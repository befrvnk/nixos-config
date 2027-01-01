package hermidashboard

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const sensorStaleAfter = 24 * time.Hour

// ZigbeeStatus summarizes MQTT and Zigbee2MQTT bridge health.
type ZigbeeStatus struct {
	Enabled       bool   `json:"enabled"`
	MQTTConnected bool   `json:"mqtt_connected"`
	BridgeState   string `json:"bridge_state"`
	DeviceCount   int    `json:"device_count"`
}

// TrendWindows groups downsampled trend series by fixed time window.
type TrendWindows struct {
	H24 *SeriesSummary `json:"24h,omitempty"`
	D7  *SeriesSummary `json:"7d,omitempty"`
	D30 *SeriesSummary `json:"30d,omitempty"`
}

// SensorStatus describes a single paired Zigbee sensor and its trend series.
type SensorStatus struct {
	ID                   string         `json:"id"`
	Slug                 string         `json:"slug,omitempty"`
	DisplayName          string         `json:"display_name"`
	FriendlyName         string         `json:"friendly_name"`
	Plant                *PlantProfile  `json:"plant,omitempty"`
	Model                string         `json:"model,omitempty"`
	Vendor               string         `json:"vendor,omitempty"`
	Description          string         `json:"description,omitempty"`
	Available            bool           `json:"available"`
	Stale                bool           `json:"stale"`
	StatusText           string         `json:"status_text"`
	MoisturePercent      *float64       `json:"moisture_percent,omitempty"`
	MoistureLabel        string         `json:"moisture_label,omitempty"`
	MoistureTone         string         `json:"moisture_tone,omitempty"`
	MoistureState        string         `json:"moisture_state,omitempty"`
	SoilMoisture         *float64       `json:"soil_moisture,omitempty"`
	Humidity             *float64       `json:"humidity,omitempty"`
	Temperature          *float64       `json:"temperature,omitempty"`
	TempTone             string         `json:"temp_tone,omitempty"`
	Illuminance                *float64       `json:"illuminance,omitempty"`
	LightTone                  string         `json:"light_tone,omitempty"`
	DaytimeAvgIlluminanceToday *float64       `json:"daytime_avg_illuminance_today,omitempty"`
	DaytimeLightTone           string         `json:"daytime_light_tone,omitempty"`
	PeakIlluminanceToday       *float64       `json:"peak_illuminance_today,omitempty"`
	PeakLightTone              string         `json:"peak_light_tone,omitempty"`
	Conductivity               *float64       `json:"conductivity,omitempty"`
	Battery         *float64       `json:"battery,omitempty"`
	BatteryLow      *bool          `json:"battery_low,omitempty"`
	Voltage         *float64       `json:"voltage,omitempty"`
	LinkQuality     *float64       `json:"linkquality,omitempty"`
	LastSeen        string         `json:"last_seen,omitempty"`
	LastSeenAgo     string         `json:"last_seen_ago,omitempty"`
	DefaultWindow   string         `json:"default_window,omitempty"`
	MoistureHistory *SeriesSummary `json:"moisture_history,omitempty"`
	TempHistory     *SeriesSummary `json:"temp_history,omitempty"`
	LightHistory    *SeriesSummary `json:"light_history,omitempty"`
	MoistureTrends  *TrendWindows  `json:"moisture_trends,omitempty"`
	TempTrends      *TrendWindows  `json:"temp_trends,omitempty"`
	LightTrends     *TrendWindows  `json:"light_trends,omitempty"`
}

type sensorRecord struct {
	id                string
	ieeeAddress       string
	friendlyName      string
	model             string
	vendor            string
	description       string
	knownFromBridge   bool
	availabilityKnown bool
	available         bool

	soilMoisture *float64
	humidity     *float64
	temperature  *float64
	illuminance  *float64
	conductivity *float64
	battery      *float64
	batteryLow   *bool
	voltage      *float64
	linkQuality  *float64
	lastSeen     time.Time
}

