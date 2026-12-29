package desktopcheck

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nixos-config/tools/simpletoml"
)

type GreeterPolicy struct {
	SettingsFile          string            `json:"settingsFile"`
	PAM                   map[string]string `json:"pam"`
	ReferencePAM          map[string]string `json:"referencePam"`
	ExpectedGreetdAuth    []string          `json:"expectedGreetdAuth"`
	Autologin             bool              `json:"autologin"`
	Binary                string            `json:"binary"`
	Command               string            `json:"command"`
	Desktops              string            `json:"desktops"`
	Frontend              string            `json:"frontend"`
	Keyring               bool              `json:"keyring"`
	Model                 string            `json:"model"`
	PasswordlessSyncUsers []string          `json:"passwordlessSyncUsers"`
	RestartIfChanged      bool              `json:"restartIfChanged"`
	SessionBinPath        string            `json:"sessionBinPath"`
	User                  string            `json:"user"`
	XKBRoot               string            `json:"xkbRoot"`
}

// PAMRows returns stripped PAM rows of the given type (e.g. "auth", "session") with inline comments removed.
func PAMRows(text, kind string) []string {
	prefix := kind + " "
	var rows []string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, prefix) {
			if idx := strings.Index(line, " #"); idx >= 0 {
				line = line[:idx]
			}
			rows = append(rows, strings.TrimSpace(line))
		}
	}
	return rows
}

func runWithTimeout(name string, args []string, env []string, timeout time.Duration) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func envSlice(base map[string]string, extra map[string]string) []string {
	merged := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		merged[k] = v
	}
	for k, v := range extra {
		merged[k] = v
	}
	out := make([]string, 0, len(merged))
	for k, v := range merged {
		out = append(out, k+"="+v)
	}
	return out
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func tableAt(root map[string]any, key string) (map[string]any, error) {
	val, ok := root[key]
	if !ok {
		return nil, fmt.Errorf("missing table %q", key)
	}
	tbl, ok := val.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%q is not a table", key)
	}
	return tbl, nil
}

