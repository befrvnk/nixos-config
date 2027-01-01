package hermidashboard

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// PlantAPIMetric describes a single sensor measurement with optional target range metadata.
type PlantAPIMetric struct {
	Value           float64      `json:"value"`
	Label           string       `json:"label,omitempty"`
	Unit            string       `json:"unit"`
	Tone            string       `json:"tone,omitempty"`
	State           string       `json:"state,omitempty"`
	Hint            string       `json:"hint,omitempty"`
	DaytimeAvgToday *float64     `json:"daytime_avg_today,omitempty"`
	DaytimeAvgTone  string       `json:"daytime_avg_tone,omitempty"`
	PeakToday       *float64     `json:"peak_today,omitempty"`
	PeakTone        string       `json:"peak_tone,omitempty"`
	InRange         *bool        `json:"in_range,omitempty"`
	Ideal           *MetricRange `json:"ideal,omitempty"`
}

// PlantAPITrends contains the downsampled trend series for the requested window.
type PlantAPITrends struct {
	Window      string         `json:"window"`
	Moisture    *SeriesSummary `json:"moisture,omitempty"`
	Temperature *SeriesSummary `json:"temperature,omitempty"`
	Illuminance *SeriesSummary `json:"illuminance,omitempty"`
}

// PlantAPIRecord is the TRMNL/Liquid-friendly JSON representation of a single plant sensor.
type PlantAPIRecord struct {
	ID            string              `json:"id"`
	Slug          string              `json:"slug"`
	Name          string              `json:"name"`
	FriendlyName  string              `json:"friendly_name"`
	Species       string              `json:"species,omitempty"`
	Location      string              `json:"location,omitempty"`
	ImageURL      string              `json:"image_url,omitempty"`
	Model         string              `json:"model,omitempty"`
	Vendor        string              `json:"vendor,omitempty"`
	Available     bool                `json:"available"`
	Stale         bool                `json:"stale"`
	Status        string              `json:"status"`
	LastSeen      string              `json:"last_seen,omitempty"`
	LastSeenLocal string              `json:"last_seen_local,omitempty"`
	LastSeenAgo   string              `json:"last_seen_ago,omitempty"`
	Battery       *float64            `json:"battery,omitempty"`
	BatteryLow    *bool               `json:"battery_low,omitempty"`
	LinkQuality   *float64            `json:"linkquality,omitempty"`
	Moisture      *PlantAPIMetric     `json:"moisture,omitempty"`
	Temperature   *PlantAPIMetric     `json:"temperature,omitempty"`
	Illuminance   *PlantAPIMetric     `json:"illuminance,omitempty"`
	AirHumidity   *PlantAPIMetric     `json:"air_humidity,omitempty"`
	Conductivity  *PlantAPIMetric     `json:"conductivity,omitempty"`
	DefaultWindow string              `json:"default_window"`
	Trends        PlantAPITrends      `json:"trends"`
	Hourly        []PlantHourlyBucket `json:"hourly"`
	Daily         []PlantDailyBucket  `json:"daily"`
}

// PlantsAPIResponse is returned by GET /api/plants.
type PlantsAPIResponse struct {
	GeneratedAt string           `json:"generated_at"`
	UpdatedAt   string           `json:"updated_at"`
	Window      string           `json:"window"`
	Timezone    string           `json:"timezone"`
	Zigbee      ZigbeeStatus     `json:"zigbee"`
	Count       int              `json:"count"`
	Plants      []PlantAPIRecord `json:"plants"`
}

// PlantSingleAPIResponse is returned by GET /api/plants/<id-or-slug>.
// Embedding PlantAPIRecord keeps top-level keys simple for Liquid templates.
type PlantSingleAPIResponse struct {
	GeneratedAt string       `json:"generated_at"`
	UpdatedAt   string       `json:"updated_at"`
	Window      string       `json:"window"`
	Timezone    string       `json:"timezone"`
	Zigbee      ZigbeeStatus `json:"zigbee"`
	PlantAPIRecord
}

