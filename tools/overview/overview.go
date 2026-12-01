// Package overview bridges the active Umbriel overview event stream to
// Noctalia V5 bar IPC. It is a behavior-compatible port of the former
// Python overview.py; the unit tests here mirror that suite's cases.
package overview

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Noctalia's IPC socket takes one "<cwd>\x1e<command>" message per
// connection and answers with a short ack. The server dispatches on EOF,
// so the write half must be shut down right after sending; without that
// it waits ~100 ms for more input. Sending directly costs ~0.2 ms, while
// spawning the 38 MB client binary per command costs ~36 ms, which is
// what made the bar lag behind the overview transition.
const commandSeparator = "\x1e"

// Seams mirroring the Python suite's @patch targets.
var (
	lookupEnv = os.LookupEnv
	// availableSockets is overridden to control socket discovery.
	availableSockets = noctaliaSockets
	// sendSocket is overridden to fake the socket transport.
	sendSocket = SendViaSocket
	// runCLI is overridden to fake the CLI fallback; the real one
	// propagates failures for systemd to restart the unit.
	runCLI = func(noctalia, command string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, noctalia, "msg", command).Run()
	}
	// applyVisibility is overridden by the watch tests.
	applyVisibility = ApplyVisibility
)

// ipcConnection abstracts one Noctalia IPC connection for tests.
type ipcConnection interface {
	connect(path string) error
	send(payload []byte) error
	closeWrite() error
	recv(size int) error
}

// dialNoctalia is overridden to fake the connection factory.
var dialNoctalia = func(path string) (ipcConnection, error) {
	return &unixConnection{}, nil
}

type unixConnection struct {
	conn *net.UnixConn
}

func (u *unixConnection) connect(path string) error {
	conn, err := net.DialTimeout("unix", path, 2*time.Second)
	if err != nil {
		return err
	}
	// Python's settimeout(2.0) covers the whole exchange: a hung server
	// falls back to the CLI instead of blocking the unit.
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	u.conn = conn.(*net.UnixConn)
	return nil
}

func (u *unixConnection) send(payload []byte) error {
	_, err := u.conn.Write(payload)
	return err
}

func (u *unixConnection) closeWrite() error {
	return u.conn.CloseWrite()
}

func (u *unixConnection) recv(size int) error {
	buf := make([]byte, size)
	_, err := u.conn.Read(buf)
	return err
}

// NoctaliaSockets locates the bar sockets; the per-display dmenu socket
// never matches.
func NoctaliaSockets() []string {
	runtime, ok := lookupEnv("XDG_RUNTIME_DIR")
	if !ok || runtime == "" {
		return nil
	}
	paths, _ := filepath.Glob(filepath.Join(runtime, "noctalia-wayland-*.sock"))
	sort.Strings(paths)
	return paths
}

func noctaliaSockets() []string { return NoctaliaSockets() }

// SendViaSocket frames one command for the Noctalia IPC socket.
func SendViaSocket(path, command string) error {
	connection, err := dialNoctalia(path)
	if err != nil {
		return err
	}
	if err := connection.connect(path); err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	payload := append([]byte(cwd), commandSeparator...)
	payload = append(payload, command...)
	if err := connection.send(payload); err != nil {
		return err
	}
	if err := connection.closeWrite(); err != nil {
		return err
	}
	return connection.recv(4096)
}

// Send dispatches one command over the socket, falling back to the CLI.
// Only the CLI failure propagates: a dead socket just moves on.
func Send(noctalia, command string) error {
	for _, path := range availableSockets() {
		if err := sendSocket(path, command); err == nil {
			return nil
		}
		// Socket vanished (Noctalia restarted); try the next one, then CLI.
	}
	return runCLI(noctalia, command)
}

// ApplyVisibility hides panels too when leaving overview, so no popup
// remains orphaned. The bar hides first: it is the part the user watches
// disappear.
func ApplyVisibility(noctalia string, isOpen bool) error {
	commands := []string{"bar-show"}
	if !isOpen {
		commands = []string{"bar-hide", "panel-close"}
	}
	for _, command := range commands {
		if err := Send(noctalia, command); err != nil {
			return err
		}
	}
	return nil
}

// SelectBackend fails closed unless the active compositor identifies
// itself, so a stale socket from another session is never used.
func SelectBackend(environment map[string]string) (string, error) {
	desktop := strings.ToLower(environment["XDG_CURRENT_DESKTOP"])
	found := false
	for _, entry := range strings.Split(desktop, ":") {
		if entry == "umbriel" {
			found = true
		}
	}
	if !found {
		return "", errors.New("no supported active compositor; refusing a stale socket")
	}
	path, ok := environment["UMBRIEL_SOCKET"]
	if !ok || path == "" {
		return "", errors.New("active Umbriel session has no UMBRIEL_SOCKET")
	}
	return path, nil
}

// dialUmbriel is overridden by the watch tests.
var dialUmbriel = func(path string) (net.Conn, error) {
	return net.Dial("unix", path)
}

// Watch subscribes to the Umbriel overview stream and mirrors its state.
// It fails closed until the initial snapshot arrives and returns an error
// when the stream ends, so systemd reconnects.
func Watch(noctalia, socketPath string) error {
	if err := applyVisibility(noctalia, false); err != nil {
		return err
	}
	connection, err := dialUmbriel(socketPath)
	if err != nil {
		return err
	}
	defer connection.Close()
	if _, err := connection.Write([]byte(`{"cmd":"subscribe","events":["overview"]}` + "\n")); err != nil {
		return err
	}
	// Umbriel subscriptions stay bidirectional: no write shutdown here.
	events := bufio.NewScanner(connection)
	var lastState *bool
	for events.Scan() {
		var event map[string]any
		if err := json.Unmarshal(events.Bytes(), &event); err != nil {
			return err
		}
		if errValue, ok := event["err"]; ok {
			return fmt.Errorf("Umbriel rejected overview subscription: %v", errValue)
		}
		if event["event"] != "overview" {
			continue
		}
		data, _ := event["data"].(map[string]any)
		isOpen, ok := data["open"].(bool)
		if !ok {
			return errors.New("invalid overview state")
		}
		if lastState == nil || *lastState != isOpen {
			if err := applyVisibility(noctalia, isOpen); err != nil {
				return err
			}
			state := isOpen
			lastState = &state
		}
	}
	return errors.New("Umbriel event stream closed; reconnect via systemd")
}

// Run selects the backend from the environment and watches it; it is the
// binary entrypoint.
func Run(argv []string) error {
	if len(argv) < 1 {
		return errors.New("usage: overview-bridge <noctalia-binary>")
	}
	environment := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		environment[key] = value
	}
	socketPath, err := SelectBackend(environment)
	if err != nil {
		return err
	}
	return Watch(argv[0], socketPath)
}
