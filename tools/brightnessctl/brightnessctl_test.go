package brightnessctl

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

type fakeEnv struct {
	runtimeDir string
	calls      []string
	level      string
	setErr     error
	readErr    error
	osdErr     error
	ddcHook    func(target string)
}

func setupFake(t *testing.T) *fakeEnv {
	t.Helper()
	f := &fakeEnv{
		runtimeDir: t.TempDir(),
		level:      "42",
	}

	oldEnv := lookupEnv
	oldOut := out
	oldSet := runBrightnessSet
	oldRead := runBrightnessRead
	oldOSD := runOSD
	oldDDC := runDDC
	oldUnlock := afterDDCUnlock
	oldLock := afterDDCLock

	lookupEnv = func(k string) (string, bool) {
		if k == "XDG_RUNTIME_DIR" {
			return f.runtimeDir, true
		}
		return "", false
	}
	out = &bytes.Buffer{}
	runBrightnessSet = func(step string) error {
		f.calls = append(f.calls, "brightnessctl -q set "+step)
		return f.setErr
	}
	runBrightnessRead = func() (string, error) {
		f.calls = append(f.calls, "brightnessctl -m")
		if f.readErr != nil {
			return "", f.readErr
		}
		return "amdgpu_bl1,backlight,100," + f.level + "%,255\n", nil
	}
	runOSD = func(target string) error {
		f.calls = append(f.calls, "noctalia msg brightness-osd "+target+"%")
		return f.osdErr
	}
	runDDC = func(target string) error {
		f.calls = append(f.calls, "ddcutil setvcp 10 "+target)
		if f.ddcHook != nil {
			f.ddcHook(target)
		}
		return nil
	}
	afterDDCUnlock = func() {}
	afterDDCLock = func() {}

	t.Cleanup(func() {
		lookupEnv = oldEnv
		out = oldOut
		runBrightnessSet = oldSet
		runBrightnessRead = oldRead
		runOSD = oldOSD
		runDDC = oldDDC
		afterDDCUnlock = oldUnlock
		afterDDCLock = oldLock
	})
	return f
}

