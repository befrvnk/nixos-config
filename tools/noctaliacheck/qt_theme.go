package noctaliacheck

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"nixos-config/tools/prepare"
)

var (
	qtTokenRe = regexp.MustCompile(`colors\.([a-z_]+)\.default\.hex`)
	hexColor  = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

func parseINI(content string) map[string]map[string]string {
	sections := make(map[string]map[string]string)
	current := ""
	for _, raw := range splitLines(content) {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			current = strings.TrimSpace(line[1 : len(line)-1])
			if _, ok := sections[current]; !ok {
				sections[current] = make(map[string]string)
			}
			continue
		}
		if current == "" {
			continue
		}
		if eq := strings.IndexByte(line, '='); eq >= 0 {
			k := strings.TrimSpace(line[:eq])
			v := strings.TrimSpace(line[eq+1:])
			sections[current][k] = v
		}
	}
	return sections
}

type qtTarget struct {
	path     string
	contents string
}

type qtFixture struct {
	root        string
	config      string
	template    string
	noctaliaBin string
	baseEnv     map[string]string
	targets     map[string]qtTarget
}

func newQtFixture() (*qtFixture, error) {
	root, err := os.MkdirTemp("", "qt-theme-*")
	if err != nil {
		return nil, err
	}
	config := filepath.Join(root, "config")
	runtime := filepath.Join(root, "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	targets := make(map[string]qtTarget, 2)
	for _, major := range []string{"5", "6"} {
		dir := filepath.Join(config, "qt"+major+"ct")
		output := filepath.Join(dir, "colors/noctalia.conf")
		if _, err := prepare.Prepare(output, filepath.Join(root, "backup-"+major), "[ColorScheme]\n"); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
		srcBytes, err := os.ReadFile(os.Getenv("QT" + major + "_CONFIG_SOURCE"))
		if err != nil {
			os.RemoveAll(root)
			return nil, err
		}
		contents := strings.ReplaceAll(string(srcBytes), os.Getenv("MANAGED_CONFIG_HOME"), config)
		target := filepath.Join(root, "managed-qt"+major+"ct.conf")
		if err := os.WriteFile(target, []byte(contents), 0o444); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
		if err := os.Symlink(target, filepath.Join(dir, "qt"+major+"ct.conf")); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
		targets[major] = qtTarget{path: target, contents: contents}
	}
	return &qtFixture{
		root:        root,
		config:      config,
		template:    filepath.Join(os.Getenv("NOCTALIA_SOURCE"), "assets/templates/qt/qtct.conf"),
		noctaliaBin: os.Getenv("NOCTALIA_BIN"),
		baseEnv: map[string]string{
			"HOME":                     root,
			"XDG_CONFIG_HOME":          config,
			"XDG_DATA_HOME":            filepath.Join(root, "data"),
			"XDG_DATA_DIRS":            filepath.Join(root, "data"),
			"XDG_STATE_HOME":           filepath.Join(root, "state"),
			"XDG_CACHE_HOME":           filepath.Join(root, "cache"),
			"XDG_RUNTIME_DIR":          runtime,
			"DISPLAY":                  "",
			"WAYLAND_DISPLAY":          "",
			"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + filepath.Join(runtime, "no-bus"),
			"QT_QPA_PLATFORM":          "offscreen",
			"QT_QPA_PLATFORMTHEME":     "qt5ct",
		},
		targets: targets,
	}, nil
}

func (f *qtFixture) close() { os.RemoveAll(f.root) }

func (f *qtFixture) env(extra map[string]string) []string {
	merged := make(map[string]string, len(f.baseEnv)+len(extra))
	for k, v := range f.baseEnv {
		merged[k] = v
	}
	for k, v := range extra {
		merged[k] = v
	}
	return cloneEnv([]string{"NOCTALIA_CONFIG_HOME", "NOCTALIA_STATE_HOME", "QT_STYLE_OVERRIDE"}, nil, merged)
}

func (f *qtFixture) probe(major string) (map[string]any, error) {
	stdout, stderr, code, err := runCmd(15*time.Second, os.Getenv("QT"+major+"_PROBE"), nil, f.env(map[string]string{
		"QT_PLUGIN_PATH": os.Getenv("QT" + major + "_PLUGIN_PATH"),
	}), "", "")
	if err != nil || code != 0 {
		return nil, fmt.Errorf("qt%s probe failed (%d, %v): %s", major, code, err, stderr)
	}
	lines := splitLines(strings.TrimSpace(stdout))
	if len(lines) == 0 {
		return nil, fmt.Errorf("qt%s probe produced empty output", major)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &out); err != nil {
		return nil, fmt.Errorf("qt%s probe JSON parse error %q: %w", major, lines[len(lines)-1], err)
	}
	return out, nil
}

func (f *qtFixture) assertMainConfigsPreserved() error {
	for major, tgt := range f.targets {
		link := filepath.Join(f.config, "qt"+major+"ct/qt"+major+"ct.conf")
		if !isSymlink(link) {
			return fmt.Errorf("%s is no longer a symlink", link)
		}
		resolved, err := filepath.EvalSymlinks(link)
		if err != nil || resolved != tgt.path {
			return fmt.Errorf("%s resolved to %q, want %q", link, resolved, tgt.path)
		}
		data, err := os.ReadFile(tgt.path)
		if err != nil || string(data) != tgt.contents {
			return fmt.Errorf("%s contents changed", tgt.path)
		}
		perm, err := fileModePerm(tgt.path)
		if err != nil || perm != 0o444 {
			return fmt.Errorf("%s mode changed: %o", tgt.path, perm)
		}
	}
	return nil
}

func runQtTheme() error {
	// 1. Real plugins follow two palettes in both modes.
	{
		f, err := newQtFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, palette := range []map[string]string{
			{"dark": "#123456", "light": "#d0e0f0"},
			{"dark": "#653412", "light": "#f0e0d0"},
		} {
			for mode, expected := range palette {
				for _, major := range []string{"5", "6"} {
					output := filepath.Join(f.config, "qt"+major+"ct/colors/noctalia.conf")
					if _, err := renderNoctaliaTheme(f.noctaliaBin, f.template, output, mode, palette, qtTokenRe, f.env(nil), f.root); err != nil {
						return err
					}
					actual, err := f.probe(major)
					if err != nil {
						return err
					}
					qtVer, _ := actual["qt"].(string)
					if !strings.HasPrefix(qtVer, major+".") {
						return fmt.Errorf("qt%s version mismatch: %q", major, qtVer)
					}
					if actual["window"] != expected || actual["foreground"] != expected || actual["highlight"] != expected {
						return fmt.Errorf("qt%s (%s) color mismatch: %+v want %s", major, mode, actual, expected)
					}
					baseStyle, _ := actual["base_style"].(string)
					if strings.ToLower(baseStyle) != "fusion" || actual["font"] != "Noto Sans" ||
						actual["fixed_font"] != "JetBrainsMono Nerd Font" || actual["icons"] != "Papirus" {
						return fmt.Errorf("qt%s (%s) style/font/icon mismatch: %+v", major, mode, actual)
					}
				}
			}
		}
		if err := f.assertMainConfigsPreserved(); err != nil {
			return err
		}
	}

	// 2. Stock palette role count is compatible with both versions.
	{
		f, err := newQtFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, major := range []string{"5", "6"} {
			output := filepath.Join(f.config, "qt"+major+"ct/colors/noctalia.conf")
			rendered, err := renderNoctaliaTheme(f.noctaliaBin, f.template, output, "dark", map[string]string{"dark": "#123456", "light": "#d0e0f0"}, qtTokenRe, f.env(nil), f.root)
			if err != nil {
				return err
			}
			ini := parseINI(rendered)
			cs := ini["ColorScheme"]
			for _, group := range []string{"active_colors", "disabled_colors", "inactive_colors"} {
				parts := strings.Split(cs[group], ",")
				if len(parts) != 22 {
					return fmt.Errorf("qt%s %s expected 22 colors, got %d", major, group, len(parts))
				}
				for _, c := range parts {
					if !hexColor.MatchString(strings.TrimSpace(c)) {
						return fmt.Errorf("qt%s %s invalid color %q", major, group, c)
					}
				}
			}
		}
		if err := f.assertMainConfigsPreserved(); err != nil {
			return err
		}
	}

	// 3. Bootstrap without rendered colors does not crash.
	{
		f, err := newQtFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, major := range []string{"5", "6"} {
			actual, err := f.probe(major)
			if err != nil {
				return err
			}
			if _, ok := actual["window"]; !ok {
				return fmt.Errorf("qt%s bootstrap missing window field", major)
			}
		}
		if err := f.assertMainConfigsPreserved(); err != nil {
			return err
		}
	}

	// 4. Readonly legacy palette is backed up then writable.
	{
		f, err := newQtFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, major := range []string{"5", "6"} {
			output := filepath.Join(f.config, "qt"+major+"ct/colors/noctalia.conf")
			if _, err := renderNoctaliaTheme(f.noctaliaBin, f.template, output, "dark", map[string]string{"dark": "#123456", "light": "#d0e0f0"}, qtTokenRe, f.env(nil), f.root); err != nil {
				return err
			}
			before, err := os.ReadFile(output)
			if err != nil {
				return err
			}
			if err := os.Chmod(output, 0o444); err != nil {
				return err
			}
			backup := filepath.Join(f.root, "legacy-"+major+".conf")
			seeded, err := prepare.Prepare(output, backup, "[ColorScheme]\n")
			if err != nil || !seeded {
				return fmt.Errorf("qt%s readonly palette not re-seeded (seeded=%v err=%v)", major, seeded, err)
			}
			bakBytes, err := os.ReadFile(backup)
			if err != nil || string(bakBytes) != string(before) {
				return fmt.Errorf("qt%s backup mismatch", major)
			}
			seeded2, err := prepare.Prepare(output, backup, "[ColorScheme]\n")
			if err != nil || seeded2 {
				return fmt.Errorf("qt%s second prepare unexpectedly re-seeded", major)
			}
			actual, err := f.probe(major)
			if err != nil || actual["window"] != "#123456" {
				return fmt.Errorf("qt%s post-prepare window mismatch: %+v (%v)", major, actual, err)
			}
		}
		if err := f.assertMainConfigsPreserved(); err != nil {
			return err
		}
	}

	return nil
}
