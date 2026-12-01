package themebridge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Ports of test_theme_bridge.py: every subprocess is faked, activation is
// always mocked, and lock probes use real flocks.

type bridgeCall struct {
	command []string
	env     map[string]string
}

type bridgeHarness struct {
	root               string
	runtime            string
	home               string
	state              string
	base               string
	mode               string
	nuTheme            string
	calls              []bridgeCall
	activationCallback func()
	failActivation     bool
	failRefresh        bool
	refreshError       bool
}

func newBridgeHarness(t *testing.T) *bridgeHarness {
	t.Helper()
	root := t.TempDir()
	h := &bridgeHarness{
		root:    root,
		runtime: filepath.Join(root, "runtime"),
		home:    filepath.Join(root, "home"),
		state:   filepath.Join(root, "state.json"),
		mode:    "light",
	}
	h.base = h.makeGeneration("base-home-manager-generation")
	h.nuTheme = filepath.Join(h.home, ".local/state/nushell/theme.nuon")
	if err := os.MkdirAll(filepath.Dir(h.nuTheme), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.nuTheme, []byte("native-palette"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldRun, oldGeneration, oldProcess := runCommand, generationFor, processRequests
	runCommand = h.fakeRun
	t.Cleanup(func() { runCommand, generationFor, processRequests = oldRun, oldGeneration, oldProcess })
	return h
}

func (h *bridgeHarness) fakeRun(command []string, env map[string]string, _ time.Duration) (string, error) {
	h.calls = append(h.calls, bridgeCall{command: command, env: env})
	stdout := ""
	switch {
	case len(command) >= 2 && command[0] == "systemctl" && command[1] == "show":
		stdout = "ActiveState=active\nJob=\n"
	case len(command) == 3 && command[0] == "noctalia" && command[2] == "theme-mode-get":
		stdout = h.mode + "\n"
	case command[0] == "nix-store":
		stdout = h.base + "\n"
	case strings.HasSuffix(command[0], "/activate"):
		if h.failActivation {
			return "", errors.New("activation failed")
		}
		if h.activationCallback != nil {
			callback := h.activationCallback
			h.activationCallback = nil
			callback()
		}
	case len(command) == 3 && command[0] == "noctalia" && command[2] == "templates-apply":
		if h.failRefresh {
			return "", errors.New("refresh failed")
		}
		if h.refreshError {
			stdout = "error: palette unavailable\n"
		} else {
			stdout = "ok\n"
		}
	}
	return stdout, nil
}

func (h *bridgeHarness) makeGeneration(name string) string {
	base := filepath.Join(h.root, name)
	for _, mode := range []string{"dark", "light"} {
		directory := filepath.Join(base, "specialisation", mode)
		if err := os.MkdirAll(directory, 0o755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(
			filepath.Join(directory, "activate"),
			[]byte("not executable: tests must mock activation"), 0o644,
		); err != nil {
			panic(err)
		}
	}
	return base
}

func (h *bridgeHarness) process() error {
	return ProcessRequests(h.runtime, h.state, "noctalia", "home-manager-test.service", "")
}

func (h *bridgeHarness) request(force, refresh bool) error {
	return Request(h.runtime, force, refresh)
}

func (h *bridgeHarness) activations() []bridgeCall {
	var out []bridgeCall
	for _, call := range h.calls {
		if strings.HasSuffix(call.command[0], "/activate") {
			out = append(out, call)
		}
	}
	return out
}

func (h *bridgeHarness) commandStrings() []string {
	var out []string
	for _, call := range h.calls {
		out = append(out, strings.Join(call.command, " "))
	}
	return out
}

func mustNoRequest(t *testing.T, runtime string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(runtime, "request.json")); !os.IsNotExist(err) {
		t.Errorf("request.json still present")
	}
}

func mustHaveRequest(t *testing.T, runtime string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(runtime, "request.json")); err != nil {
		t.Fatalf("request.json missing: %v", err)
	}
}

func stateField(t *testing.T, state string, key string) any {
	t.Helper()
	value, err := readJSON(state)
	if err != nil {
		t.Fatal(err)
	}
	return value[key]
}

func TestNoRequestDoesNothing(t *testing.T) {
	h := newBridgeHarness(t)
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	if len(h.calls) != 0 {
		t.Errorf("calls = %v", h.commandStrings())
	}
}

func TestCoalescesRequestsAndPreservesForceRefresh(t *testing.T) {
	h := newBridgeHarness(t)
	if err := h.request(true, false); err != nil {
		t.Fatal(err)
	}
	first, err := readJSON(filepath.Join(h.runtime, "request.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.request(false, true); err != nil {
		t.Fatal(err)
	}
	latest, err := readJSON(filepath.Join(h.runtime, "request.json"))
	if err != nil {
		t.Fatal(err)
	}
	if first["id"] == latest["id"] {
		t.Error("request ids did not rotate")
	}
	if !boolField(latest, "force") || !boolField(latest, "refresh") {
		t.Errorf("coalesced request = %v, want force and refresh", latest)
	}
}

func TestSelectsResolvedModeAndAvoidsReverseControl(t *testing.T) {
	h := newBridgeHarness(t)
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	activations := h.activations()
	if len(activations) != 1 {
		t.Fatalf("activations = %d, want 1", len(activations))
	}
	want := []string{filepath.Join(h.base, "specialisation", "light", "activate")}
	if strings.Join(activations[0].command, " ") != strings.Join(want, " ") {
		t.Errorf("activation = %v", activations[0].command)
	}
	if activations[0].env["NOCTALIA_THEME_BRIDGE_ACTIVE"] != "1" {
		t.Errorf("activation env = %v", activations[0].env)
	}
	mustNoRequest(t, h.runtime)
	if data, err := os.ReadFile(h.nuTheme); err != nil || string(data) != "native-palette" {
		t.Errorf("nushell theme rewritten: %v %q", err, data)
	}
	for _, command := range h.commandStrings() {
		if strings.Contains(command, "theme-mode-set") || strings.Contains(command, "noctalia.service") {
			t.Errorf("reverse control command: %s", command)
		}
	}
}

func TestNativePreferenceSyncRunsAfterActivationWithoutReverseWrites(t *testing.T) {
	h := newBridgeHarness(t)
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	commands := h.commandStrings()
	activationIndex, nativeSyncIndex := -1, -1
	for i, command := range commands {
		if strings.HasSuffix(command, "/activate") && activationIndex == -1 {
			activationIndex = i
		}
		if command == "noctalia msg templates-apply" && nativeSyncIndex == -1 {
			nativeSyncIndex = i
		}
	}
	if activationIndex == -1 || nativeSyncIndex == -1 {
		t.Fatalf("missing activation or native sync: %v", commands)
	}
	if nativeSyncIndex < activationIndex {
		t.Errorf("native sync ran before activation")
	}
	for _, command := range commands {
		if strings.HasPrefix(command, "dconf") || strings.HasPrefix(command, "gsettings") {
			t.Errorf("reverse dconf write: %s", command)
		}
		if strings.Contains(command, "theme-mode-set") {
			t.Errorf("reverse mode write: %s", command)
		}
	}
}

func TestNativeClientsAreNotRestartedByCompatibilityRefresh(t *testing.T) {
	h := newBridgeHarness(t)
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	for _, command := range h.commandStrings() {
		if strings.Contains(command, "vicinae.service") {
			t.Errorf("restarted vicinae: %s", command)
		}
		if strings.Contains(command, "try-restart") || strings.Contains(command, "swayosd.service") {
			t.Errorf("restarted native client: %s", command)
		}
	}
}

func TestNativeNushellOutputIsNotWrittenOrRequired(t *testing.T) {
	h := newBridgeHarness(t)
	before, err := os.Stat(h.nuTheme)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(h.home, ".config", "nushell")); !os.IsNotExist(err) {
		t.Errorf("bridge created a nushell config directory")
	}
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	h.mode = "dark"
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(h.nuTheme); err != nil || string(data) != "native-palette" {
		t.Errorf("nushell theme rewritten: %v %q", err, data)
	}
	after, err := os.Stat(h.nuTheme)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("nushell theme mtime changed")
	}
}

