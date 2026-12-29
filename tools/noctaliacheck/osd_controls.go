package noctaliacheck

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type osdIntegration struct {
	OSD struct {
		Position         string          `json:"position"`
		PositionVertical string          `json:"position_vertical"`
		OffsetY          int             `json:"offset_y"`
		Kinds            map[string]bool `json:"kinds"`
	} `json:"osd"`
	Audio struct {
		EnableOverdrive bool `json:"enable_overdrive"`
	} `json:"audio"`
	Binds map[string]struct {
		Action string `json:"action"`
	} `json:"binds"`
	Startup []string `json:"startup"`
}

type osdFixture struct {
	root        string
	callsPath   string
	runtimeDir  string
	binDir      string
	baseEnv     map[string]string
	brightness  string
	integration osdIntegration
}

func newOSDFixture() (*osdFixture, error) {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp("", "osd-ctrl-*")
	if err != nil {
		return nil, err
	}
	runtime := filepath.Join(root, "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	tools := filepath.Join(root, "bin")
	if err := os.MkdirAll(tools, 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	header := fmt.Sprintf("#!%s\nset -euo pipefail\n", bashPath)
	scripts := map[string]string{
		"brightnessctl": `printf 'brightnessctl %s\n' "$*" >> "$TEST_CALLS"
if [ "$1" = -q ]; then exit "${MOCK_BRIGHTNESS_FAILURE:-0}"; fi
if [ "$1" = -m ]; then
  if [[ -n "${MOCK_READ_FAILURE:-}" ]]; then exit "$MOCK_READ_FAILURE"; fi
  printf 'amdgpu_bl1,backlight,100,%s%%,255\n' "$MOCK_BRIGHTNESS"
fi
`,
		"noctalia": `printf 'noctalia %s\n' "$*" >> "$TEST_CALLS"
if [[ -n "${TEST_PAUSE_OSD:-}" ]]; then
  echo ready
  read -r || true
fi
exit "${MOCK_OSD_FAILURE:-0}"
`,
		"ddcutil": `printf 'ddcutil %s\n' "$*" >> "$TEST_CALLS"
if ! mkdir "$TEST_DDC_ACTIVE" 2>/dev/null; then printf 'ddcutil overlap\n' >> "$TEST_CALLS"; fi
if [ -n "${MOCK_DDC_RETARGET:-}" ] && [ ! -e "$TEST_RETARGETED" ]; then
  printf '%s\n' "$MOCK_DDC_RETARGET" > "$XDG_RUNTIME_DIR/brightness-ctl/target"
  touch "$TEST_RETARGETED"
fi
sleep "${MOCK_DDC_DELAY:-0}"
rmdir "$TEST_DDC_ACTIVE" 2>/dev/null || true
`,
	}
	for name, body := range scripts {
		p := filepath.Join(tools, name)
		if err := os.WriteFile(p, []byte(header+body), 0o755); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
	}
	raw, err := os.ReadFile(os.Getenv("OSD_INTEGRATION"))
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	var integration osdIntegration
	if err := json.Unmarshal(raw, &integration); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	flockBin := filepath.Join(os.Getenv("ACTIVATION_UTIL_LINUX"), "bin")
	calls := filepath.Join(root, "calls")
	return &osdFixture{
		root:       root,
		callsPath:  calls,
		runtimeDir: runtime,
		binDir:     os.Getenv("BRIGHTNESS_CONTROL_BIN"),
		baseEnv: map[string]string{
			"PATH":            tools + ":" + flockBin + ":" + os.Getenv("PATH"),
			"HOME":            root,
			"XDG_RUNTIME_DIR": runtime,
			"TEST_CALLS":      calls,
			"TEST_RETARGETED": filepath.Join(root, "retargeted"),
			"TEST_DDC_ACTIVE": filepath.Join(root, "ddc-active"),
			"MOCK_BRIGHTNESS": "42",
		},
		brightness:  "42",
		integration: integration,
	}, nil
}

func (f *osdFixture) close() { os.RemoveAll(f.root) }

func (f *osdFixture) env(extra map[string]string) []string {
	merged := make(map[string]string, len(f.baseEnv)+len(extra))
	for k, v := range f.baseEnv {
		merged[k] = v
	}
	for k, v := range extra {
		merged[k] = v
	}
	return cloneEnv(nil, nil, merged)
}

func (f *osdFixture) commands() []string {
	b, err := os.ReadFile(f.callsPath)
	if err != nil {
		return nil
	}
	return splitLines(string(b))
}

func (f *osdFixture) run(args []string, extra map[string]string) (string, string, int, error) {
	return runCmd(10*time.Second, f.binDir, args, f.env(extra), "", "")
}

func (f *osdFixture) assertLockReleased() error {
	lockPath := filepath.Join(f.runtimeDir, "brightness-ctl/ddc.lock")
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("ddc.lock still held: %w", err)
	}
	return nil
}

type pausedOSD struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stderr *bytes.Buffer
	done   bool
}

