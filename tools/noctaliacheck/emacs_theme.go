package noctaliacheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"nixos-config/tools/prepare"
)

var emacsTokenRe = regexp.MustCompile(`colors\.([a-z_0-9]+)\.default\.hex`)

type emacsProbeResult struct {
	Themes     []string `json:"themes"`
	Background string   `json:"background"`
	Foreground string   `json:"foreground"`
	Family     string   `json:"family"`
	Opacity    float64  `json:"opacity"`
}

type emacsRoute struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type emacsFixture struct {
	root        string
	output      string
	template    string
	initFile    string
	noctaliaBin string
	emacsCLI    string
	env         []string
}

func newEmacsFixture() (*emacsFixture, error) {
	root, err := os.MkdirTemp("", "emacs-theme-*")
	if err != nil {
		return nil, err
	}
	output := filepath.Join(root, "state/noctalia/emacs/noctalia-theme.el")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	initSrc, err := os.ReadFile(os.Getenv("EMACS_MANAGED_INIT"))
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	initFile := filepath.Join(root, "managed-init.el")
	stateDir := filepath.Join(root, "state")
	if err := os.WriteFile(initFile, []byte(strings.ReplaceAll(string(initSrc), os.Getenv("MANAGED_STATE_HOME"), stateDir)), 0o644); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	env := cloneEnv(nil, nil, map[string]string{
		"HOME":            root,
		"XDG_CONFIG_HOME": filepath.Join(root, "config"),
		"XDG_STATE_HOME":  stateDir,
		"XDG_DATA_HOME":   filepath.Join(root, "data"),
		"XDG_CACHE_HOME":  filepath.Join(root, "cache"),
	})
	return &emacsFixture{
		root:        root,
		output:      output,
		template:    filepath.Join(os.Getenv("NOCTALIA_SOURCE"), "assets/templates/emacs/emacs.el"),
		initFile:    initFile,
		noctaliaBin: os.Getenv("NOCTALIA_BIN"),
		emacsCLI:    os.Getenv("EMACS_CLI"),
		env:         env,
	}, nil
}

func (f *emacsFixture) close() { os.RemoveAll(f.root) }

func (f *emacsFixture) render(palette map[string]string, mode string) error {
	_, err := renderNoctaliaTheme(f.noctaliaBin, f.template, f.output, mode, palette, emacsTokenRe, f.env, f.root)
	return err
}

func (f *emacsFixture) probe() (emacsProbeResult, error) {
	probeFile := filepath.Join(f.root, "probe.el")
	probeCode := `(require 'json)
(princ (json-encode
        ` + "`" + `((themes . ,(vconcat (mapcar #'symbol-name custom-enabled-themes)))
          (background . ,(face-attribute 'default :background nil t))
          (foreground . ,(face-attribute 'default :foreground nil t))
          (family . ,(face-attribute 'default :family nil t))
          (opacity . ,(cdr (assq 'alpha-background default-frame-alist))))))
`
	if err := os.WriteFile(probeFile, []byte(probeCode), 0o644); err != nil {
		return emacsProbeResult{}, err
	}
	stdout, stderr, code, err := runCmd(20*time.Second, f.emacsCLI, []string{"--batch", "--quick", "--load", f.initFile, "--load", probeFile}, f.env, f.root, "")
	if err != nil || code != 0 {
		return emacsProbeResult{}, fmt.Errorf("emacs batch probe failed (%d, %v): %s", code, err, stderr)
	}
	var res emacsProbeResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		return res, fmt.Errorf("parse emacs probe JSON %q: %w", stdout, err)
	}
	return res, nil
}

