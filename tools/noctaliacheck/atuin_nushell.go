package noctaliacheck

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var atuinSourceRe = regexp.MustCompile(`(?m)^source ([^\n]*atuin-nushell-config\.nu)\s*$`)

type nuKeybinding struct {
	Name     string   `json:"name"`
	Modifier string   `json:"modifier"`
	Keycode  string   `json:"keycode"`
	Mode     []string `json:"mode"`
}

func runAtuinNushell() error {
	configPath := os.Getenv("NU_MANAGED_CONFIG")
	nuCLI := os.Getenv("NUSHELL_CLI")
	configBytes, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	matches := atuinSourceRe.FindAllStringSubmatch(string(configBytes), -1)
	if len(matches) != 1 {
		return fmt.Errorf("expected 1 atuin source line, found %d", len(matches))
	}
	integration := strings.Trim(matches[0][1], `"'`)
	if !isRegularFile(integration) {
		return fmt.Errorf("atuin integration file missing: %s", integration)
	}

	root, err := os.MkdirTemp("", "atuin-nu-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	for _, name := range []string{"config", "data", "state", "atuin"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			return err
		}
	}
	env := cloneEnv(nil, []string{"ATUIN_"}, map[string]string{
		"HOME":             root,
		"XDG_CONFIG_HOME":  filepath.Join(root, "config"),
		"XDG_DATA_HOME":    filepath.Join(root, "data"),
		"XDG_STATE_HOME":   filepath.Join(root, "state"),
		"ATUIN_CONFIG_DIR": filepath.Join(root, "atuin"),
		"NO_COLOR":         "1",
		"TERM":             "dumb",
	})
	code := fmt.Sprintf("$env.config.keybindings = []\nsource %q\n$env.config.keybindings | to json --raw", integration)
	stdout, stderr, exitCode, err := runCmd(20*time.Second, nuCLI, []string{"--no-config-file", "--no-history", "-c", code}, env, "", "")
	if err != nil {
		return err
	}
	if exitCode != 0 {
		return fmt.Errorf("nu exited %d: %s", exitCode, stderr)
	}
	if strings.Contains(stderr, "invalid_config") {
		return fmt.Errorf("invalid_config reported in stderr: %s", stderr)
	}

	var bindings []nuKeybinding
	if err := json.Unmarshal([]byte(stdout), &bindings); err != nil {
		return fmt.Errorf("parse keybindings JSON: %w", err)
	}
	seenNames := make(map[string]bool, len(bindings))
	byKey := make(map[string]nuKeybinding, len(bindings))
	for _, b := range bindings {
		if seenNames[b.Name] {
			return fmt.Errorf("duplicate binding name %q", b.Name)
		}
		seenNames[b.Name] = true
		byKey[b.Keycode] = b
		for _, mode := range []string{"emacs", "vi_normal", "vi_insert"} {
			if !slices.Contains(b.Mode, mode) {
				return fmt.Errorf("binding %q missing mode %q (got %v)", b.Name, mode, b.Mode)
			}
		}
	}
	if len(bindings) != 2 {
		return fmt.Errorf("expected 2 bindings, got %d", len(bindings))
	}
	if byKey["char_r"].Modifier != "control" {
		return fmt.Errorf("char_r modifier mismatch: got %q", byKey["char_r"].Modifier)
	}
	if byKey["up"].Modifier != "none" {
		return fmt.Errorf("up modifier mismatch: got %q", byKey["up"].Modifier)
	}
	return nil
}
