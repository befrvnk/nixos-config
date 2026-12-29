package noctaliacheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"nixos-config/tools/prepare"
)

var vscodeTokenRe = regexp.MustCompile(`colors\.([a-z_0-9]+)\.default\.hex`)

type vscodeFixture struct {
	root           string
	output         string
	source         string
	extension      string
	settingsSource string
	settings       map[string]any
	registration   map[string]any
	noctaliaBin    string
	vscodeCLI      string
	env            []string
}

func newVscodeFixture() (*vscodeFixture, error) {
	root, err := os.MkdirTemp("", "vscode-theme-*")
	if err != nil {
		return nil, err
	}
	output := filepath.Join(root, "state/noctalia/vscode/NoctaliaTheme-color-theme.json")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	runtime := filepath.Join(root, "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	settingsSource := os.Getenv("VSCODE_SETTINGS")
	settingsBytes, err := os.ReadFile(settingsSource)
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	var settings map[string]any
	if err := json.Unmarshal(settingsBytes, &settings); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	regBytes, err := os.ReadFile(os.Getenv("VSCODE_TEMPLATE"))
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	var registration map[string]any
	if err := json.Unmarshal(regBytes, &registration); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	env := cloneEnv([]string{
		"NOCTALIA_CONFIG_HOME", "NOCTALIA_STATE_HOME", "DBUS_SESSION_BUS_ADDRESS",
		"VSCODE_IPC_HOOK_CLI", "VSCODE_PORTABLE", "VSCODE_EXTENSIONS",
	}, nil, map[string]string{
		"HOME":                     root,
		"XDG_CONFIG_HOME":          filepath.Join(root, "config"),
		"XDG_DATA_HOME":            filepath.Join(root, "data"),
		"XDG_STATE_HOME":           filepath.Join(root, "state"),
		"XDG_CACHE_HOME":           filepath.Join(root, "cache"),
		"XDG_RUNTIME_DIR":          runtime,
		"DISPLAY":                  "",
		"WAYLAND_DISPLAY":          "",
		"DO_NOT_TRACK":             "1",
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + filepath.Join(runtime, "no-bus"),
	})
	return &vscodeFixture{
		root:           root,
		output:         output,
		source:         filepath.Join(os.Getenv("COMMUNITY_TEMPLATE_SOURCE"), "vscode/vscode.json"),
		extension:      os.Getenv("VSCODE_EXTENSION"),
		settingsSource: settingsSource,
		settings:       settings,
		registration:   registration,
		noctaliaBin:    os.Getenv("NOCTALIA_BIN"),
		vscodeCLI:      os.Getenv("VSCODE_CLI"),
		env:            env,
	}, nil
}

func (f *vscodeFixture) close() { os.RemoveAll(f.root) }

func (f *vscodeFixture) render(palette map[string]string, mode string) (map[string]any, error) {
	srcBytes, err := os.ReadFile(f.source)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(string(srcBytes), "colors.background.default.hex") {
		return nil, fmt.Errorf("vscode template missing background token")
	}
	rendered, err := renderNoctaliaTheme(f.noctaliaBin, f.source, f.output, mode, palette, vscodeTokenRe, f.env, f.root)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(rendered), &out); err != nil {
		return nil, fmt.Errorf("parse rendered vscode theme JSON: %w", err)
	}
	return out, nil
}

