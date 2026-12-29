// Package lidmonitor watches UPower LidIsClosed D-Bus events, reads the
// authoritative lid state from ACPI procfs (falling back to UPower), manages
// the /run/fprintd-lid-closed flag file, and stops fprintd when the lid closes.
package lidmonitor

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

const (
	defaultFlagPath = "/run/fprintd-lid-closed"
	defaultProcDir  = "/proc/acpi/button/lid"
	commandTimeout  = 5 * time.Second
	maxScanLineSize = 1024 * 1024
)

// Package-level seams overridden in unit tests.
var (
	lookupEnv           = os.LookupEnv
	out       io.Writer = os.Stdout

	getUPowerLidIsClosed = func(ctx context.Context) (string, error) {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		output, err := exec.CommandContext(
			cmdCtx,
			"busctl", "--system", "get-property",
			"org.freedesktop.UPower",
			"/org/freedesktop/UPower",
			"org.freedesktop.UPower",
			"LidIsClosed",
		).Output()
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(output)), nil
	}

	stopFprintd = func(ctx context.Context) error {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		return exec.CommandContext(cmdCtx, "systemctl", "stop", "fprintd.service").Run()
	}

	startUPowerMonitor = func(ctx context.Context) (io.ReadCloser, func() error, error) {
		cmd := exec.CommandContext(
			ctx,
			"stdbuf", "-oL",
			"gdbus", "monitor", "--system",
			"--dest", "org.freedesktop.UPower",
			"--object-path", "/org/freedesktop/UPower",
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
)

// ParseProcLidState parses an ACPI `/proc/acpi/button/lid/*/state` file.
func ParseProcLidState(content string) (string, bool) {
	fields := strings.Fields(content)
	if len(fields) < 2 {
		return "", false
	}
	if fields[1] == "open" || fields[1] == "closed" {
		return fields[1], true
	}
	return "", false
}

// CheckLidState reads authoritative lid state from ACPI procfs, falling back
// to UPower's LidIsClosed D-Bus property, and finally "open".
func CheckLidState(ctx context.Context, procDir string) string {
	paths, _ := filepath.Glob(filepath.Join(procDir, "*", "state"))
	sort.Strings(paths)
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if state, ok := ParseProcLidState(string(data)); ok {
			return state
		}
	}

	if prop, err := getUPowerLidIsClosed(ctx); err == nil {
		switch strings.TrimSpace(prop) {
		case "b true":
			return "closed"
		case "b false":
			return "open"
		}
	}
	return "open"
}

type syncer struct {
	flagPath      string
	procDir       string
	previousState string
}

func (s *syncer) sync(ctx context.Context) {
	current := CheckLidState(ctx, s.procDir)
	if current == s.previousState {
		return
	}
	fmt.Fprintf(out, "Lid state changed: %s\n", current)
	if current == "closed" {
		fmt.Fprintln(out, "Lid closed - creating flag file and stopping fprintd")
		_ = os.WriteFile(s.flagPath, nil, 0o644)
		_ = stopFprintd(ctx)
	} else {
		fmt.Fprintln(out, "Lid opened - removing flag file")
		err := os.Remove(s.flagPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "lidmonitor: remove flag: %v\n", err)
		}
	}
	s.previousState = current
}

func envOrDefault(key, fallback string) string {
	if val, ok := lookupEnv(key); ok && val != "" {
		return val
	}
	return fallback
}

// Run syncs the initial lid state and watches UPower LidIsClosed D-Bus events.
func Run(ctx context.Context) error {
	s := &syncer{
		flagPath: envOrDefault("LID_CLOSED_FLAG", defaultFlagPath),
		procDir:  envOrDefault("LID_PROC_DIR", defaultProcDir),
	}
	s.sync(ctx)
	if ctx.Err() != nil {
		return nil
	}

	reader, wait, err := startUPowerMonitor(ctx)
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
		if !strings.Contains(line, "LidIsClosed") && !strings.Contains(line, "is owned by") {
			continue
		}
		s.sync(ctx)
	}

	scanErr := scanner.Err()
	_ = reader.Close()
	waitErr := wait()

	if ctx.Err() != nil {
		return nil
	}
	if scanErr != nil {
		return fmt.Errorf("upower dbus monitor exited: %w", scanErr)
	}
	if waitErr != nil {
		return fmt.Errorf("upower dbus monitor exited: %w", waitErr)
	}
	return errors.New("upower dbus monitor exited")
}
