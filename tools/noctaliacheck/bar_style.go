package noctaliacheck

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
)

type barStylePolicy struct {
	Bar          map[string]any            `json:"bar"`
	Widget       map[string]map[string]any `json:"widget"`
	Font         string                    `json:"font"`
	CornerRadius float64                   `json:"cornerRadius"`
	Patches      []string                  `json:"patches"`
}

func barBool(m map[string]any, key string) (bool, bool) {
	v, ok := m[key].(bool)
	return v, ok
}

func barNum(m map[string]any, key string) (float64, bool) {
	v, ok := m[key].(float64)
	return v, ok
}

func barStr(m map[string]any, key string) (string, bool) {
	v, ok := m[key].(string)
	return v, ok
}

func barStrSlice(m map[string]any, key string) ([]string, bool) {
	raw, ok := m[key].([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, len(raw))
	for i, item := range raw {
		s, ok := item.(string)
		if !ok {
			return nil, false
		}
		out[i] = s
	}
	return out, true
}

func validateBarStyle(policy barStylePolicy) error {
	bar := policy.Bar
	if v, ok := barBool(bar, "capsule"); !ok || v {
		return fmt.Errorf("bar.capsule must be false, got %#v", bar["capsule"])
	}
	if v, ok := barNum(bar, "background_opacity"); !ok || v != 1.0 {
		return fmt.Errorf("bar.background_opacity mismatch: %#v", bar["background_opacity"])
	}
	if v, ok := barStr(bar, "background_fill"); !ok || v != "#000000" {
		return fmt.Errorf("bar.background_fill mismatch: %#v", bar["background_fill"])
	}
	for _, key := range []string{"margin_edge", "margin_ends", "radius", "border_width"} {
		if v, ok := barNum(bar, key); !ok || v != 0 {
			return fmt.Errorf("bar.%s must be 0, got %#v", key, bar[key])
		}
	}
	for _, key := range []string{"radius_bottom_left", "radius_bottom_right"} {
		if v, ok := barNum(bar, key); !ok || v != policy.CornerRadius {
			return fmt.Errorf("bar.%s must equal cornerRadius %v, got %#v", key, policy.CornerRadius, bar[key])
		}
	}
	if v, ok := barBool(bar, "concave_edge_corners"); !ok || !v {
		return fmt.Errorf("bar.concave_edge_corners must be true, got %#v", bar["concave_edge_corners"])
	}
	if v, ok := barNum(bar, "thickness"); !ok || v != 34 {
		return fmt.Errorf("bar.thickness must be 34, got %#v", bar["thickness"])
	}
	for _, key := range []string{"shadow", "compositor_blur", "auto_hide", "smart_auto_hide", "show_on_workspace_switch", "reserve_space"} {
		if v, ok := barBool(bar, key); !ok || v {
			return fmt.Errorf("bar.%s must be false, got %#v", key, bar[key])
		}
	}
	for _, patch := range []string{"bar-ipc-edge-slide.patch", "bar-background-color.patch"} {
		if !slices.Contains(policy.Patches, patch) {
			return fmt.Errorf("missing patch %q in %v", patch, policy.Patches)
		}
	}
	if v, ok := barStr(bar, "position"); !ok || v != "top" {
		return fmt.Errorf("bar.position must be top, got %#v", bar["position"])
	}
	if policy.Font != "JetBrainsMono Nerd Font" {
		return fmt.Errorf("font mismatch: %q", policy.Font)
	}
	if v, ok := barNum(bar, "font_scale"); !ok || v != 1.14 {
		return fmt.Errorf("bar.font_scale mismatch: %#v", bar["font_scale"])
	}
	if v, ok := barNum(bar, "widget_spacing"); !ok || v != 12 {
		return fmt.Errorf("bar.widget_spacing mismatch: %#v", bar["widget_spacing"])
	}
	if v, ok := barNum(bar, "padding"); !ok || v != 16 {
		return fmt.Errorf("bar.padding mismatch: %#v", bar["padding"])
	}
	if v, ok := barStr(bar, "color"); !ok || v != "#cdd6f4" {
		return fmt.Errorf("bar.color mismatch: %#v", bar["color"])
	}
	wantLists := map[string][]string{
		"start":  {"cpu", "ram", "temperature"},
		"center": {"weather", "clock", "notifications"},
		"end":    {"tray", "storage", "network", "bluetooth", "volume", "brightness", "caffeine", "lid-guard", "battery", "control-center"},
	}
	for key, want := range wantLists {
		got, ok := barStrSlice(bar, key)
		if !ok || !slices.Equal(got, want) {
			return fmt.Errorf("bar.%s mismatch: got %v want %v", key, got, want)
		}
	}
	clock := policy.Widget["clock"]
	if v, ok := barStr(clock, "format"); !ok || v != "{:%a %d %b  %H:%M}" {
		return fmt.Errorf("widget.clock.format mismatch: %#v", clock["format"])
	}
	if v, ok := barBool(clock, "anchor"); !ok || !v {
		return fmt.Errorf("widget.clock.anchor must be true")
	}
	for name, width := range map[string]float64{"cpu": 48, "ram": 48, "temperature": 56} {
		w := policy.Widget[name]
		if v, _ := barStr(w, "color"); v != "#a6adc8" {
			return fmt.Errorf("widget.%s.color mismatch: %#v", name, w["color"])
		}
		if v, _ := barStr(w, "highlight_color"); v != "#cdd6f4" {
			return fmt.Errorf("widget.%s.highlight_color mismatch: %#v", name, w["highlight_color"])
		}
		if v, _ := barStr(w, "visualization"); v != "none" {
			return fmt.Errorf("widget.%s.visualization mismatch: %#v", name, w["visualization"])
		}
		if v, _ := barNum(w, "label_min_width"); v != width {
			return fmt.Errorf("widget.%s.label_min_width mismatch: %#v want %v", name, w["label_min_width"], width)
		}
		if v, exists := w["show_value"]; exists {
			if b, ok := v.(bool); !ok || !b {
				return fmt.Errorf("widget.%s.show_value must be true", name)
			}
		}
		if v, exists := w["label_show_units"]; exists {
			if b, ok := v.(bool); !ok || !b {
				return fmt.Errorf("widget.%s.label_show_units must be true", name)
			}
		}
	}
	if v, _ := barStr(policy.Widget["battery"], "warning_color"); v != "#f38ba8" {
		return fmt.Errorf("widget.battery.warning_color mismatch")
	}
	for _, name := range []string{"network", "bluetooth"} {
		if v, ok := barBool(policy.Widget[name], "show_label"); !ok || v {
			return fmt.Errorf("widget.%s.show_label must be false", name)
		}
	}
	return nil
}

func runBarStyle() error {
	raw, err := os.ReadFile(os.Getenv("NATIVE_BAR_STYLE"))
	if err != nil {
		return err
	}
	var policy barStylePolicy
	if err := json.Unmarshal(raw, &policy); err != nil {
		return err
	}
	return validateBarStyle(policy)
}
