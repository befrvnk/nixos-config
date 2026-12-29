package noctaliacheck

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

type lockIdleBehavior struct {
	Action        string `json:"action"`
	Enabled       bool   `json:"enabled"`
	LockedTimeout int    `json:"locked_timeout"`
	Timeout       int    `json:"timeout"`
}

type lockPolicy struct {
	ConfigSource string `json:"configSource"`
	Screen       struct {
		Enabled            bool  `json:"enabled"`
		AllowEmptyPassword bool  `json:"allow_empty_password"`
		GracePeriodSeconds int   `json:"grace_period_seconds"`
		BlurredDesktop     bool  `json:"blurred_desktop"`
		Transition         []any `json:"transition"`
		Monitors           []any `json:"monitors"`
		Fingerprint        bool  `json:"fingerprint"`
		LockBeforeSuspend  bool  `json:"lock_before_suspend"`
	} `json:"screen"`
	Session struct {
		Power struct {
			Suspend string `json:"suspend"`
		} `json:"power"`
		Actions []struct {
			Action string `json:"action"`
		} `json:"actions"`
	} `json:"session"`
	ManualSuspend   []string `json:"manualSuspend"`
	SwayidleEnabled bool     `json:"swayidleEnabled"`
	UserUnits       []string `json:"userUnits"`
	Idle            struct {
		BehaviorOrder        []string                    `json:"behavior_order"`
		PreActionFadeSeconds int                         `json:"pre_action_fade_seconds"`
		Behavior             map[string]lockIdleBehavior `json:"behavior"`
	} `json:"idle"`
	Manual      []string `json:"manual"`
	Fallback    bool     `json:"fallback"`
	PasswordPAM string   `json:"passwordPam"`
}

func validatePasswordPAM(pam string) error {
	var rows [][]string
	for _, line := range splitLines(pam) {
		if strings.TrimSpace(line) != "" {
			rows = append(rows, strings.Fields(line))
		}
	}
	if len(rows) != 2 {
		return fmt.Errorf("expected 2 PAM rows, got %d", len(rows))
	}
	if len(rows[0]) != 3 || rows[0][0] != "auth" || rows[0][1] != "required" || !strings.HasSuffix(rows[0][2], "/pam_unix.so") {
		return fmt.Errorf("unexpected auth PAM row: %v", rows[0])
	}
	if len(rows[1]) != 3 || rows[1][0] != "account" || rows[1][1] != "required" || !strings.HasSuffix(rows[1][2], "/pam_unix.so") {
		return fmt.Errorf("unexpected account PAM row: %v", rows[1])
	}
	if strings.Contains(pam, "fprint") || strings.Contains(pam, "nullok") {
		return fmt.Errorf("password PAM must not contain fprint or nullok")
	}
	return nil
}

func runLockscreenPolicy() error {
	raw, err := os.ReadFile(os.Getenv("NATIVE_LOCK_POLICY"))
	if err != nil {
		return err
	}
	var p lockPolicy
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if len(p.ManualSuspend) != 1 {
		return fmt.Errorf("expected 1 manualSuspend entry, got %v", p.ManualSuspend)
	}
	suspendHelper := p.ManualSuspend[0]

	s := p.Screen
	if !s.Enabled || s.AllowEmptyPassword || s.GracePeriodSeconds != 0 || s.BlurredDesktop ||
		len(s.Transition) != 0 || len(s.Monitors) != 0 || !s.Fingerprint || !s.LockBeforeSuspend {
		return fmt.Errorf("invalid screen defaults: %+v", s)
	}
	if len(p.Manual) != 4 || !strings.HasSuffix(p.Manual[0], "/bin/noctalia") || !slices.Equal(p.Manual[1:], []string{"msg", "session", "lock"}) {
		return fmt.Errorf("unexpected manual lock route: %v", p.Manual)
	}
	if !p.Fallback {
		return fmt.Errorf("expected fallback swaylock enabled")
	}
	wantOrder := []string{"lock", "screen-off", "suspend"}
	if !slices.Equal(p.Idle.BehaviorOrder, wantOrder) || p.Idle.PreActionFadeSeconds != 0 {
		return fmt.Errorf("unexpected idle order/fade: %+v", p.Idle)
	}
	expected := map[string]lockIdleBehavior{
		"lock":       {Action: "lock", Enabled: true, LockedTimeout: 0, Timeout: 300},
		"screen-off": {Action: "screen_off", Enabled: true, LockedTimeout: 0, Timeout: 305},
		"suspend":    {Action: "lock_and_suspend", Enabled: true, LockedTimeout: 0, Timeout: 310},
	}
	if len(p.Idle.Behavior) != len(expected) {
		return fmt.Errorf("idle behavior count mismatch: %v", p.Idle.Behavior)
	}
	for name, want := range expected {
		if got := p.Idle.Behavior[name]; got != want {
			return fmt.Errorf("idle.behavior[%s] mismatch: got %+v want %+v", name, got, want)
		}
	}
	if p.SwayidleEnabled || slices.Contains(p.UserUnits, "swayidle") || !slices.Contains(p.UserUnits, "noctalia") {
		return fmt.Errorf("invalid idle/unit ownership: swayidle=%v units=%v", p.SwayidleEnabled, p.UserUnits)
	}
	if p.Session.Power.Suspend != suspendHelper+" --require-lock" {
		return fmt.Errorf("session power suspend mismatch: %q", p.Session.Power.Suspend)
	}
	actions := make([]string, len(p.Session.Actions))
	for i, a := range p.Session.Actions {
		actions[i] = a.Action
	}
	wantActions := []string{"lock", "logout", "lock_and_suspend", "reboot", "shutdown"}
	if !slices.Equal(actions, wantActions) {
		return fmt.Errorf("session actions mismatch: got %v want %v", actions, wantActions)
	}

	shPath, err := exec.LookPath("sh")
	if err != nil {
		return err
	}
	if !strings.HasPrefix(suspendHelper, "/nix/store/") {
		return fmt.Errorf("suspend helper not in /nix/store/: %q", suspendHelper)
	}
	info, err := os.Stat(suspendHelper)
	if err != nil || info.Mode()&0o111 == 0 {
		return fmt.Errorf("suspend helper not executable: %q", suspendHelper)
	}
	stdout, stderr, code, err := runCmd(10*time.Second, shPath, []string{"-c", `command -v "$1"`, "resolution-probe", suspendHelper}, []string{"PATH="}, "", "")
	if err != nil || code != 0 || strings.TrimSpace(stdout) != suspendHelper {
		return fmt.Errorf("command -v suspend helper failed (code %d, err %v): %q %s", code, err, stdout, stderr)
	}
	_, _, bareCode, err := runCmd(10*time.Second, shPath, []string{"-c", "command -v safe-suspend"}, []string{"PATH="}, "", "")
	if err != nil || bareCode == 0 {
		return fmt.Errorf("bare safe-suspend must not resolve with empty PATH")
	}

	tmp, err := os.MkdirTemp("", "lock-validate-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	valEnv := cloneEnv(nil, nil, map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": tmp,
		"XDG_STATE_HOME":  tmp,
	})
	valOut, valErr, valCode, err := runCmd(30*time.Second, os.Getenv("NOCTALIA_BIN"), []string{"config", "validate", p.ConfigSource}, valEnv, "", "")
	if err != nil || valCode != 0 {
		return fmt.Errorf("noctalia config validate failed (code %d, err %v): %s%s", valCode, err, valOut, valErr)
	}

	return validatePasswordPAM(p.PasswordPAM)
}
