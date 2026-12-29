package safesuspend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type fakeCall struct {
	calls        []string
	inhibitors   []byte
	busErr       error
	notifyErr    error
	display      string
	lockedHint   string
	loginctlErr  error
	suspendErr   error
	sessionIDEnv string
}

func row(what, who, mode string) []any {
	return []any{what, who, "Reason with spaces", mode, 1000, 12345}
}

func encodeRows(t *testing.T, rows ...[]any) []byte {
	t.Helper()
	if rows == nil {
		rows = [][]any{}
	}
	b, err := json.Marshal(map[string]any{
		"type": "a(ssssuu)",
		"data": []any{rows},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func setupFake(t *testing.T, rows ...[]any) *fakeCall {
	t.Helper()
	f := &fakeCall{
		inhibitors: encodeRows(t, rows...),
		display:    "c1",
		lockedHint: "yes",
	}

	oldEnv := lookupEnv
	oldUID := getUID
	oldErr := errOut
	oldNotify := notify
	oldList := listInhibitors
	oldDisplay := queryUserDisplay
	oldLocked := queryLockedHint
	oldSuspend := requestSuspend

	lookupEnv = func(k string) (string, bool) {
		if k == "XDG_SESSION_ID" && f.sessionIDEnv != "" {
			return f.sessionIDEnv, true
		}
		return "", false
	}
	getUID = func() int { return 1000 }
	errOut = &bytes.Buffer{}
	notify = func(summary, body string) error {
		f.calls = append(f.calls, "notify-send:"+summary+":"+body)
		return f.notifyErr
	}
	listInhibitors = func(context.Context) ([]byte, error) {
		f.calls = append(f.calls, "busctl")
		return f.inhibitors, f.busErr
	}
	queryUserDisplay = func(context.Context, int) (string, error) {
		f.calls = append(f.calls, "loginctl show-user")
		return f.display, f.loginctlErr
	}
	queryLockedHint = func(_ context.Context, session string) (string, error) {
		f.calls = append(f.calls, "loginctl show-session "+session)
		return f.lockedHint, f.loginctlErr
	}
	requestSuspend = func(context.Context) error {
		f.calls = append(f.calls, "systemctl suspend")
		return f.suspendErr
	}

	t.Cleanup(func() {
		lookupEnv = oldEnv
		getUID = oldUID
		errOut = oldErr
		notify = oldNotify
		listInhibitors = oldList
		queryUserDisplay = oldDisplay
		queryLockedHint = oldLocked
		requestSuspend = oldSuspend
	})
	return f
}

func assertSuspended(t *testing.T, f *fakeCall, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("expected suspend success, got error: %v (calls=%v)", err, f.calls)
	}
	joined := strings.Join(f.calls, "\n")
	if !strings.Contains(joined, "systemctl suspend") {
		t.Fatalf("expected systemctl suspend, calls=%v", f.calls)
	}
	if strings.Contains(joined, "notify-send:") {
		t.Fatalf("unexpected notification: calls=%v", f.calls)
	}
}

func assertBlocked(t *testing.T, f *fakeCall, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected blocked error, got nil (calls=%v)", f.calls)
	}
	joined := strings.Join(f.calls, "\n")
	if strings.Contains(joined, "systemctl suspend") {
		t.Fatalf("must not suspend when blocked: calls=%v", f.calls)
	}
	if !strings.Contains(joined, "notify-send:") {
		t.Fatalf("expected notification when blocked: calls=%v", f.calls)
	}
}

func TestNoInhibitors(t *testing.T) {
	f := setupFake(t)
	assertSuspended(t, f, Run(context.Background(), nil))
}

func TestIdleAndLidOnlyAreNotSleepBlocks(t *testing.T) {
	f := setupFake(t, row("idle", "noctalia", "block"), row("handle-lid-switch", "Noctalia Lid Guard", "block"))
	assertSuspended(t, f, Run(context.Background(), nil))
}

func TestSleepDelayDoesNotBlockLockBeforeSleep(t *testing.T) {
	f := setupFake(t, row("sleep", "swayidle", "delay"))
	assertSuspended(t, f, Run(context.Background(), nil))
}

func TestCombinedSleepBlock(t *testing.T) {
	f := setupFake(t, row("idle:sleep", "Audio Playback", "block"))
	assertBlocked(t, f, Run(context.Background(), nil))
	if !strings.Contains(strings.Join(f.calls, "\n"), "Audio Playback") {
		t.Fatalf("expected blocker name in notification, calls=%v", f.calls)
	}
}

func TestNamesWithSpacesAndMultipleBlockers(t *testing.T) {
	f := setupFake(t, row("sleep", "A Blocker With Spaces", "block"), row("sleep", "Another Blocker", "block"))
	assertBlocked(t, f, Run(context.Background(), nil))
	if !strings.Contains(strings.Join(f.calls, "\n"), "A Blocker With Spaces, Another Blocker") {
		t.Fatalf("expected joined blocker names, calls=%v", f.calls)
	}
}

func TestExactSleepToken(t *testing.T) {
	f := setupFake(t, row("handle-suspend-key:idle", "Example", "block"))
	assertSuspended(t, f, Run(context.Background(), nil))
}

func TestWeakBlockIsLeftToLogind(t *testing.T) {
	f := setupFake(t, row("sleep", "Example", "block-weak"))
	assertSuspended(t, f, Run(context.Background(), nil))
}

func TestBusFailureFailsClosed(t *testing.T) {
	f := setupFake(t)
	f.busErr = errors.New("bus unavailable")
	assertBlocked(t, f, Run(context.Background(), nil))
}

func TestInvalidJSONOrShapeFailsClosed(t *testing.T) {
	for _, raw := range []string{
		"not json",
		"null",
		"{}",
		`{"type":"s","data":["sleep"]}`,
		`{"type":"a(ssssuu)","data":[[["sleep"]]]}`,
		`{"type":"a(ssssuu)","data":[[["sleep","who","why","block","1000",123]]]}`,
	} {
		t.Run(raw, func(t *testing.T) {
			f := setupFake(t)
			f.inhibitors = []byte(raw)
			assertBlocked(t, f, Run(context.Background(), nil))
		})
	}
}

func TestNotificationFailureDoesNotRequestSleep(t *testing.T) {
	f := setupFake(t, row("sleep", "Example", "block"))
	f.notifyErr = errors.New("notify failed")
	assertBlocked(t, f, Run(context.Background(), nil))
}

func TestIdleLockedSessionCanSuspend(t *testing.T) {
	f := setupFake(t)
	f.sessionIDEnv = "c2"
	assertSuspended(t, f, Run(context.Background(), []string{"--require-lock"}))
	joined := strings.Join(f.calls, "\n")
	if !strings.Contains(joined, "loginctl show-session c2") {
		t.Fatalf("expected show-session c2, calls=%v", f.calls)
	}
	if strings.Contains(joined, "loginctl show-user") {
		t.Fatalf("must not call show-user when XDG_SESSION_ID set, calls=%v", f.calls)
	}
}

func TestIdleUnlockedSessionIsBlocked(t *testing.T) {
	f := setupFake(t)
	f.lockedHint = "no"
	assertBlocked(t, f, Run(context.Background(), []string{"--require-lock"}))
}

func TestIdleWithoutSessionEnvResolvesUserDisplay(t *testing.T) {
	f := setupFake(t)
	f.display = "c3"
	assertSuspended(t, f, Run(context.Background(), []string{"--require-lock"}))
	joined := strings.Join(f.calls, "\n")
	if !strings.Contains(joined, "loginctl show-user") || !strings.Contains(joined, "loginctl show-session c3") {
		t.Fatalf("expected show-user then show-session c3, calls=%v", f.calls)
	}
}

func TestIdleSessionQueryFailureIsBlocked(t *testing.T) {
	f := setupFake(t)
	f.loginctlErr = errors.New("loginctl failed")
	assertBlocked(t, f, Run(context.Background(), []string{"--require-lock"}))
}

func TestIdleMissingOrInvalidSessionIsBlocked(t *testing.T) {
	for _, session := range []string{"", "bad session", "--all"} {
		t.Run(session, func(t *testing.T) {
			f := setupFake(t)
			f.display = session
			assertBlocked(t, f, Run(context.Background(), []string{"--require-lock"}))
		})
	}
}

func TestIdleUnknownLockHintIsBlocked(t *testing.T) {
	for _, hint := range []string{"", "true", "unknown"} {
		t.Run(hint, func(t *testing.T) {
			f := setupFake(t)
			f.lockedHint = hint
			assertBlocked(t, f, Run(context.Background(), []string{"--require-lock"}))
		})
	}
}

func TestIdleStillRespectsSleepBlockersFirst(t *testing.T) {
	f := setupFake(t, row("sleep", "Example", "block"))
	assertBlocked(t, f, Run(context.Background(), []string{"--require-lock"}))
	if strings.Contains(strings.Join(f.calls, "\n"), "loginctl") {
		t.Fatalf("must not query loginctl when sleep blocker exists, calls=%v", f.calls)
	}
}

func TestUnknownOrExtraArgumentsAreBlocked(t *testing.T) {
	for _, args := range [][]string{{"--unknown"}, {"--require-lock", "extra"}} {
		f := setupFake(t)
		assertBlocked(t, f, Run(context.Background(), args))
	}
}

func TestSuspendErrorPropagates(t *testing.T) {
	f := setupFake(t)
	f.suspendErr = &ExitError{Code: 5}
	err := Run(context.Background(), nil)
	var exitErr *ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 5 {
		t.Fatalf("Run() error = %v, want ExitError code 5", err)
	}
	if f.calls[len(f.calls)-1] != "systemctl suspend" {
		t.Fatalf("expected systemctl suspend last, calls=%v", f.calls)
	}
}
