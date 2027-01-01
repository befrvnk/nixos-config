package hermidashboard

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// MetricRange defines an ideal inclusive [Min, Max] range for a plant sensor metric.
type MetricRange struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

// PlantProfile maps a Zigbee sensor (by IEEE address or friendly name) to a named plant and ideal ranges.
type PlantProfile struct {
	Name        string       `json:"name"`
	Species     string       `json:"species,omitempty"`
	Location    string       `json:"location,omitempty"`
	Image       string       `json:"image,omitempty"`
	Moisture    *MetricRange `json:"moisture,omitempty"`
	Temperature *MetricRange `json:"temperature,omitempty"`
	Illuminance *MetricRange `json:"illuminance,omitempty"`
}

func loadPlantsFile(path string) (map[string]PlantProfile, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read plants file %s: %w", path, err)
	}
	var raw map[string]PlantProfile
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse plants file %s: %w", path, err)
	}
	return normalizePlants(raw), nil
}

func normalizePlants(in map[string]PlantProfile) map[string]PlantProfile {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]PlantProfile, len(in))
	for k, v := range in {
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "" {
			continue
		}
		v.Name = strings.TrimSpace(v.Name)
		v.Species = strings.TrimSpace(v.Species)
		v.Location = strings.TrimSpace(v.Location)
		v.Image = strings.ToLower(strings.TrimSpace(v.Image))
		out[key] = v
	}
	return out
}

func mergePlants(base, override map[string]PlantProfile) map[string]PlantProfile {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	out := make(map[string]PlantProfile, len(base)+len(override))
	for k, v := range normalizePlants(base) {
		out[k] = v
	}
	for k, v := range normalizePlants(override) {
		out[k] = v
	}
	return out
}

func lookupPlant(plants map[string]PlantProfile, keys ...string) *PlantProfile {
	if len(plants) == 0 {
		return nil
	}
	for _, k := range keys {
		norm := strings.ToLower(strings.TrimSpace(k))
		if norm == "" {
			continue
		}
		if p, ok := plants[norm]; ok {
			return copyPlantProfile(&p)
		}
	}
	return nil
}

func copyPlantProfile(p *PlantProfile) *PlantProfile {
	if p == nil {
		return nil
	}
	cp := *p
	if p.Moisture != nil {
		r := *p.Moisture
		cp.Moisture = &r
	}
	if p.Temperature != nil {
		r := *p.Temperature
		cp.Temperature = &r
	}
	if p.Illuminance != nil {
		r := *p.Illuminance
		cp.Illuminance = &r
	}
	return &cp
}

func evalMoisture(val float64, r *MetricRange) (string, string) {
	if r == nil {
		switch {
		case val < 25:
			return "crit", "Dry"
		case val < 40:
			return "warn", "Low"
		default:
			return "ok", "OK"
		}
	}
	switch {
	case val >= r.Min && val <= r.Max:
		return "ok", "Ideal"
	case val < r.Min-10 || (val <= 0 && r.Min > 0):
		return "crit", "Too dry"
	case val < r.Min:
		return "warn", "Low"
	case val > r.Max+15:
		return "crit", "Too wet"
	default:
		return "warn", "High"
	}
}

func evalTempTone(val *float64, r *MetricRange) string {
	if val == nil || r == nil {
		return ""
	}
	switch {
	case *val >= r.Min && *val <= r.Max:
		return "ok"
	case *val >= r.Min-3 && *val <= r.Max+3:
		return "warn"
	default:
		return "crit"
	}
}

func evalLightTone(val *float64, r *MetricRange) string {
	if val == nil || r == nil {
		return ""
	}
	switch {
	case *val >= r.Min && *val <= r.Max:
		return "ok"
	case *val > r.Max:
		return "warn"
	default:
		// Keep below-range light neutral so nighttime darkness does not look like a fault.
		return ""
	}
}
