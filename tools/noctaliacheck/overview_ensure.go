package noctaliacheck

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func runOverviewEnsure() error {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		return err
	}
	root, err := os.MkdirTemp("", "ov-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)

	runtime := filepath.Join(root, "rt")
	calls := filepath.Join(root, "calls")
	systemctl := filepath.Join(root, "systemd/bin/systemctl")
	if err := os.MkdirAll(filepath.Dir(systemctl), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(systemctl, []byte(fmt.Sprintf("#!%s\nprintf '%%s\\n' \"$*\" >> \"$FAKE_CALLS\"\n", bashPath)), 0o755); err != nil {
		return err
	}

	hookBytes, err := os.ReadFile(os.Getenv("NOCTALIA_OVERVIEW_ENSURE"))
	if err != nil {
		return err
	}
	actual := os.Getenv("ACTIVATION_SYSTEMCTL")
	source := string(hookBytes)
	if !strings.Contains(source, actual) {
		return fmt.Errorf("overview hook missing systemctl path %q", actual)
	}
	source = strings.ReplaceAll(source, actual, shellQuote(systemctl))
	if strings.Contains(source, actual) {
		return fmt.Errorf("overview hook still references real systemctl")
	}

	baseEnv := func(rt string) []string {
		return cloneEnv([]string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "BASH_ENV", "ENV"}, nil, map[string]string{
			"HOME":            root,
			"DRY_RUN_CMD":     "",
			"FAKE_CALLS":      calls,
			"XDG_RUNTIME_DIR": rt,
		})
	}

	// 1. Defers without a session bus.
	for _, rt := range []string{"", runtime} {
		_, stderr, code, err := runCmd(10*time.Second, bashPath, []string{"-eu", "-c", source}, baseEnv(rt), "", "")
		if err != nil || code != 0 {
			return fmt.Errorf("overview hook failed without bus (rt=%q, code=%d, err=%v): %s", rt, code, err, stderr)
		}
		if _, err := os.Stat(calls); err == nil {
			return fmt.Errorf("overview hook unexpectedly invoked systemctl without bus")
		}
	}

	// 2. Requests idempotent start when session bus exists.
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		return err
	}
	ln, err := net.Listen("unix", filepath.Join(runtime, "bus"))
	if err != nil {
		return fmt.Errorf("listen fake bus: %w", err)
	}
	defer ln.Close()

	_, stderr, code, err := runCmd(10*time.Second, bashPath, []string{"-eu", "-c", source}, baseEnv(runtime), "", "")
	if err != nil || code != 0 {
		return fmt.Errorf("overview hook failed with bus (code=%d, err=%v): %s", code, err, stderr)
	}
	gotBytes, err := os.ReadFile(calls)
	if err != nil {
		return fmt.Errorf("read fake systemctl calls: %w", err)
	}
	want := "--user --no-block start noctalia-overview.service"
	if got := strings.TrimSpace(string(gotBytes)); got != want {
		return fmt.Errorf("systemctl call mismatch: got %q want %q", got, want)
	}
	return nil
}
