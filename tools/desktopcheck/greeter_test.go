package desktopcheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeFileMode(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestPAMRows(t *testing.T) {
	text := "auth required pam_unix.so # comment\naccount required pam_unix.so\nauth optional pam_gnome_keyring.so\n"
	got := PAMRows(text, "auth")
	want := []string{"auth required pam_unix.so", "auth optional pam_gnome_keyring.so"}
	if !slices.Equal(got, want) {
		t.Fatalf("PAMRows: got %v want %v", got, want)
	}
}

func TestRunGreeterCheckSynthetic(t *testing.T) {
	dir := t.TempDir()
	settingsFile := filepath.Join(dir, "greeter.toml")
	writeFileMode(t, settingsFile, `
[auth]
allow_empty_password = false

[session]
default = "umbriel"

[keyboard]
layout = "us-umlauts"
variant = ""
options = "lv3:ralt_switch"
`, 0o644)

	desktops := filepath.Join(dir, "desktops")
	writeFileMode(t, filepath.Join(desktops, "share/wayland-sessions/umbriel.desktop"), "[Desktop Entry]\nName=Umbriel\n", 0o644)

	xkbRoot := filepath.Join(dir, "xkb")
	writeFileMode(t, filepath.Join(xkbRoot, "symbols/us-umlauts"), "xkb_symbols {}\n", 0o644)

	sessionBin := filepath.Join(dir, "session-bin")
	writeFileMode(t, filepath.Join(sessionBin, "start-umbriel"), "#!/bin/sh\n", 0o755)

	frontend := filepath.Join(dir, "real-frontend")
	writeFileMode(t, frontend, "#!/bin/sh\nexit 0\n", 0o755)

	wrapper := filepath.Join(dir, "wrapper.sh")
	writeFileMode(t, wrapper, `#!/bin/sh
export XDG_DATA_DIRS="`+desktops+`/share:${XDG_DATA_DIRS:-/run/current-system/sw/share:/usr/local/share:/usr/share}"
export XKB_CONFIG_ROOT="`+xkbRoot+`"
export XKB_DEFAULT_MODEL="pc105"
export PATH="`+sessionBin+`:$PATH"
exec "`+frontend+`"
`, 0o755)

	binary := filepath.Join(dir, "noctalia-greeter")
	writeFileMode(t, binary, "#!/bin/sh\nif [ \"$1\" = sessions ]; then echo Umbriel; fi\n", 0o755)

	keymapProbe := filepath.Join(dir, "keymap-probe")
	writeFileMode(t, keymapProbe, "#!/bin/sh\ntest \"$GREETER_LAYOUT\" = \"us-umlauts\" && test \"$GREETER_OPTIONS\" = \"lv3:ralt_switch\"\n", 0o755)

	refGreetd := "auth substack login\naccount include login\npassword include login\nsession include login\n"
	greetd := "auth required /pam/pam_unix.so\nauth optional /gk/pam_gnome_keyring.so\naccount include login\npassword include login\nsession include login\n"
	login := "session optional pam_gnome_keyring.so auto_start\n"

	policy := GreeterPolicy{
		SettingsFile: settingsFile,
		PAM: map[string]string{
			"greetd": greetd,
			"login":  login,
		},
		ReferencePAM: map[string]string{
			"greetd": refGreetd,
			"login":  login,
		},
		ExpectedGreetdAuth: []string{
			"auth required /pam/pam_unix.so",
			"auth optional /gk/pam_gnome_keyring.so",
		},
		Autologin:             false,
		Binary:                binary,
		Command:               wrapper,
		Desktops:              desktops,
		Frontend:              frontend,
		Keyring:               true,
		Model:                 "pc105",
		PasswordlessSyncUsers: []string{},
		RestartIfChanged:      false,
		SessionBinPath:        sessionBin,
		User:                  "greeter",
		XKBRoot:               xkbRoot,
	}
	policyPath := filepath.Join(dir, "policy.json")
	data, err := json.Marshal(policy)
	if err != nil {
		t.Fatalf("marshal policy: %v", err)
	}
	writeFileMode(t, policyPath, string(data), 0o644)

	if err := RunGreeterCheck(policyPath, keymapProbe); err != nil {
		t.Fatalf("RunGreeterCheck: %v", err)
	}

	// Reject allow_empty_password = true.
	writeFileMode(t, settingsFile, `
[auth]
allow_empty_password = true

[session]
default = "umbriel"

[keyboard]
layout = "us-umlauts"
variant = ""
options = "lv3:ralt_switch"
`, 0o644)
	if err := RunGreeterCheck(policyPath, keymapProbe); err == nil {
		t.Fatal("expected error when allow_empty_password is true")
	}
}
