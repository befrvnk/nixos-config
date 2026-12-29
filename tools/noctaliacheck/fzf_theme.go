package noctaliacheck

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"nixos-config/tools/prepare"
)

var fzfTokenRe = regexp.MustCompile(`colors\.([a-z_0-9]+)\.default\.hex`)

type fzfFixture struct {
	root        string
	output      string
	template    string
	wrapper     string
	noctaliaBin string
	bashPath    string
	baseEnv     map[string]string
}

func newFzfFixture() (*fzfFixture, error) {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp("", "fzf-theme-*")
	if err != nil {
		return nil, err
	}
	output := filepath.Join(root, "config/fzf/themes/noctalia.sh")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	return &fzfFixture{
		root:        root,
		output:      output,
		template:    filepath.Join(os.Getenv("COMMUNITY_TEMPLATE_SOURCE"), "fzf/fzf.sh"),
		wrapper:     os.Getenv("FZF_WRAPPER"),
		noctaliaBin: os.Getenv("NOCTALIA_BIN"),
		bashPath:    bashPath,
		baseEnv: map[string]string{
			"HOME":            root,
			"XDG_CONFIG_HOME": filepath.Join(root, "config"),
			"XDG_DATA_HOME":   filepath.Join(root, "data"),
			"XDG_STATE_HOME":  filepath.Join(root, "state"),
			"XDG_CACHE_HOME":  filepath.Join(root, "cache"),
			"TERM":            "xterm-256color",
			"COLORTERM":       "truecolor",
		},
	}, nil
}

func (f *fzfFixture) close() { os.RemoveAll(f.root) }

func (f *fzfFixture) env(extra map[string]string) []string {
	merged := make(map[string]string, len(f.baseEnv)+len(extra))
	for k, v := range f.baseEnv {
		merged[k] = v
	}
	for k, v := range extra {
		merged[k] = v
	}
	return cloneEnv([]string{"NOCTALIA_CONFIG_HOME", "NOCTALIA_STATE_HOME"}, []string{"FZF_"}, merged)
}

func (f *fzfFixture) render(palette map[string]string, mode string) error {
	_, err := renderNoctaliaTheme(f.noctaliaBin, f.template, f.output, mode, palette, fzfTokenRe, f.env(nil), f.root)
	return err
}

func (f *fzfFixture) filter(args []string, input string, extra map[string]string) (string, string, int, error) {
	return runCmd(10*time.Second, f.wrapper, args, f.env(extra), "", input)
}