func (s *Server) handlePlants(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	window, ok := parsePlantWindowParam(r.URL.Query().Get("window"))
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "invalid window; use 24h, 7d, or 30d")
		return
	}
	if s.cfg.MQTTAddr == "" && s.cfg.ProxyHermiURL != "" {
		s.proxyGET(w, r, buildProxiedPlantsPath("/api/plants", window, r.URL.Query().Get("tz")))
		return
	}
	loc, tzName := parseTimezoneParam(r.URL.Query().Get("tz"))
	now := s.cfg.Now()

	var zigbee ZigbeeStatus
	var sensors []SensorStatus
	if s.sensors != nil {
		zigbee, sensors = s.sensors.Snapshot()
	}

	respWindow := window
	if respWindow == "" {
		respWindow = "default"
	}

	plants := make([]PlantAPIRecord, 0, len(sensors))
	for _, ss := range sensors {
		plants = append(plants, s.buildPlantAPIRecord(ss, window, loc))
	}

	resp := PlantsAPIResponse{
		GeneratedAt: now.UTC().Format(time.RFC3339),
		UpdatedAt:   now.In(loc).Format("15:04"),
		Window:      respWindow,
		Timezone:    tzName,
		Zigbee:      zigbee,
		Count:       len(plants),
		Plants:      plants,
	}
	writeJSONResponse(w, r, http.StatusOK, resp)
}

func (s *Server) handlePlantByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	key := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/plants/"))
	if key == "" {
		s.handlePlants(w, r)
		return
	}
	if strings.Contains(key, "/") {
		writeJSONError(w, http.StatusNotFound, "plant not found")
		return
	}

	window, ok := parsePlantWindowParam(r.URL.Query().Get("window"))
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "invalid window; use 24h, 7d, or 30d")
		return
	}
	if s.cfg.MQTTAddr == "" && s.cfg.ProxyHermiURL != "" {
		s.proxyGET(w, r, buildProxiedPlantsPath("/api/plants/"+url.PathEscape(key), window, r.URL.Query().Get("tz")))
		return
	}
	loc, tzName := parseTimezoneParam(r.URL.Query().Get("tz"))
	now := s.cfg.Now()

	var zigbee ZigbeeStatus
	var sensors []SensorStatus
	if s.sensors != nil {
		zigbee, sensors = s.sensors.Snapshot()
	}

	matchIdx := -1
	keyLower := strings.ToLower(key)
	// Lookup priority: IEEE address -> slug -> friendly name.
	for i, ss := range sensors {
		if strings.ToLower(ss.ID) == keyLower {
			matchIdx = i
			break
		}
	}
	if matchIdx < 0 {
		for i, ss := range sensors {
			if slugifyPlantName(ss.DisplayName) == keyLower {
				matchIdx = i
				break
			}
		}
	}
	if matchIdx < 0 {
		for i, ss := range sensors {
			if strings.ToLower(ss.FriendlyName) == keyLower {
				matchIdx = i
				break
			}
		}
	}
	if matchIdx < 0 {
		writeJSONError(w, http.StatusNotFound, "plant not found")
		return
	}

	record := s.buildPlantAPIRecord(sensors[matchIdx], window, loc)
	resp := PlantSingleAPIResponse{
		GeneratedAt:    now.UTC().Format(time.RFC3339),
		UpdatedAt:      now.In(loc).Format("15:04"),
		Window:         record.Trends.Window,
		Timezone:       tzName,
		Zigbee:         zigbee,
		PlantAPIRecord: record,
	}
	writeJSONResponse(w, r, http.StatusOK, resp)
}