type bridgeDevice struct {
	IEEEAddress  string `json:"ieee_address"`
	FriendlyName string `json:"friendly_name"`
	Type         string `json:"type"`
	Disabled     bool   `json:"disabled"`
	Definition   *struct {
		Model       string `json:"model"`
		Vendor      string `json:"vendor"`
		Description string `json:"description"`
	} `json:"definition"`
}

// SensorStore maintains live Zigbee sensor state and delegates trend storage to HistoryStore.
type SensorStore struct {
	mu            sync.RWMutex
	baseTopic     string
	enabled       bool
	mqttConnected bool
	bridgeState   string
	bridgeSeen    bool
	history       *HistoryStore
	now           func() time.Time

	plants     map[string]PlantProfile
	ieeeByName map[string]string
	records    map[string]*sensorRecord
}

// NewSensorStore constructs a SensorStore backed by history.
func NewSensorStore(baseTopic string, enabled bool, history *HistoryStore, now func() time.Time) *SensorStore {
	baseTopic = strings.Trim(strings.TrimSpace(baseTopic), "/")
	if baseTopic == "" {
		baseTopic = "zigbee2mqtt"
	}
	if now == nil {
		now = time.Now
	}
	return &SensorStore{
		baseTopic:   baseTopic,
		enabled:     enabled,
		bridgeState: "unknown",
		history:     history,
		now:         now,
		ieeeByName:  make(map[string]string),
		records:     make(map[string]*sensorRecord),
	}
}

// SetPlants configures declarative plant mappings keyed by IEEE address or friendly name.
func (st *SensorStore) SetPlants(plants map[string]PlantProfile) {
	st.mu.Lock()
	st.plants = normalizePlants(plants)
	st.mu.Unlock()
}

// SetMQTTConnected updates broker connection state.
func (st *SensorStore) SetMQTTConnected(connected bool) {
	st.mu.Lock()
	st.mqttConnected = connected
	if !connected {
		st.bridgeState = "unknown"
	}
	st.mu.Unlock()
}

// HandleMessage processes a single MQTT publish from Zigbee2MQTT.
func (st *SensorStore) HandleMessage(topic string, payload []byte) {
	prefix := st.baseTopic + "/"
	if !strings.HasPrefix(topic, prefix) {
		return
	}
	rel := strings.TrimPrefix(topic, prefix)
	if rel == "" {
		return
	}

	switch rel {
	case "bridge/state":
		st.handleBridgeState(payload)
		return
	case "bridge/devices":
		st.handleBridgeDevices(payload)
		return
	}

	if strings.HasPrefix(rel, "bridge/") {
		return
	}

	if strings.HasSuffix(rel, "/availability") {
		name := strings.TrimSuffix(rel, "/availability")
		if name == "" || strings.Contains(name, "/") {
			return
		}
		st.handleAvailability(name, payload)
		return
	}

	// Ignore /set, /get, or any other nested subtopics.
	if strings.Contains(rel, "/") {
		return
	}
	st.handleDeviceState(rel, payload)
}

func (st *SensorStore) handleBridgeState(payload []byte) {
	state := parseOnlineState(payload)
	if state == "" {
		return
	}
	st.mu.Lock()
	st.bridgeState = state
	st.mu.Unlock()
}