func TestBridgeNeverSelectsWallpaperOrWritesModeOrPalette(t *testing.T) {
	h := newBridgeHarness(t)
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	h.mode = "dark"
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	for _, command := range h.commandStrings() {
		if strings.Contains(command, "wallpaper-set") {
			t.Errorf("wallpaper command: %s", command)
		}
		if strings.HasPrefix(command, "awww") ||
			strings.Contains(command, "theme-mode-set") ||
			strings.Contains(command, "color-scheme-set") {
			t.Errorf("reverse mode/palette write: %s", command)
		}
	}
}

func TestNativeTemplateErrorResponseLeavesRequestForRetry(t *testing.T) {
	h := newBridgeHarness(t)
	h.refreshError = true
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err == nil {
		t.Fatal("refresh error swallowed")
	}
	mustHaveRequest(t, h.runtime)
	if !stateField(t, h.state, "refresh_pending").(bool) {
		t.Errorf("refresh_pending not recorded")
	}
}

func TestDuplicateModeDoesNotReactivate(t *testing.T) {
	h := newBridgeHarness(t)
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	if got := len(h.activations()); got != 1 {
		t.Errorf("activations = %d, want 1", got)
	}
}

func TestNormalActivationForceRequestReappliesSameMode(t *testing.T) {
	h := newBridgeHarness(t)
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	if err := h.request(true, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	if got := len(h.activations()); got != 2 {
		t.Errorf("activations = %d, want 2", got)
	}
}

func TestNewBaseGenerationInvalidatesCache(t *testing.T) {
	h := newBridgeHarness(t)
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	h.base = h.makeGeneration("new-home-manager-generation")
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	if got := len(h.activations()); got != 2 {
		t.Fatalf("activations = %d, want 2", got)
	}
	if stateField(t, h.state, "generation") != h.base {
		t.Errorf("cached generation not invalidated")
	}
}

func TestNewerEventDuringActivationIsNotLost(t *testing.T) {
	h := newBridgeHarness(t)
	h.activationCallback = func() {
		h.mode = "dark"
		if err := h.request(false, false); err != nil {
			t.Error(err)
		}
	}
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	if got := len(h.activations()); got != 2 {
		t.Fatalf("activations = %d, want 2", got)
	}
	if stateField(t, h.state, "mode") != "dark" {
		t.Errorf("newer event lost; state mode = %v", stateField(t, h.state, "mode"))
	}
	if data, err := os.ReadFile(h.nuTheme); err != nil || string(data) != "native-palette" {
		t.Errorf("nushell theme rewritten: %v", err)
	}
	mustNoRequest(t, h.runtime)
}

func TestExplicitTemplateRefreshDoesNotReactivateOrRestartClients(t *testing.T) {
	h := newBridgeHarness(t)
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	count := len(h.calls)
	if err := h.request(false, true); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	var extra []string
	for _, call := range h.calls[count:] {
		extra = append(extra, strings.Join(call.command, " "))
	}
	if got := len(h.activations()); got != 1 {
		t.Errorf("refresh reactivated: %d activations", got)
	}
	found := false
	for _, command := range extra {
		if command == "noctalia msg templates-apply" {
			found = true
		}
		if strings.Contains(command, "wallpaper-set") || strings.Contains(command, "try-restart") {
			t.Errorf("refresh side effect: %s", command)
		}
	}
	if !found {
		t.Errorf("no native refresh in extras: %v", extra)
	}
}

func TestActivationFailureLeavesRequestForRetry(t *testing.T) {
	h := newBridgeHarness(t)
	h.failActivation = true
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err == nil {
		t.Fatal("activation failure swallowed")
	}
	mustHaveRequest(t, h.runtime)
	if _, err := os.Stat(h.state); !os.IsNotExist(err) {
		t.Errorf("state written despite failed activation")
	}
}

func TestRefreshFailureRetriesWithoutRepeatingForcedActivation(t *testing.T) {
	h := newBridgeHarness(t)
	h.failRefresh = true
	if err := h.request(true, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err == nil {
		t.Fatal("refresh failure swallowed")
	}
	if !stateField(t, h.state, "refresh_pending").(bool) {
		t.Fatalf("refresh_pending not recorded")
	}
	h.failRefresh = false
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	if got := len(h.activations()); got != 1 {
		t.Errorf("forced activation repeated: %d", got)
	}
	if stateField(t, h.state, "refresh_pending").(bool) {
		t.Errorf("refresh_pending never cleared")
	}
	mustNoRequest(t, h.runtime)
}

func TestInvalidResolvedModeNeverActivates(t *testing.T) {
	h := newBridgeHarness(t)
	h.mode = "invalid"
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err == nil {
		t.Fatal("invalid mode accepted")
	}
	if got := h.activations(); len(got) != 0 {
		t.Errorf("activated anyway: %d", len(got))
	}
	mustHaveRequest(t, h.runtime)
}

func TestAmbiguousGenerationFailsWithoutActivation(t *testing.T) {
	h := newBridgeHarness(t)
	other := h.makeGeneration("other-home-manager-generation")
	old := generationFor
	generationFor = func(string) (string, error) {
		return "", fmt.Errorf("ambiguous: %s", other)
	}
	t.Cleanup(func() { generationFor = old })
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err == nil {
		t.Fatal("ambiguity accepted")
	}
	if got := h.activations(); len(got) != 0 {
		t.Errorf("activated anyway: %d", len(got))
	}
}

func TestWorkerHoldsPersistentAndLegacyLocksThroughActivation(t *testing.T) {
	h := newBridgeHarness(t)
	shared := filepath.Join(filepath.Dir(h.state), "theme-activation.lock")
	legacy := filepath.Join(h.runtime, "activation.lock")
	h.activationCallback = func() {
		for _, path := range []string{shared, legacy} {
			file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
			if err != nil {
				t.Errorf("lock %s missing: %v", path, err)
				continue
			}
			if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
				t.Errorf("lock %s not held during activation", path)
			}
			file.Close()
		}
	}
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(shared); err != nil {
		t.Fatalf("shared lock never created: %v", err)
	}
	file, err := os.OpenFile(shared, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Errorf("shared lock still held after processing: %v", err)
	}
}

func TestRequestBeforeRuntimeExistsIsDeferredWithoutCreatingIt(t *testing.T) {
	h := newBridgeHarness(t)
	missing := filepath.Join(h.root, "missing-runtime")
	environment := map[string]string{
		"XDG_RUNTIME_DIR":  missing,
		"HOME":             h.home,
		"XDG_STATE_HOME":   filepath.Join(h.root, "state"),
	}
	if code := Run([]string{"request", "--force", "--refresh"}, environment); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("runtime directory created before login")
	}
	if len(h.calls) != 0 {
		t.Errorf("commands run: %v", h.commandStrings())
	}
}

