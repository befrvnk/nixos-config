// Package themebridge is the temporary one-way Noctalia -> prebuilt Home
// Manager theme adapter. Requests are atomic files consumed by a systemd
// PathExists/finite-worker pair. Exec readiness lets Home Manager unit
// switching finish before this worker waits for HM activation. No
// persistent poller, Nix rebuild, Noctalia restart, or reverse mode write
// is used. It is a behavior-compatible port of the former theme_bridge.py.
package themebridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Seams mirroring the Python suite's @patch targets.
var (
	// runCommand is overridden by the unit tests to fake every subprocess.
	runCommand = func(command []string, extraEnv map[string]string, timeout time.Duration) (string, error) {
		ctx := context.Background()
		if timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
		cmd := exec.CommandContext(ctx, command[0], command[1:]...)
		if len(extraEnv) > 0 {
			env := os.Environ()
			for key, value := range extraEnv {
				env = append(env, key+"="+value)
			}
			cmd.Env = env
		}
		out, err := cmd.Output()
		return string(out), err
	}
	// generationFor is overridden for the ambiguous-generation test.
	generationFor = realGenerationFor
	// processRequests is overridden for the main wiring test.
	processRequests = ProcessRequests
	// sleepFor is overridden so deferral tests do not really wait.
	sleepFor = time.Sleep
	// currentUserUID backs the pre-login /run/user fallback.
	currentUserUID = func() int { return syscall.Getuid() }
)

func atomicJSON(path string, value map[string]any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if err := json.NewEncoder(tmp).Encode(value); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

// readJSON returns an empty object for a missing path; parse and read
// failures are the caller's to handle.
func readJSON(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return map[string]any{}, nil
		}
		return nil, err
	}
	value := map[string]any{}
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, err
	}
	return value, nil
}

func boolField(value map[string]any, key string) bool {
	field, ok := value[key].(bool)
	return ok && field
}

func stringField(value map[string]any, key string) string {
	field, _ := value[key].(string)
	return field
}

// locked holds an exclusive flock for the duration of the returned
// release function. Both new callers take the persistent lock first,
// avoiding lock inversion.
func locked(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return func() { file.Close() }, nil
}

