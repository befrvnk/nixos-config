package audioinhibit

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeInhibitor struct {
	mu     sync.Mutex
	active bool
	events []string
}

func (f *fakeInhibitor) Acquire(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.active {
		f.active = true
		f.events = append(f.events, "start")
	}
	return nil
}

func (f *fakeInhibitor) Release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.active {
		f.active = false
		f.events = append(f.events, "stop")
	}
}

func (f *fakeInhibitor) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.events))
	copy(out, f.events)
	return out
}

func overrideSeams(t *testing.T, initialStatus string) (*fakeInhibitor, io.WriteCloser, func(string), *int) {
	t.Helper()
	fake := &fakeInhibitor{}
	r, w := io.Pipe()
	var mu sync.Mutex
	status := initialStatus
	wpctlCalls := 0
	done := make(chan struct{})

	oldNew := newInhibitor
	oldWPCTL := wpctlStatus
	oldPWMon := startPWMon

	newInhibitor = func() Inhibitor { return fake }
	wpctlStatus = func(context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		wpctlCalls++
		return status, nil
	}
	startPWMon = func(ctx context.Context) (io.ReadCloser, func() error, error) {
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
		newInhibitor = oldNew
		wpctlStatus = oldWPCTL
		startPWMon = oldPWMon
	})

	setStatus := func(s string) {
		mu.Lock()
		status = s
		mu.Unlock()
	}
	return fake, w, setStatus, &wpctlCalls
}

func TestIsAudioPlaying(t *testing.T) {
	cases := []struct {
		status string
		want   bool
	}{
		{"Streams:\n 88. Firefox [active]\n", true},
		{"Streams:\n 88. Firefox [active]\n 89. Spotify [paused]\n", false},
		{"Streams:\n 88. Firefox [paused]\n", false},
		{"Streams:\n", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := IsAudioPlaying(tc.status); got != tc.want {
			t.Errorf("IsAudioPlaying(%q) = %v, want %v", tc.status, got, tc.want)
		}
	}
}

func TestAcquiresReleasesAndIgnoresClientEvents(t *testing.T) {
	fake, pw, setStatus, wpctlCalls := overrideSeams(t, "Streams:\n")
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(context.Background())
	}()

	writeLines := func(lines ...string) {
		for _, line := range lines {
			if _, err := io.WriteString(pw, line+"\n"); err != nil {
				t.Fatalf("write pw-mon line: %v", err)
			}
		}
	}
	waitEvents := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if got := strings.Join(fake.snapshot(), ","); got == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("inhibit events = %v, want %q", fake.snapshot(), want)
	}

	// 1. Active link added -> acquire inhibitor.
	setStatus("Streams:\n 88. Firefox [active]\n")
	writeLines(
		"added:",
		"\tid: 88",
		"\tpermissions: rwxm-",
		"\ttype: PipeWire:Interface:Link (version 3)",
		"",
	)
	waitEvents("start")

	// 2. Transient Client add/remove (like wpctl itself) -> must NOT call wpctl.
	writeLines(
		"added:",
		"\tid: 200",
		"\tpermissions: rwxm-",
		"\ttype: PipeWire:Interface:Client (version 3)",
		"",
		"removed:",
		"\tid: 200",
		"",
	)
	time.Sleep(40 * time.Millisecond)

	// 3. Link pauses -> release inhibitor.
	setStatus("Streams:\n 88. Firefox [paused]\n")
	writeLines(
		"changed:",
		"\tid: 88",
		"\ttype: PipeWire:Interface:Link (version 3)",
		"",
	)
	waitEvents("start,stop")

	// 4. Link resumes -> re-acquire inhibitor.
	setStatus("Streams:\n 88. Firefox [active]\n")
	writeLines(
		"changed:",
		"\tid: 88",
		"\ttype: PipeWire:Interface:Link (version 3)",
		"",
	)
	waitEvents("start,stop,start")

	// 5. Tracked link removed -> release inhibitor.
	setStatus("Streams:\n")
	writeLines(
		"removed:",
		"\tid: 88",
		"",
	)
	waitEvents("start,stop,start,stop")

	_ = pw.Close()
	if err := <-errCh; err == nil {
		t.Fatal("expected error when pw-mon closes unexpectedly")
	}

	if got := strings.Join(fake.snapshot(), ","); got != "start,stop,start,stop" {
		t.Errorf("inhibit events = %q, want start,stop,start,stop", got)
	}
	if *wpctlCalls != 5 {
		t.Errorf("wpctl calls = %d, want 5 (1 startup + 4 node/link transitions)", *wpctlCalls)
	}
}

func TestReleasesInhibitorOnPWMonEOF(t *testing.T) {
	fake, pw, setStatus, _ := overrideSeams(t, "Streams:\n")
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(context.Background())
	}()

	setStatus("Streams:\n 99. mpv [active]\n")
	_, _ = io.WriteString(pw, "added:\n\tid: 99\n\ttype: PipeWire:Interface:Node (version 3)\n\n")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(fake.snapshot()) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = pw.Close()

	err := <-errCh
	if err == nil || !strings.Contains(err.Error(), "pw-mon stream closed") {
		t.Fatalf("Run() error = %v, want pw-mon stream closed", err)
	}
	if got := strings.Join(fake.snapshot(), ","); got != "start,stop" {
		t.Errorf("inhibit events = %q, want start,stop", got)
	}
}

func TestContextCancelReleasesInhibitorAndExitsCleanly(t *testing.T) {
	fake, _, _, _ := overrideSeams(t, "Streams:\n 42. mpv [active]\n")
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Join(fake.snapshot(), ",") == "start" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := strings.Join(fake.snapshot(), ","); got != "start" {
		t.Fatalf("inhibitor not acquired on startup, events = %q", got)
	}

	start := time.Now()
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run() error after cancel = %v, want nil", err)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("Run() took %v to exit after cancel, want < 1s", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run() hung after context cancellation")
	}

	if got := strings.Join(fake.snapshot(), ","); got != "start,stop" {
		t.Errorf("inhibit events = %q, want start,stop", got)
	}
}
