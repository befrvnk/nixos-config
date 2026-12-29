package acprofile

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func setupPowerSupply(t *testing.T, initialOnline string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	acDir := filepath.Join(dir, "ACAD")
	if err := os.MkdirAll(acDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(acDir, "type"), []byte("Mains\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	onlinePath := filepath.Join(acDir, "online")
	if err := os.WriteFile(onlinePath, []byte(initialOnline+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, onlinePath
}

func overrideSeams(t *testing.T, powerSupplyDir string, failFirst int) (*io.PipeWriter, *[]string) {
	t.Helper()
	oldEnv := lookupEnv
	oldDelay := retryDelay
	oldSet := setProfile
	oldMon := startUdevMonitor

	var mu sync.Mutex
	var calls []string
	remaining := failFirst
	r, w := io.Pipe()
	done := make(chan struct{})

	lookupEnv = func(k string) (string, bool) {
		if k == "POWER_SUPPLY_DIR" {
			return powerSupplyDir, true
		}
		return "", false
	}
	retryDelay = 5 * time.Millisecond
	setProfile = func(_ context.Context, profile string) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, profile)
		if remaining > 0 {
			remaining--
			return errors.New("transient busctl error")
		}
		return nil
	}
	startUdevMonitor = func(ctx context.Context) (io.ReadCloser, func() error, error) {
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
		retryDelay = oldDelay
		setProfile = oldSet
		startUdevMonitor = oldMon
	})
	return w, &calls
}

func changeOnline(w *io.PipeWriter, path, value string) error {
	// The pipe blocks until Run scans again, after reading the baseline or
	// processing the preceding event. The blank line itself is ignored.
	if _, err := io.WriteString(w, "\n"); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(value+"\n"), 0o644)
}

func TestFindACOnlinePath(t *testing.T) {
	dir, want := setupPowerSupply(t, "0")
	// Add a Battery entry that sorts before ACAD so we verify type filtering.
	batDir := filepath.Join(dir, "0-BAT1")
	if err := os.MkdirAll(batDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(batDir, "type"), []byte("Battery\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := FindACOnlinePath(dir)
	if err != nil || got != want {
		t.Fatalf("FindACOnlinePath = (%q, %v), want %q", got, err, want)
	}

	if _, err := FindACOnlinePath(t.TempDir()); err == nil {
		t.Fatal("expected error when no Mains supply exists")
	}
}

func TestSwitchesOnlyOnACTransitions(t *testing.T) {
	dir, onlinePath := setupPowerSupply(t, "0")
	w, calls := overrideSeams(t, dir, 0)

	go func() {
		defer w.Close()
		_, _ = io.WriteString(w, "monitor will print the received events for:\n")
		// Battery tick while unplugged -> ignored.
		_, _ = io.WriteString(w, "UDEV  [1.0] change   /devices/BAT1/power_supply/BAT1 (power_supply)\n")
		// Plug in AC -> performance.
		if err := changeOnline(w, onlinePath, "1"); err != nil {
			_ = w.CloseWithError(err)
			return
		}
		_, _ = io.WriteString(w, "UDEV  [2.0] change   /devices/ACAD/power_supply/ACAD (power_supply)\n")
		// Duplicate event while plugged in -> ignored.
		_, _ = io.WriteString(w, "UDEV  [3.0] change   /devices/BAT1/power_supply/BAT1 (power_supply)\n")
		// Unplug AC -> balanced.
		if err := changeOnline(w, onlinePath, "0"); err != nil {
			_ = w.CloseWithError(err)
			return
		}
		_, _ = io.WriteString(w, "UDEV  [4.0] change   /devices/ACAD/power_supply/ACAD (power_supply)\n")
	}()

	err := Run(context.Background())
	if err == nil || err.Error() != "udevadm monitor exited" {
		t.Fatalf("Run() error = %v, want monitor exit", err)
	}
	if got := strings.Join(*calls, ","); got != "performance,balanced" {
		t.Fatalf("setProfile calls = %q, want performance,balanced", got)
	}
}

func TestRetriesTransientBusctlFailure(t *testing.T) {
	dir, onlinePath := setupPowerSupply(t, "0")
	w, calls := overrideSeams(t, dir, 1)

	go func() {
		defer w.Close()
		if err := changeOnline(w, onlinePath, "1"); err != nil {
			_ = w.CloseWithError(err)
			return
		}
		_, _ = io.WriteString(w, "UDEV  [2.0] change   /devices/ACAD/power_supply/ACAD (power_supply)\n")
	}()

	if err := Run(context.Background()); err == nil || err.Error() != "udevadm monitor exited" {
		t.Fatalf("Run() error = %v, want monitor exit", err)
	}
	if got := strings.Join(*calls, ","); got != "performance,performance" {
		t.Fatalf("setProfile calls = %q, want performance,performance", got)
	}
}

func TestContextCancelExitsCleanly(t *testing.T) {
	dir, _ := setupPowerSupply(t, "0")
	overrideSeams(t, dir, 0)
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
	dir, _ := setupPowerSupply(t, "0")
	w, _ := overrideSeams(t, dir, 0)
	_ = w.Close()
	if err := Run(context.Background()); err == nil || !strings.Contains(err.Error(), "udevadm monitor exited") {
		t.Fatalf("Run() error = %v, want udevadm monitor exited", err)
	}
}