// Request records one atomic theme request, coalescing force/refresh
// flags with a request that raced an earlier one.
func Request(runtime string, force, refresh bool) error {
	release, err := locked(filepath.Join(runtime, "request.lock"))
	if err != nil {
		return err
	}
	defer release()
	previous, err := readJSON(filepath.Join(runtime, "request.json"))
	if err != nil {
		return err
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	return atomicJSON(filepath.Join(runtime, "request.json"), map[string]any{
		"id":      hex.EncodeToString(id),
		"force":   force || boolField(previous, "force"),
		"refresh": refresh || boolField(previous, "refresh"),
	})
}

func resolvedMode(noctalia string) (string, error) {
	out, err := runCommand([]string{noctalia, "msg", "theme-mode-get"}, nil, 10*time.Second)
	if err != nil {
		return "", err
	}
	mode := strings.TrimSpace(out)
	if mode != "dark" && mode != "light" {
		return "", fmt.Errorf("invalid resolved Noctalia mode: %q", mode)
	}
	return mode, nil
}

// waitForActivation waits for the SYSTEM Home Manager activation unit,
// not a user unit, before our shared activation lock is taken; the HM
// hook never waits on us.
func waitForActivation(unit string, attempts int) error {
	for range attempts {
		out, err := runCommand(
			[]string{"systemctl", "show", unit, "-p", "ActiveState", "-p", "Job"},
			nil, 10*time.Second,
		)
		if err != nil {
			return err
		}
		properties := map[string]string{}
		for _, line := range strings.Split(out, "\n") {
			if key, value, ok := strings.Cut(line, "="); ok {
				properties[key] = value
			}
		}
		state, job := properties["ActiveState"], properties["Job"]
		if (state == "active" || state == "inactive") && (job == "" || job == "0") {
			return nil
		}
		sleepFor(500 * time.Millisecond)
	}
	return fmt.Errorf("%s did not finish; theme activation deferred", unit)
}

func realGenerationFor(mode string) (string, error) {
	out, err := runCommand(
		[]string{"nix-store", "--query", "--requisites", "/run/current-system"},
		nil, 60*time.Second,
	)
	if err != nil {
		return "", err
	}
	var candidates []string
	for _, path := range strings.Split(out, "\n") {
		path = strings.TrimSpace(path)
		if !strings.HasSuffix(path, "-home-manager-generation") {
			continue
		}
		info, err := os.Stat(filepath.Join(path, "specialisation", mode, "activate"))
		if err != nil || info.IsDir() {
			continue
		}
		candidates = append(candidates, path)
	}
	if len(candidates) != 1 {
		return "", fmt.Errorf("expected one Home Manager base generation, found %d", len(candidates))
	}
	return candidates[0], nil
}

// ProcessRequests consumes recorded requests until none remain. The same
// lock is held by ordinary HM activation hooks, so even a rebuild
// beginning after the initial wait cannot race linkGeneration. The old
// runtime lock is retained too while older generations may coexist.
func ProcessRequests(runtime, statePath, noctalia, hmUnit, activationLock string) error {
	if activationLock == "" {
		activationLock = filepath.Join(filepath.Dir(statePath), "theme-activation.lock")
	}
	requestPath := filepath.Join(runtime, "request.json")
	for {
		pendingCheck, err := readJSON(requestPath)
		if err != nil {
			return err
		}
		if len(pendingCheck) == 0 {
			return nil
		}
		if err := waitForActivation(hmUnit, 240); err != nil {
			return err
		}
		releaseShared, err := locked(activationLock)
		if err != nil {
			return err
		}
		releaseLegacy, err := locked(filepath.Join(runtime, "activation.lock"))
		if err != nil {
			releaseShared()
			return err
		}
		pendingID, applyErr := applyRequest(runtime, statePath, noctalia, requestPath)
		releaseLegacy()
		releaseShared()
		if applyErr != nil {
			return applyErr
		}
		if pendingID == "" {
			return nil
		}
		// A newer event survives. PathExists also catches a request
		// arriving between this unlink and service exit, so no final-edge
		// event is lost.
		release, err := locked(filepath.Join(runtime, "request.lock"))
		if err != nil {
			return err
		}
		current, err := readJSON(requestPath)
		if err != nil {
			release()
			return err
		}
		if stringField(current, "id") == pendingID {
			os.Remove(requestPath)
		}
		release()
	}
}

func applyRequest(runtime, statePath, noctalia, requestPath string) (string, error) {
	pending, err := readJSON(requestPath)
	if err != nil {
		return "", err
	}
	if len(pending) == 0 {
		return "", nil
	}
	mode, err := resolvedMode(noctalia)
	if err != nil {
		return "", err
	}
	base, err := generationFor(mode)
	if err != nil {
		return "", err
	}
	applied, err := readJSON(statePath)
	if err != nil {
		// This is only a cache, not user preference.
		applied = map[string]any{}
	}
	pendingID := stringField(pending, "id")
	changed := stringField(applied, "generation") != base || stringField(applied, "mode") != mode
	forced := boolField(pending, "force") && stringField(applied, "request") != pendingID
	if changed || forced {
		fmt.Printf("Applying prebuilt %s app theme from %s\n", mode, base)
		// The child activation sees the guard env; Noctalia's own hooks
		// must not recurse into this bridge.
		if _, err := runCommand(
			[]string{filepath.Join(base, "specialisation", mode, "activate")},
			map[string]string{"NOCTALIA_THEME_BRIDGE_ACTIVE": "1"},
			0,
		); err != nil {
			return "", err
		}
		// Record activation before optional UI refresh. A refresh failure
		// retries without repeating the same forced activation.
		applied = map[string]any{
			"generation":      base,
			"mode":            mode,
			"request":         pendingID,
			"refresh_pending": true,
		}
		if err := atomicJSON(statePath, applied); err != nil {
			return "", err
		}
	}
	retryRefresh := boolField(applied, "refresh_pending")
	if changed || forced || retryRefresh || boolField(pending, "refresh") {
		// Initial removal of an HM-managed dconf key resets it once. Let
		// Noctalia reassert its own preference through its native template
		// pipeline; this neither changes mode nor fires palette hooks.
		reply, err := runCommand([]string{noctalia, "msg", "templates-apply"}, nil, 10*time.Second)
		if err != nil {
			return "", err
		}
		if trimmed := strings.TrimSpace(reply); trimmed != "ok" {
			return "", fmt.Errorf("native app-theme refresh failed: %s", trimmed)
		}
		applied["refresh_pending"] = false
		if err := atomicJSON(statePath, applied); err != nil {
			return "", err
		}
		fmt.Printf("Refreshed %s app-theme clients\n", mode)
	}
	return pendingID, nil
}

const usage = "usage: theme-bridge {request,run} [--force] [--refresh]"

// Run executes the bridge CLI and returns the process exit code. The
// environment is passed explicitly so tests stay hermetic.
func Run(argv []string, env map[string]string) int {
	action := ""
	force, refresh := false, false
	for _, arg := range argv {
		switch arg {
		case "request", "run":
			action = arg
		case "--force":
			force = true
		case "--refresh":
			refresh = true
		default:
			fmt.Fprintf(os.Stderr, "error: unrecognized argument: %s\n%s\n", arg, usage)
			return 2
		}
	}
	if action == "" {
		fmt.Fprintf(os.Stderr, "error: the following arguments are required: action\n%s\n", usage)
		return 2
	}

	runtimeRoot := env["XDG_RUNTIME_DIR"]
	if runtimeRoot == "" {
		runtimeRoot = fmt.Sprintf("/run/user/%d", currentUserUID())
	}
	runtime := filepath.Join(runtimeRoot, "noctalia-theme")
	stateRoot := env["XDG_STATE_HOME"]
	if stateRoot == "" {
		stateRoot = filepath.Join(env["HOME"], ".local", "state")
	}
	statePath := filepath.Join(stateRoot, "noctalia", "theme-bridge.json")

	if action == "request" {
		// Ordinary HM activation may have replaced themed files with the
		// base. Invalidate only our applied-generation cache, even before
		// login, so the session-start request reapplies the mode instead
		// of trusting stale state.
		if force {
			os.Remove(statePath)
		}
		if info, err := os.Stat(runtimeRoot); err != nil || !info.IsDir() {
			fmt.Println("User runtime directory unavailable; deferring theme request until session startup")
			return 0
		}
		if err := Request(runtime, force, refresh); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		return 0
	}

	noctalia := env["NOCTALIA_COMMAND"]
	if noctalia == "" {
		fmt.Fprintln(os.Stderr, "error: NOCTALIA_COMMAND is required for run")
		return 1
	}
	hmUnit := env["NOCTALIA_HM_UNIT"]
	activationLock := env["NOCTALIA_ACTIVATION_LOCK"]
	if activationLock == "" {
		activationLock = filepath.Join(stateRoot, "noctalia", "theme-activation.lock")
	}
	if err := processRequests(runtime, statePath, noctalia, hmUnit, activationLock); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}