func runVscodeTheme() error {
	// 1. Official extension manifest is theme-only and data is external.
	{
		f, err := newVscodeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		pkgPath := filepath.Join(f.extension, "package.json")
		raw, err := os.ReadFile(pkgPath)
		if err != nil {
			return err
		}
		var manifest struct {
			Publisher   string `json:"publisher"`
			Name        string `json:"name"`
			Version     string `json:"version"`
			Contributes struct {
				Themes []struct {
					Label   string `json:"label"`
					UITheme string `json:"uiTheme"`
					Path    string `json:"path"`
				} `json:"themes"`
			} `json:"contributes"`
		}
		if err := json.Unmarshal(raw, &manifest); err != nil {
			return err
		}
		var rawMap map[string]any
		_ = json.Unmarshal(raw, &rawMap)
		if strings.ToLower(manifest.Publisher) != "noctalia" || manifest.Name != "noctaliatheme" || manifest.Version != "0.0.5" {
			return fmt.Errorf("unexpected extension identity: %+v", manifest)
		}
		if _, hasMain := rawMap["main"]; hasMain {
			return fmt.Errorf("extension must not define main")
		}
		if _, hasAct := rawMap["activationEvents"]; hasAct {
			return fmt.Errorf("extension must not define activationEvents")
		}
		if len(manifest.Contributes.Themes) == 0 {
			return fmt.Errorf("extension missing theme contribution")
		}
		contrib := manifest.Contributes.Themes[0]
		if contrib.Label != f.settings["workbench.colorTheme"] || contrib.UITheme != "vs-dark" {
			return fmt.Errorf("extension theme contribution mismatch: %+v", contrib)
		}
		themePath := filepath.Join(f.extension, contrib.Path)
		linkTarget, err := os.Readlink(themePath)
		wantTarget := os.Getenv("MANAGED_STATE_HOME") + "/noctalia/vscode/NoctaliaTheme-color-theme.json"
		if err != nil || linkTarget != wantTarget {
			return fmt.Errorf("extension theme symlink mismatch: %q want %q (%v)", linkTarget, wantTarget, err)
		}
		if perm, err := fileModePerm(pkgPath); err != nil || perm&0o222 != 0 {
			return fmt.Errorf("extension package.json must be readonly, got %o", perm)
		}
	}

	// 2. Pinned colors follow two palettes in both modes.
	{
		f, err := newVscodeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, palette := range []map[string]string{
			{"dark": "#123456", "light": "#d0e0f0"},
			{"dark": "#653412", "light": "#f0e0d0"},
		} {
			for mode, expected := range palette {
				theme, err := f.render(palette, mode)
				if err != nil {
					return err
				}
				colors, _ := theme["colors"].(map[string]any)
				if theme["name"] != "NoctaliaTheme" || theme["type"] != "dark" ||
					colors["editor.background"] != expected || colors["editor.foreground"] != expected {
					return fmt.Errorf("vscode (%s) mismatch: name=%v type=%v bg=%v fg=%v want %s",
						mode, theme["name"], theme["type"], colors["editor.background"], colors["editor.foreground"], expected)
				}
				if tok, _ := theme["tokenColors"].([]any); len(tok) == 0 {
					return fmt.Errorf("vscode (%s) empty tokenColors", mode)
				}
				if sh, _ := theme["semanticHighlighting"].(bool); !sh {
					return fmt.Errorf("vscode (%s) semanticHighlighting not true", mode)
				}
				if stc, _ := theme["semanticTokenColors"].(map[string]any); len(stc) == 0 {
					return fmt.Errorf("vscode (%s) empty semanticTokenColors", mode)
				}
			}
		}
	}

	// 3. Actual CLI discovers the declarative extension.
	{
		f, err := newVscodeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		bashPath, err := exec.LookPath("bash")
		if err != nil {
			return err
		}
		extsDir := filepath.Join(f.root, "extensions")
		if err := os.MkdirAll(extsDir, 0o755); err != nil {
			return err
		}
		if err := os.Symlink(f.extension, filepath.Join(extsDir, "noctalia.noctaliatheme")); err != nil {
			return err
		}
		cliScript := filepath.Join(filepath.Dir(f.vscodeCLI), ".code-wrapped")
		stdout, stderr, code, err := runCmd(45*time.Second, bashPath, []string{
			cliScript, "--extensions-dir", extsDir,
			"--user-data-dir", filepath.Join(f.root, "user-data"),
			"--list-extensions", "--show-versions",
		}, f.env, "", "")
		if err != nil || code != 0 {
			return fmt.Errorf("vscode cli --list-extensions failed (%d, %v): %s", code, err, stderr)
		}
		if !strings.Contains(strings.ToLower(stdout), "noctalia.noctaliatheme@0.0.5") {
			return fmt.Errorf("vscode cli did not discover noctalia.noctaliatheme@0.0.5: %q", stdout)
		}
	}

	// 4. Managed settings keep font intent and disable competing updates.
	{
		f, err := newVscodeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		s := f.settings
		wantFontSize := 11.0 * 4.0 / 3.0
		edFS, _ := s["editor.fontSize"].(float64)
		termFS, _ := s["terminal.integrated.fontSize"].(float64)
		if s["workbench.colorTheme"] != "NoctaliaTheme" ||
			s["window.autoDetectColorScheme"] != false ||
			s["extensions.autoUpdate"] != false ||
			s["update.mode"] != "none" ||
			s["extensions.autoCheckUpdates"] != false ||
			s["editor.fontFamily"] != "JetBrainsMono Nerd Font" ||
			s["chat.fontFamily"] != "Noto Sans" ||
			math.Abs(edFS-wantFontSize) > 1e-6 ||
			math.Abs(termFS-wantFontSize) > 1e-6 {
			return fmt.Errorf("vscode managed settings mismatch: %+v", s)
		}
		regKeys := make([]string, 0, len(f.registration))
		for k := range f.registration {
			regKeys = append(regKeys, k)
		}
		slices.Sort(regKeys)
		if !slices.Equal(regKeys, []string{"input_path", "output_path"}) ||
			f.registration["output_path"] != "$XDG_STATE_HOME/noctalia/vscode/NoctaliaTheme-color-theme.json" {
			return fmt.Errorf("vscode registration mismatch: %+v", f.registration)
		}
	}

	// 5. Rendering keeps settings and extension metadata unchanged.
	{
		f, err := newVscodeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		sBefore, _ := os.ReadFile(f.settingsSource)
		mBefore, _ := os.ReadFile(filepath.Join(f.extension, "package.json"))
		lBefore, _ := os.Readlink(filepath.Join(f.extension, "themes/NoctaliaTheme-color-theme.json"))
		if _, err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		if _, err := f.render(map[string]string{"dark": "#653412", "light": "#f0e0d0"}, "light"); err != nil {
			return err
		}
		sAfter, _ := os.ReadFile(f.settingsSource)
		mAfter, _ := os.ReadFile(filepath.Join(f.extension, "package.json"))
		lAfter, _ := os.Readlink(filepath.Join(f.extension, "themes/NoctaliaTheme-color-theme.json"))
		if !bytes.Equal(sBefore, sAfter) || !bytes.Equal(mBefore, mAfter) || lBefore != lAfter {
			return fmt.Errorf("vscode render modified settings or extension metadata")
		}
	}

	// 6. Bootstrap and legacy output are writable without store changes.
	{
		f, err := newVscodeFixture()
		if err != nil {
			return err
		}
		defer f.close()
		placeholder := `{"name": "NoctaliaTheme", "type": "dark", "colors": {}, "tokenColors": []}`
		backup := filepath.Join(f.root, "original.json")
		if _, err := prepare.Prepare(f.output, backup, placeholder); err != nil {
			return err
		}
		data, _ := os.ReadFile(f.output)
		var parsed map[string]any
		if err := json.Unmarshal(data, &parsed); err != nil || parsed["name"] != "NoctaliaTheme" {
			return fmt.Errorf("vscode bootstrap mismatch: %q (%v)", string(data), err)
		}
		if err := os.Chmod(f.output, 0o444); err != nil {
			return err
		}
		seeded, err := prepare.Prepare(f.output, backup, "unused")
		if err != nil || !seeded {
			return fmt.Errorf("expected readonly vscode output re-seeded")
		}
		bak, _ := os.ReadFile(backup)
		perm, _ := fileModePerm(f.output)
		if string(bak) != placeholder || perm != 0o644 {
			return fmt.Errorf("vscode backup/perm mismatch: perm=%o", perm)
		}
		seeded2, err := prepare.Prepare(f.output, backup, "unused")
		if err != nil || seeded2 {
			return fmt.Errorf("expected second vscode prepare skipped")
		}
	}

	return nil
}
