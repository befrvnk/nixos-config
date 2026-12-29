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

	"nixos-config/tools/prepare"
)

var zenTokenRe = regexp.MustCompile(`colors\.([a-z_0-9]+)\.(?:dark|light|default)\.hex`)

type zenEntry struct {
	link   string
	target string
	text   string
}

type zenIntegration struct {
	Policies map[string]any    `json:"policies"`
	Chrome   map[string]string `json:"chrome"`
	Content  map[string]string `json:"content"`
	Launcher string            `json:"launcher"`
}

type zenFixture struct {
	root        string
	state       string
	runtime     string
	source      string
	noctaliaBin string
	integration zenIntegration
	entries     map[string]zenEntry
	env         []string
}

func newZenFixture() (*zenFixture, error) {
	root, err := os.MkdirTemp("", "zen-theme-*")
	if err != nil {
		return nil, err
	}
	state := filepath.Join(root, "state")
	runtime := filepath.Join(state, "noctalia/zen-browser")
	if err := os.MkdirAll(runtime, 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	intBytes, err := os.ReadFile(os.Getenv("ZEN_INTEGRATION"))
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	var integration zenIntegration
	if err := json.Unmarshal(intBytes, &integration); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	entries := make(map[string]zenEntry, 2)
	for _, spec := range []struct{ style, key string }{
		{"userChrome", "ZEN_CHROME_ENTRY"},
		{"userContent", "ZEN_CONTENT_ENTRY"},
	} {
		raw, err := os.ReadFile(os.Getenv(spec.key))
		if err != nil {
			os.RemoveAll(root)
			return nil, err
		}
		entryText := strings.ReplaceAll(string(raw), os.Getenv("MANAGED_STATE_HOME"), state)
		target := filepath.Join(root, "managed-"+spec.style+".css")
		if err := os.WriteFile(target, []byte(entryText), 0o444); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
		link := filepath.Join(root, ".zen/default/chrome", spec.style+".css")
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
		if err := os.Symlink(target, link); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
		entries[spec.style] = zenEntry{link: link, target: target, text: entryText}
	}
	env := cloneEnv([]string{"NOCTALIA_CONFIG_HOME", "NOCTALIA_STATE_HOME", "DBUS_SESSION_BUS_ADDRESS"}, nil, map[string]string{
		"HOME":            root,
		"XDG_CONFIG_HOME": filepath.Join(root, "config"),
		"XDG_STATE_HOME":  state,
		"XDG_DATA_HOME":   filepath.Join(root, "data"),
		"XDG_CACHE_HOME":  filepath.Join(root, "cache"),
	})
	return &zenFixture{
		root:        root,
		state:       state,
		runtime:     runtime,
		source:      filepath.Join(os.Getenv("COMMUNITY_TEMPLATE_SOURCE"), "zen-browser"),
		noctaliaBin: os.Getenv("NOCTALIA_BIN"),
		integration: integration,
		entries:     entries,
		env:         env,
	}, nil
}

func (f *zenFixture) close() { os.RemoveAll(f.root) }

func (f *zenFixture) render(palette map[string]string, defaultMode string) error {
	for _, style := range []string{"userChrome", "userContent"} {
		tpl := filepath.Join(f.source, "zen-"+style+".css")
		out := filepath.Join(f.runtime, "zen-"+style+".css")
		if _, err := renderNoctaliaTheme(f.noctaliaBin, tpl, out, defaultMode, palette, zenTokenRe, f.env, f.root); err != nil {
			return err
		}
	}
	return nil
}

func runZenTheme() error {
	// 1. Both upstream styles render two palettes and modes.
	{
		f, err := newZenFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, palette := range []map[string]string{
			{"dark": "#123456", "light": "#d0e0f0"},
			{"dark": "#653412", "light": "#f0e0d0"},
		} {
			for _, def := range []string{"dark", "light"} {
				if err := f.render(palette, def); err != nil {
					return err
				}
				dirEntries, err := os.ReadDir(f.runtime)
				if err != nil {
					return err
				}
				for _, de := range dirEntries {
					cssBytes, err := os.ReadFile(filepath.Join(f.runtime, de.Name()))
					if err != nil {
						return err
					}
					css := string(cssBytes)
					for mode, expected := range palette {
						if !strings.Contains(css, fmt.Sprintf("@media (prefers-color-scheme: %s)", mode)) {
							return fmt.Errorf("%s missing prefers-color-scheme: %s", de.Name(), mode)
						}
						baseRe := regexp.MustCompile(`--base:\s*` + regexp.QuoteMeta(expected) + `;`)
						primRe := regexp.MustCompile(`--primary:\s*` + regexp.QuoteMeta(expected) + `;`)
						if !baseRe.MatchString(css) || !primRe.MatchString(css) {
							return fmt.Errorf("%s (%s) missing --base/--primary %s", de.Name(), mode, expected)
						}
					}
				}
				contentCSS, _ := os.ReadFile(filepath.Join(f.runtime, "zen-userContent.css"))
				if !strings.Contains(string(contentCSS), "@-moz-document") {
					return fmt.Errorf("zen-userContent.css missing @-moz-document")
				}
			}
		}
	}

	// 2. CSS contains both modes independently of active mode.
	{
		f, err := newZenFixture()
		if err != nil {
			return err
		}
		defer f.close()
		palette := map[string]string{"dark": "#123456", "light": "#d0e0f0"}
		if err := f.render(palette, "dark"); err != nil {
			return err
		}
		before := make(map[string][]byte)
		for _, name := range []string{"zen-userChrome.css", "zen-userContent.css"} {
			b, _ := os.ReadFile(filepath.Join(f.runtime, name))
			before[name] = b
		}
		if err := f.render(palette, "light"); err != nil {
			return err
		}
		for name, b := range before {
			after, _ := os.ReadFile(filepath.Join(f.runtime, name))
			if !bytes.Equal(b, after) {
				return fmt.Errorf("%s depended on active mode", name)
			}
		}
	}

	// 3. Managed imports and non-color layout are preserved.
	{
		f, err := newZenFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for style, e := range f.entries {
			lines := splitLines(e.text)
			wantFirst := fmt.Sprintf(`@import url("file://%s/zen-%s.css");`, f.runtime, style)
			resolved, _ := filepath.EvalSymlinks(e.link)
			perm, _ := fileModePerm(e.target)
			if len(lines) == 0 || lines[0] != wantFirst || !isSymlink(e.link) || resolved != e.target || perm != 0o444 || strings.Contains(e.text, "Catppuccin") {
				return fmt.Errorf("zen %s import mismatch", style)
			}
		}
		content := f.entries["userContent"].text
		for _, want := range []string{"82px", "64px", "max-width: 609px"} {
			if !strings.Contains(content, want) {
				return fmt.Errorf("zen userContent missing %q", want)
			}
		}
		for _, spec := range []struct {
			kind   string
			reg    map[string]string
			suffix string
		}{
			{"chrome", f.integration.Chrome, "/zen-browser/zen-userChrome.css"},
			{"content", f.integration.Content, "/zen-browser/zen-userContent.css"},
		} {
			keys := make([]string, 0, len(spec.reg))
			for k := range spec.reg {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			if !slices.Equal(keys, []string{"input_path", "output_path"}) ||
				!strings.HasPrefix(spec.reg["output_path"], "$XDG_STATE_HOME/") ||
				!strings.HasSuffix(spec.reg["input_path"], spec.suffix) {
				return fmt.Errorf("zen %s registration mismatch: %+v", spec.kind, spec.reg)
			}
		}
	}

	// 4. Browser policies and launcher remain protected.
	{
		f, err := newZenFixture()
		if err != nil {
			return err
		}
		defer f.close()
		policies := f.integration.Policies
		prefs, _ := policies["Preferences"].(map[string]any)
		if !reflect.DeepEqual(prefs["toolkit.legacyUserProfileCustomizations.stylesheets"], map[string]any{"Value": true, "Status": "locked"}) {
			return fmt.Errorf("zen stylesheet policy mismatch: %#v", prefs["toolkit.legacyUserProfileCustomizations.stylesheets"])
		}
		if _, hasDev := prefs["devtools.chrome.enabled"]; hasDev {
			return fmt.Errorf("zen must not enable devtools.chrome.enabled")
		}
		for _, k := range []string{"signon.rememberSignons", "signon.autofillForms", "signon.formlessCapture.enabled", "signon.generation.enabled"} {
			if !reflect.DeepEqual(prefs[k], map[string]any{"Value": false, "Status": "locked"}) {
				return fmt.Errorf("zen signon pref %s mismatch: %#v", k, prefs[k])
			}
		}
		if policies["PasswordManagerEnabled"] != false {
			return fmt.Errorf("zen PasswordManagerEnabled must be false")
		}
		etp, _ := policies["EnableTrackingProtection"].(map[string]any)
		if etp["Locked"] != true {
			return fmt.Errorf("zen EnableTrackingProtection must be locked")
		}
		exts, _ := policies["ExtensionSettings"].(map[string]any)
		for _, guid := range []string{"uBlock0@raymondhill.net", "{d634138d-c276-4fc8-924b-40a0ea21d284}"} {
			entry, _ := exts[guid].(map[string]any)
			if entry["installation_mode"] != "force_installed" {
				return fmt.Errorf("zen extension %s not force_installed", guid)
			}
		}
		if f.integration.Launcher != "zen-launch %U" {
			return fmt.Errorf("zen launcher mismatch: %q", f.integration.Launcher)
		}
	}

	// 5. Launcher uses package with actual declared policies.
	{
		f, err := newZenFixture()
		if err != nil {
			return err
		}
		defer f.close()
		launcherBytes, err := os.ReadFile(os.Getenv("ZEN_LAUNCHER"))
		if err != nil {
			return err
		}
		wantExec := fmt.Sprintf(`exec %s -P "Default Profile" "$@"`, os.Getenv("ZEN_PACKAGE_BIN"))
		if !strings.Contains(string(launcherBytes), wantExec) {
			return fmt.Errorf("zen launcher missing %q", wantExec)
		}
		matches, err := filepath.Glob(filepath.Join(os.Getenv("ZEN_POLICY_PACKAGE"), "lib/*/distribution/policies.json"))
		if err != nil || len(matches) != 1 {
			return fmt.Errorf("expected 1 distribution/policies.json, got %v (%v)", matches, err)
		}
		raw, err := os.ReadFile(matches[0])
		if err != nil {
			return err
		}
		var doc struct {
			Policies map[string]any `json:"policies"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return err
		}
		for k, wantVal := range f.integration.Policies {
			if !reflect.DeepEqual(doc.Policies[k], wantVal) {
				return fmt.Errorf("installed zen policy %s mismatch", k)
			}
		}
	}

	// 6. Rendering does not modify profile imports, preferences, or backups.
	{
		f, err := newZenFixture()
		if err != nil {
			return err
		}
		defer f.close()
		tracked := make(map[string][]byte)
		for _, prof := range []string{".zen/default", ".zen/default-backup", "config/zen/unmanaged"} {
			dir := filepath.Join(f.root, prof)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			for _, name := range []string{"user.js", "prefs.js", "profiles.ini"} {
				p := filepath.Join(dir, name)
				content := []byte("unrelated " + name + "\n")
				if err := os.WriteFile(p, content, 0o644); err != nil {
					return err
				}
				tracked[p] = content
			}
		}
		if err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		if err := f.render(map[string]string{"dark": "#653412", "light": "#f0e0d0"}, "light"); err != nil {
			return err
		}
		for p, before := range tracked {
			after, _ := os.ReadFile(p)
			if !bytes.Equal(before, after) {
				return fmt.Errorf("zen render modified %s", p)
			}
		}
		for _, e := range f.entries {
			after, _ := os.ReadFile(e.target)
			if !isSymlink(e.link) || string(after) != e.text {
				return fmt.Errorf("zen render modified managed entry %s", e.target)
			}
		}
		if _, err := os.Stat(filepath.Join(f.root, "cache/noctalia/zen-browser")); err == nil {
			return fmt.Errorf("zen render created cache directory")
		}
	}

	// 7. Runtime bootstrap and protected output are safe.
	{
		f, err := newZenFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, style := range []string{"userChrome", "userContent"} {
			p := filepath.Join(f.runtime, "zen-"+style+".css")
			backup := filepath.Join(f.root, "backup-"+style+".css")
			if _, err := prepare.Prepare(p, backup, "/* Awaiting Noctalia. */"); err != nil {
				return err
			}
			data, _ := os.ReadFile(p)
			if string(data) != "/* Awaiting Noctalia. */" {
				return fmt.Errorf("zen bootstrap mismatch for %s", style)
			}
			if err := os.WriteFile(p, []byte("/* Legacy output. */"), 0o644); err != nil {
				return err
			}
			if err := os.Chmod(p, 0o444); err != nil {
				return err
			}
			seeded, err := prepare.Prepare(p, backup, "unused")
			if err != nil || !seeded {
				return fmt.Errorf("expected readonly zen %s re-seeded", style)
			}
			bak, _ := os.ReadFile(backup)
			perm, _ := fileModePerm(p)
			if string(bak) != "/* Legacy output. */" || perm != 0o644 {
				return fmt.Errorf("zen %s backup/perm mismatch", style)
			}
			seeded2, err := prepare.Prepare(p, backup, "unused")
			if err != nil || seeded2 {
				return fmt.Errorf("expected second zen %s prepare skipped", style)
			}
		}
	}

	return nil
}