func TestUnsetAndEmptyRuntimeRequestDoNotCreateRunUser(t *testing.T) {
	h := newBridgeHarness(t)
	oldUID := currentUserUID
	currentUserUID = func() int { return 2147483647 }
	t.Cleanup(func() { currentUserUID = oldUID })
	for name, extra := range map[string]map[string]string{
		"unset": {},
		"empty": {"XDG_RUNTIME_DIR": ""},
	} {
		environment := map[string]string{
			"HOME":           h.home,
			"XDG_STATE_HOME": filepath.Join(h.root, "state"),
		}
		for key, value := range extra {
			environment[key] = value
		}
		if code := Run([]string{"request"}, environment); code != 0 {
			t.Fatalf("%s: exit code %d", name, code)
		}
		if _, err := os.Stat("/run/user/2147483647"); !os.IsNotExist(err) {
			t.Errorf("%s: /run/user fallback created", name)
		}
	}
	if len(h.calls) != 0 {
		t.Errorf("commands run: %v", h.commandStrings())
	}
}

func TestSessionStartRequestIsRetainedWhenRuntimeExists(t *testing.T) {
	h := newBridgeHarness(t)
	if err := os.Mkdir(h.runtime, 0o755); err != nil {
		t.Fatal(err)
	}
	environment := map[string]string{
		"XDG_RUNTIME_DIR": h.runtime,
		"HOME":            h.home,
		"XDG_STATE_HOME":  filepath.Join(h.root, "state"),
	}
	if code := Run([]string{"request", "--force", "--refresh"}, environment); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	pending, err := readJSON(filepath.Join(h.runtime, "noctalia-theme", "request.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !boolField(pending, "force") || !boolField(pending, "refresh") {
		t.Errorf("retained request = %v, want force and refresh", pending)
	}
}

func TestPreloginForceInvalidatesOnlyTheBridgeCache(t *testing.T) {
	h := newBridgeHarness(t)
	state := filepath.Join(h.root, "state", "noctalia")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(state, "theme-bridge.json")
	if err := os.WriteFile(cache, []byte(`{"generation": "old", "mode": "light"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(state, "settings.toml")
	preferences := "[theme]\nmode = \"auto\"\n"
	if err := os.WriteFile(settings, []byte(preferences), 0o644); err != nil {
		t.Fatal(err)
	}
	environment := map[string]string{
		"HOME":            h.home,
		"XDG_STATE_HOME":  filepath.Join(h.root, "state"),
		"XDG_RUNTIME_DIR": filepath.Join(h.root, "missing-runtime"),
	}
	if code := Run([]string{"request", "--force"}, environment); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Errorf("bridge cache not invalidated")
	}
	if data, err := os.ReadFile(settings); err != nil || string(data) != preferences {
		t.Errorf("settings.toml touched: %v", err)
	}
}

func TestStartupRefreshReappliesAfterPreloginBaseActivation(t *testing.T) {
	h := newBridgeHarness(t)
	h.state = filepath.Join(h.root, "state", "noctalia", "theme-bridge.json")
	if err := h.request(false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	if got := len(h.activations()); got != 1 {
		t.Fatalf("activations = %d, want 1", got)
	}
	environment := map[string]string{
		"HOME":            h.home,
		"XDG_STATE_HOME":   filepath.Join(h.root, "state"),
		"XDG_RUNTIME_DIR": filepath.Join(h.root, "missing-runtime"),
	}
	if code := Run([]string{"request", "--force", "--refresh"}, environment); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if _, err := os.Stat(h.state); !os.IsNotExist(err) {
		t.Fatalf("applied-generation cache survived pre-login force")
	}
	if err := h.request(false, true); err != nil {
		t.Fatal(err)
	}
	if err := h.process(); err != nil {
		t.Fatal(err)
	}
	if got := len(h.activations()); got != 2 {
		t.Errorf("activations = %d, want 2", got)
	}
}

func TestMainWorkerUsesTheExplicitSharedActivationLock(t *testing.T) {
	h := newBridgeHarness(t)
	shared := filepath.Join(h.root, "canonical-state", "theme-activation.lock")
	environment := map[string]string{
		"HOME":                   h.home,
		"XDG_RUNTIME_DIR":        h.runtime,
		"NOCTALIA_ACTIVATION_LOCK": shared,
		"NOCTALIA_COMMAND":       "noctalia",
		"NOCTALIA_HM_UNIT":       "home-manager-test.service",
	}
	captured := ""
	oldProcess := processRequests
	processRequests = func(_, _, _, _, activationLock string) error {
		captured = activationLock
		return nil
	}
	t.Cleanup(func() { processRequests = oldProcess })
	if code := Run([]string{"run"}, environment); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if captured != shared {
		t.Errorf("activation lock = %q, want %q", captured, shared)
	}
}

func TestBusyHmUnitDefersActivation(t *testing.T) {
	oldRun, oldSleep := runCommand, sleepFor
	runCommand = func([]string, map[string]string, time.Duration) (string, error) {
		return "ActiveState=activating\nJob=42\n", nil
	}
	sleepFor = func(time.Duration) {}
	t.Cleanup(func() { runCommand, sleepFor = oldRun, oldSleep })
	if err := waitForActivation("home-manager-test.service", 2); err == nil {
		t.Fatal("busy unit reported as finished")
	}
}