func (s *Server) buildPlantAPIRecord(ss SensorStatus, requestedWindow string, loc *time.Location) PlantAPIRecord {
	effWindow := requestedWindow
	if effWindow == "" {
		effWindow = ss.DefaultWindow
		if effWindow == "" {
			effWindow = "24h"
		}
	}

	dailyDays := 7
	if effWindow == "30d" {
		dailyDays = 30
	}

	rec := PlantAPIRecord{
		ID:            ss.ID,
		Slug:          slugifyPlantName(ss.DisplayName),
		Name:          ss.DisplayName,
		FriendlyName:  ss.FriendlyName,
		ImageURL:      plantImageURL(ss),
		Model:         ss.Model,
		Vendor:        ss.Vendor,
		Available:     ss.Available,
		Stale:         ss.Stale,
		Status:        ss.StatusText,
		LastSeen:      ss.LastSeen,
		LastSeenAgo:   ss.LastSeenAgo,
		Battery:       copyFloatPtr(ss.Battery),
		BatteryLow:    copyBoolPtr(ss.BatteryLow),
		LinkQuality:   copyFloatPtr(ss.LinkQuality),
		DefaultWindow: ss.DefaultWindow,
		Trends: PlantAPITrends{
			Window:      effWindow,
			Moisture:    selectTrendWindow(ss.MoistureTrends, effWindow),
			Temperature: selectTrendWindow(ss.TempTrends, effWindow),
			Illuminance: selectTrendWindow(ss.LightTrends, effWindow),
		},
	}

	if rec.DefaultWindow == "" {
		rec.DefaultWindow = "24h"
	}

	if ss.LastSeen != "" {
		if parsed, err := time.Parse(time.RFC3339, ss.LastSeen); err == nil {
			rec.LastSeenLocal = parsed.In(loc).Format("15:04")
		}
	}

	var mRange, tRange, lRange *MetricRange
	if ss.Plant != nil {
		rec.Species = ss.Plant.Species
		rec.Location = ss.Plant.Location
		mRange = copyMetricRange(ss.Plant.Moisture)
		tRange = copyMetricRange(ss.Plant.Temperature)
		lRange = copyMetricRange(ss.Plant.Illuminance)
	}

	if ss.MoisturePercent != nil {
		rec.Moisture = &PlantAPIMetric{
			Value:   *ss.MoisturePercent,
			Label:   ss.MoistureLabel,
			Unit:    "%",
			Tone:    ss.MoistureTone,
			State:   ss.MoistureState,
			InRange: metricInRange(*ss.MoisturePercent, mRange),
			Ideal:   mRange,
		}
	}
	if ss.Temperature != nil {
		rec.Temperature = &PlantAPIMetric{
			Value:   *ss.Temperature,
			Unit:    "°C",
			Tone:    ss.TempTone,
			InRange: metricInRange(*ss.Temperature, tRange),
			Ideal:   tRange,
		}
	}
	if ss.Illuminance != nil {
		var lastSeen time.Time
		if ss.LastSeen != "" {
			if parsed, err := time.Parse(time.RFC3339, ss.LastSeen); err == nil {
				lastSeen = parsed
			}
		}
		dayAvg := daytimeAvgIlluminanceForDay(s.history, ss.ID, ss.Illuminance, lastSeen, s.cfg.Now(), loc)
		peak := peakIlluminanceForDay(s.history, ss.ID, ss.Illuminance, lastSeen, s.cfg.Now(), loc)
		rec.Illuminance = &PlantAPIMetric{
			Value:           *ss.Illuminance,
			Unit:            "lx",
			Tone:            ss.LightTone,
			Hint:            lightHint(ss),
			DaytimeAvgToday: dayAvg,
			DaytimeAvgTone:  evalLightTone(dayAvg, lRange),
			PeakToday:       peak,
			PeakTone:        evalLightTone(peak, lRange),
			InRange:         metricInRange(*ss.Illuminance, lRange),
			Ideal:           lRange,
		}
	}
	if ss.SoilMoisture != nil && ss.Humidity != nil {
		rec.AirHumidity = &PlantAPIMetric{
			Value: *ss.Humidity,
			Unit:  "%",
		}
	}
	if ss.Conductivity != nil {
		rec.Conductivity = &PlantAPIMetric{
			Value: *ss.Conductivity,
			Unit:  "µS/cm",
		}
	}

	if s.history != nil {
		rec.Hourly = s.history.HourlyBuckets(ss.ID, 24, loc)
		rec.Daily = s.history.DailyBuckets(ss.ID, dailyDays, loc)
	} else {
		rec.Hourly = []PlantHourlyBucket{}
		rec.Daily = []PlantDailyBucket{}
	}

	return rec
}

func parsePlantWindowParam(raw string) (string, bool) {
	w := strings.ToLower(strings.TrimSpace(raw))
	switch w {
	case "", "24h", "7d", "30d":
		return w, true
	default:
		return "", false
	}
}

func parseTimezoneParam(raw string) (*time.Location, string) {
	name := strings.TrimSpace(raw)
	if name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc, loc.String()
		}
	}
	return time.Local, time.Local.String()
}

func buildProxiedPlantsPath(basePath, window, tz string) string {
	q := url.Values{}
	if window != "" {
		q.Set("window", window)
	}
	if tz := strings.TrimSpace(tz); tz != "" {
		q.Set("tz", tz)
	}
	if encoded := q.Encode(); encoded != "" {
		return basePath + "?" + encoded
	}
	return basePath
}

func slugifyPlantName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func metricInRange(val float64, r *MetricRange) *bool {
	if r == nil {
		return nil
	}
	ok := val >= r.Min && val <= r.Max
	return &ok
}

func copyMetricRange(r *MetricRange) *MetricRange {
	if r == nil {
		return nil
	}
	cp := *r
	return &cp
}

func writeJSONResponse(w http.ResponseWriter, r *http.Request, status int, payload any) {
	setSecurityHeaders(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	setSecurityHeaders(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Error string `json:"error"`
	}{Error: msg})
}
