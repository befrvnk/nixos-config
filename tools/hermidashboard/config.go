package hermidashboard

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// LayoutConfig controls which dashboard widgets are shown and in what order.
type LayoutConfig struct {
	Order    []string `json:"order,omitempty"`
	Disabled []string `json:"disabled,omitempty"`
}

// ServiceTargetConfig is the JSON representation of a probed local service.
type ServiceTargetConfig struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	Port           int    `json:"port"`
	Linkable       bool   `json:"linkable"`
	ProbeURL       string `json:"probe_url"`
	RequireHTTP200 bool   `json:"require_http_200,omitempty"`
}

// DashboardFileConfig unifies layout, service probes, plant metadata, direct
// feeds, and arbitrary future widget configs into a single declarative JSON file.
type DashboardFileConfig struct {
	DefaultHost string                     `json:"default_host,omitempty"`
	Layout      *LayoutConfig              `json:"layout,omitempty"`
	Services    []ServiceTargetConfig      `json:"services,omitempty"`
	Plants      map[string]PlantProfile    `json:"plants,omitempty"`
	Feeds       *FeedsConfig               `json:"feeds,omitempty"`
	Widgets     map[string]json.RawMessage `json:"widgets,omitempty"`
}

func loadDashboardConfigFile(path string) (*DashboardFileConfig, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read dashboard config %s: %w", path, err)
	}
	var cfg DashboardFileConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("decode dashboard config %s: %w", path, err)
	}
	return &cfg, nil
}

// WidgetConfig decodes an optional per-widget JSON block from widgets.<id>.
func (c *DashboardFileConfig) WidgetConfig(id string, dst any) (bool, error) {
	if c == nil || len(c.Widgets) == 0 {
		return false, nil
	}
	raw, ok := c.Widgets[id]
	if !ok || len(raw) == 0 {
		return false, nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return false, fmt.Errorf("decode widget config %q: %w", id, err)
	}
	return true, nil
}

func toServiceTargets(in []ServiceTargetConfig) []ServiceTarget {
	if len(in) == 0 {
		return nil
	}
	out := make([]ServiceTarget, 0, len(in))
	for _, sc := range in {
		out = append(out, ServiceTarget{
			ID:             strings.TrimSpace(sc.ID),
			Name:           strings.TrimSpace(sc.Name),
			Description:    strings.TrimSpace(sc.Description),
			Port:           sc.Port,
			Linkable:       sc.Linkable,
			ProbeURL:       strings.TrimSpace(sc.ProbeURL),
			RequireHTTP200: sc.RequireHTTP200,
		})
	}
	return out
}
