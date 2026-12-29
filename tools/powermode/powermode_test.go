package powermode

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func overrideEnv(t *testing.T, vars map[string]string) {
	t.Helper()
	old := lookupEnv
	lookupEnv = func(key string) (string, bool) {
		v, ok := vars[key]
		return v, ok
	}
	t.Cleanup(func() { lookupEnv = old })
}

func overrideRetryDelay(t *testing.T, d time.Duration) {
	t.Helper()
	old := initialRetryDelay
	initialRetryDelay = d
	t.Cleanup(func() { initialRetryDelay = old })
}

type callLog struct {
	mu    sync.Mutex
	calls []string
}

func (l *callLog) add(entry string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, entry)
}

func (l *callLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, len(l.calls))
	copy(out, l.calls)
	return out
}

func overrideCommands(t *testing.T, initialProfile string) (*callLog, func(string)) {
	t.Helper()
	log := &callLog{}
	var mu sync.Mutex
	profile := initialProfile

	oldGet := getProfile
	oldSet := setVRR
	oldUnset := unsetVRR
	oldLegacy := unsetLegacyMode

	getProfile = func(context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		return profile, nil
	}
	setVRR = func(context.Context) error {
		log.add("set-vrr")
		return nil
	}
	unsetVRR = func(context.Context) error {
		log.add("unset-vrr")
		return nil
	}
	unsetLegacyMode = func(context.Context) error {
		log.add("unset-legacy")
		return nil
	}
	t.Cleanup(func() {
		getProfile = oldGet
		setVRR = oldSet
		unsetVRR = oldUnset
		unsetLegacyMode = oldLegacy
	})

	setProfile := func(p string) {
		mu.Lock()
		profile = p
		mu.Unlock()
	}
	return log, setProfile
}

func overridePPD(t *testing.T) (io.WriteCloser, func()) {
	t.Helper()
	r, w := io.Pipe()
	done := make(chan struct{})
	old := startPPDMonitor
	startPPDMonitor = func(ctx context.Context) (io.ReadCloser, func() error, error) {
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
		startPPDMonitor = old
	})
	return w, func() { _ = w.Close() }
}

