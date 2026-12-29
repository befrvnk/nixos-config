package noctaliacheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"nixos-config/tools/prepare"
	"nixos-config/tools/simpletoml"
)

var starshipTokenRe = regexp.MustCompile(`colors\.([a-z_0-9]+)\.default\.hex`)

type starshipFixture struct {
	root        string
	output      string
	template    string
	base        string
	noctaliaBin string
	starshipCLI string
	env         []string
}

func newStarshipFixture() (*starshipFixture, error) {
	root, err := os.MkdirTemp("", "starship-theme-*")
	if err != nil {
		return nil, err
	}
	output := filepath.Join(root, "state/noctalia/starship.toml")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	env := cloneEnv(nil, nil, map[string]string{
		"HOME":            root,
		"STARSHIP_CONFIG": output,
		"STARSHIP_CACHE":  filepath.Join(root, "cache/starship"),
		"STARSHIP_SHELL":  "nu",
		"XDG_CONFIG_HOME": filepath.Join(root, "config"),
		"XDG_STATE_HOME":  filepath.Join(root, "state"),
		"XDG_DATA_HOME":   filepath.Join(root, "data"),
		"XDG_CACHE_HOME":  filepath.Join(root, "cache"),
		"TERM":            "xterm-256color",
		"COLORTERM":       "truecolor",
	})
	return &starshipFixture{
		root:        root,
		output:      output,
		template:    os.Getenv("STARSHIP_TEMPLATE"),
		base:        os.Getenv("STARSHIP_BASE"),
		noctaliaBin: os.Getenv("NOCTALIA_BIN"),
		starshipCLI: os.Getenv("STARSHIP_CLI"),
		env:         env,
	}, nil
}

func (f *starshipFixture) close() { os.RemoveAll(f.root) }

func (f *starshipFixture) render(palette map[string]string, mode string) (map[string]any, error) {
	rendered, err := renderNoctaliaTheme(f.noctaliaBin, f.template, f.output, mode, palette, starshipTokenRe, f.env, f.root)
	if err != nil {
		return nil, err
	}
	return simpletoml.Parse(rendered)
}

func (f *starshipFixture) character() (string, error) {
	stdout, stderr, code, err := runCmd(15*time.Second, f.starshipCLI, []string{"module", "character", "--status", "0"}, f.env, f.root, "")
	if err != nil || code != 0 {
		return "", fmt.Errorf("starship module character failed (%d, %v): %s", code, err, stderr)
	}
	if strings.Contains(stderr, "Error") || !strings.Contains(stdout, "❯") {
		return "", fmt.Errorf("starship character unexpected output: stdout=%q stderr=%q", stdout, stderr)
	}
	return stdout, nil
}

