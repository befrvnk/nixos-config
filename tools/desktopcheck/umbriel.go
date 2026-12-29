package desktopcheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	rolePlaceholderRe = regexp.MustCompile(`colors\.([a-z_0-9]+)\.default\.hex_stripped`)
	fKeyRe            = regexp.MustCompile(`^F[0-9]+$`)
	execStartUmbriel  = regexp.MustCompile(`exec (\S+)/bin/start-umbriel`)
)

type UmbrielKeybind struct {
	Action          string `json:"action"`
	Repeat          *bool  `json:"repeat,omitempty"`
	AllowWhenLocked *bool  `json:"allow_when_locked,omitempty"`
}

type UmbrielPolicy struct {
	Config             string            `json:"config"`
	ConfigHome         string            `json:"configHome"`
	Settings           map[string]any    `json:"settings"`
	Launcher           string            `json:"launcher"`
	Package            string            `json:"package"`
	Source             string            `json:"source"`
	OriginalBindings   []string          `json:"originalBindings"`
	NoctorTemplate     map[string]any    `json:"noctorTemplate"`
	Native             string            `json:"native"`
	Sessions           string            `json:"sessions"`
	SafeSuspend        string            `json:"safeSuspend"`
	OverviewConditions []string          `json:"overviewConditions"`
	Portal             string            `json:"portal"`
	PortalRouting      map[string]string `json:"portalRouting"`
	Coreutils          string            `json:"coreutils"`
	Systemd            string            `json:"systemd"`
	HomeVars           string            `json:"homeVars"`
}

func nestedMap(m map[string]any, keys ...string) (map[string]any, error) {
	cur := m
	for _, k := range keys {
		raw, ok := cur[k]
		if !ok {
			return nil, fmt.Errorf("missing key %q", strings.Join(keys, "."))
		}
		next, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("key %q is not an object", k)
		}
		cur = next
	}
	return cur, nil
}

func nestedString(m map[string]any, keys ...string) (string, error) {
	parent, err := nestedMap(m, keys[:len(keys)-1]...)
	if err != nil {
		return "", err
	}
	leaf := keys[len(keys)-1]
	val, ok := parent[leaf].(string)
	if !ok {
		return "", fmt.Errorf("key %q is not a string", strings.Join(keys, "."))
	}
	return val, nil
}

func nestedBool(m map[string]any, keys ...string) (bool, error) {
	parent, err := nestedMap(m, keys[:len(keys)-1]...)
	if err != nil {
		return false, err
	}
	leaf := keys[len(keys)-1]
	val, ok := parent[leaf].(bool)
	if !ok {
		return false, fmt.Errorf("key %q is not a bool", strings.Join(keys, "."))
	}
	return val, nil
}

func nestedNumber(m map[string]any, keys ...string) (float64, error) {
	parent, err := nestedMap(m, keys[:len(keys)-1]...)
	if err != nil {
		return 0, err
	}
	leaf := keys[len(keys)-1]
	val, ok := parent[leaf].(float64)
	if !ok {
		return 0, fmt.Errorf("key %q is not a number", strings.Join(keys, "."))
	}
	return val, nil
}

