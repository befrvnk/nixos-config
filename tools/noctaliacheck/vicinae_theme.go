package noctaliacheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"nixos-config/tools/prepare"
)

var vicinaeTokenRe = regexp.MustCompile(`colors\.([a-z_]+)\.default\.hex`)

type vicinaeProbeResult struct {
	ID          string `json:"id"`
	Variant     string `json:"variant"`
	Name        string `json:"name"`
	Diagnostics []any  `json:"diagnostics"`
	Background  string `json:"background"`
	Foreground  string `json:"foreground"`
	Accent      string `json:"accent"`
}

type vicinaeFixture struct {
	root        string
	source      string
	output      string
	icon        string
	iconSource  string
	callsPath   string
	bashPath    string
	noctaliaBin string
	probeBin    string
	env         []string
}

func newVicinaeFixture() (*vicinaeFixture, error) {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp("", "vicinae-theme-*")
	if err != nil {
		return nil, err
	}
	output := filepath.Join(root, "data/vicinae/themes/noctalia.toml")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	tools := filepath.Join(root, "bin")
	if err := os.MkdirAll(tools, 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	calls := filepath.Join(root, "vicinae-calls")
	if err := os.WriteFile(filepath.Join(tools, "vicinae"), []byte(fmt.Sprintf("#!%s\nprintf '%%s\\n' \"$*\" >> \"$VICINAE_TEST_CALLS\"\n", bashPath)), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	env := cloneEnv([]string{"NOCTALIA_CONFIG_HOME", "NOCTALIA_STATE_HOME", "VICINAE_OVERRIDES"}, nil, map[string]string{
		"HOME":                     root,
		"XDG_CONFIG_HOME":          filepath.Join(root, "config"),
		"XDG_DATA_HOME":            filepath.Join(root, "data"),
		"XDG_STATE_HOME":           filepath.Join(root, "state"),
		"XDG_CACHE_HOME":           filepath.Join(root, "cache"),
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + filepath.Join(root, "no-bus"),
		"PATH":                     tools + ":" + os.Getenv("PATH"),
		"VICINAE_TEST_CALLS":       calls,
	})
	return &vicinaeFixture{
		root:        root,
		source:      filepath.Join(os.Getenv("COMMUNITY_TEMPLATE_SOURCE"), "vicinae"),
		output:      output,
		icon:        filepath.Join(filepath.Dir(output), "noctalia.svg"),
		iconSource:  filepath.Join(os.Getenv("NOCTALIA_SOURCE"), "assets/noctalia.svg"),
		callsPath:   calls,
		bashPath:    bashPath,
		noctaliaBin: os.Getenv("NOCTALIA_BIN"),
		probeBin:    os.Getenv("VICINAE_PROBE"),
		env:         env,
	}, nil
}

func (f *vicinaeFixture) close() { os.RemoveAll(f.root) }

func (f *vicinaeFixture) apply() error {
	_, stderr, code, err := runCmd(10*time.Second, f.bashPath, []string{filepath.Join(f.source, "apply.sh"), f.iconSource}, f.env, "", "")
	if err != nil || code != 0 {
		return fmt.Errorf("vicinae apply.sh failed (%d, %v): %s", code, err, stderr)
	}
	return nil
}

func (f *vicinaeFixture) parse() (vicinaeProbeResult, error) {
	stdout, stderr, code, err := runCmd(10*time.Second, f.probeBin, []string{f.output}, f.env, "", "")
	if err != nil || code != 0 {
		return vicinaeProbeResult{}, fmt.Errorf("vicinae probe failed (%d, %v): %s", code, err, stderr)
	}
	var res vicinaeProbeResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		return res, fmt.Errorf("parse vicinae probe JSON %q: %w", stdout, err)
	}
	return res, nil
}

func (f *vicinaeFixture) render(palette map[string]string, mode string) error {
	_, err := renderNoctaliaTheme(f.noctaliaBin, filepath.Join(f.source, "vicinae.toml"), f.output, mode, palette, vicinaeTokenRe, f.env, f.root)
	return err
}

func runVicinaeTheme() error {
	// 1. Reviewed template parses two palettes in both modes.
	{
		f, err := newVicinaeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, palette := range []map[string]string{
			{"dark": "#123456", "light": "#d0e0f0"},
			{"dark": "#653412", "light": "#f0e0d0"},
		} {
			for mode, expected := range palette {
				if err := f.render(palette, mode); err != nil {
					return err
				}
				if err := f.apply(); err != nil {
					return err
				}
				theme, err := f.parse()
				if err != nil {
					return err
				}
				if theme.ID != "noctalia" || theme.Variant != mode || theme.Name != "Noctalia" ||
					len(theme.Diagnostics) != 0 || theme.Background != expected ||
					theme.Foreground != expected || theme.Accent != expected {
					return fmt.Errorf("vicinae (%s) mismatch: %+v want %s", mode, theme, expected)
				}
			}
		}
		callsBytes, _ := os.ReadFile(f.callsPath)
		for _, line := range splitLines(string(callsBytes)) {
			if line != "theme set noctalia" {
				return fmt.Errorf("unexpected vicinae call: %q", line)
			}
		}
	}

	// 2. Native reload selector matches both declarative modes.
	{
		f, err := newVicinaeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		raw, err := os.ReadFile(os.Getenv("VICINAE_SETTINGS"))
		if err != nil {
			return err
		}
		var settings struct {
			Theme map[string]struct {
				Name      string `json:"name"`
				IconTheme string `json:"icon_theme"`
			} `json:"theme"`
		}
		if err := json.Unmarshal(raw, &settings); err != nil {
			return err
		}
		for _, mode := range []string{"dark", "light"} {
			if settings.Theme[mode].Name != "noctalia" || settings.Theme[mode].IconTheme != "Papirus" {
				return fmt.Errorf("vicinae settings[%s] mismatch: %+v", mode, settings.Theme[mode])
			}
		}
		if err := f.apply(); err != nil {
			return err
		}
		callsBytes, _ := os.ReadFile(f.callsPath)
		if string(callsBytes) != "theme set noctalia\n" {
			return fmt.Errorf("vicinae calls mismatch: %q", string(callsBytes))
		}
	}

	// 3. Apply preserves existing readonly icon and config files.
	{
		f, err := newVicinaeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := os.WriteFile(f.icon, []byte("original legacy icon"), 0o444); err != nil {
			return err
		}
		cfgDir := filepath.Join(f.root, "config/vicinae")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			return err
		}
		managedBytes, _ := os.ReadFile(os.Getenv("VICINAE_SETTINGS"))
		managed := filepath.Join(f.root, "declarative-settings.json")
		if err := os.WriteFile(managed, managedBytes, 0o444); err != nil {
			return err
		}
		if err := os.Symlink(managed, filepath.Join(cfgDir, "nix.json")); err != nil {
			return err
		}
		userCfg := filepath.Join(cfgDir, "settings.json")
		if err := os.WriteFile(userCfg, []byte("{\"unrelated\":true}\n"), 0o644); err != nil {
			return err
		}
		if err := f.apply(); err != nil {
			return err
		}
		iconData, _ := os.ReadFile(f.icon)
		iconPerm, _ := fileModePerm(f.icon)
		mAfter, _ := os.ReadFile(managed)
		uAfter, _ := os.ReadFile(userCfg)
		if string(iconData) != "original legacy icon" || iconPerm != 0o444 || !isSymlink(filepath.Join(cfgDir, "nix.json")) ||
			!bytes.Equal(mAfter, managedBytes) || string(uAfter) != "{\"unrelated\":true}\n" {
			return fmt.Errorf("vicinae apply modified protected icon or config")
		}
	}

	// 4. Apply installs missing icon without overwrite on repeat.
	{
		f, err := newVicinaeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.apply(); err != nil {
			return err
		}
		got, _ := os.ReadFile(f.icon)
		want, _ := os.ReadFile(f.iconSource)
		if !bytes.Equal(got, want) {
			return fmt.Errorf("vicinae installed icon mismatch")
		}
		ino, _ := fileInode(f.icon)
		if err := f.apply(); err != nil {
			return err
		}
		afterIno, _ := fileInode(f.icon)
		if afterIno != ino {
			return fmt.Errorf("vicinae apply overwrote existing icon")
		}
	}

	// 5. Placeholder uses builtin inheritance until first render.
	{
		f, err := newVicinaeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		ph := "[meta]\nname = \"Noctalia\"\ndescription = \"Awaiting native template\"\nvariant = \"dark\"\ninherits = \"vicinae-dark\"\n"
		if _, err := prepare.Prepare(f.output, filepath.Join(f.root, "backup.toml"), ph); err != nil {
			return err
		}
		theme, err := f.parse()
		if err != nil {
			return err
		}
		if theme.ID != "noctalia" || theme.Variant != "dark" || len(theme.Diagnostics) != 0 || !hexColor.MatchString(theme.Background) {
			return fmt.Errorf("vicinae placeholder mismatch: %+v", theme)
		}
	}

	// 6. Protected output migration preserves rendered theme and backup.
	{
		f, err := newVicinaeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		if err := f.apply(); err != nil {
			return err
		}
		before, _ := os.ReadFile(f.output)
		if err := os.Chmod(f.output, 0o444); err != nil {
			return err
		}
		backup := filepath.Join(f.root, "backup.toml")
		seeded, err := prepare.Prepare(f.output, backup, "unused placeholder")
		if err != nil || !seeded {
			return fmt.Errorf("expected readonly vicinae re-seeded")
		}
		bak, _ := os.ReadFile(backup)
		if !bytes.Equal(bak, before) {
			return fmt.Errorf("vicinae backup mismatch")
		}
		seeded2, err := prepare.Prepare(f.output, backup, "unused placeholder")
		if err != nil || seeded2 {
			return fmt.Errorf("expected second vicinae prepare skipped")
		}
		theme, err := f.parse()
		if err != nil || theme.Background != "#123456" {
			return fmt.Errorf("vicinae post-prepare mismatch: %+v (%v)", theme, err)
		}
	}

	return nil
}
