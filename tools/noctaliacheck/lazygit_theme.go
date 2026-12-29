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

var lazygitTokenRe = regexp.MustCompile(`colors\.([a-z_0-9]+)\.default\.hex`)

type lazygitFixture struct {
	root        string
	output      string
	template    string
	baseTarget  string
	base        string
	repo        string
	noctaliaBin string
	lazygitCLI  string
	baseEnv     map[string]string
}

func newLazygitFixture() (*lazygitFixture, error) {
	root, err := os.MkdirTemp("", "lazygit-theme-*")
	if err != nil {
		return nil, err
	}
	output := filepath.Join(root, "config/lazygit/themes/noctalia.yml")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	baseTarget := filepath.Join(root, "managed-base.yml")
	baseContent := `gui:
  theme:
    activeBorderColor: ["#010101"]
keybinding:
  universal:
    quit: x
disableStartupPopups: true
update:
  method: never
git:
  autoFetch: false
`
	if err := os.WriteFile(baseTarget, []byte(baseContent), 0o444); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	base := filepath.Join(filepath.Dir(filepath.Dir(output)), "config.yml")
	if err := os.Symlink(baseTarget, base); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	envMap := map[string]string{
		"HOME":                root,
		"XDG_CONFIG_HOME":     filepath.Join(root, "config"),
		"XDG_DATA_HOME":       filepath.Join(root, "data"),
		"XDG_STATE_HOME":      filepath.Join(root, "state"),
		"XDG_CACHE_HOME":      filepath.Join(root, "cache"),
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_CONFIG_GLOBAL":   "/dev/null",
		"TERM":                "xterm-256color",
		"COLORTERM":           "truecolor",
	}
	repo := filepath.Join(root, "repo")
	env := cloneEnv([]string{"LG_CONFIG_FILE"}, nil, envMap)
	if _, stderr, code, err := runCmd(10*time.Second, "git", []string{"init", "-q", "-b", "test", repo}, env, "", ""); err != nil || code != 0 {
		os.RemoveAll(root)
		return nil, fmt.Errorf("git init failed (%d, %v): %s", code, err, stderr)
	}
	if _, stderr, code, err := runCmd(10*time.Second, "git", []string{
		"-C", repo, "-c", "user.name=Theme Test", "-c", "user.email=theme@example.invalid",
		"commit", "--allow-empty", "-qm", "test fixture",
	}, env, "", ""); err != nil || code != 0 {
		os.RemoveAll(root)
		return nil, fmt.Errorf("git commit failed (%d, %v): %s", code, err, stderr)
	}
	return &lazygitFixture{
		root:        root,
		output:      output,
		template:    filepath.Join(os.Getenv("COMMUNITY_TEMPLATE_SOURCE"), "lazygit/lazygit.yml"),
		baseTarget:  baseTarget,
		base:        base,
		repo:        repo,
		noctaliaBin: os.Getenv("NOCTALIA_BIN"),
		lazygitCLI:  os.Getenv("LAZYGIT_CLI"),
		baseEnv:     envMap,
	}, nil
}

func (f *lazygitFixture) close() { os.RemoveAll(f.root) }

func (f *lazygitFixture) env(extra map[string]string) []string {
	merged := make(map[string]string, len(f.baseEnv)+len(extra))
	for k, v := range f.baseEnv {
		merged[k] = v
	}
	for k, v := range extra {
		merged[k] = v
	}
	return cloneEnv([]string{"LG_CONFIG_FILE"}, nil, merged)
}

func (f *lazygitFixture) render(palette map[string]string, mode string) (string, error) {
	return renderNoctaliaTheme(f.noctaliaBin, f.template, f.output, mode, palette, lazygitTokenRe, f.env(nil), f.root)
}

func (f *lazygitFixture) runTUI(expected string, explicit bool) error {
	files := f.base + "," + f.output
	envExtra := map[string]string{"LG_CONFIG_FILE": files}
	var args []string
	if explicit {
		envExtra["LG_CONFIG_FILE"] = filepath.Join(f.root, "must-not-load.yml")
		args = []string{"--use-config-file", files}
	}
	sess, err := startPTY(f.lazygitCLI, args, f.env(envExtra), f.repo, 40, 140, 0, "", false)
	if err != nil {
		return err
	}
	defer sess.close()

	if err := sess.waitFor(rgbMarker(expected), 15*time.Second); err != nil {
		return fmt.Errorf("lazygit RGB marker: %w", err)
	}
	if err := sess.write([]byte("x")); err != nil {
		return err
	}
	code, err := sess.wait(8 * time.Second)
	if err != nil || code != 0 {
		return fmt.Errorf("lazygit exit code=%d err=%v (tail: %q)", code, err, sess.tail(2500))
	}
	return nil
}

