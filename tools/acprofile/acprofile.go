// Package acprofile watches udev power_supply events and switches the active
// Power Profiles Daemon profile between performance (AC online) and balanced
// (on battery). Power Saver is never selected automatically.
package acprofile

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
	defaultPowerSupplyDir = "/sys/class/power_supply"
	commandTimeout        = 5 * time.Second
	maxSetAttempts        = 3
	maxScanLineSize       = 1024 * 1024
)

// Package-level seams overridden in unit tests.
var (
	lookupEnv  = os.LookupEnv
	retryDelay = 1 * time.Second

	setProfile = func(ctx context.Context, profile string) error {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		return exec.CommandContext(
			cmdCtx,
			"busctl", "--system", "set-property",
			"net.hadess.PowerProfiles",
			"/net/hadess/PowerProfiles",
			"net.hadess.PowerProfiles",
			"ActiveProfile", "s", profile,
		).Run()
	}

	startUdevMonitor = func(ctx context.Context) (io.ReadCloser, func() error, error) {
		cmd := exec.CommandContext(
			ctx,
			"stdbuf", "-oL",
			"udevadm", "monitor", "--udev", "--subsystem-match=power_supply",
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

// FindACOnlinePath returns the sysfs `online` file path for the first Mains
// power supply found in powerSupplyDir.
func FindACOnlinePath(powerSupplyDir string) (string, error) {
	entries, err := os.ReadDir(powerSupplyDir)
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		typePath := filepath.Join(powerSupplyDir, name, "type")
		data, err := os.ReadFile(typePath)
		if err != nil {
			continue
		}
		if strings.TrimSpace(string(data)) == "Mains" {
			return filepath.Join(powerSupplyDir, name, "online"), nil
		}
	}
	return "", errors.New("no AC adapter found in sysfs")
}

func setProfileWithRetry(ctx context.Context, profile string) error {
	var lastErr error
	for attempt := 0; attempt < maxSetAttempts; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := setProfile(ctx, profile); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if attempt+1 >= maxSetAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retryDelay):
		}
	}
	return lastErr
}

func readTrimmed(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// Run resolves the AC adapter sysfs path and watches udev power_supply events
// to switch between performance and balanced on AC transitions.
func Run(ctx context.Context) error {
	powerSupplyDir := defaultPowerSupplyDir
	if v, ok := lookupEnv("POWER_SUPPLY_DIR"); ok && v != "" {
		powerSupplyDir = v
	}

	acOnlinePath, err := FindACOnlinePath(powerSupplyDir)
	if err != nil {
		return err
	}
	lastOnline, err := readTrimmed(acOnlinePath)
	if err != nil {
		return err
	}

	reader, wait, err := startUdevMonitor(ctx)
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
		if !strings.HasPrefix(line, "UDEV") || !strings.Contains(line, "power_supply") {
			continue
		}
		currentOnline, err := readTrimmed(acOnlinePath)
		if err != nil || currentOnline == lastOnline {
			continue
		}
		target := "balanced"
		if currentOnline == "1" {
			target = "performance"
		}
		if err := setProfileWithRetry(ctx, target); err != nil {
			_ = reader.Close()
			_ = wait()
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("set power profile %q: %w", target, err)
		}
		lastOnline = currentOnline
	}

	scanErr := scanner.Err()
	_ = reader.Close()
	waitErr := wait()

	if ctx.Err() != nil {
		return nil
	}
	if scanErr != nil {
		return fmt.Errorf("udevadm monitor exited: %w", scanErr)
	}
	if waitErr != nil {
		return fmt.Errorf("udevadm monitor exited: %w", waitErr)
	}
	return errors.New("udevadm monitor exited")
}
