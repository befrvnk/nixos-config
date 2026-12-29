package noctaliacheck

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"nixos-config/tools/prepare"
)

var gtkTokenRe = regexp.MustCompile(`colors\.([a-z_]+)\.default\.hex`)

type gtkTarget struct {
	link   string
	target string
}

type gtkFixture struct {
	root        string
	config      string
	data        string
	assets      string
	noctaliaBin string
	bashPath    string
	callsPath   string
	targets     []gtkTarget
	baseEnv     map[string]string
}

func newGtkFixture() (*gtkFixture, error) {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp("", "gtk-theme-*")
	if err != nil {
		return nil, err
	}
	config := filepath.Join(root, "config")
	data := filepath.Join(root, "data")
	var targets []gtkTarget
	for _, version := range []string{"3.0", "4.0"} {
		dir := filepath.Join(config, "gtk-"+version)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
		target := filepath.Join(root, "managed-gtk-"+version+".css")
		if err := os.WriteFile(target, []byte("@import url(\"noctalia.css\");\n"), 0o444); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
		link := filepath.Join(dir, "gtk.css")
		if err := os.Symlink(target, link); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
		targets = append(targets, gtkTarget{link: link, target: target})
		if _, err := prepare.Prepare(filepath.Join(dir, "noctalia.css"), filepath.Join(root, "backup-"+version), "/* Awaiting the native GTK template. */\n"); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
	}
	for _, theme := range []string{"adw-gtk3", "adw-gtk3-dark"} {
		if err := os.MkdirAll(filepath.Join(data, "themes", theme), 0o755); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
	}
	tools := filepath.Join(root, "bin")
	if err := os.MkdirAll(tools, 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	calls := filepath.Join(root, "settings-calls")
	header := fmt.Sprintf("#!%s\nset -euo pipefail\n", bashPath)
	gsettings := header + `if [ "$1" = list-schemas ]; then
    if [ "${GTK_NO_SCHEMAS:-}" != 1 ]; then
        printf 'org.gnome.desktop.interface\n'
    fi
elif [ "$1" = set ]; then
    printf 'gsettings %s\n' "$*" >> "$GTK_SETTINGS_CALLS"
else
    exit 1
fi
`
	dconf := header + `printf 'dconf %s\n' "$*" >> "$GTK_SETTINGS_CALLS"` + "\n"
	if err := os.WriteFile(filepath.Join(tools, "gsettings"), []byte(gsettings), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(tools, "dconf"), []byte(dconf), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	return &gtkFixture{
		root:        root,
		config:      config,
		data:        data,
		assets:      filepath.Join(os.Getenv("NOCTALIA_SOURCE"), "assets/templates/gtk"),
		noctaliaBin: os.Getenv("NOCTALIA_BIN"),
		bashPath:    bashPath,
		callsPath:   calls,
		targets:     targets,
		baseEnv: map[string]string{
			"HOME":               root,
			"XDG_CONFIG_HOME":    config,
			"XDG_DATA_HOME":      data,
			"XDG_DATA_DIRS":      data,
			"XDG_STATE_HOME":     filepath.Join(root, "state"),
			"XDG_CACHE_HOME":     filepath.Join(root, "cache"),
			"GSETTINGS_BACKEND":  "memory",
			"PATH":               tools + ":" + os.Getenv("PATH"),
			"GTK_SETTINGS_CALLS": calls,
		},
	}, nil
}

func (f *gtkFixture) close() { os.RemoveAll(f.root) }

func (f *gtkFixture) env(extra map[string]string) []string {
	merged := make(map[string]string, len(f.baseEnv)+len(extra))
	for k, v := range f.baseEnv {
		merged[k] = v
	}
	for k, v := range extra {
		merged[k] = v
	}
	return cloneEnv([]string{"NOCTALIA_CONFIG_HOME", "NOCTALIA_STATE_HOME", "DBUS_SESSION_BUS_ADDRESS"}, nil, merged)
}

func (f *gtkFixture) apply(mode string, extra map[string]string) (string, string, int, error) {
	return runCmd(10*time.Second, f.bashPath, []string{filepath.Join(f.assets, "apply.sh"), mode}, f.env(extra), "", "")
}

func (f *gtkFixture) assertManagedImportsPreserved() error {
	for _, t := range f.targets {
		if !isSymlink(t.link) {
			return fmt.Errorf("%s is no longer a symlink", t.link)
		}
		resolved, err := filepath.EvalSymlinks(t.link)
		if err != nil || resolved != t.target {
			return fmt.Errorf("%s resolves to %q, want %q (%v)", t.link, resolved, t.target, err)
		}
		data, err := os.ReadFile(t.target)
		if err != nil || string(data) != "@import url(\"noctalia.css\");\n" {
			return fmt.Errorf("%s contents changed: %q (%v)", t.target, string(data), err)
		}
		perm, err := fileModePerm(t.target)
		if err != nil || perm&0o200 != 0 {
			return fmt.Errorf("%s became writable: %o (%v)", t.target, perm, err)
		}
	}
	return nil
}

func runGtkTheme() error {
	// 1. Apply preserves import symlinks and selects base theme.
	{
		f, err := newGtkFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, tc := range []struct{ mode, theme string }{{"dark", "adw-gtk3-dark"}, {"light", "adw-gtk3"}} {
			_, stderr, code, err := f.apply(tc.mode, nil)
			if err != nil || code != 0 {
				return fmt.Errorf("gtk apply %s failed (%d, %v): %s", tc.mode, code, err, stderr)
			}
			if err := f.assertManagedImportsPreserved(); err != nil {
				return err
			}
			callsBytes, _ := os.ReadFile(f.callsPath)
			lines := splitLines(string(callsBytes))
			want := "gsettings set org.gnome.desktop.interface gtk-theme " + tc.theme
			if len(lines) == 0 || lines[len(lines)-1] != want {
				return fmt.Errorf("gtk apply %s calls mismatch: got %v want tail %q", tc.mode, lines, want)
			}
		}
		callsBytes, _ := os.ReadFile(f.callsPath)
		if strings.Contains(string(callsBytes), "color-scheme") {
			return fmt.Errorf("gtk apply must not touch color-scheme: %s", string(callsBytes))
		}
	}

	// 2. dconf fallback does not touch color-scheme.
	{
		f, err := newGtkFixture()
		if err != nil {
			return err
		}
		defer f.close()
		_, stderr, code, err := f.apply("dark", map[string]string{"GTK_NO_SCHEMAS": "1"})
		if err != nil || code != 0 {
			return fmt.Errorf("gtk dconf fallback failed (%d, %v): %s", code, err, stderr)
		}
		callsBytes, _ := os.ReadFile(f.callsPath)
		want := "dconf write /org/gnome/desktop/interface/gtk-theme 'adw-gtk3-dark'"
		if got := strings.TrimSpace(string(callsBytes)); got != want {
			return fmt.Errorf("gtk dconf call mismatch: got %q want %q", got, want)
		}
		if err := f.assertManagedImportsPreserved(); err != nil {
			return err
		}
	}

	// 3. Missing output fails without rewriting imports or setting theme.
	{
		f, err := newGtkFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := os.Remove(filepath.Join(f.config, "gtk-4.0/noctalia.css")); err != nil {
			return err
		}
		_, stderr, code, err := f.apply("light", nil)
		if err != nil || code == 0 || !strings.Contains(stderr, "GTK4 noctalia.css not found") {
			return fmt.Errorf("missing gtk4 css not rejected: code=%d err=%v stderr=%q", code, err, stderr)
		}
		if _, err := os.Stat(f.callsPath); err == nil {
			return fmt.Errorf("missing gtk4 css unexpectedly changed settings")
		}
		if err := f.assertManagedImportsPreserved(); err != nil {
			return err
		}
	}

	// 4. CSS placeholders are valid and writable.
	{
		f, err := newGtkFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, version := range []string{"3.0", "4.0"} {
			p := filepath.Join(f.config, "gtk-"+version, "noctalia.css")
			data, err := os.ReadFile(p)
			if err != nil || string(data) != "/* Awaiting the native GTK template. */\n" {
				return fmt.Errorf("placeholder mismatch for %s: %q (%v)", p, string(data), err)
			}
			perm, err := fileModePerm(p)
			if err != nil || perm&0o200 == 0 || isSymlink(p) {
				return fmt.Errorf("placeholder %s must be regular writable file (perm=%o)", p, perm)
			}
		}
	}

	// 5. Repeated activation keeps generated CSS.
	{
		f, err := newGtkFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, version := range []string{"3.0", "4.0"} {
			p := filepath.Join(f.config, "gtk-"+version, "noctalia.css")
			content := "@define-color accent_color #123456;\n"
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				return err
			}
			ino, err := fileInode(p)
			if err != nil {
				return err
			}
			seeded, err := prepare.Prepare(p, filepath.Join(f.root, "backup-"+version), "/* placeholder */")
			if err != nil || seeded {
				return fmt.Errorf("prepare unexpectedly re-seeded %s (seeded=%v err=%v)", p, seeded, err)
			}
			afterIno, err := fileInode(p)
			if err != nil || afterIno != ino {
				return fmt.Errorf("inode changed for %s", p)
			}
		}
		if err := f.assertManagedImportsPreserved(); err != nil {
			return err
		}
	}

	// 6. Pinned templates follow palette changes in both modes.
	{
		f, err := newGtkFixture()
		if err != nil {
			return err
		}
		defer f.close()
		palettes := []map[string]string{
			{"dark": "#123456", "light": "#d0e0f0"},
			{"dark": "#653412", "light": "#f0e0d0"},
		}
		for _, spec := range []struct{ version, tpl string }{{"3.0", "gtk3.css"}, {"4.0", "gtk4.css"}} {
			tplPath := filepath.Join(f.assets, spec.tpl)
			tplBytes, err := os.ReadFile(tplPath)
			if err != nil {
				return err
			}
			tplStr := string(tplBytes)
			if !strings.Contains(tplStr, "colors.primary.default.hex") || !strings.Contains(tplStr, "colors.surface.default.hex") {
				return fmt.Errorf("template %s missing primary/surface tokens", spec.tpl)
			}
			output := filepath.Join(f.config, "gtk-"+spec.version, "noctalia.css")
			for _, palette := range palettes {
				for mode, expected := range palette {
					rendered, err := renderNoctaliaTheme(f.noctaliaBin, tplPath, output, mode, palette, gtkTokenRe, f.env(nil), f.root)
					if err != nil {
						return err
					}
					if !strings.Contains(rendered, "@define-color accent_color "+expected+";") ||
						!strings.Contains(rendered, "@define-color window_bg_color "+expected+";") {
						return fmt.Errorf("gtk %s (%s) missing expected color %s", spec.version, mode, expected)
					}
					if spec.version == "4.0" && !strings.Contains(rendered, "--accent-color: "+expected+";") {
						return fmt.Errorf("gtk4 (%s) missing --accent-color: %s", mode, expected)
					}
				}
			}
			if err := f.assertManagedImportsPreserved(); err != nil {
				return err
			}
		}
	}

	return nil
}
