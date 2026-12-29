package spotifysuspend

import (
	"context"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func overrideSeams(t *testing.T, initialStatus string, delay time.Duration) (*io.PipeWriter, func(string), *[]string) {
	t.Helper()
	oldMon := startSleepMonitor
	oldStatus := spotifyStatus
	oldCtrl := spotifyControl
	oldDelay := resumeDelay

	var mu sync.Mutex
	status := initialStatus
	var controls []string
	r, w := io.Pipe()
	done := make(chan struct{})

	resumeDelay = delay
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
	spotifyStatus = func(context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		return status, nil
	}
	spotifyControl = func(_ context.Context, action string) error {
		mu.Lock()
		controls = append(controls, action)
		mu.Unlock()
		return nil
	}

	t.Cleanup(func() {
		close(done)
		_ = w.Close()
		_ = r.Close()
		startSleepMonitor = oldMon
		spotifyStatus = oldStatus
		spotifyControl = oldCtrl
		resumeDelay = oldDelay
	})
	setStatus := func(s string) {
		mu.Lock()
		status = s
		mu.Unlock()
	}
	return w, setStatus, &controls
}

func TestParsePrepareForSleep(t *testing.T) {
	cases := []struct {
		line     string
		sleeping bool
		ok       bool
	}{
		{"/org/freedesktop/login1: org.freedesktop.login1.Manager.PrepareForSleep (true,)", true, true},
		{"/org/freedesktop/login1: org.freedesktop.login1.Manager.PrepareForSleep (false,)", false, true},
		{"/org/freedesktop/login1: org.freedesktop.DBus.Properties.PropertiesChanged", false, false},
		{"PrepareForSleep ()", false, false},
	}
	for _, tc := range cases {
		sleeping, ok := ParsePrepareForSleep(tc.line)
		if sleeping != tc.sleeping || ok != tc.ok {
			t.Errorf("ParsePrepareForSleep(%q) = (%v, %v), want (%v, %v)", tc.line, sleeping, ok, tc.sleeping, tc.ok)
		}
	}
}

func TestMonitorUsesSystemBusForLogin1(t *testing.T) {
	if !slices.Contains(MonitorArgs, "--system") {
		t.Fatalf("MonitorArgs = %v, must monitor --system bus", MonitorArgs)
	}
	if slices.Contains(MonitorArgs, "--user") {
		t.Fatalf("MonitorArgs = %v, must not monitor --user bus", MonitorArgs)
	}
	if !slices.Contains(MonitorArgs, "/org/freedesktop/login1") {
		t.Fatalf("MonitorArgs = %v, must watch /org/freedesktop/login1", MonitorArgs)
	}
}

func TestPausesPlayingSpotifyOnSuspendAndResumes(t *testing.T) {
	w, _, controls := overrideSeams(t, "Playing", 5*time.Millisecond)
	go func() {
		defer w.Close()
		_, _ = io.WriteString(w, "/org/freedesktop/login1: org.freedesktop.login1.Manager.PrepareForSleep (true,)\n")
		_, _ = io.WriteString(w, "/org/freedesktop/login1: org.freedesktop.login1.Manager.PrepareForSleep (false,)\n")
		// Duplicate wake without suspend must not trigger another play.
		_, _ = io.WriteString(w, "/org/freedesktop/login1: org.freedesktop.login1.Manager.PrepareForSleep (false,)\n")
	}()

	err := Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "login1 sleep monitor exited") {
		t.Fatalf("Run() error = %v, want monitor exit", err)
	}
	if got := strings.Join(*controls, ","); got != "pause,play" {
		t.Fatalf("controls = %q, want pause,play", got)
	}
}

func TestDoesNotResumeWhenSpotifyWasNotPlaying(t *testing.T) {
	w, _, controls := overrideSeams(t, "Paused", 5*time.Millisecond)
	go func() {
		defer w.Close()
		_, _ = io.WriteString(w, "/org/freedesktop/login1: org.freedesktop.login1.Manager.PrepareForSleep (true,)\n")
		_, _ = io.WriteString(w, "/org/freedesktop/login1: org.freedesktop.login1.Manager.PrepareForSleep (false,)\n")
	}()

	_ = Run(context.Background())
	if len(*controls) != 0 {
		t.Fatalf("expected no playerctl calls when paused, got %v", *controls)
	}
}

func TestContextCancelDuringResumeDelayExitsCleanly(t *testing.T) {
	w, _, controls := overrideSeams(t, "Playing", 10*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx)
	}()

	_, _ = io.WriteString(w, "/org/freedesktop/login1: org.freedesktop.login1.Manager.PrepareForSleep (true,)\n")
	_, _ = io.WriteString(w, "/org/freedesktop/login1: org.freedesktop.login1.Manager.PrepareForSleep (false,)\n")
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
		t.Fatal("Run() hung during resumeDelay after cancel")
	}
	if got := strings.Join(*controls, ","); got != "pause" {
		t.Fatalf("controls = %q, want only pause (play canceled)", got)
	}
}

func TestMonitorEOFReturnsError(t *testing.T) {
	w, _, _ := overrideSeams(t, "Paused", 5*time.Millisecond)
	_ = w.Close()
	if err := Run(context.Background()); err == nil || !strings.Contains(err.Error(), "login1 sleep monitor exited") {
		t.Fatalf("Run() error = %v, want login1 sleep monitor exited", err)
	}
}