func runStarshipTheme() error {
	// 1. Native palette is unmodified and managed base is the prefix.
	{
		f, err := newStarshipFixture()
		if err != nil {
			return err
		}
		defer f.close()
		shipped, err := os.ReadFile(filepath.Join(os.Getenv("NOCTALIA_COMMUNITY_TEMPLATES"), "starship/starship.toml"))
		if err != nil {
			return err
		}
		tplBytes, err := os.ReadFile(f.template)
		if err != nil {
			return err
		}
		baseBytes, err := os.ReadFile(f.base)
		if err != nil {
			return err
		}
		if !bytes.HasSuffix(tplBytes, shipped) || !bytes.HasPrefix(tplBytes, baseBytes) {
			return fmt.Errorf("starship template prefix/suffix mismatch")
		}
		baseParsed, err := simpletoml.Parse(string(baseBytes))
		if err != nil {
			return err
		}
		if baseParsed["palette"] != "noctalia" {
			return fmt.Errorf("starship base palette mismatch: %#v", baseParsed["palette"])
		}
		perm, err := fileModePerm(f.base)
		if err != nil || perm&0o222 != 0 {
			return fmt.Errorf("starship base should be readonly, got %o", perm)
		}
	}

	// 2. Two palettes and modes parse as complete Starship configs.
	{
		f, err := newStarshipFixture()
		if err != nil {
			return err
		}
		defer f.close()
		baseBytes, _ := os.ReadFile(f.base)
		baseParsed, err := simpletoml.Parse(string(baseBytes))
		if err != nil {
			return err
		}
		for _, palette := range []map[string]string{
			{"dark": "#123456", "light": "#d0e0f0"},
			{"dark": "#653412", "light": "#f0e0d0"},
		} {
			for mode, expected := range palette {
				res, err := f.render(palette, mode)
				if err != nil {
					return err
				}
				if res["palette"] != "noctalia" {
					return fmt.Errorf("starship (%s) palette mismatch: %#v", mode, res["palette"])
				}
				pals, _ := res["palettes"].(map[string]any)
				noc, _ := pals["noctalia"].(map[string]any)
				if noc["green"] != expected || noc["text"] != expected {
					return fmt.Errorf("starship (%s) colors mismatch: %+v want %s", mode, noc, expected)
				}
				if _, hasBase16 := pals["base16"]; hasBase16 {
					return fmt.Errorf("starship (%s) must not define base16 palette", mode)
				}
				for key, wantVal := range baseParsed {
					if key == "palettes" {
						wantPals, _ := wantVal.(map[string]any)
						for name, pv := range wantPals {
							if !reflect.DeepEqual(pals[name], pv) {
								return fmt.Errorf("starship base palette %s changed", name)
							}
						}
					} else if !reflect.DeepEqual(res[key], wantVal) {
						return fmt.Errorf("starship base key %s changed: got %#v want %#v", key, res[key], wantVal)
					}
				}
			}
		}
	}

	// 3. Real Starship prompt uses latest RGB palette.
	{
		f, err := newStarshipFixture()
		if err != nil {
			return err
		}
		defer f.close()
		palette := map[string]string{"dark": "#123456", "light": "#d0e0f0"}
		for mode, expected := range palette {
			if _, err := f.render(palette, mode); err != nil {
				return err
			}
			ch, err := f.character()
			if err != nil {
				return err
			}
			var r, g, b int
			fmt.Sscanf(expected, "#%02x%02x%02x", &r, &g, &b)
			marker := fmt.Sprintf(";2;%d;%d;%d", r, g, b)
			if !strings.Contains(ch, marker) {
				return fmt.Errorf("starship (%s) missing RGB marker %s in %q", mode, marker, ch)
			}
		}
	}

	// 4. Native config printing and pointers do not write base.
	{
		f, err := newStarshipFixture()
		if err != nil {
			return err
		}
		defer f.close()
		before, _ := os.ReadFile(f.base)
		if _, err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		stdout, stderr, code, err := runCmd(15*time.Second, f.starshipCLI, []string{"print-config", "palette"}, f.env, f.root, "")
		if err != nil || code != 0 || !strings.Contains(stdout, "noctalia") {
			return fmt.Errorf("starship print-config failed (%d, %v): %s / %s", code, err, stdout, stderr)
		}
		after, _ := os.ReadFile(f.base)
		if !bytes.Equal(before, after) {
			return fmt.Errorf("starship base modified")
		}
		ptrBytes, err := os.ReadFile(os.Getenv("STARSHIP_POINTERS"))
		if err != nil {
			return err
		}
		var ptr struct {
			Session string         `json:"session"`
			Nushell string         `json:"nushell"`
			Entry   map[string]any `json:"entry"`
		}
		if err := json.Unmarshal(ptrBytes, &ptr); err != nil {
			return err
		}
		want := os.Getenv("MANAGED_STATE_HOME") + "/noctalia/starship.toml"
		if ptr.Session != want || ptr.Nushell != want {
			return fmt.Errorf("starship pointers mismatch: %+v want %q", ptr, want)
		}
		keys := make([]string, 0, len(ptr.Entry))
		for k := range ptr.Entry {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, []string{"input_path", "output_path"}) {
			return fmt.Errorf("starship entry keys mismatch: %v", keys)
		}
	}

	// 5. Bootstrap keeps Starship functional before first palette.
	{
		f, err := newStarshipFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if _, err := prepare.Prepare(f.output, filepath.Join(f.root, "backup.toml"), "# Awaiting native palette.\n"); err != nil {
			return err
		}
		data, _ := os.ReadFile(f.output)
		parsed, err := simpletoml.Parse(string(data))
		if err != nil || len(parsed) != 0 {
			return fmt.Errorf("starship bootstrap parse mismatch: %#v (%v)", parsed, err)
		}
		if _, err := f.character(); err != nil {
			return err
		}
	}

	// 6. Protected runtime config is preserved and backed up.
	{
		f, err := newStarshipFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if _, err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		before, _ := os.ReadFile(f.output)
		if err := os.Chmod(f.output, 0o444); err != nil {
			return err
		}
		backup := filepath.Join(f.root, "backup.toml")
		seeded, err := prepare.Prepare(f.output, backup, "unused")
		if err != nil || !seeded {
			return fmt.Errorf("expected readonly starship re-seeded")
		}
		bak, _ := os.ReadFile(backup)
		if !bytes.Equal(bak, before) {
			return fmt.Errorf("starship backup mismatch")
		}
		seeded2, err := prepare.Prepare(f.output, backup, "unused")
		if err != nil || seeded2 {
			return fmt.Errorf("expected second starship prepare skipped")
		}
		if _, err := f.character(); err != nil {
			return err
		}
	}

	return nil
}
