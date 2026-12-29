package onepasslock

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func overrideSeams(t *testing.T, lockErr error) (*io.PipeWriter, *bytes.Buffer, *int) {
	t.Helper()
	oldMon := startSleepMonitor
	oldLock := lockOnePassword
	oldErrOut := errOut

	var mu sync.Mutex
	calls := 0
	var errBuf bytes.Buffer
	r, w := io.Pipe()
	done := make(chan struct{})

	errOut = &errBuf
	lockOnePassword = func(context.Context) error {
		mu.Lock()
		calls++
		mu.Unlock()
		return lockErr
	}
	startSleepMonitor = func(ctx context.Context) (io.ReadCloser, func() error, error) {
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
		startSleepMonitor = oldMon
		lockOnePassword = oldLock
		errOut = oldErrOut
	})
	return w, &errBuf, &calls
}

func TestLocksOnPrepareForSleepTrueAndIgnoresFalse(t *testing.T) {
	w, errBuf, calls := overrideSeams(t, nil)
	go func() {
		defer w.Close()
		_, _ = io.WriteString(w, "/org/freedesktop/login1: org.freedesktop.login1.Manager.PrepareForSleep (false,)\n")
		_, _ = io.WriteString(w, "/org/freedesktop/login1: org.freedesktop.DBus.Properties.PropertiesChanged\n")
		_, _ = io.WriteString(w, "/org/freedesktop/login1: org.freedesktop.login1.Manager.PrepareForSleep (true,)\n")
	}()

	err := Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "login1 sleep monitor exited") {
		t.Fatalf("Run() error = %v, want monitor exit", err)
	}
	if *calls != 1 {
		t.Fatalf("lock calls = %d, want 1", *calls)
	}
	if errBuf.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", errBuf.String())
	}
}

func TestLogsErrorAndContinuesWhenLockFails(t *testing.T) {
	w, errBuf, calls := overrideSeams(t, errors.New("app not running"))
	go func() {
		defer w.Close()
		_, _ = io.WriteString(w, "/org/freedesktop/login1: org.freedesktop.login1.Manager.PrepareForSleep (true,)\n")
		_, _ = io.WriteString(w, "/org/freedesktop/login1: org.freedesktop.login1.Manager.PrepareForSleep (true,)\n")
	}()

	err := Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "login1 sleep monitor exited") {
		t.Fatalf("Run() error = %v, want monitor exit", err)
	}
	if *calls != 2 {
		t.Fatalf("expected watcher to continue after failure: lock calls = %d, want 2", *calls)
	}
	if !strings.Contains(errBuf.String(), "could not lock 1Password") {
		t.Fatalf("expected error log, got %q", errBuf.String())
	}
}

func TestContextCancelExitsCleanly(t *testing.T) {
	overrideSeams(t, nil)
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
	w, _, _ := overrideSeams(t, nil)
	_ = w.Close()
	if err := Run(context.Background()); err == nil || !strings.Contains(err.Error(), "login1 sleep monitor exited") {
		t.Fatalf("Run() error = %v, want login1 sleep monitor exited", err)
	}
}
