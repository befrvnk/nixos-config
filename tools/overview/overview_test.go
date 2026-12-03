package overview

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Each test overrides exactly the seams the corresponding Python test
// patched, restoring them afterwards.

type recordedCLI struct {
	calls []string
	err   error
}

func (r *recordedCLI) cli(noctalia, command string) error {
	r.calls = append(r.calls, noctalia+" msg "+command)
	return r.err
}

func overrideCLI(t *testing.T) *recordedCLI {
	t.Helper()
	recorder := &recordedCLI{}
	old := runCLI
	runCLI = recorder.cli
	t.Cleanup(func() { runCLI = old })
	return recorder
}

func overrideSockets(t *testing.T, paths ...string) {
	t.Helper()
	old := availableSockets
	availableSockets = func() []string { return paths }
	t.Cleanup(func() { availableSockets = old })
}

func TestOpenShowsBarViaCliFallback(t *testing.T) {
	overrideSockets(t)
	cli := overrideCLI(t)
	if err := ApplyVisibility("/bin/noctalia", true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cli.calls) != 1 || cli.calls[0] != "/bin/noctalia msg bar-show" {
		t.Errorf("CLI calls = %v, want one bar-show", cli.calls)
	}
}

func TestCloseHidesBarBeforePanel(t *testing.T) {
	overrideSockets(t)
	cli := overrideCLI(t)
	if err := ApplyVisibility("/bin/noctalia", false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"/bin/noctalia msg bar-hide", "/bin/noctalia msg panel-close"}
	if strings.Join(cli.calls, "|") != strings.Join(want, "|") {
		t.Errorf("CLI calls = %v, want %v", cli.calls, want)
	}
}

