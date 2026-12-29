package desktopcheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestValidateUmbrielBindings(t *testing.T) {
	binds := map[string]any{
		"Mod+Shift+S":          map[string]any{"action": "spawn /bin/safe-suspend"},
		"Mod+Shift+X":          map[string]any{"action": "spawn noctalia session"},
		"XF86AudioRaiseVolume": map[string]any{"action": "spawn wpctl volume-up 5%"},
		"XF86MonBrightnessUp":  map[string]any{"action": "spawn /bin/brightness-ctl up"},
		"Mod+Shift+D":          map[string]any{"action": "output-toggle eDP-1"},
		"Mod+WheelUp":          map[string]any{"action": "workspace-prev"},
		"Alt+Tab":              map[string]any{"action": "spawn /bin/noctalia msg window-switcher", "repeat": false},
	}
	orig := []string{
		"Mod+Shift+S",
		"Mod+Shift+X",
		"XF86AudioRaiseVolume",
		"XF86MonBrightnessUp",
		"Mod+WheelScrollUp",
	}
	for i := 1; i <= 9; i++ {
		key := "Mod+" + string(rune('0'+i))
		binds[key] = map[string]any{"action": "workspace-switch " + string(rune('0'+i))}
		orig = append(orig, key)
	}

	policy := UmbrielPolicy{
		Native:           "/bin/noctalia",
		SafeSuspend:      "/bin/safe-suspend",
		OriginalBindings: orig,
		Settings:         map[string]any{"keybinds": binds},
	}
	if err := ValidateUmbrielBindings(policy); err != nil {
		t.Fatalf("ValidateUmbrielBindings: %v", err)
	}

	// Reject repeat=true on Alt+Tab.
	binds["Alt+Tab"] = map[string]any{"action": "spawn /bin/noctalia msg window-switcher", "repeat": true}
	if err := ValidateUmbrielBindings(policy); err == nil {
		t.Fatal("expected error for Alt+Tab repeat=true")
	}
}

func TestValidateUmbrielLayout(t *testing.T) {
	dir := t.TempDir()
	startup := filepath.Join(dir, "audio-init.sh")
	writeFileMode(t, startup, "#!/bin/sh\ntimeout 0.5 pw-loopback\n", 0o755)

	settings := map[string]any{
		"layout":     map[string]any{"mode": "scrolling", "gap": float64(12)},
		"appearance": map[string]any{"corner_radius": float64(16), "border_width": float64(4)},
		"overview":   map[string]any{"workspace_wallpaper": false, "background_blur": false},
		"colors":     map[string]any{"overview": map[string]any{"workspace_background": "#00000000"}},
		"input":      map[string]any{"keyboard": map[string]any{"layout": "us-umlauts"}},
		"general":    map[string]any{"autostart": []any{startup}},
	}
	if err := ValidateUmbrielLayout(settings); err != nil {
		t.Fatalf("ValidateUmbrielLayout: %v", err)
	}

	settings["events"] = map[string]any{}
	if err := ValidateUmbrielLayout(settings); err == nil {
		t.Fatal("expected error when events key is present")
	}
}

func TestValidatePortalConfig(t *testing.T) {
	dir := t.TempDir()
	portalFile := filepath.Join(dir, "share/xdg-desktop-portal/portals/umbriel.portal")
	writeFileMode(t, portalFile, `[portal]
Interfaces=org.freedesktop.impl.portal.InputCapture;org.freedesktop.impl.portal.ScreenCast;org.freedesktop.impl.portal.Screenshot
UseIn=umbriel
`, 0o644)

	routing := map[string]string{
		"org.freedesktop.impl.portal.InputCapture": "umbriel",
		"org.freedesktop.impl.portal.ScreenCast":   "umbriel",
		"org.freedesktop.impl.portal.Screenshot":   "umbriel",
		"org.freedesktop.impl.portal.Settings":     "gtk",
	}
	if err := ValidatePortalConfig(dir, routing); err != nil {
		t.Fatalf("ValidatePortalConfig: %v", err)
	}
}

func TestRunLauncherFixture(t *testing.T) {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}
	idPath, err := exec.LookPath("id")
	if err != nil {
		t.Skip("id not found")
	}

	dir := t.TempDir()
	fakeCoreutils := filepath.Join(dir, "coreutils")
	if err := os.MkdirAll(filepath.Join(fakeCoreutils, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(idPath, filepath.Join(fakeCoreutils, "bin/id")); err != nil {
		t.Fatal(err)
	}

	launcher := filepath.Join(dir, "launcher.sh")
	writeFileMode(t, launcher, `#!/usr/bin/env bash
set -euo pipefail
hm="/etc/profiles/per-user/$(id -un)/etc/profile.d/hm-session-vars.sh"
if [ ! -r "$hm" ]; then
  echo "home-manager environment is unavailable" >&2
  exit 1
fi
source "$hm"
export XKB_CONFIG_ROOT="/patched/xkb"
/real/systemctl --user stop graphical-session.target
exec /real/umbriel/bin/start-umbriel "$@"
`, 0o755)

	policy := UmbrielPolicy{
		Coreutils: fakeCoreutils,
		Systemd:   "/real/systemctl",
		Launcher:  launcher,
	}
	env := map[string]string{"PATH": os.Getenv("PATH"), "HOME": dir}

	fx, err := runLauncherFixture(dir, bashPath, policy, env, true, false)
	if err != nil {
		t.Fatalf("runLauncherFixture: %v", err)
	}
	if fx.exitCode != 0 || fx.hmValue != "loaded" || fx.xkbRoot != "/patched/xkb" || !slices.Equal(fx.args, []string{"argument with spaces"}) {
		t.Fatalf("unexpected fixture result: %+v", fx)
	}
	wantEvents := []string{"systemctl --user stop graphical-session.target", "native argument with spaces"}
	if !slices.Equal(fx.events, wantEvents) {
		t.Fatalf("events mismatch: got %v want %v", fx.events, wantEvents)
	}

	fxMissing, err := runLauncherFixture(dir, bashPath, policy, env, false, false)
	if err != nil {
		t.Fatalf("runLauncherFixture missing: %v", err)
	}
	if fxMissing.exitCode == 0 || fxMissing.stdout != "" {
		t.Fatalf("expected non-zero exit with empty stdout, got %+v", fxMissing)
	}
}