func runLazygitTheme() error {
	// 1. Stock theme renders two palettes in both modes.
	{
		f, err := newLazygitFixture()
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
				if !strings.Contains(rendered, `"`+expected+`"`) || !strings.HasPrefix(rendered, "gui:\n  theme:\n") {
					return fmt.Errorf("lazygit (%s) rendered mismatch for %s", mode, expected)
				}
			}
		}
	}

	// 2. Real lazygit merges base and uses generated truecolor.
	{
		f, err := newLazygitFixture()
		if err != nil {
			return err
		}
		defer f.close()
		before, _ := os.ReadFile(f.baseTarget)
		palette := map[string]string{"dark": "#123456", "light": "#d0e0f0"}
		for mode, expected := range palette {
			if _, err := f.render(palette, mode); err != nil {
				return err
			}
			if err := f.runTUI(expected, false); err != nil {
				return fmt.Errorf("lazygit (%s): %w", mode, err)
			}
		}
		after, _ := os.ReadFile(f.baseTarget)
		if !bytes.Equal(before, after) || !isSymlink(f.base) {
			return fmt.Errorf("lazygit modified managed base")
		}
	}

	// 3. Explicit config flag overrides custom environment.
	{
		f, err := newLazygitFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if _, err := f.render(map[string]string{"dark": "#653412", "light": "#f0e0d0"}, "dark"); err != nil {
			return err
		}
		if err := f.runTUI("#653412", true); err != nil {
			return err
		}
	}

	// 4. Wrapper uses native default list without settings hook.
	{
		wrapperBytes, err := os.ReadFile(os.Getenv("LAZYGIT_WRAPPER"))
		if err != nil {
			return err
		}
		wrapper := string(wrapperBytes)
		root := os.Getenv("MANAGED_CONFIG_HOME") + "/lazygit"
		if !strings.Contains(wrapper, root+"/config.yml,"+root+"/themes/noctalia.yml") || !strings.Contains(wrapper, "LG_CONFIG_FILE") {
			return fmt.Errorf("lazygit wrapper mismatch")
		}
		regBytes, err := os.ReadFile(os.Getenv("LAZYGIT_REGISTRATION"))
		if err != nil {
			return err
		}
		var reg map[string]any
		if err := json.Unmarshal(regBytes, &reg); err != nil {
			return err
		}
		keys := make([]string, 0, len(reg))
		for k := range reg {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, []string{"input_path", "output_path"}) {
			return fmt.Errorf("lazygit registration mismatch: %v", keys)
		}
		baseBytes, err := os.ReadFile(os.Getenv("LAZYGIT_BASE"))
		if err != nil {
			return err
		}
		base := string(baseBytes)
		if !strings.Contains(base, "gui:") || strings.Contains(base, "activeBorderColor") {
			return fmt.Errorf("lazygit base config mismatch")
		}
	}

	// 5. Rendering never changes the managed base.
	{
		f, err := newLazygitFixture()
		if err != nil {
			return err
		}
		defer f.close()
		before, _ := os.ReadFile(f.baseTarget)
		if _, err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		if _, err := f.render(map[string]string{"dark": "#653412", "light": "#f0e0d0"}, "light"); err != nil {
			return err
		}
		after, _ := os.ReadFile(f.baseTarget)
		perm, _ := fileModePerm(f.baseTarget)
		if !bytes.Equal(before, after) || perm != 0o444 {
			return fmt.Errorf("lazygit render modified managed base")
		}
	}

	// 6. Bootstrap and legacy output are safe.
	{
		f, err := newLazygitFixture()
		if err != nil {
			return err
		}
		defer f.close()
		backup := filepath.Join(f.root, "backup.yml")
		if _, err := prepare.Prepare(f.output, backup, "{}"); err != nil {
			return err
		}
		data, _ := os.ReadFile(f.output)
		if string(data) != "{}" {
			return fmt.Errorf("lazygit bootstrap mismatch: %q", string(data))
		}
		if err := os.Chmod(f.output, 0o444); err != nil {
			return err
		}
		seeded, err := prepare.Prepare(f.output, backup, "unused")
		bak, _ := os.ReadFile(backup)
		seeded2, err2 := prepare.Prepare(f.output, backup, "unused")
		if err != nil || !seeded || string(bak) != "{}" || err2 != nil || seeded2 {
			return fmt.Errorf("lazygit backup/repeat mismatch")
		}
	}

	return nil
}