func runFzfTheme() error {
	// 1. Stock snippet renders two palettes and preserves existing options.
	{
		f, err := newFzfFixture()
		if err != nil {
			return err
		}
		defer f.close()
		base := "--exact --delimiter=: --nth=2"
		for _, palette := range []map[string]string{
			{"dark": "#123456", "light": "#d0e0f0"},
			{"dark": "#653412", "light": "#f0e0d0"},
		} {
			for mode, expected := range palette {
				if err := f.render(palette, mode); err != nil {
					return err
				}
				stdout, stderr, code, err := runCmd(10*time.Second, f.bashPath, []string{
					"-c", `source "$1"; printf "%s" "$FZF_DEFAULT_OPTS"`, "test", f.output,
				}, f.env(map[string]string{"FZF_DEFAULT_OPTS": base}), "", "")
				if err != nil || code != 0 {
					return fmt.Errorf("fzf source failed (%d, %v): %s", code, err, stderr)
				}
				if !strings.HasPrefix(stdout, base+"\n") {
					return fmt.Errorf("fzf did not preserve base opts: %q", stdout)
				}
				colorCount := 0
				for _, line := range splitLines(stdout) {
					if strings.HasPrefix(line, "--color=") {
						colorCount++
						if !strings.HasSuffix(line, expected) {
							return fmt.Errorf("fzf color line %q does not end with %s", line, expected)
						}
					}
				}
				if colorCount != 15 {
					return fmt.Errorf("expected 15 fzf --color= lines, got %d", colorCount)
				}
			}
		}
	}

	// 2. Real wrapper honors options and explicit CLI overrides.
	{
		f, err := newFzfFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		extra := map[string]string{"FZF_DEFAULT_OPTS": "--exact --delimiter=: --nth=2"}
		stdout, stderr, code, err := f.filter([]string{"--filter", "match"}, "left:match\nmatch:nope\n", extra)
		if err != nil || code != 0 || stdout != "left:match\n" {
			return fmt.Errorf("fzf nth=2 mismatch (%d, %v): %q %s", code, err, stdout, stderr)
		}
		stdout2, stderr2, code2, err2 := f.filter([]string{"--filter", "match", "--nth=1"}, "left:match\nmatch:nope\n", extra)
		if err2 != nil || code2 != 0 || stdout2 != "match:nope\n" {
			return fmt.Errorf("fzf nth=1 override mismatch (%d, %v): %q %s", code2, err2, stdout2, stderr2)
		}
	}

	// 3. Existing default options file still applies.
	{
		f, err := newFzfFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "light"); err != nil {
			return err
		}
		optsFile := filepath.Join(f.root, "options")
		orig := "--exact --delimiter=: --nth=2\n"
		if err := os.WriteFile(optsFile, []byte(orig), 0o644); err != nil {
			return err
		}
		stdout, stderr, code, err := f.filter([]string{"--filter", "match"}, "left:match\nmatch:nope\n", map[string]string{
			"FZF_DEFAULT_OPTS_FILE": optsFile,
			"FZF_DEFAULT_OPTS":      "--no-sort",
		})
		after, _ := os.ReadFile(optsFile)
		if err != nil || code != 0 || stdout != "left:match\n" || string(after) != orig {
			return fmt.Errorf("fzf opts file mismatch (%d, %v): %q %s", code, err, stdout, stderr)
		}
	}

	// 4. Nushell repeated calls do not mutate or accumulate parent options.
	{
		f, err := newFzfFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		code := `
$env.FZF_DEFAULT_OPTS = '--exact'
let first = (['alpha' 'beta'] | str join (char nl) | run-external $env.NOCTALIA_TEST_FZF '--filter' beta)
let second = (['alpha' 'beta'] | str join (char nl) | run-external $env.NOCTALIA_TEST_FZF '--filter' alpha)
{first: ($first | str trim), second: ($second | str trim), opts: $env.FZF_DEFAULT_OPTS} | to json --raw
`
		stdout, stderr, exitCode, err := runCmd(15*time.Second, os.Getenv("NUSHELL_CLI"), []string{"--no-config-file", "-c", code},
			f.env(map[string]string{"NOCTALIA_TEST_FZF": f.wrapper}), "", "")
		if err != nil || exitCode != 0 {
			return fmt.Errorf("fzf nushell test failed (%d, %v): %s", exitCode, err, stderr)
		}
		var got map[string]string
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			return err
		}
		if got["first"] != "beta" || got["second"] != "alpha" || got["opts"] != "--exact" {
			return fmt.Errorf("fzf nushell result mismatch: %+v", got)
		}
	}

	// 5. New pickers use latest palette with real truecolor output.
	{
		f, err := newFzfFixture()
		if err != nil {
			return err
		}
		defer f.close()
		palette := map[string]string{"dark": "#123456", "light": "#d0e0f0"}
		for mode, expected := range palette {
			if err := f.render(palette, mode); err != nil {
				return err
			}
			sess, err := startPTY(f.wrapper, []string{"--no-sort"}, f.env(nil), f.root, 35, 120, 2, "alpha\nbeta\n", true)
			if err != nil {
				return err
			}
			waitErr := sess.waitFor(rgbMarker(expected), 15*time.Second)
			if waitErr != nil {
				sess.close()
				return fmt.Errorf("fzf (%s) RGB marker: %w", mode, waitErr)
			}
			if err := sess.write([]byte("\r")); err != nil {
				sess.close()
				return err
			}
			code, err := sess.wait(8 * time.Second)
			out := string(sess.stdoutBytes())
			sess.close()
			if err != nil || code != 0 || out != "alpha\n" {
				return fmt.Errorf("fzf (%s) picker mismatch: code=%d err=%v out=%q", mode, code, err, out)
			}
		}
	}

	// 6. Missing bootstrap and protected snippets are safe.
	{
		f, err := newFzfFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if _, _, code, err := f.filter([]string{"--filter", "match"}, "match\n", nil); err != nil || code != 0 {
			return fmt.Errorf("fzf without theme failed (%d, %v)", code, err)
		}
		backup := filepath.Join(f.root, "backup.sh")
		if _, err := prepare.Prepare(f.output, backup, "# Awaiting native colors."); err != nil {
			return err
		}
		if _, _, code, err := f.filter([]string{"--filter", "match"}, "match\n", nil); err != nil || code != 0 {
			return fmt.Errorf("fzf with placeholder failed (%d, %v)", code, err)
		}
		if err := os.Chmod(f.output, 0o444); err != nil {
			return err
		}
		seeded, err := prepare.Prepare(f.output, backup, "unused")
		bak, _ := os.ReadFile(backup)
		seeded2, err2 := prepare.Prepare(f.output, backup, "unused")
		if err != nil || !seeded || string(bak) != "# Awaiting native colors." || err2 != nil || seeded2 {
			return fmt.Errorf("fzf backup/repeat mismatch")
		}
	}

	// 7. Registration has only upstream bash input and no hook.
	{
		raw, err := os.ReadFile(os.Getenv("FZF_REGISTRATION"))
		if err != nil {
			return err
		}
		var reg map[string]string
		if err := json.Unmarshal(raw, &reg); err != nil {
			return err
		}
		keys := make([]string, 0, len(reg))
		for k := range reg {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, []string{"input_path", "output_path"}) ||
			!strings.HasSuffix(reg["input_path"], "/fzf/fzf.sh") ||
			reg["output_path"] != "$XDG_CONFIG_HOME/fzf/themes/noctalia.sh" {
			return fmt.Errorf("fzf registration mismatch: %+v", reg)
		}
	}

	return nil
}