func TestBarCommandsPreferTheSocket(t *testing.T) {
	overrideSockets(t, "/run/user/1000/noctalia-wayland-0.sock")
	cli := overrideCLI(t)
	old := sendSocket
	var sent []string
	sendSocket = func(_, command string) error {
		sent = append(sent, command)
		return nil
	}
	t.Cleanup(func() { sendSocket = old })

	if err := ApplyVisibility("/bin/noctalia", false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Join(sent, "|") != "bar-hide|panel-close" {
		t.Errorf("socket commands = %v", sent)
	}
	if len(cli.calls) != 0 {
		t.Errorf("CLI used despite live socket: %v", cli.calls)
	}
}

func TestSocketFailureFallsBackToCli(t *testing.T) {
	overrideSockets(t, "/run/user/1000/noctalia-wayland-0.sock")
	cli := overrideCLI(t)
	old := sendSocket
	sendSocket = func(_, _ string) error { return errors.New("socket gone") }
	t.Cleanup(func() { sendSocket = old })

	if err := ApplyVisibility("/bin/noctalia", true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cli.calls) != 1 || cli.calls[0] != "/bin/noctalia msg bar-show" {
		t.Errorf("CLI fallback calls = %v", cli.calls)
	}
}

type fakeIPC struct {
	record *ipcRecord
}

type ipcRecord struct {
	connects []string
	payloads [][]byte
	writes   int
	recvs    []int
}

func (f fakeIPC) connect(path string) error {
	f.record.connects = append(f.record.connects, path)
	return nil
}

func (f fakeIPC) send(payload []byte) error {
	f.record.payloads = append(f.record.payloads, payload)
	return nil
}

func (f fakeIPC) closeWrite() error {
	f.record.writes++
	return nil
}

func (f fakeIPC) recv(size int) error {
	f.record.recvs = append(f.record.recvs, size)
	return nil
}

func TestSocketPayloadFramesCwdAndShutdowns(t *testing.T) {
	old := dialNoctalia
	record := &ipcRecord{}
	dialNoctalia = func(string) (ipcConnection, error) { return fakeIPC{record}, nil }
	t.Cleanup(func() { dialNoctalia = old })

	if err := SendViaSocket("/run/user/1000/noctalia-wayland-0.sock", "bar-hide"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cwd, _ := os.Getwd()
	if len(record.connects) != 1 || record.connects[0] != "/run/user/1000/noctalia-wayland-0.sock" {
		t.Errorf("connects = %v", record.connects)
	}
	want := append([]byte(cwd), commandSeparator...)
	want = append(want, "bar-hide"...)
	if len(record.payloads) != 1 || string(record.payloads[0]) != string(want) {
		t.Errorf("payload = %q, want %q", record.payloads, want)
	}
	if record.writes != 1 {
		t.Errorf("shutdown calls = %d, want 1", record.writes)
	}
	if len(record.recvs) != 1 || record.recvs[0] != 4096 {
		t.Errorf("recv sizes = %v, want one 4096", record.recvs)
	}
}

func TestSocketDiscoveryTargetsBarSocketsOnly(t *testing.T) {
	runtime := t.TempDir()
	for _, name := range []string{
		"noctalia-wayland-1.sock",
		"noctalia-wayland-0.sock",
		"noctalia-dmenu-wayland-0.sock",
		"other.txt",
	} {
		if err := os.WriteFile(filepath.Join(runtime, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := lookupEnv
	lookupEnv = func(key string) (string, bool) {
		if key == "XDG_RUNTIME_DIR" {
			return runtime, true
		}
		return "", false
	}
	t.Cleanup(func() { lookupEnv = old })

	got := NoctaliaSockets()
	want := []string{
		filepath.Join(runtime, "noctalia-wayland-0.sock"),
		filepath.Join(runtime, "noctalia-wayland-1.sock"),
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("sockets = %v, want %v (sorted, dmenu excluded)", got, want)
	}
}

func TestSocketDiscoveryWithoutRuntimeDirIsEmpty(t *testing.T) {
	old := lookupEnv
	lookupEnv = func(string) (string, bool) { return "", false }
	t.Cleanup(func() { lookupEnv = old })
	if got := NoctaliaSockets(); len(got) != 0 {
		t.Errorf("sockets = %v, want none", got)
	}
}

func TestBackendSelectionUsesTheActiveDesktopSocket(t *testing.T) {
	path, err := SelectBackend(map[string]string{
		"UMBRIEL_SOCKET":     "/active",
		"XDG_CURRENT_DESKTOP": "Umbriel",
	})
	if err != nil || path != "/active" {
		t.Errorf("SelectBackend = %q, %v", path, err)
	}
}

func TestMissingActiveOrUnknownDesktopNeverFallsBackToStaleSocket(t *testing.T) {
	cases := []map[string]string{
		{"XDG_CURRENT_DESKTOP": "umbriel", "UMBRIEL_SOCKET": ""},
		{"UMBRIEL_SOCKET": "/stale"},
		{"XDG_CURRENT_DESKTOP": "unknown", "UMBRIEL_SOCKET": "/stale"},
	}
	for _, environment := range cases {
		if _, err := SelectBackend(environment); err == nil {
			t.Errorf("SelectBackend(%v) succeeded, want refusal", environment)
		}
	}
}

// fakeUmbrielConn feeds a scripted event stream to Watch through the
// real net.Conn path.
type fakeUmbrielConn struct {
	lines  string
	reads  int
	writes []string
}

func (f *fakeUmbrielConn) Read(p []byte) (int, error) {
	rest := f.lines
	if rest == "" {
		return 0, io.EOF
	}
	line := rest
	if i := strings.Index(line, "\n"); i >= 0 {
		line = line[:i+1]
	}
	f.lines = rest[len(line):]
	f.reads++
	return copy(p, line), nil
}

func (f *fakeUmbrielConn) Write(p []byte) (int, error) {
	f.writes = append(f.writes, string(p))
	return len(p), nil
}

func (f *fakeUmbrielConn) Close() error                       { return nil }
func (f *fakeUmbrielConn) LocalAddr() net.Addr                { return nil }
func (f *fakeUmbrielConn) RemoteAddr() net.Addr               { return nil }
func (f *fakeUmbrielConn) SetDeadline(time.Time) error         { return nil }
func (f *fakeUmbrielConn) SetReadDeadline(time.Time) error     { return nil }
func (f *fakeUmbrielConn) SetWriteDeadline(time.Time) error    { return nil }

func overrideUmbriel(t *testing.T, script string) *fakeUmbrielConn {
	t.Helper()
	fake := &fakeUmbrielConn{lines: script}
	old := dialUmbriel
	dialUmbriel = func(string) (net.Conn, error) { return fake, nil }
	t.Cleanup(func() { dialUmbriel = old })
	return fake
}

func overrideApply(t *testing.T) *[]string {
	t.Helper()
	var calls []string
	old := applyVisibility
	applyVisibility = func(noctalia string, isOpen bool) error {
		calls = append(calls, noctalia+" "+map[bool]string{true: "true", false: "false"}[isOpen])
		return nil
	}
	t.Cleanup(func() { applyVisibility = old })
	return &calls
}

func TestSubscriptionInitialStateDuplicatesAndClose(t *testing.T) {
	script := `{"ok":true}
{"event":"overview","data":{"open":false}}
{"event":"overview","data":{"open":true}}
{"event":"overview","data":{"open":true}}
{"event":"windows","data":{}}
{"event":"overview","data":{"open":false}}
`
	fake := overrideUmbriel(t, script)
	calls := overrideApply(t)

	err := Watch("/bin/noctalia", "/private/umbriel")
	if err == nil {
		t.Fatal("Watch returned nil, want stream-closed error")
	}
	if len(fake.writes) != 1 || fake.writes[0] != `{"cmd":"subscribe","events":["overview"]}`+"\n" {
		t.Errorf("subscribe writes = %v", fake.writes)
	}
	want := []string{
		"/bin/noctalia false", // fail closed before the snapshot
		"/bin/noctalia false",
		"/bin/noctalia true",
		"/bin/noctalia false", // duplicate true skipped, windows skipped
	}
	if strings.Join(*calls, "|") != strings.Join(want, "|") {
		t.Errorf("visibility calls = %v, want %v", *calls, want)
	}
}

func TestRejectionNeverShowsBar(t *testing.T) {
	overrideUmbriel(t, `{"err":"rejected"}
`)
	calls := overrideApply(t)

	err := Watch("/bin/noctalia", "/private/umbriel")
	if err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Errorf("Watch error = %v, want rejection", err)
	}
	if len(*calls) != 1 || (*calls)[0] != "/bin/noctalia false" {
		t.Errorf("visibility calls = %v, want only the closed start", *calls)
	}
}

func TestNonBooleanOverviewStateIsNotTruthyVisibility(t *testing.T) {
	overrideUmbriel(t, `{"event":"overview","data":{"open":"false"}}
`)
	calls := overrideApply(t)

	err := Watch("/bin/noctalia", "/private/umbriel")
	if err == nil {
		t.Fatal("string state accepted, want error")
	}
	if len(*calls) != 1 || (*calls)[0] != "/bin/noctalia false" {
		t.Errorf("visibility calls = %v, want only the closed start", *calls)
	}
}

func TestIpcFailurePropagatesForSystemdRestart(t *testing.T) {
	overrideSockets(t)
	old := runCLI
	runCLI = func(string, string) error { return errors.New("cli timeout") }
	t.Cleanup(func() { runCLI = old })

	if err := ApplyVisibility("/bin/noctalia", true); err == nil {
		t.Error("CLI failure swallowed; systemd would never restart")
	}
}

// Real-socket coverage the Python mocks could not express.

func listenOnTestSocket(t *testing.T, path string) net.Listener {
	t.Helper()
	// Use a relative address so a long TMPDIR does not exceed the Unix socket
	// path limit. Tests using this helper must not run in parallel.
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

	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener
}

func TestSendViaSocketOnARealSocket(t *testing.T) {
	const path = "noctalia-wayland-0.sock"
	listener := listenOnTestSocket(t, path)

	payloads := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var got []byte
		buf := make([]byte, 4096)
		for {
			n, err := conn.Read(buf)
			got = append(got, buf[:n]...)
			if err != nil {
				break
			}
		}
		payloads <- string(got)
		conn.Write([]byte("ack"))
	}()

	if err := SendViaSocket(path, "bar-show"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cwd, _ := os.Getwd()
	want := cwd + commandSeparator + "bar-show"
	if got := <-payloads; got != want {
		t.Errorf("server payload = %q, want %q", got, want)
	}
}

func TestWatchOnARealSocket(t *testing.T) {
	const path = "umbriel.sock"
	listener := listenOnTestSocket(t, path)

	subscribe := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 4096)
		n, _ := conn.Read(buf)
		subscribe <- string(buf[:n])
		conn.Write([]byte(`{"event":"overview","data":{"open":true}}` + "\n"))
		conn.Write([]byte(`{"event":"overview","data":{"open":false}}` + "\n"))
		conn.Close()
	}()

	calls := overrideApply(t)
	err := Watch("/bin/noctalia", path)
	if err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("Watch error = %v, want stream-closed (server closed after the snapshot)", err)
	}
	if got := <-subscribe; got != `{"cmd":"subscribe","events":["overview"]}`+"\n" {
		t.Errorf("subscribe line = %q", got)
	}
	want := []string{
		"/bin/noctalia false", // fail closed before the snapshot
		"/bin/noctalia true",
		"/bin/noctalia false", // stream closed: caller reconnects
	}
	if strings.Join(*calls, "|") != strings.Join(want, "|") {
		t.Errorf("visibility calls = %v, want %v", *calls, want)
	}
}