func runEmacsTheme() error {
	// 1. Two palettes and modes load in real batch Emacs.
	{
		f, err := newEmacsFixture()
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
				actual, err := f.probe()
				if err != nil {
					return err
				}
				if !slices.Equal(actual.Themes, []string{"noctalia"}) || actual.Background != expected || actual.Foreground != expected {
					return fmt.Errorf("emacs (%s) mismatch: %+v want %s", mode, actual, expected)
				}
			}
		}
	}

	// 2. Managed font and opacity are preserved.
	{
		f, err := newEmacsFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		actual, err := f.probe()
		if err != nil || actual.Opacity != 100 {
			return fmt.Errorf("emacs opacity mismatch: %+v (%v)", actual, err)
		}
		initBytes, err := os.ReadFile(f.initFile)
		if err != nil {
			return err
		}
		text := string(initBytes)
		if !strings.Contains(text, `:family "JetBrainsMono Nerd Font"`) || !strings.Contains(text, ":size 11") ||
			strings.Contains(text, "base16-stylix") || strings.Contains(text, "emacsclient") {
			return fmt.Errorf("emacs init policy mismatch")
		}
	}

	// 3. Missing and placeholder output do not break startup.
	{
		f, err := newEmacsFixture()
		if err != nil {
			return err
		}
		defer f.close()
		empty, err := f.probe()
		if err != nil || len(empty.Themes) != 0 {
			return fmt.Errorf("missing emacs theme failed: %+v (%v)", empty, err)
		}
		if _, err := prepare.Prepare(f.output, filepath.Join(f.root, "backup.el"), `(deftheme noctalia "Awaiting native colors.") (provide-theme (quote noctalia))`); err != nil {
			return err
		}
		ph, err := f.probe()
		if err != nil || !slices.Equal(ph.Themes, []string{"noctalia"}) {
			return fmt.Errorf("placeholder emacs theme failed: %+v (%v)", ph, err)
		}
	}

	// 4. Personal doom and spacemacs wrapper routes are unchanged.
	{
		raw, err := os.ReadFile(os.Getenv("EMACS_ROUTES"))
		if err != nil {
			return err
		}
		var routes []emacsRoute
		if err := json.Unmarshal(raw, &routes); err != nil {
			return err
		}
		names := make([]string, len(routes))
		for i, r := range routes {
			names[i] = r.Name
			data, err := os.ReadFile(r.Path)
			if err != nil {
				return err
			}
			dir := "emacs-spacemacs"
			if r.Name == "doom-emacs" {
				dir = "emacs-doom"
			}
			text := string(data)
			if !strings.Contains(text, fmt.Sprintf(`--init-directory="$HOME/.config/%s"`, dir)) ||
				strings.Contains(text, "noctalia") || strings.Contains(text, "with-packages") {
				return fmt.Errorf("emacs route %s unexpected contents", r.Name)
			}
		}
		slices.Sort(names)
		if !slices.Equal(names, []string{"doom-emacs", "spacemacs"}) {
			return fmt.Errorf("unexpected emacs routes: %v", names)
		}
	}

	// 5. Render and batch probe never write personal profiles.
	{
		f, err := newEmacsFixture()
		if err != nil {
			return err
		}
		defer f.close()
		personal := []string{filepath.Join(f.root, "config/doom/config.el"), filepath.Join(f.root, ".spacemacs")}
		before := make(map[string][]byte, len(personal))
		for _, p := range personal {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			content := []byte(";;; personal file must remain untouched\n")
			if err := os.WriteFile(p, content, 0o644); err != nil {
				return err
			}
			before[p] = content
		}
		initBefore, _ := os.ReadFile(f.initFile)
		if err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		if _, err := f.probe(); err != nil {
			return err
		}
		initAfter, _ := os.ReadFile(f.initFile)
		if !bytes.Equal(initBefore, initAfter) {
			return fmt.Errorf("managed emacs init changed")
		}
		for _, p := range personal {
			after, _ := os.ReadFile(p)
			if !bytes.Equal(before[p], after) {
				return fmt.Errorf("personal emacs file modified: %s", p)
			}
		}
	}

	// 6. Protected runtime output is backed up without losing theme.
	{
		f, err := newEmacsFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		before, _ := os.ReadFile(f.output)
		if err := os.Chmod(f.output, 0o444); err != nil {
			return err
		}
		backup := filepath.Join(f.root, "backup.el")
		seeded, err := prepare.Prepare(f.output, backup, "unused")
		if err != nil || !seeded {
			return fmt.Errorf("expected readonly emacs theme re-seeded")
		}
		bak, _ := os.ReadFile(backup)
		if !bytes.Equal(bak, before) {
			return fmt.Errorf("emacs backup mismatch")
		}
		seeded2, err := prepare.Prepare(f.output, backup, "unused")
		if err != nil || seeded2 {
			return fmt.Errorf("expected second emacs prepare to skip")
		}
		actual, err := f.probe()
		if err != nil || actual.Background != "#123456" {
			return fmt.Errorf("emacs post-prepare mismatch: %+v (%v)", actual, err)
		}
	}

	return nil
}
