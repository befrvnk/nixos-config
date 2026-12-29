// Package safesuspend guards `systemctl suspend` by validating logind's
// structured ListInhibitors response, respecting high-level sleep blockers, and
// optionally confirming the active graphical session is locked (--require-lock).
package safesuspend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const commandTimeout = 5 * time.Second

var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// ExitError carries an exact process exit code to propagate from main.
type ExitError struct {
	Code int
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("exit status %d", e.Code)
}

// Package-level seams overridden in unit tests.
var (
	lookupEnv           = os.LookupEnv
	getUID              = os.Getuid
	errOut    io.Writer = os.Stderr

	notify = func(summary, body string) error {
		return exec.Command("notify-send", "-t", "5000", "-i", "dialog-warning", summary, body).Run()
	}

	listInhibitors = func(ctx context.Context) ([]byte, error) {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		return exec.CommandContext(
			cmdCtx,
			"busctl", "--system", "--timeout=5s", "--json=short", "call",
			"org.freedesktop.login1",
			"/org/freedesktop/login1",
			"org.freedesktop.login1.Manager",
			"ListInhibitors",
		).Output()
	}

	queryUserDisplay = func(ctx context.Context, uid int) (string, error) {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		out, err := exec.CommandContext(
			cmdCtx,
			"loginctl", "show-user", strconv.Itoa(uid), "-p", "Display", "--value",
		).Output()
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(out)), nil
	}

	queryLockedHint = func(ctx context.Context, session string) (string, error) {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		out, err := exec.CommandContext(
			cmdCtx,
			"loginctl", "show-session", session, "-p", "LockedHint", "--value",
		).Output()
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(out)), nil
	}

	requestSuspend = func(ctx context.Context) error {
		return exec.CommandContext(ctx, "systemctl", "suspend").Run()
	}
)

// ParseArgs validates safe-suspend CLI flags.
func ParseArgs(args []string) (requireLock bool, err error) {
	if len(args) == 0 {
		return false, nil
	}
	if len(args) == 1 && args[0] == "--require-lock" {
		return true, nil
	}
	return false, errors.New("Usage: safe-suspend [--require-lock]")
}

// ParseSleepBlockers strictly validates logind's `a(ssssuu)` JSON response and
// returns sorted unique `who` names holding a `block` lock containing `sleep`.
func ParseSleepBlockers(raw []byte) ([]string, error) {
	var envelope struct {
		Type *string           `json:"type"`
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, err
	}
	if envelope.Type == nil || *envelope.Type != "a(ssssuu)" || len(envelope.Data) != 1 {
		return nil, errors.New("invalid ListInhibitors response")
	}

	var rows []json.RawMessage
	if err := json.Unmarshal(envelope.Data[0], &rows); err != nil {
		return nil, errors.New("invalid ListInhibitors response")
	}

	seen := make(map[string]struct{})
	for _, rawRow := range rows {
		var cols []any
		if err := json.Unmarshal(rawRow, &cols); err != nil || len(cols) != 6 {
			return nil, errors.New("invalid ListInhibitors row")
		}
		what, ok0 := cols[0].(string)
		who, ok1 := cols[1].(string)
		_, ok2 := cols[2].(string)
		mode, ok3 := cols[3].(string)
		_, ok4 := cols[4].(float64)
		_, ok5 := cols[5].(float64)
		if !ok0 || !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
			return nil, errors.New("invalid ListInhibitors row")
		}
		if mode == "block" && slices.Contains(strings.Split(what, ":"), "sleep") {
			seen[who] = struct{}{}
		}
	}

	blockers := make([]string, 0, len(seen))
	for who := range seen {
		blockers = append(blockers, who)
	}
	sort.Strings(blockers)
	return blockers, nil
}

func failClosed(msg string) error {
	fmt.Fprintln(errOut, msg)
	_ = notify("Suspend Unavailable", msg)
	return &ExitError{Code: 1}
}

func exitCodeFromErr(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() > 0 {
		return ee.ExitCode()
	}
	var custom *ExitError
	if errors.As(err, &custom) && custom.Code > 0 {
		return custom.Code
	}
	return 1
}

// Run checks sleep inhibitors (and session lock when --require-lock is set)
// before requesting `systemctl suspend`.
func Run(ctx context.Context, args []string) error {
	requireLock, err := ParseArgs(args)
	if err != nil {
		return failClosed(err.Error())
	}

	raw, err := listInhibitors(ctx)
	if err != nil {
		return failClosed("Could not read sleep inhibitors; suspend was not requested.")
	}
	blockers, err := ParseSleepBlockers(raw)
	if err != nil {
		return failClosed("Could not parse sleep inhibitors; suspend was not requested.")
	}
	if len(blockers) > 0 {
		_ = notify("Suspend Blocked", strings.Join(blockers, ", ")+" is preventing sleep.")
		return &ExitError{Code: 1}
	}

	if requireLock {
		session, _ := lookupEnv("XDG_SESSION_ID")
		if session == "" {
			session, err = queryUserDisplay(ctx, getUID())
			if err != nil {
				return failClosed("Could not resolve the graphical session; suspend was not requested.")
			}
		}
		if !sessionIDRe.MatchString(session) {
			return failClosed("No valid graphical session; suspend was not requested.")
		}
		locked, err := queryLockedHint(ctx, session)
		if err != nil || locked != "yes" {
			return failClosed("Session lock was not confirmed; suspend was not requested.")
		}
	}

	if err := requestSuspend(ctx); err != nil {
		return &ExitError{Code: exitCodeFromErr(err)}
	}
	return nil
}
