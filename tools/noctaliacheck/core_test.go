package noctaliacheck

import (
	"slices"
	"strings"
	"testing"
)

func TestShellQuote(t *testing.T) {
	if got, want := shellQuote("light mountain's image.jpg"), `'light mountain'"'"'s image.jpg'`; got != want {
		t.Fatalf("shellQuote mismatch: got %q want %q", got, want)
	}
}

func TestCloneEnv(t *testing.T) {
	t.Setenv("NOCTALIA_TEST_KEEP", "1")
	t.Setenv("NOCTALIA_TEST_DROP", "2")
	t.Setenv("ATUIN_DROP_ME", "3")
	env := cloneEnv([]string{"NOCTALIA_TEST_DROP"}, []string{"ATUIN_"}, map[string]string{"ADDED": "yes"})
	if !slices.Contains(env, "NOCTALIA_TEST_KEEP=1") || !slices.Contains(env, "ADDED=yes") {
		t.Fatalf("missing expected env entries: %v", env)
	}
	for _, entry := range env {
		if strings.HasPrefix(entry, "NOCTALIA_TEST_DROP=") || strings.HasPrefix(entry, "ATUIN_") {
			t.Fatalf("dropped env leaked: %s", entry)
		}
	}
}

func TestValidateBarStyle(t *testing.T) {
	policy := barStylePolicy{
		Bar: map[string]any{
			"capsule":                  false,
			"background_opacity":       float64(1),
			"background_fill":          "#000000",
			"margin_edge":              float64(0),
			"margin_ends":              float64(0),
			"radius":                   float64(0),
			"radius_bottom_left":       float64(16),
			"radius_bottom_right":      float64(16),
			"concave_edge_corners":     true,
			"border_width":             float64(0),
			"thickness":                float64(34),
			"shadow":                   false,
			"compositor_blur":          false,
			"auto_hide":                false,
			"smart_auto_hide":          false,
			"show_on_workspace_switch": false,
			"reserve_space":            false,
			"position":                 "top",
			"font_scale":               1.14,
			"widget_spacing":           float64(12),
			"padding":                  float64(16),
			"color":                    "#cdd6f4",
			"start":                    []any{"cpu", "ram", "temperature"},
			"center":                   []any{"weather", "clock", "notifications"},
			"end":                      []any{"tray", "storage", "network", "bluetooth", "volume", "brightness", "caffeine", "lid-guard", "battery", "control-center"},
		},
		Widget: map[string]map[string]any{
			"clock":       {"format": "{:%a %d %b  %H:%M}", "anchor": true},
			"cpu":         {"color": "#a6adc8", "highlight_color": "#cdd6f4", "visualization": "none", "label_min_width": float64(48)},
			"ram":         {"color": "#a6adc8", "highlight_color": "#cdd6f4", "visualization": "none", "label_min_width": float64(48)},
			"temperature": {"color": "#a6adc8", "highlight_color": "#cdd6f4", "visualization": "none", "label_min_width": float64(56)},
			"battery":     {"warning_color": "#f38ba8"},
			"network":     {"show_label": false},
			"bluetooth":   {"show_label": false},
		},
		Font:         "JetBrainsMono Nerd Font",
		CornerRadius: 16,
		Patches:      []string{"bar-ipc-edge-slide.patch", "bar-background-color.patch"},
	}
	if err := validateBarStyle(policy); err != nil {
		t.Fatalf("validateBarStyle: %v", err)
	}
	policy.Bar["reserve_space"] = true
	if err := validateBarStyle(policy); err == nil {
		t.Fatal("expected error when reserve_space is true")
	}
}

func TestValidatePasswordPAM(t *testing.T) {
	valid := "auth required /nix/store/x/lib/security/pam_unix.so\naccount required /nix/store/x/lib/security/pam_unix.so\n"
	if err := validatePasswordPAM(valid); err != nil {
		t.Fatalf("validatePasswordPAM: %v", err)
	}
	if err := validatePasswordPAM(valid + "auth sufficient pam_fprintd.so\n"); err == nil {
		t.Fatal("expected error for extra PAM row")
	}
}
