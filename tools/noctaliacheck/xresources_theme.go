package noctaliacheck

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"nixos-config/tools/prepare"
)

var (
	xresTokenRe = regexp.MustCompile(`colors\.([a-z_0-9]+)\.default\.hex`)
	digitsRe    = regexp.MustCompile(`^[0-9]+$`)
)

type xresFixture struct {
	root        string
	state       string
	output      string
	template    string
	target      string
	main        string
	hook        string
	noctaliaBin string
	xrdbCLI     string
	xvfbCLI     string
	bashPath    string
	envMap      map[string]string
	xvfbCmd     *exec.Cmd
}

func newXresFixture() (*xresFixture, error) {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp("", "xres-*")
	if err != nil {
		return nil, err
	}
	state := filepath.Join(root, "state")
	output := filepath.Join(state, "noctalia/Xresources")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	mainSrc, err := os.ReadFile(os.Getenv("XRESOURCES_MAIN"))
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	target := filepath.Join(root, "managed-resources")
	text := strings.ReplaceAll(string(mainSrc), os.Getenv("MANAGED_STATE_HOME"), state)
	if err := os.WriteFile(target, []byte(text), 0o444); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	mainPath := filepath.Join(root, ".Xresources")
	if err := os.Symlink(target, mainPath); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	hookSrc, err := os.ReadFile(os.Getenv("XRESOURCES_HOOK"))
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	managedHome := os.Getenv("MANAGED_HOME")
	body := string(hookSrc)
	if !strings.Contains(body, managedHome+"/.Xresources") {
		os.RemoveAll(root)
		return nil, fmt.Errorf("Xresources hook missing %s/.Xresources", managedHome)
	}
	hookPath := filepath.Join(root, "apply.sh")
	if err := os.WriteFile(hookPath, []byte(strings.ReplaceAll(body, managedHome, root)), 0o644); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	return &xresFixture{
		root:        root,
		state:       state,
		output:      output,
		template:    os.Getenv("XRESOURCES_TEMPLATE"),
		target:      target,
		main:        mainPath,
		hook:        hookPath,
		noctaliaBin: os.Getenv("NOCTALIA_BIN"),
		xrdbCLI:     os.Getenv("XRDB_CLI"),
		xvfbCLI:     os.Getenv("XVFB_CLI"),
		bashPath:    bashPath,
		envMap: map[string]string{
			"HOME":            root,
			"XDG_STATE_HOME":  state,
			"XDG_CONFIG_HOME": filepath.Join(root, "config"),
			"XDG_CACHE_HOME":  filepath.Join(root, "cache"),
		},
	}, nil
}

func (f *xresFixture) env() []string {
	return cloneEnv([]string{"DISPLAY", "XAUTHORITY", "NOCTALIA_CONFIG_HOME", "NOCTALIA_STATE_HOME"}, nil, f.envMap)
}

func (f *xresFixture) close() {
	if f.xvfbCmd != nil && f.xvfbCmd.Process != nil {
		_ = f.xvfbCmd.Process.Signal(os.Interrupt)
		done := make(chan error, 1)
		go func() { done <- f.xvfbCmd.Wait() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = f.xvfbCmd.Process.Kill()
			<-done
		}
	}
	os.RemoveAll(f.root)
}

func (f *xresFixture) startServer() error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd := exec.Command(f.xvfbCLI, "-displayfd", "3", "-screen", "0", "800x600x24", "-nolisten", "tcp", "-noreset")
	cmd.ExtraFiles = []*os.File{w}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		r.Close()
		w.Close()
		return err
	}
	w.Close()
	f.xvfbCmd = cmd

	type readResult struct {
		s   string
		err error
	}
	ch := make(chan readResult, 1)
	go func() {
		buf := make([]byte, 100)
		n, rerr := r.Read(buf)
		ch <- readResult{s: strings.TrimSpace(string(buf[:n])), err: rerr}
	}()

	var num string
	select {
	case res := <-ch:
		r.Close()
		if res.err != nil {
			return fmt.Errorf("read Xvfb displayfd: %w (stderr: %s)", res.err, stderr.String())
		}
		num = res.s
	case <-time.After(15 * time.Second):
		r.Close()
		return fmt.Errorf("timed out waiting for Xvfb displayfd (stderr: %s)", stderr.String())
	}
	if !digitsRe.MatchString(num) {
		return fmt.Errorf("invalid Xvfb display number: %q", num)
	}
	f.envMap["DISPLAY"] = ":" + num
	return nil
}

func (f *xresFixture) apply() error {
	_, stderr, code, err := runCmd(10*time.Second, f.bashPath, []string{f.hook}, f.env(), "", "")
	if err != nil || code != 0 {
		return fmt.Errorf("xrdb apply failed (%d, %v): %s", code, err, stderr)
	}
	return nil
}

