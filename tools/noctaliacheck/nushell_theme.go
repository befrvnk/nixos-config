package noctaliacheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"nixos-config/tools/prepare"
)

var nuTokenRe = regexp.MustCompile(`colors\.([a-z_0-9]+)\.default\.hex`)

type nuThemeFixture struct {
	root        string
	output      string
	template    string
	reader      string
	noctaliaBin string
	nuCLI       string
	env         []string
}

func newNuThemeFixture() (*nuThemeFixture, error) {
	root, err := os.MkdirTemp("", "nu-theme-*")
	if err != nil {
		return nil, err
	}
	output := filepath.Join(root, "state/nushell/theme.nuon")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	env := cloneEnv([]string{"NOCTALIA_CONFIG_HOME", "NOCTALIA_STATE_HOME", "NUSHELL_THEME_MTIME"}, nil, map[string]string{
		"HOME":            root,
		"XDG_STATE_HOME":  filepath.Join(root, "state"),
		"XDG_CONFIG_HOME": filepath.Join(root, "config"),
		"XDG_DATA_HOME":   filepath.Join(root, "data"),
		"XDG_CACHE_HOME":  filepath.Join(root, "cache"),
	})
	return &nuThemeFixture{
		root:        root,
		output:      output,
		template:    os.Getenv("NUSHELL_THEME_TEMPLATE"),
		reader:      os.Getenv("NUSHELL_THEME_READER"),
		noctaliaBin: os.Getenv("NOCTALIA_BIN"),
		nuCLI:       os.Getenv("NUSHELL_CLI"),
		env:         env,
	}, nil
}

func (f *nuThemeFixture) close() { os.RemoveAll(f.root) }

func (f *nuThemeFixture) nu(code string) (any, error) {
	script := filepath.Join(f.root, "test.nu")
	if err := os.WriteFile(script, []byte(code), 0o644); err != nil {
		return nil, err
	}
	stdout, stderr, exitCode, err := runCmd(15*time.Second, f.nuCLI, []string{"--no-config-file", script}, f.env, "", "")
	if err != nil || exitCode != 0 {
		return nil, fmt.Errorf("nu failed (%d, %v): %s", exitCode, err, stderr)
	}
	var out any
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		return nil, fmt.Errorf("parse nu JSON %q: %w", stdout, err)
	}
	return out, nil
}

func (f *nuThemeFixture) render(palette map[string]string, mode string, output string) error {
	if output == "" {
		output = f.output
	}
	_, err := renderNoctaliaTheme(f.noctaliaBin, f.template, output, mode, palette, nuTokenRe, f.env, f.root)
	return err
}

func (f *nuThemeFixture) source() string {
	return fmt.Sprintf("source '%s'\n", f.reader)
}

