// Package bluetoothac watches UPower AC adapter events and powers on
// Bluetooth whenever AC transitions online (keeping power-on-boot off to save
// battery when starting unplugged).
package bluetoothac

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
	commandTimeout     = 5 * time.Second
	bluetoothTimeout   = 10 * time.Second
	maxPowerOnAttempts = 5
	maxScanLineSize    = 1024 * 1024
)

// Package-level seams overridden in unit tests.
var (
	retryDelay = 2 * time.Second

	listUPowerDevices = func(ctx context.Context) (string, error) {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		out, err := exec.CommandContext(cmdCtx, "upower", "-e").Output()
		if err != nil {
			return "", err
		}
		return string(out), nil
	}

	inspectUPowerDevice = func(ctx context.Context, device string) (string, error) {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		out, err := exec.CommandContext(cmdCtx, "upower", "-i", device).Output()
		if err != nil {
			return "", err
		}
		return string(out), nil
	}

	powerOnBluetooth = func(ctx context.Context) error {
		cmdCtx, cancel := context.WithTimeout(ctx, bluetoothTimeout)
		defer cancel()
		return exec.CommandContext(cmdCtx, "bluetoothctl", "--timeout", "5", "power", "on").Run()
	}

	startUPowerMonitor = func(ctx context.Context) (io.ReadCloser, func() error, error) {
		cmd := exec.CommandContext(ctx, "stdbuf", "-oL", "upower", "--monitor-detail")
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

// ParseACDevice returns the first UPower line-power device path from `upower -e`.
func ParseACDevice(output string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.Contains(trimmed, "/line_power_") {
			return trimmed, true
		}
	}
	return "", false
}

// ParseOnline parses an `online: yes|no` line from `upower -i` or monitor output.
func ParseOnline(output string) (bool, bool) {
	for _, line := range strings.Split(output, "\n") {
		_, after, ok := strings.Cut(line, "online:")
		if !ok {
			continue
		}
		fields := strings.Fields(after)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "yes":
			return true, true
		case "no":
			return false, true
		}
	}
	return false, false
}

func powerOnWithRetry(ctx context.Context) {
	for attempt := 0; attempt < maxPowerOnAttempts; attempt++ {
		if ctx.Err() != nil {
			return
		}
		if err := powerOnBluetooth(ctx); err == nil {
			return
		}
		if attempt+1 >= maxPowerOnAttempts {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryDelay):
		}
	}
}

// Run finds the AC adapter in UPower, enables Bluetooth if currently online,
// and watches `upower --monitor-detail` for offline-to-online transitions.
func Run(ctx context.Context) error {
	devices, err := listUPowerDevices(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	acDevice, ok := ParseACDevice(devices)
	if !ok {
		return errors.New("no AC adapter device found in UPower")
	}

	lastOnline := false
	if info, err := inspectUPowerDevice(ctx, acDevice); err == nil {
		if online, found := ParseOnline(info); found {
			lastOnline = online
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	if lastOnline {
		powerOnWithRetry(ctx)
	}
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

	monitoringDevice := false
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), maxScanLineSize)
	for scanner.Scan() {
		line := scanner.Text()
		if _, after, ok := strings.Cut(line, "device changed:"); ok {
			currentDevice := strings.TrimSpace(after)
			monitoringDevice = currentDevice == acDevice
			continue
		}
		if !monitoringDevice {
			continue
		}
		online, ok := ParseOnline(line)
		if !ok {
			continue
		}
		if online && !lastOnline {
			powerOnWithRetry(ctx)
		}
		lastOnline = online
	}

	scanErr := scanner.Err()
	_ = reader.Close()
	waitErr := wait()

	if ctx.Err() != nil {
		return nil
	}
	if scanErr != nil {
		return fmt.Errorf("upower monitor exited: %w", scanErr)
	}
	if waitErr != nil {
		return fmt.Errorf("upower monitor exited: %w", waitErr)
	}
	return errors.New("upower monitor exited")
}
