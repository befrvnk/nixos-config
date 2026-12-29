package noctaliacheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"nixos-config/tools/prepare"
)

var zedTokenRe = regexp.MustCompile(`colors\.([a-z_0-9]+)\.(?:dark|light|default)\.hex`)

type zedFamily struct {
	Name   string `json:"name"`
	Themes []struct {
		Name       string         `json:"name"`
		Appearance string         `json:"appearance"`
		Style      map[string]any `json:"style"`
	} `json:"themes"`
}

type zedFixture struct {
	root        string
	config      string
	output      string
	template    string
	settings    map[string]any
	noctaliaBin string
	bashPath    string
	env         []string
}

func newZedFixture() (*zedFixture, error) {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp("", "zed-theme-*")
	if err != nil {
		return nil, err
	}
	config := filepath.Join(root, "config")
	output := filepath.Join(config, "zed/themes/noctalia.json")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	settingsBytes, err := os.ReadFile(os.Getenv("ZED_SETTINGS"))
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	var settings map[string]any
	if err := json.Unmarshal(settingsBytes, &settings); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	env := cloneEnv([]string{"NOCTALIA_CONFIG_HOME", "NOCTALIA_STATE_HOME", "DBUS_SESSION_BUS_ADDRESS"}, nil, map[string]string{
		"HOME":            root,
		"XDG_CONFIG_HOME": config,
		"XDG_DATA_HOME":   filepath.Join(root, "data"),
		"XDG_STATE_HOME":  filepath.Join(root, "state"),
		"XDG_CACHE_HOME":  filepath.Join(root, "cache"),
	})
	return &zedFixture{
		root:        root,
		config:      config,
		output:      output,
		template:    filepath.Join(os.Getenv("COMMUNITY_TEMPLATE_SOURCE"), "zed/zed.json"),
		settings:    settings,
		noctaliaBin: os.Getenv("NOCTALIA_BIN"),
		bashPath:    bashPath,
		env:         env,
	}, nil
}

func (f *zedFixture) close() { os.RemoveAll(f.root) }

func (f *zedFixture) render(palette map[string]string, defaultMode string) (zedFamily, error) {
	srcBytes, err := os.ReadFile(f.template)
	if err != nil {
		return zedFamily{}, err
	}
	if !strings.Contains(string(srcBytes), "colors.background.") {
		return zedFamily{}, fmt.Errorf("zed template missing background token")
	}
	rendered, err := renderNoctaliaTheme(f.noctaliaBin, f.template, f.output, defaultMode, palette, zedTokenRe, f.env, f.root)
	if err != nil {
		return zedFamily{}, err
	}
	var fam zedFamily
	if err := json.Unmarshal([]byte(rendered), &fam); err != nil {
		return fam, fmt.Errorf("parse zed family JSON: %w", err)
	}
	return fam, nil
}