func (f *osdFixture) pauseAtOSD(level int) (*pausedOSD, error) {
	cmd := exec.Command(f.binDir, "raise")
	cmd.Env = f.env(map[string]string{
		"MOCK_BRIGHTNESS": strconv.Itoa(level),
		"TEST_PAUSE_OSD":  "1",
	})
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		stdin.Close()
		return nil, err
	}

	lineCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		r := bufio.NewReader(stdout)
		line, rerr := r.ReadString('\n')
		if rerr != nil {
			errCh <- rerr
			return
		}
		lineCh <- line
	}()

	select {
	case line := <-lineCh:
		if line != "ready\n" {
			stdin.Close()
			_ = cmd.Wait()
			return nil, fmt.Errorf("expected ready line, got %q (stderr: %s)", line, stderr.String())
		}
	case rerr := <-errCh:
		stdin.Close()
		_ = cmd.Wait()
		return nil, fmt.Errorf("failed waiting for OSD ready: %w (stderr: %s)", rerr, stderr.String())
	case <-time.After(10 * time.Second):
		stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("timed out waiting for OSD ready")
	}

	return &pausedOSD{cmd: cmd, stdin: stdin, stderr: &stderr}, nil
}

func (p *pausedOSD) finish() error {
	if p.done {
		return nil
	}
	p.done = true
	_ = p.stdin.Close()
	waitCh := make(chan error, 1)
	go func() { waitCh <- p.cmd.Wait() }()
	select {
	case err := <-waitCh:
		if err != nil {
			return fmt.Errorf("paused brightness-ctl failed: %w: %s", err, p.stderr.String())
		}
		return nil
	case <-time.After(10 * time.Second):
		_ = p.cmd.Process.Kill()
		<-waitCh
		return fmt.Errorf("timed out waiting for paused brightness-ctl")
	}
}