func listenOnTestSocket(t *testing.T, name string) net.Listener {
	t.Helper()
	dir := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Errorf("restore working directory: %v", err)
		}
	})
	ln, err := net.Listen("unix", name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func TestParseBusctlProfile(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"s \"balanced\"\n", "balanced", true},
		{"s \"power-saver\"", "power-saver", true},
		{"s \"\"\n", "", false},
		{"b true\n", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := ParseBusctlProfile(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseBusctlProfile(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestResolveUmbrielSocket(t *testing.T) {
	got, err := ResolveUmbrielSocket(func(k string) (string, bool) {
		if k == "UMBRIEL_SOCKET" {
			return "/custom/umbriel.sock", true
		}
		return "", false
	})
	if err != nil || got != "/custom/umbriel.sock" {
		t.Fatalf("ResolveUmbrielSocket(UMBRIEL_SOCKET) = (%q, %v)", got, err)
	}

	got, err = ResolveUmbrielSocket(func(k string) (string, bool) {
		switch k {
		case "XDG_RUNTIME_DIR":
			return "/run/user/1000", true
		case "WAYLAND_DISPLAY":
			return "wayland-0", true
		}
		return "", false
	})
	want := filepath.Join("/run/user/1000", "umbriel-wayland-0.sock")
	if err != nil || got != want {
		t.Fatalf("ResolveUmbrielSocket(fallback) = (%q, %v), want %q", got, err, want)
	}

	if _, err := ResolveUmbrielSocket(func(string) (string, bool) { return "", false }); err == nil {
		t.Fatal("expected error when no socket env vars are set")
	}
}

func TestDefersVRRChangeWhileOverviewIsOpen(t *testing.T) {
	log, setProfile := overrideCommands(t, "balanced")
	ctx := context.Background()
	s := NewState()

	if err := s.SyncProfile(ctx); err != nil {
		t.Fatal(err)
	}
	if calls := log.snapshot(); len(calls) != 0 {
		t.Fatalf("expected no calls before initial overview snapshot, got %v", calls)
	}

	s.OnOverview(ctx, false)
	if got := strings.Join(log.snapshot(), ","); got != "unset-legacy,unset-vrr" {
		t.Fatalf("after initial close got %q, want unset-legacy,unset-vrr", got)
	}

	s.OnOverview(ctx, true)
	setProfile("power-saver")
	if err := s.SyncProfile(ctx); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(log.snapshot(), ","); got != "unset-legacy,unset-vrr" {
		t.Fatalf("VRR applied while overview open: %q", got)
	}

	s.OnOverview(ctx, false)
	if got := strings.Join(log.snapshot(), ","); got != "unset-legacy,unset-vrr,set-vrr" {
		t.Fatalf("expected deferred set-vrr on overview close, got %q", got)
	}
}

func TestCoalescesTogglesBackToAppliedStateWhileOpen(t *testing.T) {
	log, setProfile := overrideCommands(t, "balanced")
	ctx := context.Background()
	s := NewState()

	_ = s.SyncProfile(ctx)
	s.OnOverview(ctx, false)
	s.OnOverview(ctx, true)

	setProfile("power-saver")
	_ = s.SyncProfile(ctx)
	setProfile("balanced")
	_ = s.SyncProfile(ctx)

	s.OnOverview(ctx, false)
	if got := strings.Join(log.snapshot(), ","); got != "unset-legacy,unset-vrr" {
		t.Fatalf("expected no extra VRR command after coalesced toggle, got %q", got)
	}
}

func TestStartupWhileOverviewOpenWaitsForClose(t *testing.T) {
	log, _ := overrideCommands(t, "power-saver")
	ctx := context.Background()
	s := NewState()

	if err := s.SyncProfile(ctx); err != nil {
		t.Fatal(err)
	}
	s.OnOverview(ctx, true)
	if calls := log.snapshot(); len(calls) != 0 {
		t.Fatalf("expected no umbriel calls while overview open at startup, got %v", calls)
	}

	s.OnOverview(ctx, false)
	if got := strings.Join(log.snapshot(), ","); got != "unset-legacy,set-vrr" {
		t.Fatalf("expected unset-legacy,set-vrr on close, got %q", got)
	}
}

func TestWatchOverRealUnixSocketAndContextCancel(t *testing.T) {
	const sockName = "umbriel.sock"
	ln := listenOnTestSocket(t, sockName)
	overrideEnv(t, map[string]string{"UMBRIEL_SOCKET": sockName})
	overrideRetryDelay(t, 10*time.Millisecond)
	log, setProfile := overrideCommands(t, "balanced")
	ppdWriter, _ := overridePPD(t)

	subscribe := make(chan string, 1)
	serverConn := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		buf := make([]byte, 4096)
		n, _ := conn.Read(buf)
		subscribe <- string(buf[:n])
		serverConn <- conn
	}()

	processed := make(chan event, 16)
	oldOnEvent := onEvent
	onEvent = func(ev event) { processed <- ev }
	t.Cleanup(func() { onEvent = oldOnEvent })

	waitEvent := func(want event) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case got := <-processed:
				if got == want {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for event %+v", want)
			}
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx)
	}()

	if got := <-subscribe; got != `{"cmd":"subscribe","events":["overview"]}`+"\n" {
		t.Fatalf("subscribe payload = %q", got)
	}
	conn := <-serverConn
	defer conn.Close()

	// Send initial closed overview snapshot, then open, toggle profile, and close.
	_, _ = conn.Write([]byte(`{"event":"overview","data":{"mode":"workspaces","open":false}}` + "\n"))
	waitEvent(event{kind: eventOverview, open: false})
	waitForCalls(t, log, 2)

	_, _ = conn.Write([]byte(`{"event":"overview","data":{"mode":"workspaces","open":true}}` + "\n"))
	waitEvent(event{kind: eventOverview, open: true})

	setProfile("power-saver")
	_, _ = io.WriteString(ppdWriter, "/net/hadess/PowerProfiles: PropertiesChanged ({'ActiveProfile': <'power-saver'>})\n")
	waitEvent(event{kind: eventPPD})
	if got := strings.Join(log.snapshot(), ","); got != "unset-legacy,unset-vrr" {
		t.Fatalf("VRR changed while overview was open: %q", got)
	}

	_, _ = conn.Write([]byte(`{"event":"overview","data":{"mode":"workspaces","open":false}}` + "\n"))
	waitEvent(event{kind: eventOverview, open: false})
	waitForCalls(t, log, 3)
	if got := strings.Join(log.snapshot(), ","); got != "unset-legacy,unset-vrr,set-vrr" {
		t.Fatalf("expected deferred set-vrr after close, got %q", got)
	}

	// Cancel context while both streams are blocked and verify prompt clean exit.
	start := time.Now()
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run returned error after cancel: %v", err)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("Run took %v to exit after cancel, want < 1s", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run hung after context cancellation")
	}
}

func TestStreamCloseReturnsErrorForSystemdRestart(t *testing.T) {
	t.Run("overview socket closes", func(t *testing.T) {
		const sockName = "umbriel.sock"
		ln := listenOnTestSocket(t, sockName)
		overrideEnv(t, map[string]string{"UMBRIEL_SOCKET": sockName})
		overrideRetryDelay(t, 10*time.Millisecond)
		overrideCommands(t, "balanced")
		overridePPD(t)

		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			buf := make([]byte, 4096)
			_, _ = conn.Read(buf)
			_ = conn.Close()
		}()

		err := Run(context.Background())
		if err == nil || !strings.Contains(err.Error(), "overview stream closed") {
			t.Fatalf("Run() error = %v, want overview stream closed", err)
		}
	})

	t.Run("ppd monitor exits", func(t *testing.T) {
		const sockName = "umbriel.sock"
		ln := listenOnTestSocket(t, sockName)
		overrideEnv(t, map[string]string{"UMBRIEL_SOCKET": sockName})
		overrideRetryDelay(t, 10*time.Millisecond)
		overrideCommands(t, "balanced")
		_, closePPD := overridePPD(t)

		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			buf := make([]byte, 4096)
			_, _ = conn.Read(buf)
			// Hold socket open until Run cancels it.
			_, _ = io.Copy(io.Discard, conn)
		}()

		closePPD()
		err := Run(context.Background())
		if err == nil || !strings.Contains(err.Error(), "ppd monitor exited") {
			t.Fatalf("Run() error = %v, want ppd monitor exited", err)
		}
	})
}

func waitForCalls(t *testing.T, log *callLog, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(log.snapshot()) >= want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d calls, got %v", want, log.snapshot())
}
