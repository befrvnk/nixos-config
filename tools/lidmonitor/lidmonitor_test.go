package lidmonitor

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func overrideSeams(t *testing.T, flagPath, procDir string, initialBus string) (*io.PipeWriter, func(string), *int, *int) {
	t.Helper()
	oldEnv := lookupEnv
	oldOut := out
	oldBus := getUPowerLidIsClosed
	oldStop := stopFprintd
	oldMon := startUPowerMonitor

	var mu sync.Mutex
	busState := initialBus
	busCalls := 0
	stopCalls := 0
	r, w := io.Pipe()
	done := make(chan struct{})

	lookupEnv = func(k string) (string, bool) {
		switch k {
		case "LID_CLOSED_FLAG":
			return flagPath, true
		case "LID_PROC_DIR":
			return procDir, true
		}
		return "", false
	}
	out = &bytes.Buffer{}
	getUPowerLidIsClosed = func(context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		busCalls++
		return busState, nil
	}
	stopFprintd = func(context.Context) error {
		mu.Lock()
		stopCalls++
		mu.Unlock()
		return nil
	}
	startUPowerMonitor = func(ctx context.Context) (io.ReadCloser, func() error, error) {
		go func() {
			select {
			case <-ctx.Done():
				_ = r.Close()
			case <-done:
			}
		}()
		return r, func() error { return nil }, nil
	}

	t.Cleanup(func() {
		close(done)
		_ = w.Close()
		_ = r.Close()
		lookupEnv = oldEnv
		out = oldOut
		getUPowerLidIsClosed = oldBus
		stopFprintd = oldStop
		startUPowerMonitor = oldMon
	})

	setBus := func(v string) {
		mu.Lock()
		busState = v
		mu.Unlock()
	}
	return w, setBus, &busCalls, &stopCalls
}

func writeProcState(t *testing.T, stateFile, state string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(stateFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile, []byte("state:      "+state+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestOpenToClosedToOpenTransitions(t *testing.T) {
	tmp := t.TempDir()
	procDir := filepath.Join(tmp, "lid")
	stateFile := filepath.Join(procDir, "LID0", "state")
	flagPath := filepath.Join(tmp, "fprintd-lid-closed")
	writeProcState(t, stateFile, "open")

	w, _, _, stopCalls := overrideSeams(t, flagPath, procDir, "b false")
	go func() {
		defer w.Close()
		// OnBattery must be ignored even though procfs already changed.
		writeProcState(t, stateFile, "closed")
		_, _ = io.WriteString(w, "/org/freedesktop/UPower: PropertiesChanged ({'OnBattery': <true>})\n")
		_, _ = io.WriteString(w, "/org/freedesktop/UPower: PropertiesChanged ({'LidIsClosed': <true>})\n")
		// Duplicate closed must not call stopFprintd twice.
		_, _ = io.WriteString(w, "/org/freedesktop/UPower: PropertiesChanged ({'LidIsClosed': <true>})\n")
		time.Sleep(20 * time.Millisecond)
		writeProcState(t, stateFile, "open")
		_, _ = io.WriteString(w, "/org/freedesktop/UPower: PropertiesChanged ({'LidIsClosed': <false>})\n")
	}()

	err := Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "upower dbus monitor exited") {
		t.Fatalf("Run() error = %v, want monitor exit", err)
	}
	if fileExists(flagPath) {
		t.Fatal("flag file should be removed after lid opens")
	}
	if *stopCalls != 1 {
		t.Fatalf("stopFprintd calls = %d, want 1", *stopCalls)
	}
}

func TestInitialClosedCreatesFlagAndStopsFprintd(t *testing.T) {
	tmp := t.TempDir()
	procDir := filepath.Join(tmp, "lid")
	flagPath := filepath.Join(tmp, "fprintd-lid-closed")
	writeProcState(t, filepath.Join(procDir, "LID0", "state"), "closed")

	w, _, _, stopCalls := overrideSeams(t, flagPath, procDir, "b false")
	_ = w.Close()
	_ = Run(context.Background())
	if !fileExists(flagPath) {
		t.Fatal("flag file should exist when lid starts closed")
	}
	if *stopCalls != 1 {
		t.Fatalf("stopFprintd calls = %d, want 1", *stopCalls)
	}
}

func TestFallsBackToUPowerBusctlWhenProcfsAbsent(t *testing.T) {
	tmp := t.TempDir()
	procDir := filepath.Join(tmp, "missing-lid")
	flagPath := filepath.Join(tmp, "fprintd-lid-closed")

	w, setBus, busCalls, stopCalls := overrideSeams(t, flagPath, procDir, "b false")
	go func() {
		defer w.Close()
		setBus("b true")
		_, _ = io.WriteString(w, "/org/freedesktop/UPower: PropertiesChanged ({'LidIsClosed': <true>})\n")
	}()

	_ = Run(context.Background())
	if !fileExists(flagPath) {
		t.Fatal("flag file should exist after UPower fallback reports closed")
	}
	if *busCalls < 1 {
		t.Fatalf("expected busctl fallback call, got %d", *busCalls)
	}
	if *stopCalls != 1 {
		t.Fatalf("stopFprintd calls = %d, want 1", *stopCalls)
	}
}

func TestContextCancelExitsCleanly(t *testing.T) {
	tmp := t.TempDir()
	procDir := filepath.Join(tmp, "lid")
	flagPath := filepath.Join(tmp, "fprintd-lid-closed")
	writeProcState(t, filepath.Join(procDir, "LID0", "state"), "open")
	overrideSeams(t, flagPath, procDir, "b false")

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx)
	}()

	time.Sleep(30 * time.Millisecond)
	start := time.Now()
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run() error after cancel = %v, want nil", err)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("Run() took %v after cancel, want < 1s", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run() hung after cancel")
	}
}

func TestMonitorEOFReturnsError(t *testing.T) {
	tmp := t.TempDir()
	procDir := filepath.Join(tmp, "lid")
	flagPath := filepath.Join(tmp, "fprintd-lid-closed")
	writeProcState(t, filepath.Join(procDir, "LID0", "state"), "open")
	w, _, _, _ := overrideSeams(t, flagPath, procDir, "b false")
	_ = w.Close()

	if err := Run(context.Background()); err == nil || !strings.Contains(err.Error(), "upower dbus monitor exited") {
		t.Fatalf("Run() error = %v, want upower dbus monitor exited", err)
	}
}