func parseKeybinds(settings map[string]any) (map[string]UmbrielKeybind, error) {
	raw, ok := settings["keybinds"]
	if !ok {
		return nil, fmt.Errorf("missing settings.keybinds")
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var binds map[string]UmbrielKeybind
	if err := json.Unmarshal(data, &binds); err != nil {
		return nil, fmt.Errorf("parse keybinds: %w", err)
	}
	return binds, nil
}

// ValidateUmbrielBindings checks keybind preservation, hardware paths, and Alt+Tab policy.
func ValidateUmbrielBindings(policy UmbrielPolicy) error {
	binds, err := parseKeybinds(policy.Settings)
	if err != nil {
		return err
	}

	wantKeys := make(map[string]bool, len(policy.OriginalBindings)+2)
	for _, name := range policy.OriginalBindings {
		wantKeys[strings.ReplaceAll(name, "WheelScroll", "Wheel")] = true
	}
	wantKeys["Alt+Tab"] = true
	wantKeys["Mod+Shift+D"] = true

	if len(binds) != len(wantKeys) {
		return fmt.Errorf("keybind count mismatch: got %d want %d", len(binds), len(wantKeys))
	}
	for k := range wantKeys {
		if _, ok := binds[k]; !ok {
			return fmt.Errorf("missing expected keybind %q", k)
		}
	}
	for k := range binds {
		if !wantKeys[k] {
			return fmt.Errorf("unexpected extra keybind %q", k)
		}
		if fKeyRe.MatchString(k) {
			return fmt.Errorf("unexpected F-key binding %q", k)
		}
	}

	if !strings.Contains(binds["Mod+Shift+S"].Action, policy.SafeSuspend) {
		return fmt.Errorf("Mod+Shift+S action %q missing safeSuspend %q", binds["Mod+Shift+S"].Action, policy.SafeSuspend)
	}
	if !strings.Contains(binds["Mod+Shift+X"].Action, "session") {
		return fmt.Errorf("Mod+Shift+X action %q missing session", binds["Mod+Shift+X"].Action)
	}
	volAction := binds["XF86AudioRaiseVolume"].Action
	if !strings.Contains(volAction, "volume-up") || !strings.Contains(volAction, "5%") {
		return fmt.Errorf("XF86AudioRaiseVolume action %q missing volume-up / 5%%", volAction)
	}
	if !strings.Contains(binds["XF86MonBrightnessUp"].Action, "brightness-ctl") {
		return fmt.Errorf("XF86MonBrightnessUp action %q missing brightness-ctl", binds["XF86MonBrightnessUp"].Action)
	}
	if binds["Mod+Shift+D"].Action != "output-toggle eDP-1" {
		return fmt.Errorf("Mod+Shift+D action mismatch: got %q", binds["Mod+Shift+D"].Action)
	}
	for i := 1; i <= 9; i++ {
		key := fmt.Sprintf("Mod+%d", i)
		want := fmt.Sprintf("workspace-switch %d", i)
		if binds[key].Action != want {
			return fmt.Errorf("%s action mismatch: got %q want %q", key, binds[key].Action, want)
		}
	}

	altTab := binds["Alt+Tab"]
	wantAltTab := "spawn " + policy.Native + " msg window-switcher"
	if altTab.Action != wantAltTab {
		return fmt.Errorf("Alt+Tab action mismatch: got %q want %q", altTab.Action, wantAltTab)
	}
	if altTab.Repeat == nil || *altTab.Repeat {
		return fmt.Errorf("Alt+Tab must set repeat=false")
	}
	if altTab.AllowWhenLocked != nil && *altTab.AllowWhenLocked {
		return fmt.Errorf("Alt+Tab must not allow_when_locked")
	}
	if _, ok := binds["Alt+Shift+Tab"]; ok {
		return fmt.Errorf("Alt+Shift+Tab must not be bound")
	}
	return nil
}

// ValidateUmbrielLayout checks layout, appearance, overview, colors, keyboard, and autostart policy.
func ValidateUmbrielLayout(settings map[string]any) error {
	if mode, err := nestedString(settings, "layout", "mode"); err != nil || mode != "scrolling" {
		return fmt.Errorf("layout.mode mismatch: %q (%v)", mode, err)
	}
	if gap, err := nestedNumber(settings, "layout", "gap"); err != nil || gap != 12 {
		return fmt.Errorf("layout.gap mismatch: %v (%v)", gap, err)
	}
	if r, err := nestedNumber(settings, "appearance", "corner_radius"); err != nil || r != 16 {
		return fmt.Errorf("appearance.corner_radius mismatch: %v (%v)", r, err)
	}
	if bw, err := nestedNumber(settings, "appearance", "border_width"); err != nil || bw != 4 {
		return fmt.Errorf("appearance.border_width mismatch: %v (%v)", bw, err)
	}
	if wp, err := nestedBool(settings, "overview", "workspace_wallpaper"); err != nil || wp {
		return fmt.Errorf("overview.workspace_wallpaper must be false (got %v, %v)", wp, err)
	}
	if blur, err := nestedBool(settings, "overview", "background_blur"); err != nil || blur {
		return fmt.Errorf("overview.background_blur must be false (got %v, %v)", blur, err)
	}
	if bg, err := nestedString(settings, "colors", "overview", "workspace_background"); err != nil || bg != "#00000000" {
		return fmt.Errorf("colors.overview.workspace_background mismatch: %q (%v)", bg, err)
	}
	if _, ok := settings["events"]; ok {
		return fmt.Errorf("settings.events must not be set")
	}
	if layout, err := nestedString(settings, "input", "keyboard", "layout"); err != nil || layout != "us-umlauts" {
		return fmt.Errorf("input.keyboard.layout mismatch: %q (%v)", layout, err)
	}
	general, err := nestedMap(settings, "general")
	if err != nil {
		return err
	}
	rawStartup, ok := general["autostart"].([]any)
	if !ok {
		return fmt.Errorf("general.autostart is not a list")
	}
	if len(rawStartup) != 1 {
		return fmt.Errorf("expected 1 autostart entry, got %d", len(rawStartup))
	}
	startup := make([]string, len(rawStartup))
	for i, item := range rawStartup {
		s, ok := item.(string)
		if !ok {
			return fmt.Errorf("general.autostart[%d] is not a string", i)
		}
		startup[i] = s
	}
	scriptBytes, err := os.ReadFile(startup[0])
	if err != nil {
		return fmt.Errorf("read autostart script %s: %w", startup[0], err)
	}
	script := string(scriptBytes)
	if !strings.Contains(script, "pw-loopback") || !strings.Contains(script, "timeout 0.5") {
		return fmt.Errorf("autostart script missing pw-loopback or timeout 0.5")
	}
	joined := strings.Join(startup, " ")
	if strings.Contains(joined, "xwayland-satellite") || strings.Contains(joined, "noctalia") {
		return fmt.Errorf("autostart must not include xwayland-satellite or noctalia: %q", joined)
	}
	return nil
}

// ValidatePortalConfig checks umbriel.portal interfaces and desktop routing.
func ValidatePortalConfig(portalPath string, routing map[string]string) error {
	textBytes, err := os.ReadFile(filepath.Join(portalPath, "share/xdg-desktop-portal/portals/umbriel.portal"))
	if err != nil {
		return err
	}
	text := string(textBytes)
	for _, iface := range []string{"InputCapture", "ScreenCast", "Screenshot"} {
		name := "org.freedesktop.impl.portal." + iface
		if !strings.Contains(text, name) {
			return fmt.Errorf("umbriel.portal missing interface %s", name)
		}
		if routing[name] != "umbriel" {
			return fmt.Errorf("portalRouting[%s] mismatch: got %q want umbriel", name, routing[name])
		}
	}
	if routing["org.freedesktop.impl.portal.Settings"] != "gtk" {
		return fmt.Errorf("portalRouting[Settings] mismatch: got %q want gtk", routing["org.freedesktop.impl.portal.Settings"])
	}
	if !strings.Contains(text, "UseIn=umbriel") {
		return fmt.Errorf("umbriel.portal missing UseIn=umbriel")
	}
	return nil
}

type launcherFixtureResult struct {
	exitCode int
	stdout   string
	stderr   string
	events   []string
	hmValue  string
	xkbRoot  string
	args     []string
}

func runLauncherFixture(root string, bashPath string, policy UmbrielPolicy, baseEnv map[string]string, profile bool, real bool) (launcherFixtureResult, error) {
	fxDir, err := os.MkdirTemp(root, "launcher-*")
	if err != nil {
		return launcherFixtureResult{}, err
	}
	profiles := filepath.Join(fxDir, "profiles")
	eventsPath := filepath.Join(fxDir, "events")

	idBin := filepath.Join(policy.Coreutils, "bin/id")
	userOut, _, err := runWithTimeout(idBin, []string{"-un"}, envSlice(baseEnv, nil), 10*time.Second)
	if err != nil {
		return launcherFixtureResult{}, fmt.Errorf("id -un failed: %w", err)
	}
	user := strings.TrimSpace(userOut)

	if profile {
		hmFile := filepath.Join(profiles, user, "etc/profile.d/hm-session-vars.sh")
		if err := os.MkdirAll(filepath.Dir(hmFile), 0o755); err != nil {
			return launcherFixtureResult{}, err
		}
		var contents string
		if real {
			data, err := os.ReadFile(policy.HomeVars)
			if err != nil {
				return launcherFixtureResult{}, err
			}
			contents = string(data)
		}
		if err := os.WriteFile(hmFile, []byte(contents+"\nexport FIXTURE_HM_VALUE=loaded\n"), 0o644); err != nil {
			return launcherFixtureResult{}, err
		}
	}

	fakeSystemctl := filepath.Join(fxDir, "systemd/bin/systemctl")
	if err := os.MkdirAll(filepath.Dir(fakeSystemctl), 0o755); err != nil {
		return launcherFixtureResult{}, err
	}
	systemctlScript := fmt.Sprintf("#!%s\nprintf 'systemctl %%s\\n' \"$*\" >> \"$FIXTURE_EVENTS\"\n", bashPath)
	if err := os.WriteFile(fakeSystemctl, []byte(systemctlScript), 0o755); err != nil {
		return launcherFixtureResult{}, err
	}

	nativeDir := filepath.Join(fxDir, "native")
	fakeStart := filepath.Join(nativeDir, "bin/start-umbriel")
	if err := os.MkdirAll(filepath.Dir(fakeStart), 0o755); err != nil {
		return launcherFixtureResult{}, err
	}
	startScript := fmt.Sprintf(`#!%s
printf 'native %%s\n' "$*" >> "$FIXTURE_EVENTS"
printf '%%s\0%%s\0' "${FIXTURE_HM_VALUE-}" "${XKB_CONFIG_ROOT-}"
for arg in "$@"; do
  printf '%%s\0' "$arg"
done
`, bashPath)
	if err := os.WriteFile(fakeStart, []byte(startScript), 0o755); err != nil {
		return launcherFixtureResult{}, err
	}

	launcherBytes, err := os.ReadFile(policy.Launcher)
	if err != nil {
		return launcherFixtureResult{}, err
	}
	source := string(launcherBytes)
	source = strings.ReplaceAll(source, "/etc/profiles/per-user", profiles)
	source = strings.ReplaceAll(source, policy.Systemd, fakeSystemctl)
	match := execStartUmbriel.FindStringSubmatch(source)
	if match == nil {
		return launcherFixtureResult{}, fmt.Errorf("could not locate exec .../bin/start-umbriel in launcher")
	}
	source = strings.ReplaceAll(source, match[1], nativeDir)

	scriptPath := filepath.Join(fxDir, "launcher.sh")
	if err := os.WriteFile(scriptPath, []byte(source), 0o644); err != nil {
		return launcherFixtureResult{}, err
	}

	stdout, stderr, runErr := runWithTimeout(bashPath, []string{scriptPath, "argument with spaces"}, envSlice(baseEnv, map[string]string{
		"SHELL":           "/fixture/nu",
		"FIXTURE_EVENTS":  eventsPath,
		"XKB_CONFIG_ROOT": "/fixture/unpatched",
	}), 10*time.Second)

	res := launcherFixtureResult{
		stdout: stdout,
		stderr: stderr,
	}
	if runErr != nil {
		if ee, ok := runErr.(*exec.ExitError); ok {
			res.exitCode = ee.ExitCode()
		} else {
			return res, runErr
		}
	}
	if evBytes, err := os.ReadFile(eventsPath); err == nil {
		res.events = splitLines(string(evBytes))
	}
	if res.exitCode == 0 && stdout != "" {
		parts := strings.Split(strings.TrimSuffix(stdout, "\x00"), "\x00")
		if len(parts) < 2 {
			return res, fmt.Errorf("unexpected fake start-umbriel output: %q", stdout)
		}
		res.hmValue = parts[0]
		res.xkbRoot = parts[1]
		if len(parts) > 2 {
			res.args = parts[2:]
		}
	}
	return res, nil
}

// RunUmbrielCheck verifies the Umbriel config, Noctalia template rendering, bindings, layout, portals, and launcher wrapper.
func RunUmbrielCheck(policyPath string) error {
	raw, err := os.ReadFile(policyPath)
	if err != nil {
		return fmt.Errorf("read policy: %w", err)
	}
	var policy UmbrielPolicy
	if err := json.Unmarshal(raw, &policy); err != nil {
		return fmt.Errorf("parse policy: %w", err)
	}

	bashPath, err := exec.LookPath("bash")
	if err != nil {
		return fmt.Errorf("bash not found: %w", err)
	}

	root, err := os.MkdirTemp("", "umbriel-check-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)

	home := filepath.Join(root, "home")
	configHome := filepath.Join(home, ".config")
	configPath := filepath.Join(configHome, "umbriel/config.toml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return err
	}

	configBytes, err := os.ReadFile(policy.Config)
	if err != nil {
		return err
	}
	target := filepath.Join(root, "managed.toml")
	managed := strings.ReplaceAll(string(configBytes), policy.ConfigHome, configHome)
	if err := os.WriteFile(target, []byte(managed), 0o444); err != nil {
		return err
	}
	if err := os.Symlink(target, configPath); err != nil {
		return err
	}

	xkbRoot, err := nestedString(policy.Settings, "environment", "XKB_CONFIG_ROOT")
	if err != nil {
		return err
	}
	env := map[string]string{
		"HOME":            home,
		"PATH":            os.Getenv("PATH"),
		"XDG_CONFIG_HOME": configHome,
		"XDG_STATE_HOME":  filepath.Join(root, "state"),
		"XDG_CACHE_HOME":  filepath.Join(root, "cache"),
		"XKB_CONFIG_ROOT": xkbRoot,
	}
	binary := filepath.Join(policy.Package, "bin/umbriel")

	validate := func(expected int) error {
		stdout, stderr, err := runWithTimeout(binary, []string{"config", "validate", "-c", configPath}, envSlice(env, nil), 20*time.Second)
		code := 0
		if err != nil {
			ee, ok := err.(*exec.ExitError)
			if !ok {
				return fmt.Errorf("umbriel validate exec error: %w", err)
			}
			code = ee.ExitCode()
		}
		if code != expected {
			return fmt.Errorf("umbriel config validate exit %d, want %d: %s%s", code, expected, stdout, stderr)
		}
		return nil
	}

	// 1. Validate main config with missing optional colors.
	if err := validate(0); err != nil {
		return err
	}

	// 2. Render maintained native template in dark & light modes, leaving main readonly.
	templatePath, ok := policy.NoctorTemplate["input_path"].(string)
	if !ok {
		return fmt.Errorf("noctorTemplate.input_path missing or not a string")
	}
	tplBytes, err := os.ReadFile(templatePath)
	if err != nil {
		return err
	}
	roles := make(map[string]bool)
	for _, m := range rolePlaceholderRe.FindAllStringSubmatch(string(tplBytes), -1) {
		roles[m[1]] = true
	}
	palette := make(map[string]map[string]string, 2)
	for mode, color := range map[string]string{"dark": "#123456", "light": "#abcdef"} {
		entry := make(map[string]string, len(roles))
		for role := range roles {
			entry[role] = color
		}
		palette[mode] = entry
	}
	paletteBytes, err := json.Marshal(palette)
	if err != nil {
		return err
	}
	fixture := filepath.Join(root, "palette.json")
	if err := os.WriteFile(fixture, paletteBytes, 0o644); err != nil {
		return err
	}
	beforeBytes, err := os.ReadFile(target)
	if err != nil {
		return err
	}
	outputPath := filepath.Join(filepath.Dir(configPath), "noctalia.toml")
	for _, mode := range []string{"dark", "light"} {
		_, stderr, err := runWithTimeout(policy.Native, []string{
			"theme", "--theme-json", fixture, "--both", "--default-mode", mode,
			"--render", templatePath + ":" + outputPath,
		}, envSlice(env, nil), 30*time.Second)
		if err != nil {
			return fmt.Errorf("noctalia theme render (%s) failed: %v: %s", mode, err, stderr)
		}
		outBytes, err := os.ReadFile(outputPath)
		if err != nil {
			return err
		}
		if strings.Contains(string(outBytes), "{{") {
			return fmt.Errorf("unrendered placeholder left in noctalia.toml (%s mode)", mode)
		}
		if err := validate(0); err != nil {
			return err
		}
	}
	afterBytes, err := os.ReadFile(target)
	if err != nil {
		return err
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		return fmt.Errorf("managed.toml was modified during theme render")
	}
	fi, err := os.Lstat(configPath)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("config.toml is no longer a symlink")
	}
	if _, hasHook := policy.NoctorTemplate["post_hook"]; hasHook {
		return fmt.Errorf("noctorTemplate must not define post_hook")
	}

	// 3. Invalid optional data must be rejected.
	if err := os.WriteFile(outputPath, []byte("this is [invalid"), 0o644); err != nil {
		return err
	}
	if err := validate(1); err != nil {
		return err
	}

	// 4 & 5. Bindings and Alt+Tab policy.
	if err := ValidateUmbrielBindings(policy); err != nil {
		return err
	}

	// 6. Layout, appearance, overview, colors, keyboard, and autostart policy.
	if err := ValidateUmbrielLayout(policy.Settings); err != nil {
		return err
	}

	// 7. Umbriel session desktop entry and overview conditions.
	desktopBytes, err := os.ReadFile(filepath.Join(policy.Sessions, "share/wayland-sessions/umbriel.desktop"))
	if err != nil {
		return err
	}
	desktop := string(desktopBytes)
	if !strings.Contains(desktop, "Name=Umbriel") || !strings.Contains(desktop, "Exec="+policy.Launcher) {
		return fmt.Errorf("umbriel.desktop missing Name=Umbriel or Exec=%s", policy.Launcher)
	}
	wantConds := []string{"WAYLAND_DISPLAY", "|UMBRIEL_SOCKET"}
	gotConds := slices.Clone(policy.OverviewConditions)
	slices.Sort(gotConds)
	slices.Sort(wantConds)
	if !slices.Equal(gotConds, wantConds) {
		return fmt.Errorf("overviewConditions mismatch: got %v want %v", policy.OverviewConditions, wantConds)
	}

	// 8. Portal interfaces and routing.
	if err := ValidatePortalConfig(policy.Portal, policy.PortalRouting); err != nil {
		return err
	}

	// 9 & 10. Nushell session wrapper loads HM and clears stale graphical-session.target.
	fx, err := runLauncherFixture(root, bashPath, policy, env, true, false)
	if err != nil {
		return err
	}
	if fx.exitCode != 0 {
		return fmt.Errorf("launcher fixture failed (exit %d): %s", fx.exitCode, fx.stderr)
	}
	if fx.hmValue != "loaded" || !slices.Equal(fx.args, []string{"argument with spaces"}) || fx.xkbRoot != xkbRoot {
		return fmt.Errorf("launcher fixture mismatch: hm=%q args=%v xkb=%q (want loaded, [argument with spaces], %q)", fx.hmValue, fx.args, fx.xkbRoot, xkbRoot)
	}
	if len(fx.events) < 2 || fx.events[0] != "systemctl --user stop graphical-session.target" || fx.events[1] != "native argument with spaces" {
		return fmt.Errorf("launcher event order mismatch: %v", fx.events)
	}

	// 11. Real generated HM profile supports unset optional environment.
	fxReal, err := runLauncherFixture(root, bashPath, policy, env, true, true)
	if err != nil {
		return err
	}
	if fxReal.exitCode != 0 || fxReal.hmValue != "loaded" {
		return fmt.Errorf("real HM profile fixture failed (exit %d, hm=%q): %s", fxReal.exitCode, fxReal.hmValue, fxReal.stderr)
	}

	// 12. Missing HM profile fails instead of starting partial environment.
	fxMissing, err := runLauncherFixture(root, bashPath, policy, env, false, false)
	if err != nil {
		return err
	}
	if fxMissing.exitCode == 0 {
		return fmt.Errorf("missing HM profile unexpectedly succeeded")
	}
	if !strings.Contains(fxMissing.stderr, "environment is unavailable") {
		return fmt.Errorf("missing HM profile stderr mismatch: %q", fxMissing.stderr)
	}
	if fxMissing.stdout != "" {
		return fmt.Errorf("missing HM profile stdout must be empty, got %q", fxMissing.stdout)
	}

	return nil
}