func runOSDControls() error {
	// 1. Bindings, OSD, audio policy, and startup script checks.
	{
		f, err := newOSDFixture()
		if err != nil {
			return err
		}
		defer f.close()
		binds := f.integration.Binds
		for key, command := range map[string]string{
			"XF86AudioRaiseVolume": "volume-up",
			"XF86AudioLowerVolume": "volume-down",
		} {
			action := binds[key].Action
			if !strings.Contains(action, "/bin/noctalia msg "+command) || !strings.HasSuffix(action, " 5%") {
				return fmt.Errorf("%s action mismatch: %q", key, action)
			}
		}
		if !strings.Contains(binds["XF86AudioMute"].Action, "/bin/noctalia msg volume-mute") {
			return fmt.Errorf("XF86AudioMute action mismatch: %q", binds["XF86AudioMute"].Action)
		}
		if f.integration.Audio.EnableOverdrive {
			return fmt.Errorf("audio.enable_overdrive must be false")
		}
		osd := f.integration.OSD
		if osd.Position != "top_center" || osd.PositionVertical != "top_center" || osd.OffsetY != 50 {
			return fmt.Errorf("OSD placement mismatch: %+v", osd)
		}
		if !osd.Kinds["volume"] || !osd.Kinds["volume_output"] || !osd.Kinds["brightness"] || osd.Kinds["volume_input"] || osd.Kinds["lock_keys"] {
			return fmt.Errorf("OSD kinds mismatch: %v", osd.Kinds)
		}
		for key, act := range map[string]string{"XF86MonBrightnessUp": "raise", "XF86MonBrightnessDown": "lower"} {
			if binds[key].Action != "spawn brightness-ctl "+act {
				return fmt.Errorf("%s action mismatch: %q", key, binds[key].Action)
			}
		}
		if len(f.commands()) != 0 {
			return fmt.Errorf("unexpected mock calls during static policy check")
		}
		if len(f.integration.Startup) != 1 {
			return fmt.Errorf("expected 1 startup script, got %d", len(f.integration.Startup))
		}
		scriptBytes, err := os.ReadFile(f.integration.Startup[0])
		if err != nil {
			return err
		}
		script := string(scriptBytes)
		for _, want := range []string{"pw-loopback", "timeout 0.5", "media.class=Audio/Sink", "node.target=@DEFAULT_AUDIO_SINK@"} {
			if !strings.Contains(script, want) {
				return fmt.Errorf("startup script missing %q", want)
			}
		}
		if strings.Contains(script, "volume-ctl") || strings.Contains(script, "xwayland-satellite") {
			return fmt.Errorf("startup script contains forbidden tool")
		}
	}

	// 2. Raise/lower internal + DDC sync.
	{
		f, err := newOSDFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, tc := range []struct{ action, step string }{{"raise", "5%+"}, {"lower", "5%-"}} {
			_ = os.Remove(f.callsPath)
			_, stderr, code, err := f.run([]string{tc.action}, nil)
			if err != nil || code != 0 {
				return fmt.Errorf("%s failed (%d, %v): %s", tc.action, code, err, stderr)
			}
			want := []string{"brightnessctl -q set " + tc.step, "brightnessctl -m", "noctalia msg brightness-osd 42%", "ddcutil setvcp 10 42"}
			if got := f.commands(); !slices.Equal(got, want) {
				return fmt.Errorf("%s commands mismatch:\ngot:  %v\nwant: %v", tc.action, got, want)
			}
		}
		targetBytes, err := os.ReadFile(filepath.Join(f.runtimeDir, "brightness-ctl/target"))
		if err != nil || string(targetBytes) != "42\n" {
			return fmt.Errorf("target mismatch: %q (%v)", string(targetBytes), err)
		}
		if err := f.assertLockReleased(); err != nil {
			return err
		}
	}

	// 3. Missing native OSD does not block hardware sync.
	{
		f, err := newOSDFixture()
		if err != nil {
			return err
		}
		defer f.close()
		_, stderr, code, err := f.run([]string{"raise"}, map[string]string{"MOCK_OSD_FAILURE": "1"})
		if err != nil || code != 0 || !slices.Contains(f.commands(), "ddcutil setvcp 10 42") {
			return fmt.Errorf("OSD failure blocked DDC (%d, %v): %s, calls=%v", code, err, stderr, f.commands())
		}
	}

	// 4. Failed internal change does not show OSD or publish target.
	{
		f, err := newOSDFixture()
		if err != nil {
			return err
		}
		defer f.close()
		_, _, code, err := f.run([]string{"raise"}, map[string]string{"MOCK_BRIGHTNESS_FAILURE": "2"})
		if err != nil || code != 2 || !slices.Equal(f.commands(), []string{"brightnessctl -q set 5%+"}) {
			return fmt.Errorf("failed internal change mismatch: code=%d err=%v calls=%v", code, err, f.commands())
		}
		if _, err := os.Stat(filepath.Join(f.runtimeDir, "brightness-ctl/target")); err == nil {
			return fmt.Errorf("target must not exist after failed internal change")
		}
	}

	// 5. Failed read does not publish target.
	{
		f, err := newOSDFixture()
		if err != nil {
			return err
		}
		defer f.close()
		_, _, code, err := f.run([]string{"raise"}, map[string]string{"MOCK_READ_FAILURE": "3"})
		if err != nil || code != 3 || !slices.Equal(f.commands(), []string{"brightnessctl -q set 5%+", "brightnessctl -m"}) {
			return fmt.Errorf("failed read mismatch: code=%d err=%v calls=%v", code, err, f.commands())
		}
		if _, err := os.Stat(filepath.Join(f.runtimeDir, "brightness-ctl/target")); err == nil {
			return fmt.Errorf("target must not exist after failed read")
		}
	}

	// 6. Worker catches up when target changes mid-write.
	{
		f, err := newOSDFixture()
		if err != nil {
			return err
		}
		defer f.close()
		_, stderr, code, err := f.run([]string{"raise"}, map[string]string{"MOCK_DDC_RETARGET": "75"})
		if err != nil || code != 0 {
			return fmt.Errorf("retarget test failed (%d, %v): %s", code, err, stderr)
		}
		var ddc []string
		for _, c := range f.commands() {
			if strings.HasPrefix(c, "ddcutil") {
				ddc = append(ddc, c)
			}
		}
		if !slices.Equal(ddc, []string{"ddcutil setvcp 10 42", "ddcutil setvcp 10 75"}) {
			return fmt.Errorf("retarget DDC calls mismatch: %v", ddc)
		}
		if err := f.assertLockReleased(); err != nil {
			return err
		}
	}

	// 7. Delayed OSD cannot overwrite newer internal brightness.
	{
		f, err := newOSDFixture()
		if err != nil {
			return err
		}
		defer f.close()
		first, err := f.pauseAtOSD(42)
		if err != nil {
			return err
		}
		defer first.finish()
		_, stderr, code, err := f.run([]string{"raise"}, map[string]string{"MOCK_BRIGHTNESS": "47"})
		if err != nil || code != 0 {
			return fmt.Errorf("newer press failed (%d, %v): %s", code, err, stderr)
		}
		if !slices.Contains(f.commands(), "ddcutil setvcp 10 47") {
			return fmt.Errorf("newer press missing ddcutil 47: %v", f.commands())
		}
		if err := first.finish(); err != nil {
			return err
		}
		tb, _ := os.ReadFile(filepath.Join(f.runtimeDir, "brightness-ctl/target"))
		cmds := f.commands()
		if string(tb) != "47\n" || len(cmds) == 0 || cmds[len(cmds)-1] != "ddcutil setvcp 10 47" {
			return fmt.Errorf("delayed OSD overwrote target: %q cmds=%v", string(tb), cmds)
		}
	}

	// 8. Held worker lock avoids second DDC worker.
	{
		f, err := newOSDFixture()
		if err != nil {
			return err
		}
		defer f.close()
		state := filepath.Join(f.runtimeDir, "brightness-ctl")
		if err := os.MkdirAll(state, 0o755); err != nil {
			return err
		}
		lockFile, err := os.OpenFile(filepath.Join(state, "ddc.lock"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
			lockFile.Close()
			return err
		}
		_, stderr, code, err := f.run([]string{"lower"}, nil)
		lockFile.Close()
		if err != nil || code != 0 {
			return fmt.Errorf("held lock test failed (%d, %v): %s", code, err, stderr)
		}
		cmds := f.commands()
		if !slices.Contains(cmds, "noctalia msg brightness-osd 42%") {
			return fmt.Errorf("held lock test skipped OSD: %v", cmds)
		}
		for _, c := range cmds {
			if strings.HasPrefix(c, "ddcutil") {
				return fmt.Errorf("held lock test spawned ddcutil: %v", cmds)
			}
		}
	}

	// 9. Stale lock file does not block sync.
	{
		f, err := newOSDFixture()
		if err != nil {
			return err
		}
		defer f.close()
		state := filepath.Join(f.runtimeDir, "brightness-ctl")
		if err := os.MkdirAll(state, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(state, "ddc.lock"), nil, 0o644); err != nil {
			return err
		}
		_, stderr, code, err := f.run([]string{"lower"}, nil)
		if err != nil || code != 0 || !slices.Contains(f.commands(), "ddcutil setvcp 10 42") {
			return fmt.Errorf("stale lock test failed (%d, %v): %s cmds=%v", code, err, stderr, f.commands())
		}
		if err := f.assertLockReleased(); err != nil {
			return err
		}
	}

	// 10. Concurrent presses serialize DDC and finish at latest target.
	{
		f, err := newOSDFixture()
		if err != nil {
			return err
		}
		defer f.close()
		f.baseEnv["MOCK_DDC_DELAY"] = "0.05"
		var presses []*pausedOSD
		defer func() {
			for _, p := range presses {
				_ = p.finish()
			}
		}()
		for level := 10; level < 90; level += 10 {
			p, err := f.pauseAtOSD(level)
			if err != nil {
				return err
			}
			presses = append(presses, p)
		}
		for _, p := range presses {
			_, _ = p.stdin.Write([]byte("\n"))
		}
		for _, p := range presses {
			if err := p.finish(); err != nil {
				return err
			}
		}
		var ddc []string
		for _, c := range f.commands() {
			if strings.HasPrefix(c, "ddcutil") {
				ddc = append(ddc, c)
			}
		}
		if slices.Contains(ddc, "ddcutil overlap") {
			return fmt.Errorf("concurrent DDC overlap detected: %v", ddc)
		}
		if len(ddc) == 0 || ddc[len(ddc)-1] != "ddcutil setvcp 10 80" {
			return fmt.Errorf("concurrent DDC final target mismatch: %v", ddc)
		}
		if err := f.assertLockReleased(); err != nil {
			return err
		}
	}

	// 11. Invalid actions do not touch hardware.
	{
		f, err := newOSDFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, args := range [][]string{{}, {"invalid"}} {
			_, _, code, err := f.run(args, nil)
			if err != nil || code == 0 {
				return fmt.Errorf("invalid args %v unexpectedly succeeded", args)
			}
		}
		if len(f.commands()) != 0 {
			return fmt.Errorf("invalid args called tools: %v", f.commands())
		}
	}

	return nil
}
