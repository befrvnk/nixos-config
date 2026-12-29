package bluetoothac

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func overrideSeams(t *testing.T, devices, initialInfo string, powerOn func(context.Context) error) (*io.PipeWriter, *int) {
	t.Helper()
	oldList := listUPowerDevices
	oldInspect := inspectUPowerDevice
	oldPowerOn := powerOnBluetooth
	oldMonitor := startUPowerMonitor
	oldDelay := retryDelay

	r, w := io.Pipe()
	done := make(chan struct{})
	var mu sync.Mutex
	calls := 0

	listUPowerDevices = func(context.Context) (string, error) { return devices, nil }
	inspectUPowerDevice = func(context.Context, string) (string, error) { return initialInfo, nil }
	powerOnBluetooth = func(ctx context.Context) error {
		mu.Lock()
		calls++
		mu.Unlock()
		if powerOn != nil {
			return powerOn(ctx)
		}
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
	retryDelay = 5 * time.Millisecond

	t.Cleanup(func() {
		close(done)
		_ = w.Close()
		_ = r.Close()
		listUPowerDevices = oldList
		inspectUPowerDevice = oldInspect
		powerOnBluetooth = oldPowerOn
		startUPowerMonitor = oldMonitor
		retryDelay = oldDelay
	})
	return w, &calls
}

func TestParseACDevice(t *testing.T) {
	out := "/org/freedesktop/UPower/devices/battery_BAT1\n/org/freedesktop/UPower/devices/line_power_ACAD\n"
	got, ok := ParseACDevice(out)
	if !ok || got != "/org/freedesktop/UPower/devices/line_power_ACAD" {
		t.Fatalf("ParseACDevice = (%q, %v)", got, ok)
	}
	if _, ok := ParseACDevice("/org/freedesktop/UPower/devices/battery_BAT1\n"); ok {
		t.Fatal("expected false when no line_power device exists")
	}
}

func TestParseOnline(t *testing.T) {
	cases := []struct {
		in     string
		online bool
		ok     bool
	}{
		{"    online:             yes\n", true, true},
		{"  online: no", false, true},
		{"  state: discharging", false, false},
		{"  online: maybe", false, false},
		{"", false, false},
	}
	for _, tc := range cases {
		online, ok := ParseOnline(tc.in)
		if online != tc.online || ok != tc.ok {
			t.Errorf("ParseOnline(%q) = (%v, %v), want (%v, %v)", tc.in, online, ok, tc.online, tc.ok)
		}
	}
}

func TestInitialOnlinePowersOnBluetooth(t *testing.T) {
	const dev = "/org/freedesktop/UPower/devices/line_power_ACAD"
	w, calls := overrideSeams(t, dev+"\n", "  online: yes\n", nil)
	_ = w.Close()

	err := Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "upower monitor exited") {
		t.Fatalf("Run() error = %v, want monitor exit", err)
	}
	if *calls != 1 {
		t.Fatalf("powerOn calls = %d, want 1", *calls)
	}
}

func TestPowersOnOnlyOnOfflineToOnlineForTargetDevice(t *testing.T) {
	const dev = "/org/freedesktop/UPower/devices/line_power_ACAD"
	w, calls := overrideSeams(t, dev+"\n", "  online: no\n", nil)
	go func() {
		defer w.Close()
		_, _ = io.WriteString(w, strings.Join([]string{
			// Unrelated device with online: yes must be ignored.
			"[12:00:00] device changed:     /org/freedesktop/UPower/devices/battery_BAT1",
			"  online: yes",
			// Target AC goes online -> power on (1).
			"[12:00:01] device changed:     " + dev,
			"  online: yes",
			// Duplicate online -> ignored.
			"[12:00:02] device changed:     " + dev,
			"  online: yes",
			// Goes offline -> ignored.
			"[12:00:03] device changed:     " + dev,
			"  online: no",
			// Goes online again -> power on (2).
			"[12:00:04] device changed:     " + dev,
			"  online: yes",
		}, "\n")+"\n")
	}()

	err := Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "upower monitor exited") {
		t.Fatalf("Run() error = %v, want monitor exit", err)
	}
	if *calls != 2 {
		t.Fatalf("powerOn calls = %d, want 2", *calls)
	}
}

func TestPowerOnRetriesAndHonorsContextCancel(t *testing.T) {
	const dev = "/org/freedesktop/UPower/devices/line_power_ACAD"
	attempts := 0
	w, calls := overrideSeams(t, dev+"\n", "  online: yes\n", func(context.Context) error {
		attempts++
		if attempts < 3 {
			return errors.New("adapter busy")
		}
		return nil
	})
	_ = w.Close()
	_ = Run(context.Background())
	if *calls != 3 {
		t.Fatalf("powerOn retry calls = %d, want 3", *calls)
	}

	// Now verify cancel stops retries promptly.
	oldPowerOn := powerOnBluetooth
	oldDelay := retryDelay
	retryDelay = 10 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	firstAttempt := make(chan struct{}, 1)
	powerOnBluetooth = func(context.Context) error {
		select {
		case firstAttempt <- struct{}{}:
		default:
		}
		return errors.New("still failing")
	}
	t.Cleanup(func() {
		powerOnBluetooth = oldPowerOn
		retryDelay = oldDelay
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		powerOnWithRetry(ctx)
	}()
	<-firstAttempt
	start := time.Now()
	cancel()
	select {
	case <-done:
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("powerOnWithRetry took %v after cancel, want < 1s", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("powerOnWithRetry hung after cancel")
	}
}

func TestContextCancelExitsCleanly(t *testing.T) {
	const dev = "/org/freedesktop/UPower/devices/line_power_ACAD"
	overrideSeams(t, dev+"\n", "  online: no\n", nil)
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
	const dev = "/org/freedesktop/UPower/devices/line_power_ACAD"
	w, _ := overrideSeams(t, dev+"\n", "  online: no\n", nil)
	_ = w.Close()
	if err := Run(context.Background()); err == nil || !strings.Contains(err.Error(), "upower monitor exited") {
		t.Fatalf("Run() error = %v, want upower monitor exited", err)
	}
}
