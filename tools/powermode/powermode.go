// Package powermode syncs Umbriel's internal panel VRR setting with the active
// Power Profiles Daemon profile while deferring runtime config reloads until
// the overview is closed so Noctalia's bar/tray stays open.
package powermode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultOutput = "eDP-1"
	// Umbriel's `config set` expects a TOML string literal including quotes.
	powersaveVRR    = `"disabled"`
	commandTimeout  = 5 * time.Second
	maxScanLineSize = 1024 * 1024
)

type eventKind int

const (
	eventOverview eventKind = iota
	eventPPD
)

type event struct {
	kind eventKind
	open bool
}

// Package-level seams overridden in unit tests.
var (
	lookupEnv         = os.LookupEnv
	initialRetryDelay = 1 * time.Second
	onEvent           = func(event) {}

	dialUmbriel = func(path string) (net.Conn, error) {
		return net.Dial("unix", path)
	}

	startPPDMonitor = func(ctx context.Context) (io.ReadCloser, func() error, error) {
		cmd := exec.CommandContext(
			ctx,
			"stdbuf", "-oL",
			"gdbus", "monitor", "--system",
			"--dest", "net.hadess.PowerProfiles",
			"--object-path", "/net/hadess/PowerProfiles",
		)
		cmd.Cancel = func() error {
			if cmd.Process == nil {
				return os.ErrProcessDone
			}
			return cmd.Process.Signal(syscall.SIGTERM)
		}
		cmd.WaitDelay = 2 * time.Second
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return nil, nil, err
		}
		if err := cmd.Start(); err != nil {
			_ = stdout.Close()
			return nil, nil, err
		}
		return stdout, cmd.Wait, nil
	}

	getProfile = func(ctx context.Context) (string, error) {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		out, err := exec.CommandContext(
			cmdCtx,
			"busctl", "--system", "get-property",
			"net.hadess.PowerProfiles",
			"/net/hadess/PowerProfiles",
			"net.hadess.PowerProfiles",
			"ActiveProfile",
		).Output()
		if err != nil {
			return "", err
		}
		profile, ok := ParseBusctlProfile(string(out))
		if !ok {
			return "", fmt.Errorf("unexpected busctl output: %q", strings.TrimSpace(string(out)))
		}
		return profile, nil
	}

	setVRR = func(ctx context.Context) error {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		return exec.CommandContext(
			cmdCtx,
			"umbriel", "config", "set",
			"output."+defaultOutput+".vrr",
			powersaveVRR,
		).Run()
	}

	unsetVRR = func(ctx context.Context) error {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		return exec.CommandContext(
			cmdCtx,
			"umbriel", "config", "unset",
			"output."+defaultOutput+".vrr",
		).Run()
	}

	unsetLegacyMode = func(ctx context.Context) error {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		return exec.CommandContext(
			cmdCtx,
			"umbriel", "config", "unset",
			"output."+defaultOutput+".mode",
		).Run()
	}
)

// ResolveUmbrielSocket returns the Umbriel IPC socket path from UMBRIEL_SOCKET,
// falling back to $XDG_RUNTIME_DIR/umbriel-$WAYLAND_DISPLAY.sock.
func ResolveUmbrielSocket(lookup func(string) (string, bool)) (string, error) {
	if sock, ok := lookup("UMBRIEL_SOCKET"); ok && sock != "" {
		return sock, nil
	}
	runtimeDir, hasRuntime := lookup("XDG_RUNTIME_DIR")
	waylandDisplay, hasDisplay := lookup("WAYLAND_DISPLAY")
	if hasRuntime && runtimeDir != "" && hasDisplay && waylandDisplay != "" {
		return filepath.Join(runtimeDir, "umbriel-"+waylandDisplay+".sock"), nil
	}
	return "", errors.New("neither UMBRIEL_SOCKET nor XDG_RUNTIME_DIR+WAYLAND_DISPLAY is set")
}

// ParseBusctlProfile parses `busctl get-property` string output (`s "balanced"`).
func ParseBusctlProfile(output string) (string, bool) {
	trimmed := strings.TrimSpace(output)
	if !strings.HasPrefix(trimmed, `s "`) || !strings.HasSuffix(trimmed, `"`) {
		return "", false
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(trimmed, `s "`), `"`)
	if inner == "" {
		return "", false
	}
	return inner, true
}

// State tracks overview visibility and deferred VRR config application.
type State struct {
	overviewOpen  bool
	desiredState  string
	appliedState  string
	legacyCleared bool

	getProfile      func(context.Context) (string, error)
	setVRR          func(context.Context) error
	unsetVRR        func(context.Context) error
	unsetLegacyMode func(context.Context) error
}

// NewState returns a State starting conservatively with overviewOpen=true until
// the initial snapshot from Umbriel arrives.
func NewState() *State {
	return &State{
		overviewOpen:    true,
		getProfile:      getProfile,
		setVRR:          setVRR,
		unsetVRR:        unsetVRR,
		unsetLegacyMode: unsetLegacyMode,
	}
}

