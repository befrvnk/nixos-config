// Package onepasslock watches org.freedesktop.login1.Manager.PrepareForSleep
// on the system D-Bus and calls 1Password's Lock method on the session bus
// before sleep so its SSH keys require another unlock after resume.
package onepasslock

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const (
	lockTimeout     = 6 * time.Second
	maxScanLineSize = 1024 * 1024
)

// Package-level seams overridden in unit tests.
var (
	errOut io.Writer = os.Stderr

	startSleepMonitor = func(ctx context.Context) (io.ReadCloser, func() error, error) {
		cmd := exec.CommandContext(
			ctx,
			"stdbuf", "-oL",
			"gdbus", "monitor", "--system",
			"--dest", "org.freedesktop.login1",
			"--object-path", "/org/freedesktop/login1",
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

	lockOnePassword = func(ctx context.Context) error {
		cmdCtx, cancel := context.WithTimeout(ctx, lockTimeout)
		defer cancel()
		return exec.CommandContext(
			cmdCtx,
			"busctl", "--user", "--timeout=5", "call",
			"com.onepassword.OnePassword",
			"/com/onepassword/onepassword",
			"com.onepassword.OnePassword",
			"Lock",
		).Run()
	}
)

// IsPrepareForSleepTrue reports whether a gdbus line indicates entering sleep.
func IsPrepareForSleepTrue(line string) bool {
	return strings.Contains(line, "PrepareForSleep") && strings.Contains(line, "(true")
}

// Run monitors PrepareForSleep on the system bus and locks 1Password on sleep.
func Run(ctx context.Context) error {
	reader, wait, err := startSleepMonitor(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}

	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), maxScanLineSize)
	for scanner.Scan() {
		if !IsPrepareForSleepTrue(scanner.Text()) {
			continue
		}
		if err := lockOnePassword(ctx); err != nil {
			fmt.Fprintf(errOut, "1password-lock-on-suspend: could not lock 1Password: %v\n", err)
		}
	}

	scanErr := scanner.Err()
	_ = reader.Close()
	waitErr := wait()

	if ctx.Err() != nil {
		return nil
	}
	if scanErr != nil {
		return fmt.Errorf("login1 sleep monitor exited: %w", scanErr)
	}
	if waitErr != nil {
		return fmt.Errorf("login1 sleep monitor exited: %w", waitErr)
	}
	return errors.New("login1 sleep monitor exited")
}