func (st *SensorStore) handleBridgeDevices(payload []byte) {
	var devs []bridgeDevice
	if err := json.Unmarshal(payload, &devs); err != nil {
		return
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	st.bridgeSeen = true
	newIEEEByName := make(map[string]string, len(devs))
	activeIEEEs := make(map[string]bool, len(devs))

	for _, d := range devs {
		if d.Type == "Coordinator" || d.Disabled || d.IEEEAddress == "" || d.FriendlyName == "" {
			continue
		}
		activeIEEEs[d.IEEEAddress] = true
		newIEEEByName[d.FriendlyName] = d.IEEEAddress

		// Migrate any record previously keyed by friendly_name before bridge/devices arrived.
		rec := st.records[d.IEEEAddress]
		if legacy, ok := st.records[d.FriendlyName]; ok && legacy != rec {
			if rec == nil {
				rec = legacy
				rec.id = d.IEEEAddress
				st.records[d.IEEEAddress] = rec
			}
			delete(st.records, d.FriendlyName)
		}
		if rec == nil {
			rec = &sensorRecord{id: d.IEEEAddress}
			st.records[d.IEEEAddress] = rec
		}

		rec.ieeeAddress = d.IEEEAddress
		rec.friendlyName = d.FriendlyName
		rec.knownFromBridge = true
		if d.Definition != nil {
			rec.model = d.Definition.Model
			rec.vendor = d.Definition.Vendor
			rec.description = d.Definition.Description
		}
	}

	for id, rec := range st.records {
		if rec.knownFromBridge && !activeIEEEs[rec.ieeeAddress] {
			delete(st.records, id)
		}
	}
	st.ieeeByName = newIEEEByName
}

func (st *SensorStore) handleAvailability(friendlyName string, payload []byte) {
	state := parseOnlineState(payload)
	if state == "" {
		return
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	id := friendlyName
	if ieee, ok := st.ieeeByName[friendlyName]; ok {
		id = ieee
	}
	rec := st.records[id]
	if rec == nil {
		rec = &sensorRecord{
			id:           id,
			friendlyName: friendlyName,
		}
		st.records[id] = rec
	}
	rec.availabilityKnown = true
	rec.available = state == "online"
}

func (st *SensorStore) handleDeviceState(friendlyName string, payload []byte) {
	var raw map[string]any
	if err := json.Unmarshal(payload, &raw); err != nil {
		return
	}

	soilMoisture, hasSoil := jsonFloat(raw, "soil_moisture")
	humidity, hasHum := jsonFloat(raw, "humidity")
	temperature, hasTemp := jsonFloat(raw, "temperature")
	illuminance, hasLux := jsonFloat(raw, "illuminance_lux")
	if !hasLux {
		illuminance, hasLux = jsonFloat(raw, "illuminance")
	}
	conductivity, hasCond := jsonFloat(raw, "soil_conductivity")
	if !hasCond {
		conductivity, hasCond = jsonFloat(raw, "conductivity")
	}
	battery, hasBat := jsonFloat(raw, "battery")
	batteryLow, hasBatLow := jsonBool(raw, "battery_low")
	voltage, hasVolt := jsonFloat(raw, "voltage")
	linkQuality, hasLQI := jsonFloat(raw, "linkquality")
	lastSeen, hasLastSeen := jsonLastSeen(raw)

	if !hasSoil && !hasHum && !hasTemp && !hasLux && !hasCond && !hasBat && !hasBatLow && !hasVolt && !hasLQI && !hasLastSeen {
		return
	}

	if !hasLastSeen {
		lastSeen = st.now()
	}

	st.mu.Lock()
	id := friendlyName
	if ieee, ok := st.ieeeByName[friendlyName]; ok {
		id = ieee
	}
	rec := st.records[id]
	if rec == nil {
		rec = &sensorRecord{
			id:           id,
			friendlyName: friendlyName,
		}
		st.records[id] = rec
	}
	if rec.friendlyName == "" {
		rec.friendlyName = friendlyName
	}

	if hasSoil {
		v := round1(soilMoisture)
		rec.soilMoisture = &v
	}
	if hasHum {
		v := round1(humidity)
		rec.humidity = &v
	}
	if hasTemp {
		v := round1(temperature)
		rec.temperature = &v
	}
	if hasLux {
		v := round1(illuminance)
		rec.illuminance = &v
	}
	if hasCond {
		v := round1(conductivity)
		rec.conductivity = &v
	}
	if hasBat {
		v := round1(battery)
		rec.battery = &v
	}
	if hasBatLow {
		v := batteryLow
		rec.batteryLow = &v
	}
	if hasVolt {
		v := round1(voltage)
		rec.voltage = &v
	}
	if hasLQI {
		v := round1(linkQuality)
		rec.linkQuality = &v
	}
	if lastSeen.After(rec.lastSeen) {
		rec.lastSeen = lastSeen
	}

	sample := HistorySample{
		DeviceID:     rec.id,
		Timestamp:    rec.lastSeen.Unix(),
		SoilMoisture: copyFloatPtr(rec.soilMoisture),
		Humidity:     copyFloatPtr(rec.humidity),
		Temperature:  copyFloatPtr(rec.temperature),
		Illuminance:  copyFloatPtr(rec.illuminance),
		Conductivity: copyFloatPtr(rec.conductivity),
		Battery:      copyFloatPtr(rec.battery),
	}
	hasMetric := hasSoil || hasHum || hasTemp || hasLux || hasCond || hasBat
	st.mu.Unlock()

	if st.history != nil && hasMetric {
		st.history.Record(sample)
	}
}

// Snapshot returns the current Zigbee status and sorted sensor cards with 7-day sparklines.
func (st *SensorStore) Snapshot() (ZigbeeStatus, []SensorStatus) {
	now := st.now()

	st.mu.RLock()
	z := ZigbeeStatus{
		Enabled:       st.enabled,
		MQTTConnected: st.mqttConnected,
		BridgeState:   st.bridgeState,
	}

	records := make([]sensorRecord, 0, len(st.records))
	bridgeCount := 0
	for _, rec := range st.records {
		if rec.knownFromBridge {
			bridgeCount++
		}
		records = append(records, *rec)
	}
	if st.bridgeSeen {
		z.DeviceCount = bridgeCount
	} else {
		z.DeviceCount = len(records)
	}
	plants := st.plants
	st.mu.RUnlock()

	out := make([]SensorStatus, 0, len(records))
	for _, rec := range records {
		plant := lookupPlant(plants, rec.ieeeAddress, rec.id, rec.friendlyName)
		displayName := rec.friendlyName
		if plant != nil && plant.Name != "" {
			displayName = plant.Name
		}

		ss := SensorStatus{
			ID:           rec.id,
			Slug:         slugifyPlantName(displayName),
			DisplayName:  displayName,
			FriendlyName: rec.friendlyName,
			Plant:        plant,
			Model:        rec.model,
			Vendor:       rec.vendor,
			Description:  rec.description,
			SoilMoisture: copyFloatPtr(rec.soilMoisture),
			Humidity:     copyFloatPtr(rec.humidity),
			Temperature:  copyFloatPtr(rec.temperature),
			Illuminance:  copyFloatPtr(rec.illuminance),
			Conductivity: copyFloatPtr(rec.conductivity),
			Battery:      copyFloatPtr(rec.battery),
			BatteryLow:   copyBoolPtr(rec.batteryLow),
			Voltage:      copyFloatPtr(rec.voltage),
			LinkQuality:  copyFloatPtr(rec.linkQuality),
		}

		var moistureRange *MetricRange
		var tempRange *MetricRange
		var lightRange *MetricRange
		if plant != nil {
			moistureRange = plant.Moisture
			tempRange = plant.Temperature
			lightRange = plant.Illuminance
		}
		ss.TempTone = evalTempTone(rec.temperature, tempRange)
		ss.LightTone = evalLightTone(rec.illuminance, lightRange)
		dayAvgLux := daytimeAvgIlluminanceForDay(st.history, rec.id, rec.illuminance, rec.lastSeen, now, time.Local)
		ss.DaytimeAvgIlluminanceToday = dayAvgLux
		ss.DaytimeLightTone = evalLightTone(dayAvgLux, lightRange)
		peakLux := peakIlluminanceForDay(st.history, rec.id, rec.illuminance, rec.lastSeen, now, time.Local)
		ss.PeakIlluminanceToday = peakLux
		ss.PeakLightTone = evalLightTone(peakLux, lightRange)

		hasData := !rec.lastSeen.IsZero()
		if hasData {
			ss.LastSeen = rec.lastSeen.UTC().Format(time.RFC3339)
			ss.LastSeenAgo = formatAgo(now.Sub(rec.lastSeen))
			ss.Stale = now.Sub(rec.lastSeen) > sensorStaleAfter
		}

		switch {
		case !hasData:
			ss.Available = rec.availabilityKnown && rec.available
			ss.StatusText = "Waiting for reading"
		case rec.availabilityKnown && !rec.available:
			ss.Available = false
			ss.StatusText = "Offline"
		case ss.Stale:
			ss.Available = false
			ss.StatusText = "Stale"
		default:
			ss.Available = true
			ss.StatusText = "Online"
		}

		defWindow := "24h"
		if st.history != nil {
			defWindow = defaultWindowForAge(now, st.history.OldestTimestamp(rec.id))
		}
		ss.DefaultWindow = defWindow

		if rec.soilMoisture != nil {
			ss.MoisturePercent = copyFloatPtr(rec.soilMoisture)
			ss.MoistureLabel = "Soil Moisture"
			ss.MoistureTone, ss.MoistureState = evalMoisture(*rec.soilMoisture, moistureRange)
			if st.history != nil {
				ss.MoistureTrends = buildTrendWindows(st.history, rec.id, func(s HistorySample) *float64 { return s.SoilMoisture })
				ss.MoistureHistory = selectTrendWindow(ss.MoistureTrends, defWindow)
			}
		} else if rec.humidity != nil {
			ss.MoisturePercent = copyFloatPtr(rec.humidity)
			ss.MoistureLabel = "Humidity"
			ss.MoistureTone, ss.MoistureState = evalMoisture(*rec.humidity, moistureRange)
			if st.history != nil {
				ss.MoistureTrends = buildTrendWindows(st.history, rec.id, func(s HistorySample) *float64 { return s.Humidity })
				ss.MoistureHistory = selectTrendWindow(ss.MoistureTrends, defWindow)
			}
		}

		if rec.temperature != nil && st.history != nil {
			ss.TempTrends = buildTrendWindows(st.history, rec.id, func(s HistorySample) *float64 { return s.Temperature })
			ss.TempHistory = selectTrendWindow(ss.TempTrends, defWindow)
		}

		if rec.illuminance != nil && st.history != nil {
			ss.LightTrends = buildLightTrendWindows(st.history, rec.id, time.Local)
			ss.LightHistory = selectTrendWindow(ss.LightTrends, defWindow)
		}

		out = append(out, ss)
	}

	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].DisplayName) < strings.ToLower(out[j].DisplayName)
	})
	return z, out
}