func assertDDCLockReleased(t *testing.T, runtimeDir string) {
	t.Helper()
	lockPath := filepath.Join(runtimeDir, "brightness-ctl", "ddc.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("expected ddc.lock to be released: %v", err)
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

func TestRaiseLowerAndDDC(t *testing.T) {
	for _, tc := range []struct {
		action string
		step   string
	}{
		{"raise", "5%+"},
		{"lower", "5%-"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			f := setupFake(t)
			if err := Run([]string{tc.action}); err != nil {
				t.Fatalf("Run(%q) error = %v", tc.action, err)
			}
			want := []string{
				"brightnessctl -q set " + tc.step,
				"brightnessctl -m",
				"noctalia msg brightness-osd 42%",
				"ddcutil setvcp 10 42",
			}
			if strings.Join(f.calls, "|") != strings.Join(want, "|") {
				t.Fatalf("calls = %v, want %v", f.calls, want)
			}
			data, err := os.ReadFile(filepath.Join(f.runtimeDir, "brightness-ctl", "target"))
			if err != nil || string(data) != "42\n" {
				t.Fatalf("target file = %q, %v", data, err)
			}
			assertDDCLockReleased(t, f.runtimeDir)
		})
	}
}

func TestMissingOSDDoesNotBlockDDC(t *testing.T) {
	f := setupFake(t)
	f.osdErr = errors.New("shell not running")
	if err := Run([]string{"raise"}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !strings.Contains(strings.Join(f.calls, "\n"), "ddcutil setvcp 10 42") {
		t.Fatalf("expected DDC sync even when OSD fails, calls = %v", f.calls)
	}
}

func TestFailedInternalSetPropagatesExitCodeWithoutTarget(t *testing.T) {
	f := setupFake(t)
	f.setErr = &ExitError{Code: 2, Err: errors.New("permission denied")}
	err := Run([]string{"raise"})
	var exitErr *ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 2 {
		t.Fatalf("Run() error = %v, want ExitError code 2", err)
	}
	if len(f.calls) != 1 || f.calls[0] != "brightnessctl -q set 5%+" {
		t.Fatalf("calls = %v", f.calls)
	}
	if _, statErr := os.Stat(filepath.Join(f.runtimeDir, "brightness-ctl", "target")); !os.IsNotExist(statErr) {
		t.Fatal("target file must not exist after failed set")
	}
}

func TestFailedReadPropagatesExitCodeWithoutTarget(t *testing.T) {
	f := setupFake(t)
	f.readErr = &ExitError{Code: 3, Err: errors.New("read failed")}
	err := Run([]string{"raise"})
	var exitErr *ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 3 {
		t.Fatalf("Run() error = %v, want ExitError code 3", err)
	}
	want := "brightnessctl -q set 5%+|brightnessctl -m"
	if strings.Join(f.calls, "|") != want {
		t.Fatalf("calls = %v, want %v", f.calls, want)
	}
	if _, statErr := os.Stat(filepath.Join(f.runtimeDir, "brightness-ctl", "target")); !os.IsNotExist(statErr) {
		t.Fatal("target file must not exist after failed read")
	}
}

func TestExternalWorkerCatchesUpWhenTargetChanges(t *testing.T) {
	f := setupFake(t)
	retargeted := false
	f.ddcHook = func(string) {
		if !retargeted {
			retargeted = true
			_ = os.WriteFile(filepath.Join(f.runtimeDir, "brightness-ctl", "target"), []byte("75\n"), 0o644)
		}
	}
	if err := Run([]string{"raise"}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	var ddc []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "ddcutil") {
			ddc = append(ddc, c)
		}
	}
	if strings.Join(ddc, "|") != "ddcutil setvcp 10 42|ddcutil setvcp 10 75" {
		t.Fatalf("ddc calls = %v", ddc)
	}
	assertDDCLockReleased(t, f.runtimeDir)
}

func TestReacquiringWorkerReappliesSameTargetAfterAnotherWorker(t *testing.T) {
	f := setupFake(t)
	targetFile := filepath.Join(f.runtimeDir, "brightness-ctl", "target")
	unlocks := 0
	locks := 0
	// Force another worker to apply 75 in the unlock gap, then publish 42 again
	// just as the original worker reacquires the real lock.
	afterDDCUnlock = func() {
		unlocks++
		if unlocks == 1 {
			_ = os.WriteFile(targetFile, []byte("75\n"), 0o644)
			f.calls = append(f.calls, "ddcutil setvcp 10 75")
		}
	}
	afterDDCLock = func() {
		locks++
		if locks == 2 {
			_ = os.WriteFile(targetFile, []byte("42\n"), 0o644)
		}
	}
	if err := Run([]string{"raise"}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	var ddc []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "ddcutil") {
			ddc = append(ddc, c)
		}
	}
	if strings.Join(ddc, "|") != "ddcutil setvcp 10 42|ddcutil setvcp 10 75|ddcutil setvcp 10 42" {
		t.Fatalf("ddc calls = %v", ddc)
	}
	assertDDCLockReleased(t, f.runtimeDir)
}

func TestHeldWorkerLockSkipsSecondDDCWorker(t *testing.T) {
	f := setupFake(t)
	state := filepath.Join(f.runtimeDir, "brightness-ctl")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(state, "ddc.lock"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		_ = lock.Close()
	}()

	if err := Run([]string{"lower"}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	joined := strings.Join(f.calls, "\n")
	if !strings.Contains(joined, "noctalia msg brightness-osd 42%") {
		t.Fatalf("expected OSD call, got %v", f.calls)
	}
	if strings.Contains(joined, "ddcutil") {
		t.Fatalf("expected no ddcutil call while lock held, got %v", f.calls)
	}
}

func TestStaleLockFileDoesNotBlockSync(t *testing.T) {
	f := setupFake(t)
	state := filepath.Join(f.runtimeDir, "brightness-ctl")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "ddc.lock"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"lower"}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !strings.Contains(strings.Join(f.calls, "\n"), "ddcutil setvcp 10 42") {
		t.Fatalf("expected ddcutil call with stale lock file, got %v", f.calls)
	}
	assertDDCLockReleased(t, f.runtimeDir)
}

func TestInvalidActionsDoNotTouchHardware(t *testing.T) {
	for _, args := range [][]string{{}, {"invalid"}, {"raise", "extra"}} {
		f := setupFake(t)
		if err := Run(args); err == nil {
			t.Fatalf("Run(%v) succeeded, want error", args)
		}
		if len(f.calls) != 0 {
			t.Fatalf("Run(%v) touched hardware: %v", args, f.calls)
		}
	}
}