func runNushellTheme() error {
	// 1. Two palettes and modes produce real Nu color records.
	{
		f, err := newNuThemeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, palette := range []map[string]string{
			{"dark": "#123456", "light": "#d0e0f0"},
			{"dark": "#653412", "light": "#f0e0d0"},
		} {
			for mode, expected := range palette {
				if err := f.render(palette, mode, ""); err != nil {
					return err
				}
				raw, err := f.nu(f.source() + "$env.config.color_config | to json --raw\n")
				if err != nil {
					return err
				}
				theme, ok := raw.(map[string]any)
				if !ok {
					return fmt.Errorf("color_config not object: %#v", raw)
				}
				if theme["header"] != expected || theme["string"] != expected || theme["hints"] != expected {
					return fmt.Errorf("nu color mismatch (%s): %+v want %s", mode, theme, expected)
				}
				shapeInt, _ := theme["shape_int"].(map[string]any)
				shapeGarbage, _ := theme["shape_garbage"].(map[string]any)
				if shapeInt["fg"] != expected || shapeInt["attr"] != "b" ||
					shapeGarbage["fg"] != expected || shapeGarbage["bg"] != expected {
					return fmt.Errorf("nu shape colors mismatch (%s): int=%v garbage=%v", mode, shapeInt, shapeGarbage)
				}
			}
		}
	}

	// 2. Same-session prompt reload preserves other hooks and settings.
	{
		f, err := newNuThemeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark", ""); err != nil {
			return err
		}
		nextFile := filepath.Join(f.root, "next.nuon")
		if err := f.render(map[string]string{"dark": "#653412", "light": "#f0e0d0"}, "light", nextFile); err != nil {
			return err
		}
		code := `$env.config.hooks.pre_prompt = [{|| $env.EXISTING_HOOK = 'kept'}]
$env.config.show_banner = false
let bindings = $env.config.keybindings
let completions = $env.config.completions
` + f.source() + fmt.Sprintf(`
let before = $env.config.color_config.header
sleep 20ms
open --raw '%s' | save --force (nushell-theme-path)
do --env ($env.config.hooks.pre_prompt | last)
do --env ($env.config.hooks.pre_prompt | first)
{before: $before, after: $env.config.color_config.header,
 hooks: ($env.config.hooks.pre_prompt | length), existing: $env.EXISTING_HOOK,
 keys_unchanged: ($bindings == $env.config.keybindings),
 completion_unchanged: ($completions == $env.config.completions), banner: $env.config.show_banner} | to json --raw
`, nextFile)
		raw, err := f.nu(code)
		if err != nil {
			return err
		}
		got := raw.(map[string]any)
		if got["before"] != "#123456" || got["after"] != "#f0e0d0" || got["hooks"] != float64(2) ||
			got["existing"] != "kept" || got["keys_unchanged"] != true || got["completion_unchanged"] != true || got["banner"] != false {
			return fmt.Errorf("nu prompt reload mismatch: %+v", got)
		}
	}

	// 3. Missing, empty, non-record, and partial data leave existing colors intact.
	{
		f, err := newNuThemeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, tc := range []*string{nil, strPtr("{}"), strPtr("[1 2]"), strPtr("{ header:")} {
			if tc == nil {
				_ = os.Remove(f.output)
			} else {
				if err := os.WriteFile(f.output, []byte(*tc), 0o644); err != nil {
					return err
				}
			}
			raw, err := f.nu("$env.config.color_config = {header: 'green'}\n" + f.source() + `
{header: $env.config.color_config.header, cached: ('NUSHELL_THEME_MTIME' in $env)} | to json --raw
`)
			if err != nil {
				return err
			}
			got := raw.(map[string]any)
			if got["header"] != "green" || got["cached"] != false {
				return fmt.Errorf("malformed nuon corrupted colors: %+v", got)
			}
		}
	}

	// 4. Failed refresh keeps colors and retries when valid data arrives.
	{
		f, err := newNuThemeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark", ""); err != nil {
			return err
		}
		nextFile := filepath.Join(f.root, "next.nuon")
		if err := f.render(map[string]string{"dark": "#653412", "light": "#f0e0d0"}, "dark", nextFile); err != nil {
			return err
		}
		code := f.source() + fmt.Sprintf(`
let stamp = $env.NUSHELL_THEME_MTIME
sleep 20ms
'{ header:' | save --force (nushell-theme-path)
refresh-nushell-theme
let retained = ($env.config.color_config.header == '#123456' and $env.NUSHELL_THEME_MTIME == $stamp)
open --raw '%s' | save --force (nushell-theme-path)
refresh-nushell-theme
{retained: $retained, repaired: $env.config.color_config.header} | to json --raw
`, nextFile)
		raw, err := f.nu(code)
		if err != nil {
			return err
		}
		got := raw.(map[string]any)
		if got["retained"] != true || got["repaired"] != "#653412" {
			return fmt.Errorf("nu refresh retry mismatch: %+v", got)
		}
	}

	// 5. Unchanged file skips reload and XDG path is used.
	{
		f, err := newNuThemeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark", ""); err != nil {
			return err
		}
		raw, err := f.nu(f.source() + `
$env.config.color_config.header = 'yellow'
refresh-nushell-theme
{header: $env.config.color_config.header, path: (nushell-theme-path)} | to json --raw
`)
		if err != nil {
			return err
		}
		got := raw.(map[string]any)
		if got["header"] != "yellow" || got["path"] != f.output {
			return fmt.Errorf("nu unchanged skip mismatch: %+v want path %s", got, f.output)
		}
		if _, err := os.Stat(filepath.Join(f.root, ".local/state/nushell")); err == nil {
			return fmt.Errorf("nu touched default ~/.local/state/nushell")
		}
	}

	// 6. Bootstrap and protected output preserve native data.
	{
		f, err := newNuThemeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		backup := filepath.Join(f.root, "original.nuon")
		if _, err := prepare.Prepare(f.output, backup, "{}"); err != nil {
			return err
		}
		loaded, err := f.nu(f.source() + "load-nushell-theme | to json --raw\n")
		if err != nil || loaded != nil {
			return fmt.Errorf("bootstrap nuon load mismatch: %#v (%v)", loaded, err)
		}
		if err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark", ""); err != nil {
			return err
		}
		before, _ := os.ReadFile(f.output)
		if err := os.Chmod(f.output, 0o444); err != nil {
			return err
		}
		seeded, err := prepare.Prepare(f.output, backup, "{}")
		if err != nil || !seeded {
			return fmt.Errorf("expected readonly nuon re-seeded")
		}
		bak, _ := os.ReadFile(backup)
		if !bytes.Equal(bak, before) {
			return fmt.Errorf("nuon backup mismatch")
		}
		seeded2, err := prepare.Prepare(f.output, backup, "{}")
		if err != nil || seeded2 {
			return fmt.Errorf("expected second nuon prepare skipped")
		}
		hdr, err := f.nu(f.source() + "$env.config.color_config.header | to json --raw\n")
		if err != nil || hdr != "#123456" {
			return fmt.Errorf("nuon post-prepare mismatch: %#v (%v)", hdr, err)
		}
	}

	return nil
}

func strPtr(s string) *string { return &s }