// RunGreeterCheck verifies noctalia-greeter config, PAM stacks, wrapper exports, session discovery, and keymap compilation.
func RunGreeterCheck(policyPath, keymapProbePath string) error {
	raw, err := os.ReadFile(policyPath)
	if err != nil {
		return fmt.Errorf("read policy: %w", err)
	}
	var policy GreeterPolicy
	if err := json.Unmarshal(raw, &policy); err != nil {
		return fmt.Errorf("parse policy: %w", err)
	}

	bashPath, err := exec.LookPath("bash")
	if err != nil {
		return fmt.Errorf("bash not found: %w", err)
	}

	root, err := os.MkdirTemp("", "greeter-check-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)

	baseEnv := map[string]string{
		"HOME":   root,
		"PATH":   os.Getenv("PATH"),
		"LANG":   "C.UTF-8",
		"LC_ALL": "C.UTF-8",
	}

	fake := filepath.Join(root, "frontend")
	fakeScript := fmt.Sprintf("#!%s\nprintf '%%s\\n' \"$XDG_DATA_DIRS\" \"$XKB_CONFIG_ROOT\" \"$XKB_DEFAULT_MODEL\" \"$PATH\"\n", bashPath)
	if err := os.WriteFile(fake, []byte(fakeScript), 0o755); err != nil {
		return err
	}

	cmdSourceBytes, err := os.ReadFile(policy.Command)
	if err != nil {
		return fmt.Errorf("read command script: %w", err)
	}
	cmdSource := string(cmdSourceBytes)
	if !strings.Contains(cmdSource, policy.Frontend) {
		return fmt.Errorf("wrapper command does not contain frontend path %q", policy.Frontend)
	}
	scriptPath := filepath.Join(root, "session.sh")
	if err := os.WriteFile(scriptPath, []byte(strings.ReplaceAll(cmdSource, policy.Frontend, fake)), 0o644); err != nil {
		return err
	}

	runEnvironment := func(extra map[string]string) ([]string, error) {
		stdout, stderr, err := runWithTimeout(bashPath, []string{scriptPath}, envSlice(baseEnv, extra), 10*time.Second)
		if err != nil {
			return nil, fmt.Errorf("wrapper failed: %v: %s", err, stderr)
		}
		lines := splitLines(stdout)
		if len(lines) != 4 {
			return nil, fmt.Errorf("expected 4 env lines from wrapper, got %d: %q", len(lines), stdout)
		}
		return lines, nil
	}

	// 1. Password entry required to start authentication.
	settingsBytes, err := os.ReadFile(policy.SettingsFile)
	if err != nil {
		return fmt.Errorf("read settings file: %w", err)
	}
	config, err := simpletoml.Parse(string(settingsBytes))
	if err != nil {
		return fmt.Errorf("parse settings TOML: %w", err)
	}
	authTbl, err := tableAt(config, "auth")
	if err != nil {
		return err
	}
	if allow, ok := authTbl["allow_empty_password"].(bool); !ok || allow {
		return fmt.Errorf("expected auth.allow_empty_password == false, got %#v", authTbl["allow_empty_password"])
	}
	sessionTbl, err := tableAt(config, "session")
	if err != nil {
		return err
	}
	if sessionTbl["default"] != "umbriel" {
		return fmt.Errorf("expected session.default == umbriel, got %#v", sessionTbl["default"])
	}
	keyboardTbl, err := tableAt(config, "keyboard")
	if err != nil {
		return err
	}
	if keyboardTbl["layout"] != "us-umlauts" {
		return fmt.Errorf("expected keyboard.layout == us-umlauts, got %#v", keyboardTbl["layout"])
	}
	if keyboardTbl["options"] != "lv3:ralt_switch" {
		return fmt.Errorf("expected keyboard.options == lv3:ralt_switch, got %#v", keyboardTbl["options"])
	}
	if _, ok := config["user"]; ok {
		return fmt.Errorf("config must not pin user")
	}
	if _, ok := config["appearance"]; ok {
		return fmt.Errorf("config must not pin appearance")
	}

	// 2. Non-greetd PAM stacks and safe session defaults unchanged.
	for name, text := range policy.PAM {
		if name != "greetd" && text != policy.ReferencePAM[name] {
			return fmt.Errorf("non-greetd PAM stack changed: %s", name)
		}
	}
	if !policy.Keyring {
		return fmt.Errorf("expected keyring == true")
	}
	if len(policy.PasswordlessSyncUsers) != 0 {
		return fmt.Errorf("expected passwordlessSyncUsers == [], got %v", policy.PasswordlessSyncUsers)
	}
	if policy.Autologin {
		return fmt.Errorf("expected autologin == false")
	}
	if policy.RestartIfChanged {
		return fmt.Errorf("expected restartIfChanged == false")
	}
	if policy.User != "greeter" {
		return fmt.Errorf("expected user == greeter, got %q", policy.User)
	}

	// 3. Greetd auth requires password then caches token for keyring.
	authRows := PAMRows(policy.PAM["greetd"], "auth")
	if !slices.Equal(authRows, policy.ExpectedGreetdAuth) {
		return fmt.Errorf("greetd auth mismatch:\ngot:  %v\nwant: %v", authRows, policy.ExpectedGreetdAuth)
	}
	forbidden := []string{"nullok", "pam_permit", "pam_fprintd", "substack", "include"}
	for _, row := range authRows {
		for _, word := range forbidden {
			if strings.Contains(row, word) {
				return fmt.Errorf("forbidden token %q in greetd auth row %q", word, row)
			}
		}
	}
	if !slices.Contains(PAMRows(policy.ReferencePAM["greetd"], "auth"), "auth substack login") {
		return fmt.Errorf("reference greetd auth missing 'auth substack login'")
	}

	// 4. Greetd account, password, and session stacks remain unchanged.
	for _, kind := range []string{"account", "password", "session"} {
		got := PAMRows(policy.PAM["greetd"], kind)
		want := PAMRows(policy.ReferencePAM["greetd"], kind)
		if !slices.Equal(got, want) {
			return fmt.Errorf("greetd %s stack changed:\ngot:  %v\nwant: %v", kind, got, want)
		}
	}
	if !slices.Contains(PAMRows(policy.PAM["greetd"], "session"), "session include login") {
		return fmt.Errorf("greetd session missing 'session include login'")
	}
	hasKeyringAutoStart := false
	for _, row := range PAMRows(policy.PAM["login"], "session") {
		if strings.Contains(row, "pam_gnome_keyring.so auto_start") {
			hasKeyringAutoStart = true
			break
		}
	}
	if !hasKeyringAutoStart {
		return fmt.Errorf("login session missing 'pam_gnome_keyring.so auto_start'")
	}

	// 5. Wrapper exports scoped session and custom keyboard paths.
	lines, err := runEnvironment(nil)
	if err != nil {
		return err
	}
	data, xkb, model, pathVal := lines[0], lines[1], lines[2], lines[3]
	wantData := policy.Desktops + "/share:/run/current-system/sw/share:/usr/local/share:/usr/share"
	if data != wantData {
		return fmt.Errorf("XDG_DATA_DIRS mismatch: got %q want %q", data, wantData)
	}
	if xkb != policy.XKBRoot {
		return fmt.Errorf("XKB_CONFIG_ROOT mismatch: got %q want %q", xkb, policy.XKBRoot)
	}
	if model != policy.Model {
		return fmt.Errorf("XKB_DEFAULT_MODEL mismatch: got %q want %q", model, policy.Model)
	}
	wantPath := policy.SessionBinPath + ":" + baseEnv["PATH"]
	if pathVal != wantPath {
		return fmt.Errorf("PATH mismatch: got %q want %q", pathVal, wantPath)
	}
	if !isRegularFile(filepath.Join(xkb, "symbols/us-umlauts")) {
		return fmt.Errorf("missing symbols/us-umlauts under %s", xkb)
	}
	foundStartUmbriel := false
	for _, dir := range strings.Split(policy.SessionBinPath, ":") {
		if isRegularFile(filepath.Join(dir, "start-umbriel")) {
			foundStartUmbriel = true
			break
		}
	}
	if !foundStartUmbriel {
		return fmt.Errorf("start-umbriel not found in sessionBinPath %q", policy.SessionBinPath)
	}

	// 6. Wrapper preserves existing XDG_DATA_DIRS and overrides wrong XKB_CONFIG_ROOT.
	overrideLines, err := runEnvironment(map[string]string{
		"XDG_DATA_DIRS":   "/fixture/data:/fixture/share",
		"XKB_CONFIG_ROOT": "/wrong",
	})
	if err != nil {
		return err
	}
	wantOverrideData := policy.Desktops + "/share:/fixture/data:/fixture/share"
	if overrideLines[0] != wantOverrideData {
		return fmt.Errorf("override XDG_DATA_DIRS mismatch: got %q want %q", overrideLines[0], wantOverrideData)
	}
	if overrideLines[1] != policy.XKBRoot {
		return fmt.Errorf("override XKB_CONFIG_ROOT mismatch: got %q want %q", overrideLines[1], policy.XKBRoot)
	}

	// 7. Installed binary discovers Umbriel without display or authentication.
	stdout, stderr, err := runWithTimeout(policy.Binary, []string{"sessions"}, envSlice(baseEnv, map[string]string{
		"XDG_DATA_DIRS": data,
		"PATH":          pathVal,
	}), 10*time.Second)
	if err != nil {
		return fmt.Errorf("greeter sessions command failed: %v: %s", err, stderr)
	}
	if !slices.Contains(splitLines(stdout), "Umbriel") {
		return fmt.Errorf("Umbriel not found in sessions output: %q", stdout)
	}
	desktopBytes, err := os.ReadFile(filepath.Join(policy.Desktops, "share/wayland-sessions/umbriel.desktop"))
	if err != nil {
		return fmt.Errorf("read umbriel.desktop: %w", err)
	}
	if !strings.Contains(string(desktopBytes), "Name=Umbriel") {
		return fmt.Errorf("umbriel.desktop missing Name=Umbriel")
	}

	// 8. Real custom keymap compiles without any device.
	layout, _ := keyboardTbl["layout"].(string)
	variant, _ := keyboardTbl["variant"].(string)
	options, _ := keyboardTbl["options"].(string)
	_, stderr, err = runWithTimeout(keymapProbePath, nil, envSlice(baseEnv, map[string]string{
		"XKB_CONFIG_ROOT":   xkb,
		"XKB_DEFAULT_MODEL": model,
		"GREETER_LAYOUT":    layout,
		"GREETER_VARIANT":   variant,
		"GREETER_OPTIONS":   options,
	}), 10*time.Second)
	if err != nil {
		return fmt.Errorf("keymap probe failed: %v: %s", err, stderr)
	}

	return nil
}
