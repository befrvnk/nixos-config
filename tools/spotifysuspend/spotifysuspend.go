// Package spotifysuspend watches org.freedesktop.login1.Manager.PrepareForSleep
// on the system D-Bus to pause Spotify before suspend and resume it after wake
// if it was playing.
package spotifysuspend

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
	commandTimeout  = 5 * time.Second
	maxScanLineSize = 1024 * 1024
)

// MonitorArgs are passed to stdbuf to watch login1 PrepareForSleep on the
// system bus (the previous shell watcher mistakenly used --user).
var MonitorArgs = []string{
	"-oL",
	"gdbus", "monitor", "--system",
	"--dest", "org.freedesktop.login1",
	"--object-path", "/org/freedesktop/login1",
}

// Package-level seams overridden in unit tests.
var (
	resumeDelay = 2 * time.Second

	startSleepMonitor = func(ctx context.Context) (io.ReadCloser, func() error, error) {
		cmd := exec.CommandContext(ctx, "stdbuf", MonitorArgs...)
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

	spotifyStatus = func(ctx context.Context) (string, error) {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		out, err := exec.CommandContext(cmdCtx, "playerctl", "-p", "spotify", "status").Output()
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(out)), nil
	}

	spotifyControl = func(ctx context.Context, action string) error {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		return exec.CommandContext(cmdCtx, "playerctl", "-p", "spotify", action).Run()
	}
)

// ParsePrepareForSleep parses a gdbus PrepareForSleep signal line.
func ParsePrepareForSleep(line string) (sleeping bool, ok bool) {
	if !strings.Contains(line, "PrepareForSleep") {
		return false, false
	}
	if strings.Contains(line, "(true") {
		return true, true
	}
	if strings.Contains(line, "(false") {
		return false, true
	}
	return false, false
}

// Run monitors PrepareForSleep on the system bus, pausing Spotify when playing
// before sleep and resuming after resumeDelay on wake.
func Run(ctx context.Context) error {
	reader, wait, err := startSleepMonitor(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}

	wasPlaying := false
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), maxScanLineSize)
	for scanner.Scan() {
		sleeping, ok := ParsePrepareForSleep(scanner.Text())
		if !ok {
			continue
		}
		if sleeping {
			if status, err := spotifyStatus(ctx); err == nil && status == "Playing" {
				_ = spotifyControl(ctx, "pause")
				wasPlaying = true
			} else {
				wasPlaying = false
			}
			continue
		}
		if wasPlaying {
			select {
			case <-ctx.Done():
				_ = reader.Close()
				_ = wait()
				return nil
			case <-time.After(resumeDelay):
			}
			_ = spotifyControl(ctx, "play")
			wasPlaying = false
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