func parseOnlineState(payload []byte) string {
	trimmed := strings.TrimSpace(string(payload))
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "{") {
		var obj struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil {
			s := strings.ToLower(strings.TrimSpace(obj.State))
			if s == "online" || s == "offline" {
				return s
			}
		}
		return ""
	}
	s := strings.ToLower(strings.Trim(trimmed, `"`))
	if s == "online" || s == "offline" {
		return s
	}
	return ""
}

func jsonFloat(m map[string]any, key string) (float64, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return n, true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

func jsonBool(m map[string]any, key string) (bool, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

func jsonLastSeen(m map[string]any) (time.Time, bool) {
	v, ok := m["last_seen"]
	if !ok || v == nil {
		return time.Time{}, false
	}
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return time.Time{}, false
		}
		if parsed, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return parsed, true
		}
		if parsed, err := time.Parse(time.RFC3339, s); err == nil {
			return parsed, true
		}
		return time.Time{}, false
	case float64:
		if t <= 0 {
			return time.Time{}, false
		}
		// Zigbee2MQTT epoch mode uses milliseconds.
		if t > 1e12 {
			return time.UnixMilli(int64(t)), true
		}
		return time.Unix(int64(t), 0), true
	default:
		return time.Time{}, false
	}
}

func formatAgo(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func defaultWindowForAge(now time.Time, oldestTS int64) string {
	if oldestTS <= 0 {
		return "24h"
	}
	age := now.Sub(time.Unix(oldestTS, 0))
	switch {
	case age > 7*24*time.Hour:
		return "30d"
	case age > 24*time.Hour:
		return "7d"
	default:
		return "24h"
	}
}

func buildTrendWindows(hs *HistoryStore, deviceID string, extract func(HistorySample) *float64) *TrendWindows {
	tw := &TrendWindows{
		H24: hs.SeriesWindow(deviceID, 24*time.Hour, "24h", extract, trendPoints24h),
		D7:  hs.SeriesWindow(deviceID, 7*24*time.Hour, "7d", extract, trendPoints7d),
		D30: hs.SeriesWindow(deviceID, 30*24*time.Hour, "30d", extract, trendPoints30d),
	}
	if tw.H24 == nil && tw.D7 == nil && tw.D30 == nil {
		return nil
	}
	return tw
}

func buildLightTrendWindows(hs *HistoryStore, deviceID string, loc *time.Location) *TrendWindows {
	tw := &TrendWindows{
		H24: hs.SeriesWindow(deviceID, 24*time.Hour, "24h", func(s HistorySample) *float64 { return s.Illuminance }, trendPoints24h),
		D7:  hs.DaytimeLightSeries(deviceID, 7, "7d", loc),
		D30: hs.DaytimeLightSeries(deviceID, 30, "30d", loc),
	}
	if tw.H24 == nil && tw.D7 == nil && tw.D30 == nil {
		return nil
	}
	return tw
}

func selectTrendWindow(tw *TrendWindows, window string) *SeriesSummary {
	if tw == nil {
		return nil
	}
	switch window {
	case "30d":
		if tw.D30 != nil {
			return tw.D30
		}
	case "7d":
		if tw.D7 != nil {
			return tw.D7
		}
	default:
		if tw.H24 != nil {
			return tw.H24
		}
	}
	if tw.H24 != nil {
		return tw.H24
	}
	if tw.D7 != nil {
		return tw.D7
	}
	return tw.D30
}

func daytimeAvgIlluminanceForDay(hs *HistoryStore, deviceID string, current *float64, lastSeen, now time.Time, loc *time.Location) *float64 {
	if loc == nil {
		loc = time.Local
	}
	if hs != nil {
		if avg := hs.DaytimeAvgIlluminanceToday(deviceID, loc); avg != nil {
			return avg
		}
	}
	if current != nil && *current >= daytimeLuxThreshold && !lastSeen.IsZero() && sameLocalDate(lastSeen, now, loc) {
		v := round1(*current)
		return &v
	}
	return nil
}

func peakIlluminanceForDay(hs *HistoryStore, deviceID string, current *float64, lastSeen, now time.Time, loc *time.Location) *float64 {
	if loc == nil {
		loc = time.Local
	}
	var peak *float64
	if hs != nil {
		peak = hs.PeakIlluminanceToday(deviceID, loc)
	}
	if current != nil && !lastSeen.IsZero() && sameLocalDate(lastSeen, now, loc) {
		if peak == nil || *current > *peak {
			v := round1(*current)
			peak = &v
		}
	}
	return peak
}

func sameLocalDate(a, b time.Time, loc *time.Location) bool {
	ya, ma, da := a.In(loc).Date()
	yb, mb, db := b.In(loc).Date()
	return ya == yb && ma == mb && da == db
}

func copyFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func copyBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