func (f *zedFixture) mergeSettings() (map[string]any, error) {
	bodyBytes, err := os.ReadFile(os.Getenv("ZED_SETTINGS_ACTIVATION"))
	if err != nil {
		return nil, err
	}
	managedCfg := os.Getenv("MANAGED_CONFIG_HOME")
	body := string(bodyBytes)
	if !strings.Contains(body, managedCfg+"/zed/settings.json") {
		return nil, fmt.Errorf("zed activation script missing %s/zed/settings.json", managedCfg)
	}
	body = strings.ReplaceAll(body, managedCfg, f.config)
	if strings.Contains(body, managedCfg) {
		return nil, fmt.Errorf("zed activation script still references managed config home")
	}
	_, stderr, code, err := runCmd(15*time.Second, f.bashPath, []string{"-eu", "-c", body}, f.env, "", "")
	if err != nil || code != 0 {
		return nil, fmt.Errorf("zed settings activation failed (%d, %v): %s", code, err, stderr)
	}
	raw, err := os.ReadFile(filepath.Join(f.config, "zed/settings.json"))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func runZedTheme() error {
	// 1. Upstream family renders two palettes and all four variants.
	{
		f, err := newZedFixture()
		if err != nil {
			return err
		}
		defer f.close()
		wantNames := map[string]bool{
			"Noctalia Dark":              true,
			"Noctalia Light":             true,
			"Noctalia Dark Transparent":  true,
			"Noctalia Light Transparent": true,
		}
		themeCfg, _ := f.settings["theme"].(map[string]any)
		for _, palette := range []map[string]string{
			{"dark": "#123456", "light": "#d0e0f0"},
			{"dark": "#653412", "light": "#f0e0d0"},
		} {
			for _, defMode := range []string{"dark", "light"} {
				fam, err := f.render(palette, defMode)
				if err != nil {
					return err
				}
				if fam.Name != "Noctalia" || len(fam.Themes) != len(wantNames) {
					return fmt.Errorf("zed family header mismatch: name=%q count=%d", fam.Name, len(fam.Themes))
				}
				for _, th := range fam.Themes {
					if !wantNames[th.Name] {
						return fmt.Errorf("unexpected zed variant %q", th.Name)
					}
					expected := palette[th.Appearance]
					appearance := "opaque"
					edBg := expected
					if strings.Contains(th.Name, "Transparent") {
						appearance = "transparent"
						edBg = "#00000000"
					}
					bg, _ := th.Style["background"].(string)
					syntax, _ := th.Style["syntax"].(map[string]any)
					if !strings.HasPrefix(bg, expected) || th.Style["editor.background"] != edBg ||
						th.Style["editor.foreground"] != expected || th.Style["background.appearance"] != appearance ||
						len(syntax) == 0 {
						return fmt.Errorf("zed variant %s style mismatch: bg=%q edBg=%v edFg=%v app=%v",
							th.Name, bg, th.Style["editor.background"], th.Style["editor.foreground"], th.Style["background.appearance"])
					}
				}
				for _, mode := range []string{"dark", "light"} {
					sel, _ := themeCfg[mode].(string)
					if !wantNames[sel] {
						return fmt.Errorf("zed settings theme.%s=%q not in rendered variants", mode, sel)
					}
				}
			}
		}
	}

	// 2. Family bytes do not depend on active mode.
	{
		f, err := newZedFixture()
		if err != nil {
			return err
		}
		defer f.close()
		palette := map[string]string{"dark": "#123456", "light": "#d0e0f0"}
		if _, err := f.render(palette, "dark"); err != nil {
			return err
		}
		before, _ := os.ReadFile(f.output)
		if _, err := f.render(palette, "light"); err != nil {
			return err
		}
		after, _ := os.ReadFile(f.output)
		if !bytes.Equal(before, after) {
			return fmt.Errorf("zed family bytes depended on active mode")
		}
	}

	// 3. Actual settings merger preserves unrelated user preferences.
	{
		f, err := newZedFixture()
		if err != nil {
			return err
		}
		defer f.close()
		target := filepath.Join(f.config, "zed/settings.json")
		initial := `{
// Mutable user preferences must survive the managed theme change.
"theme": "Base16 Catppuccin Latte",
"icon_theme": "Catppuccin Mocha",
"auto_install_extensions": {"python": true},
"languages": {"Python": {"language_servers": ["ruff"]}}
}`
		if err := os.WriteFile(target, []byte(initial), 0o600); err != nil {
			return err
		}
		merged, err := f.mergeSettings()
		if err != nil {
			return err
		}
		wantTheme := map[string]any{"mode": "system", "dark": "Noctalia Dark", "light": "Noctalia Light"}
		ext, _ := merged["auto_install_extensions"].(map[string]any)
		langs, _ := merged["languages"].(map[string]any)
		py, _ := langs["Python"].(map[string]any)
		pyLS, _ := py["language_servers"].([]any)
		tabBar, _ := merged["tab_bar"].(map[string]any)
		bufFS, _ := merged["buffer_font_size"].(float64)
		uiFS, _ := merged["ui_font_size"].(float64)
		wantFS := 11.0 * 4.0 / 3.0
		if !reflect.DeepEqual(merged["theme"], wantTheme) ||
			merged["icon_theme"] != "Catppuccin Mocha" ||
			ext["python"] != true || ext["nix"] != true ||
			len(pyLS) != 1 || pyLS[0] != "ruff" ||
			merged["buffer_font_family"] != "JetBrainsMono Nerd Font" ||
			merged["ui_font_family"] != "Noto Sans" ||
			math.Abs(bufFS-wantFS) > 1e-6 || math.Abs(uiFS-wantFS) > 1e-6 ||
			tabBar["show"] != false {
			return fmt.Errorf("zed merged settings mismatch: %+v", merged)
		}
		if perm, err := fileModePerm(target); err != nil || perm != 0o600 {
			return fmt.Errorf("zed settings mode changed: %o", perm)
		}
		merged2, err := f.mergeSettings()
		if err != nil || !reflect.DeepEqual(merged, merged2) {
			return fmt.Errorf("zed settings merger not idempotent")
		}
	}

	// 4. Rendering never changes editor settings.
	{
		f, err := newZedFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if _, err := f.mergeSettings(); err != nil {
			return err
		}
		target := filepath.Join(f.config, "zed/settings.json")
		before, _ := os.ReadFile(target)
		if _, err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		if _, err := f.render(map[string]string{"dark": "#653412", "light": "#f0e0d0"}, "light"); err != nil {
			return err
		}
		after, _ := os.ReadFile(target)
		if !bytes.Equal(before, after) {
			return fmt.Errorf("zed render modified settings.json")
		}
	}

	// 5. Protected runtime family is backed up and kept on activation.
	{
		f, err := newZedFixture()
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
		backup := filepath.Join(f.root, "original.json")
		seeded, err := prepare.Prepare(f.output, backup, "{}")
		if err != nil || !seeded {
			return fmt.Errorf("expected readonly zed family re-seeded")
		}
		bak, _ := os.ReadFile(backup)
		if !bytes.Equal(bak, before) {
			return fmt.Errorf("zed backup mismatch")
		}
		seeded2, err := prepare.Prepare(f.output, backup, "{}")
		if err != nil || seeded2 {
			return fmt.Errorf("expected second zed prepare skipped")
		}
		after, _ := os.ReadFile(f.output)
		if !bytes.Equal(after, before) {
			return fmt.Errorf("zed family contents changed")
		}
	}

	// 6. Bootstrap family exposes the declarative selectors.
	{
		f, err := newZedFixture()
		if err != nil {
			return err
		}
		defer f.close()
		themeCfg, _ := f.settings["theme"].(map[string]any)
		phObj := map[string]any{
			"name":   "Noctalia",
			"author": "Noctalia",
			"themes": []map[string]any{
				{"name": themeCfg["dark"], "appearance": "dark", "style": map[string]any{}},
				{"name": themeCfg["light"], "appearance": "light", "style": map[string]any{}},
			},
		}
		phBytes, _ := json.Marshal(phObj)
		if _, err := prepare.Prepare(f.output, filepath.Join(f.root, "backup.json"), string(phBytes)); err != nil {
			return err
		}
		data, _ := os.ReadFile(f.output)
		var fam zedFamily
		if err := json.Unmarshal(data, &fam); err != nil || len(fam.Themes) != 2 {
			return fmt.Errorf("zed bootstrap family mismatch: %+v (%v)", fam, err)
		}
		if perm, err := fileModePerm(f.output); err != nil || isSymlink(f.output) || perm != 0o644 {
			return fmt.Errorf("zed bootstrap file must be regular 0644, got %o", perm)
		}
	}

	return nil
}