// ApplyPending applies any deferred legacy cleanup or VRR change once the
// overview is closed.
func (s *State) ApplyPending(ctx context.Context) error {
	if s.overviewOpen {
		return nil
	}

	if !s.legacyCleared {
		_ = s.unsetLegacyMode(ctx)
		s.legacyCleared = true
	}

	if s.desiredState == "" || s.desiredState == s.appliedState {
		return nil
	}

	if s.desiredState == "power-saver" {
		if err := s.setVRR(ctx); err != nil {
			return err
		}
	} else {
		_ = s.unsetVRR(ctx)
	}

	s.appliedState = s.desiredState
	return nil
}

// SyncProfile queries the active PPD profile, updates desiredState, and applies
// it if the overview is closed. Transient apply failures do not abort syncing.
func (s *State) SyncProfile(ctx context.Context) error {
	profile, err := s.getProfile(ctx)
	if err != nil {
		return err
	}
	if profile == "" {
		return errors.New("empty power profile")
	}

	if profile == "power-saver" {
		s.desiredState = "power-saver"
	} else {
		s.desiredState = "default"
	}

	_ = s.ApplyPending(ctx)
	return nil
}

// OnOverview updates overview visibility and flushes pending VRR updates on close.
func (s *State) OnOverview(ctx context.Context, isOpen bool) {
	s.overviewOpen = isOpen
	if !isOpen {
		_ = s.ApplyPending(ctx)
	}
}

func watchOverview(ctx context.Context, socketPath string, events chan<- event) error {
	conn, err := dialUmbriel(socketPath)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	defer close(done)
	defer conn.Close()

	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	if _, err := conn.Write([]byte(`{"cmd":"subscribe","events":["overview"]}` + "\n")); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64*1024), maxScanLineSize)
	for scanner.Scan() {
		var payload map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &payload); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if errVal, ok := payload["err"]; ok {
			return fmt.Errorf("umbriel rejected overview subscription: %v", errVal)
		}
		if payload["event"] != "overview" {
			continue
		}
		data, _ := payload["data"].(map[string]any)
		isOpen, ok := data["open"].(bool)
		if !ok {
			return errors.New("invalid overview state")
		}
		select {
		case events <- event{kind: eventOverview, open: isOpen}:
		case <-ctx.Done():
			return nil
		}
	}

	if ctx.Err() != nil {
		return nil
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("umbriel overview stream closed: %w", err)
	}
	return errors.New("umbriel overview stream closed")
}

func watchPPD(ctx context.Context, events chan<- event) error {
	reader, wait, err := startPPDMonitor(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}

	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), maxScanLineSize)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.Contains(line, "ActiveProfile") && !strings.Contains(line, "is owned by") {
			continue
		}
		select {
		case events <- event{kind: eventPPD}:
		case <-ctx.Done():
			_ = reader.Close()
			_ = wait()
			return nil
		}
	}
	scanErr := scanner.Err()
	_ = reader.Close()
	waitErr := wait()

	if ctx.Err() != nil {
		return nil
	}
	if scanErr != nil {
		return fmt.Errorf("ppd monitor exited: %w", scanErr)
	}
	if waitErr != nil {
		return fmt.Errorf("ppd monitor exited: %w", waitErr)
	}
	return errors.New("ppd monitor exited")
}

// Run resolves the Umbriel socket, watches overview and PPD D-Bus events, and
// exits cleanly with nil when ctx is canceled.
func Run(ctx context.Context) error {
	socketPath, err := ResolveUmbrielSocket(lookupEnv)
	if err != nil {
		return err
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	events := make(chan event, 32)
	errCh := make(chan error, 2)
	var wg sync.WaitGroup

	wg.Add(2)
	go func() {
		defer wg.Done()
		errCh <- watchOverview(runCtx, socketPath, events)
	}()
	go func() {
		defer wg.Done()
		errCh <- watchPPD(runCtx, events)
	}()

	state := NewState()
	const maxInitialAttempts = 5
	attempts := 0
	var retryCh <-chan time.Time
	var retryTimer *time.Timer
	stopRetry := func() {
		if retryTimer != nil {
			retryTimer.Stop()
			retryTimer = nil
		}
		retryCh = nil
	}
	defer stopRetry()

	tryInitialSync := func() {
		attempts++
		if err := state.SyncProfile(runCtx); err == nil {
			stopRetry()
			return
		}
		if attempts >= maxInitialAttempts || runCtx.Err() != nil {
			stopRetry()
			return
		}
		if retryTimer == nil {
			retryTimer = time.NewTimer(initialRetryDelay)
		} else {
			retryTimer.Reset(initialRetryDelay)
		}
		retryCh = retryTimer.C
	}

	tryInitialSync()

	var exitErr error
	for {
		select {
		case <-runCtx.Done():
			cancel()
			wg.Wait()
			if ctx.Err() != nil {
				return nil
			}
			return exitErr
		case err := <-errCh:
			cancel()
			wg.Wait()
			if ctx.Err() != nil {
				return nil
			}
			if err == nil {
				return errors.New("event stream closed unexpectedly")
			}
			return err
		case ev := <-events:
			switch ev.kind {
			case eventOverview:
				state.OnOverview(runCtx, ev.open)
			case eventPPD:
				if err := state.SyncProfile(runCtx); err == nil {
					stopRetry()
				}
			}
			onEvent(ev)
		case <-retryCh:
			tryInitialSync()
		}
	}
}