func (f *xresFixture) query() (map[string]string, error) {
	stdout, stderr, code, err := runCmd(10*time.Second, f.xrdbCLI, []string{"-query"}, f.env(), "", "")
	if err != nil || code != 0 {
		return nil, fmt.Errorf("xrdb -query failed (%d, %v): %s", code, err, stderr)
	}
	out := make(map[string]string)
	for _, line := range splitLines(stdout) {
		if k, v, ok := strings.Cut(line, ":"); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out, nil
}

func mapsEqualString(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func runXresourcesTheme() error {
	// 1. Two palettes and modes reach real X resource database.
	{
		f, err := newXresFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.startServer(); err != nil {
			return err
		}
		for _, palette := range []map[string]string{
			{"dark": "#123456", "light": "#d0e0f0"},
			{"dark": "#653412", "light": "#f0e0d0"},
		} {
			for mode, expected := range palette {
				if _, err := renderNoctaliaTheme(f.noctaliaBin, f.template, f.output, mode, palette, xresTokenRe, f.env(), f.root); err != nil {
					return err
				}
				if err := f.apply(); err != nil {
					return err
				}
				actual, err := f.query()
				if err != nil {
					return err
				}
				for _, key := range []string{"*background", "*foreground", "*cursorColor", "*color0", "*color15", "Sxiv.background"} {
					if actual[key] != expected {
						return fmt.Errorf("xrdb %s mismatch (%s): got %q want %q", key, mode, actual[key], expected)
					}
				}
				if actual["*.faceName"] != "JetBrainsMono Nerd Font" || actual["*.faceSize"] != "11" ||
					actual["Xcursor.theme"] != "Quintom_Snow" || actual["Xcursor.size"] != "24" {
					return fmt.Errorf("xrdb font/cursor mismatch: %+v", actual)
				}
			}
		}
	}

	// 2. Merge keeps unrelated resources and is idempotent.
	{
		f, err := newXresFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.startServer(); err != nil {
			return err
		}
		_, stderr, code, err := runCmd(10*time.Second, f.xrdbCLI, []string{"-merge"}, f.env(), "", "Unrelated.keep: yes\n")
		if err != nil || code != 0 {
			return fmt.Errorf("xrdb -merge unrelated failed (%d, %v): %s", code, err, stderr)
		}
		if _, err := renderNoctaliaTheme(f.noctaliaBin, f.template, f.output, "dark", map[string]string{"dark": "#123456", "light": "#d0e0f0"}, xresTokenRe, f.env(), f.root); err != nil {
			return err
		}
		if err := f.apply(); err != nil {
			return err
		}
		before, err := f.query()
		if err != nil {
			return err
		}
		if err := f.apply(); err != nil {
			return err
		}
		after, err := f.query()
		if err != nil {
			return err
		}
		if !mapsEqualString(before, after) || before["Unrelated.keep"] != "yes" {
			return fmt.Errorf("xrdb merge not idempotent or lost unrelated resource")
		}
	}

	// 3. No DISPLAY skips cleanly.
	{
		f, err := newXresFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.apply(); err != nil {
			return err
		}
		if !isSymlink(f.main) {
			return fmt.Errorf(".Xresources is no longer a symlink")
		}
	}

	// 4. Real merge never changes managed main file.
	{
		f, err := newXresFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.startServer(); err != nil {
			return err
		}
		before, err := os.ReadFile(f.target)
		if err != nil {
			return err
		}
		if _, err := renderNoctaliaTheme(f.noctaliaBin, f.template, f.output, "dark", map[string]string{"dark": "#123456", "light": "#d0e0f0"}, xresTokenRe, f.env(), f.root); err != nil {
			return err
		}
		if err := f.apply(); err != nil {
			return err
		}
		after, err := os.ReadFile(f.target)
		if err != nil || !bytes.Equal(before, after) || !isSymlink(f.main) {
			return fmt.Errorf("managed Xresources main file changed")
		}
		perm, err := fileModePerm(f.target)
		if err != nil || perm != 0o444 {
			return fmt.Errorf("managed Xresources mode changed: %o", perm)
		}
		if !strings.HasPrefix(string(before), fmt.Sprintf("#include %q", f.output)) {
			return fmt.Errorf("managed Xresources missing #include prefix: %q", string(before))
		}
	}

	// 5. Bootstrap comments work with real preprocessor.
	{
		f, err := newXresFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := f.startServer(); err != nil {
			return err
		}
		if _, err := prepare.Prepare(f.output, filepath.Join(f.root, "backup"), "! Awaiting native colors."); err != nil {
			return err
		}
		if err := f.apply(); err != nil {
			return err
		}
		q, err := f.query()
		if err != nil || q["Xcursor.theme"] != "Quintom_Snow" {
			return fmt.Errorf("bootstrap Xresources failed: %+v (%v)", q, err)
		}
	}

	// 6. Protected runtime output is privatized with backup.
	{
		f, err := newXresFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if _, err := renderNoctaliaTheme(f.noctaliaBin, f.template, f.output, "dark", map[string]string{"dark": "#123456", "light": "#d0e0f0"}, xresTokenRe, f.env(), f.root); err != nil {
			return err
		}
		before, err := os.ReadFile(f.output)
		if err != nil {
			return err
		}
		if err := os.Chmod(f.output, 0o444); err != nil {
			return err
		}
		backup := filepath.Join(f.root, "backup")
		seeded, err := prepare.Prepare(f.output, backup, "unused")
		if err != nil || !seeded {
			return fmt.Errorf("expected readonly Xresources re-seed")
		}
		bak, err := os.ReadFile(backup)
		if err != nil || !bytes.Equal(bak, before) {
			return fmt.Errorf("Xresources backup mismatch")
		}
		seeded2, err := prepare.Prepare(f.output, backup, "unused")
		if err != nil || seeded2 {
			return fmt.Errorf("expected second Xresources prepare to skip")
		}
		perm, err := fileModePerm(f.output)
		if err != nil || perm != 0o644 {
			return fmt.Errorf("expected Xresources mode 0644, got %o", perm)
		}
	}

	return nil
}
