package noctaliacheck

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"nixos-config/tools/prepare"
)

var (
	btopTokenRe = regexp.MustCompile(`colors\.([a-z_0-9]+)\.default\.hex`)
	btopFieldRe = regexp.MustCompile(`(?m)^theme\[([^]]+)\]="(#[0-9a-fA-F]{6})"$`)
)

func rgbMarker(hex string) []byte {
	var r, g, b int
	fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b)
	return []byte(fmt.Sprintf(";2;%d;%d;%d", r, g, b))
}

type btopFixture struct {
	root        string
	config      string
	target      string
	output      string
	assets      string
	callsPath   string
	bashPath    string
	noctaliaBin string
	btopCLI     string
	baseEnv     map[string]string
}

func newBtopFixture() (*btopFixture, error) {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp("", "btop-theme-*")
	if err != nil {
		return nil, err
	}
	cfgDir := filepath.Join(root, "config/btop")
	output := filepath.Join(cfgDir, "themes/noctalia.theme")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	srcCfg, err := os.ReadFile(os.Getenv("BTOP_CONFIG"))
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	target := filepath.Join(root, "managed-btop.conf")
	if err := os.WriteFile(target, srcCfg, 0o444); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	cfg := filepath.Join(cfgDir, "btop.conf")
	if err := os.Symlink(target, cfg); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	tools := filepath.Join(root, "bin")
	if err := os.MkdirAll(tools, 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	header := fmt.Sprintf("#!%s\n", bashPath)
	calls := filepath.Join(root, "signals")
	if err := os.WriteFile(filepath.Join(tools, "pgrep"), []byte(header+"exit \"${MOCK_BTOP_RUNNING:-0}\"\n"), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(tools, "pkill"), []byte(header+"printf \"%s\\n\" \"$*\" >> \"$BTOP_TEST_SIGNALS\"\n"), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	return &btopFixture{
		root:        root,
		config:      cfg,
		target:      target,
		output:      output,
		assets:      filepath.Join(os.Getenv("NOCTALIA_SOURCE"), "assets/templates/btop"),
		callsPath:   calls,
		bashPath:    bashPath,
		noctaliaBin: os.Getenv("NOCTALIA_BIN"),
		btopCLI:     os.Getenv("BTOP_CLI"),
		baseEnv: map[string]string{
			"HOME":              root,
			"XDG_CONFIG_HOME":   filepath.Join(root, "config"),
			"XDG_STATE_HOME":    filepath.Join(root, "state"),
			"XDG_DATA_HOME":     filepath.Join(root, "data"),
			"XDG_CACHE_HOME":    filepath.Join(root, "cache"),
			"TERM":              "xterm-256color",
			"COLORTERM":         "truecolor",
			"PATH":              tools + ":" + os.Getenv("PATH"),
			"BTOP_TEST_SIGNALS": calls,
		},
	}, nil
}

func (f *btopFixture) close() { os.RemoveAll(f.root) }

func (f *btopFixture) env(extra map[string]string) []string {
	merged := make(map[string]string, len(f.baseEnv)+len(extra))
	for k, v := range f.baseEnv {
		merged[k] = v
	}
	for k, v := range extra {
		merged[k] = v
	}
	return cloneEnv(nil, nil, merged)
}

func (f *btopFixture) render(palette map[string]string, mode string) (string, error) {
	return renderNoctaliaTheme(f.noctaliaBin, filepath.Join(f.assets, "btop.theme"), f.output, mode, palette, btopTokenRe, f.env(nil), f.root)
}

func (f *btopFixture) apply(extra map[string]string) error {
	_, stderr, code, err := runCmd(10*time.Second, f.bashPath, []string{filepath.Join(f.assets, "apply.sh")}, f.env(extra), "", "")
	if err != nil || code != 0 {
		return fmt.Errorf("btop apply.sh failed (%d, %v): %s", code, err, stderr)
	}
	return nil
}

func runBtopTheme() error {
	// 1. Two palettes and modes render native theme fields.
	{
		f, err := newBtopFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, palette := range []map[string]string{
			{"dark": "#123456", "light": "#d0e0f0"},
			{"dark": "#653412", "light": "#f0e0d0"},
		} {
			for mode, expected := range palette {
				rendered, err := f.render(palette, mode)
				if err != nil {
					return err
				}
				matches := btopFieldRe.FindAllStringSubmatch(rendered, -1)
				if len(matches) <= 30 {
					return fmt.Errorf("expected >30 btop theme fields, got %d", len(matches))
				}
				fields := make(map[string]string, len(matches))
				for _, m := range matches {
					fields[m[1]] = m[2]
				}
				for _, key := range []string{"main_bg", "main_fg", "title", "cpu_box", "cpu_start", "mem_box"} {
					if fields[key] != expected {
						return fmt.Errorf("btop (%s) field %s=%q want %q", mode, key, fields[key], expected)
					}
				}
			}
		}
	}

	// 2. Stock hook preserves managed selector and requests native reload.
	{
		f, err := newBtopFixture()
		if err != nil {
			return err
		}
		defer f.close()
		before, _ := os.ReadFile(f.target)
		if err := f.apply(nil); err != nil {
			return err
		}
		sigBytes, _ := os.ReadFile(f.callsPath)
		after, _ := os.ReadFile(f.target)
		perm, _ := fileModePerm(f.target)
		if string(sigBytes) != "-SIGUSR2 -x btop\n" || !isSymlink(f.config) || !bytes.Equal(before, after) || perm != 0o444 {
			return fmt.Errorf("btop apply hook mismatch: signals=%q perm=%o", string(sigBytes), perm)
		}
	}

	// 3. Stock hook does not signal when no btop is running.
	{
		f, err := newBtopFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.apply(map[string]string{"MOCK_BTOP_RUNNING": "1"}); err != nil {
			return err
		}
		if _, err := os.Stat(f.callsPath); err == nil {
			return fmt.Errorf("btop hook signaled when no btop running")
		}
	}

	// 4. Real btop reads and reloads palette on its own SIGUSR2.
	{
		f, err := newBtopFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if _, err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		before, _ := os.ReadFile(f.target)
		sess, err := startPTY(f.btopCLI, []string{
			"--config", f.config, "--themes-dir", filepath.Dir(f.output),
			"--force-utf", "--no-tty",
		}, f.env(nil), f.root, 40, 140, 0, "", false)
		if err != nil {
			return err
		}
		defer sess.close()

		if err := sess.waitFor(rgbMarker("#123456"), 15*time.Second); err != nil {
			return fmt.Errorf("btop dark RGB: %w", err)
		}
		sess.clearCaptured()
		if _, err := f.render(map[string]string{"dark": "#653412", "light": "#f0e0d0"}, "light"); err != nil {
			return err
		}
		if err := sess.signal(syscall.SIGUSR2); err != nil {
			return err
		}
		if err := sess.waitFor(rgbMarker("#f0e0d0"), 15*time.Second); err != nil {
			return fmt.Errorf("btop light RGB after SIGUSR2: %w", err)
		}
		if err := sess.write([]byte("q")); err != nil {
			return err
		}
		code, err := sess.wait(8 * time.Second)
		if err != nil || code != 0 {
			return fmt.Errorf("btop exit code=%d err=%v", code, err)
		}
		after, _ := os.ReadFile(f.target)
		if !isSymlink(f.config) || !bytes.Equal(before, after) {
			return fmt.Errorf("btop modified managed config")
		}
	}

	// 5. Update rate, keys, and declarative selector preserved.
	{
		f, err := newBtopFixture()
		if err != nil {
			return err
		}
		defer f.close()
		raw, _ := os.ReadFile(f.target)
		text := string(raw)
		if !strings.Contains(text, `color_theme = "noctalia"`) ||
			!strings.Contains(text, "update_ms = 1000") ||
			!strings.Contains(text, "vim_keys = False") ||
			strings.Contains(text, `color_theme = "stylix"`) {
			return fmt.Errorf("btop declarative config mismatch")
		}
	}

	// 6. Bootstrap and protected output leave managed config untouched.
	{
		f, err := newBtopFixture()
		if err != nil {
			return err
		}
		defer f.close()
		before, _ := os.ReadFile(f.target)
		backup := filepath.Join(f.root, "original.theme")
		if _, err := prepare.Prepare(f.output, backup, "# Awaiting native btop colors."); err != nil {
			return err
		}
		data, _ := os.ReadFile(f.output)
		if !strings.HasPrefix(string(data), "#") {
			return fmt.Errorf("btop bootstrap does not start with #")
		}
		if _, err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		contents, _ := os.ReadFile(f.output)
		if err := os.Chmod(f.output, 0o444); err != nil {
			return err
		}
		seeded, err := prepare.Prepare(f.output, backup, "unused")
		if err != nil || !seeded {
			return fmt.Errorf("expected readonly btop theme re-seeded")
		}
		bak, _ := os.ReadFile(backup)
		seeded2, err := prepare.Prepare(f.output, backup, "unused")
		after, _ := os.ReadFile(f.target)
		if !bytes.Equal(bak, contents) || err != nil || seeded2 || !bytes.Equal(before, after) {
			return fmt.Errorf("btop backup/repeat mismatch")
		}
	}

	return nil
}
