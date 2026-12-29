// Package brightnessctl adjusts internal display brightness synchronously
// via brightnessctl, shows a best-effort Noctalia OSD, and coalesces external
// monitor DDC/CI updates behind a non-blocking flock worker loop.
package brightnessctl

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// ExitError carries an exact process exit code to propagate from main.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

func (e *ExitError) Unwrap() error { return e.Err }

// Package-level seams overridden in unit tests.
var (
	lookupEnv                = os.LookupEnv
	out            io.Writer = os.Stdout
	afterDDCUnlock           = func() {}
	afterDDCLock             = func() {}

	runBrightnessSet = func(step string) error {
		return exec.Command("brightnessctl", "-q", "set", step).Run()
	}

	runBrightnessRead = func() (string, error) {
		b, err := exec.Command("brightnessctl", "-m").Output()
		if err != nil {
			return "", err
		}
		return string(b), nil
	}

	runOSD = func(target string) error {
		cmd := exec.Command("noctalia", "msg", "brightness-osd", target+"%")
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}

	runDDC = func(target string) error {
		return exec.Command("ddcutil", "setvcp", "10", target).Run()
	}
)

// ParseStep validates CLI arguments and returns the brightnessctl step.
func ParseStep(args []string) (string, error) {
	if len(args) != 1 {
		return "", errors.New("Usage: brightness-ctl <raise|lower>")
	}
	switch args[0] {
	case "raise":
		return "5%+", nil
	case "lower":
		return "5%-", nil
	default:
		return "", errors.New("Usage: brightness-ctl <raise|lower>")
	}
}

// ParseBrightnessOutput extracts the percentage value (without '%') from
// `brightnessctl -m` output.
func ParseBrightnessOutput(output string) (string, error) {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Split(line, ",")
		if len(fields) < 4 {
			return "", fmt.Errorf("unexpected brightnessctl output: %q", line)
		}
		val := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(fields[3]), "%"))
		if val == "" {
			return "", fmt.Errorf("empty brightness percentage in %q", line)
		}
		return val, nil
	}
	return "", errors.New("empty brightnessctl output")
}

// ResolveRuntimeDir returns the state directory for brightness-ctl locks and
// target file.
func ResolveRuntimeDir(lookup func(string) (string, bool)) string {
	var base string
	if v, ok := lookup("XDG_RUNTIME_DIR"); ok && v != "" {
		base = v
	} else if v, ok := lookup("XDG_CACHE_HOME"); ok && v != "" {
		base = v
	} else if v, ok := lookup("HOME"); ok && v != "" {
		base = filepath.Join(v, ".cache")
	} else {
		base = os.TempDir()
	}
	return filepath.Join(base, "brightness-ctl")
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

func writeTargetAtomic(targetFile, target string) error {
	tmpFile := targetFile + "." + strconv.Itoa(os.Getpid())
	if err := os.WriteFile(tmpFile, []byte(target+"\n"), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpFile, targetFile); err != nil {
		_ = os.Remove(tmpFile)
		return err
	}
	return nil
}

func readTarget(targetFile string) (string, error) {
	data, err := os.ReadFile(targetFile)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func isLockContended(err error) bool {
	return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
}

// Run adjusts internal brightness, updates the OSD, and syncs external DDC.
func Run(args []string) error {
	step, err := ParseStep(args)
	if err != nil {
		fmt.Fprintln(out, err.Error())
		return &ExitError{Code: 1, Err: err}
	}

	runtimeDir := ResolveRuntimeDir(lookupEnv)
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		return &ExitError{Code: 1, Err: err}
	}
	targetFile := filepath.Join(runtimeDir, "target")
	internalLockPath := filepath.Join(runtimeDir, "internal.lock")
	ddcLockPath := filepath.Join(runtimeDir, "ddc.lock")

	// Phase 1: serialize internal brightness updates and target publication.
	internalLock, err := os.OpenFile(internalLockPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return &ExitError{Code: 1, Err: err}
	}
	if err := syscall.Flock(int(internalLock.Fd()), syscall.LOCK_EX); err != nil {
		_ = internalLock.Close()
		return &ExitError{Code: 1, Err: err}
	}

	var target string
	phase1Err := func() error {
		defer func() {
			_ = syscall.Flock(int(internalLock.Fd()), syscall.LOCK_UN)
			_ = internalLock.Close()
		}()
		if err := runBrightnessSet(step); err != nil {
			return &ExitError{Code: exitCodeFromErr(err), Err: err}
		}
		raw, err := runBrightnessRead()
		if err != nil {
			return &ExitError{Code: exitCodeFromErr(err), Err: err}
		}
		parsed, err := ParseBrightnessOutput(raw)
		if err != nil {
			return &ExitError{Code: 1, Err: err}
		}
		if err := writeTargetAtomic(targetFile, parsed); err != nil {
			return &ExitError{Code: 1, Err: err}
		}
		target = parsed
		return nil
	}()
	if phase1Err != nil {
		return phase1Err
	}

	// Phase 2: best-effort display-only OSD outside both locks.
	_ = runOSD(target)

	// Phase 3: coalesce DDC writes behind a non-blocking flock worker loop.
	ddcLock, err := os.OpenFile(ddcLockPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return &ExitError{Code: 1, Err: err}
	}
	defer ddcLock.Close()

	for {
		if err := syscall.Flock(int(ddcLock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			if isLockContended(err) {
				break
			}
			return &ExitError{Code: 1, Err: err}
		}
		afterDDCLock()
		current, err := readTarget(targetFile)
		if err != nil {
			_ = syscall.Flock(int(ddcLock.Fd()), syscall.LOCK_UN)
			return &ExitError{Code: 1, Err: err}
		}
		if current == "" {
			_ = syscall.Flock(int(ddcLock.Fd()), syscall.LOCK_UN)
			break
		}
		_ = runDDC(current)
		if err := syscall.Flock(int(ddcLock.Fd()), syscall.LOCK_UN); err != nil {
			return &ExitError{Code: 1, Err: err}
		}
		afterDDCUnlock()
		latest, err := readTarget(targetFile)
		if err != nil {
			return &ExitError{Code: 1, Err: err}
		}
		if latest == current {
			break
		}
	}
	return nil
}
