package hermidashboard

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSensorStoreBridgeDevicesAndRenameHistory(t *testing.T) {
	now := time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC)
	history := NewHistoryStore("", func() time.Time { return now })
	store := NewSensorStore("zigbee2mqtt", true, history, func() time.Time { return now })

	store.SetMQTTConnected(true)
	store.HandleMessage("zigbee2mqtt/bridge/state", []byte(`{"state":"online"}`))
	store.HandleMessage("zigbee2mqtt/bridge/devices", []byte(`[
		{"ieee_address":"0xcoord","friendly_name":"Coordinator","type":"Coordinator","disabled":false},
		{"ieee_address":"0xdisabled","friendly_name":"Old Sensor","type":"EndDevice","disabled":true},
		{"ieee_address":"0xplant1","friendly_name":"Monstera","type":"EndDevice","disabled":false,"definition":{"model":"SGS01","vendor":"Tuya","description":"Soil sensor"}}
	]`))

	// Should ignore /set and /get topics and bridge/logging.
	store.HandleMessage("zigbee2mqtt/Monstera/set", []byte(`{"soil_moisture":99}`))
	store.HandleMessage("zigbee2mqtt/bridge/logging", []byte(`{"message":"hi"}`))

	t1 := now.Add(-2 * time.Hour).Format(time.RFC3339)
	t2 := now.Add(-1 * time.Hour).Format(time.RFC3339)

	store.HandleMessage("zigbee2mqtt/Monstera/availability", []byte(`{"state":"online"}`))
	store.HandleMessage("zigbee2mqtt/Monstera", []byte(`{"soil_moisture":35,"temperature":21.5,"illuminance_lux":420,"soil_conductivity":310,"battery":88,"linkquality":112,"last_seen":"`+t1+`"}`))
	// Partial update preserves previous fields.
	store.HandleMessage("zigbee2mqtt/Monstera", []byte(`{"soil_moisture":32,"last_seen":"`+t2+`"}`))

	// Rename device in Zigbee2MQTT; history must stay attached to ieee_address.
	store.HandleMessage("zigbee2mqtt/bridge/devices", []byte(`[
		{"ieee_address":"0xplant1","friendly_name":"Living Room Monstera","type":"EndDevice","disabled":false,"definition":{"model":"SGS01","vendor":"Tuya","description":"Soil sensor"}}
	]`))

	z, sensors := store.Snapshot()
	if !z.Enabled || !z.MQTTConnected || z.BridgeState != "online" || z.DeviceCount != 1 {
		t.Fatalf("unexpected zigbee status: %+v", z)
	}
	if len(sensors) != 1 {
		t.Fatalf("expected 1 sensor, got %d", len(sensors))
	}
	s := sensors[0]
	if s.ID != "0xplant1" || s.FriendlyName != "Living Room Monstera" {
		t.Fatalf("unexpected sensor identity after rename: %+v", s)
	}
	if s.MoistureLabel != "Soil Moisture" || s.MoisturePercent == nil || *s.MoisturePercent != 32 || s.MoistureTone != "warn" {
		t.Fatalf("unexpected moisture: %+v", s)
	}
	if s.Temperature == nil || *s.Temperature != 21.5 || s.Battery == nil || *s.Battery != 88 {
		t.Fatalf("expected partial update to retain temp/battery, got %+v", s)
	}
	if s.Illuminance == nil || *s.Illuminance != 420 || s.Conductivity == nil || *s.Conductivity != 310 {
		t.Fatalf("unexpected lux/conductivity: %+v", s)
	}
	if s.MoistureHistory == nil || len(s.MoistureHistory.Points) != 2 {
		t.Fatalf("expected 2 history points preserved across rename, got %+v", s.MoistureHistory)
	}
	if !s.Available || s.Stale || s.StatusText != "Online" || s.LastSeenAgo != "1h ago" {
		t.Fatalf("unexpected availability/freshness: %+v", s)
	}
}

func TestSensorStoreStaleAndHumidityFallback(t *testing.T) {
	now := time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC)
	store := NewSensorStore("zigbee2mqtt", true, NewHistoryStore("", func() time.Time { return now }), func() time.Time { return now })

	oldTS := now.Add(-30 * time.Hour).UnixMilli()
	store.HandleMessage("zigbee2mqtt/Greenhouse", []byte(`{"humidity":22,"temperature":18.4,"last_seen":`+strconvI64(oldTS)+`}`))

	_, sensors := store.Snapshot()
	if len(sensors) != 1 {
		t.Fatalf("expected 1 sensor, got %d", len(sensors))
	}
	s := sensors[0]
	if !s.Stale || s.Available || s.StatusText != "Stale" {
		t.Fatalf("expected stale status, got %+v", s)
	}
	if s.MoistureLabel != "Humidity" || s.MoistureTone != "crit" {
		t.Fatalf("expected humidity fallback with crit tone, got %+v", s)
	}
}

func TestSensorStorePlantMappingAndRanges(t *testing.T) {
	now := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	plantsFile := filepath.Join(t.TempDir(), "plants.json")
	content := `{
		"0xA4C13813C7C1E284": {
			"name": "Monstera",
			"species": "Monstera deliciosa",
			"location": "Living Room",
			"image": "monstera",
			"moisture": {"min": 30, "max": 60},
			"temperature": {"min": 18, "max": 27},
			"illuminance": {"min": 500, "max": 5000}
		}
	}`
	if err := os.WriteFile(plantsFile, []byte(content), 0o600); err != nil {
		t.Fatalf("write plants file: %v", err)
	}
	plants, err := loadPlantsFile(plantsFile)
	if err != nil {
		t.Fatalf("loadPlantsFile: %v", err)
	}

	store := NewSensorStore("zigbee2mqtt", true, NewHistoryStore("", func() time.Time { return now }), func() time.Time { return now })
	store.SetPlants(plants)
	store.HandleMessage("zigbee2mqtt/bridge/devices", []byte(`[
		{"ieee_address":"0xa4c13813c7c1e284","friendly_name":"0xa4c13813c7c1e284","type":"EndDevice","disabled":false,"definition":{"model":"HZ-SL10","vendor":"Haozee"}}
	]`))
	store.HandleMessage("zigbee2mqtt/0xa4c13813c7c1e284", []byte(`{"soil_moisture":0,"temperature":24.2,"illuminance":24,"battery":100,"last_seen":"`+now.Format(time.RFC3339)+`"}`))

	_, sensors := store.Snapshot()
	if len(sensors) != 1 {
		t.Fatalf("expected 1 sensor, got %d", len(sensors))
	}
	s := sensors[0]
	if s.DisplayName != "Monstera" || s.Slug != "monstera" || s.Plant == nil || s.Plant.Location != "Living Room" || s.Plant.Species != "Monstera deliciosa" || s.Plant.Image != "monstera" {
		t.Fatalf("unexpected plant mapping: %+v", s)
	}
	if s.DaytimeAvgIlluminanceToday == nil || *s.DaytimeAvgIlluminanceToday != 24 || s.DaytimeLightTone != "" {
		t.Fatalf("expected daytime avg illuminance 24 (neutral), got avg=%v tone=%q", s.DaytimeAvgIlluminanceToday, s.DaytimeLightTone)
	}
	if s.PeakIlluminanceToday == nil || *s.PeakIlluminanceToday != 24 || s.PeakLightTone != "" {
		t.Fatalf("expected peak illuminance 24 (neutral), got peak=%v tone=%q", s.PeakIlluminanceToday, s.PeakLightTone)
	}
	if s.DefaultWindow != "24h" || s.MoistureTrends == nil || s.MoistureTrends.H24 == nil || s.MoistureTrends.H24.SpanLabel != "24h" {
		t.Fatalf("expected 24h default window and moisture trend, got def=%q trends=%+v", s.DefaultWindow, s.MoistureTrends)
	}
	if s.MoistureTrends.D7 == nil || s.MoistureTrends.D7.SpanLabel != "7d" || s.MoistureTrends.D30 == nil || s.MoistureTrends.D30.SpanLabel != "30d" {
		t.Fatalf("expected 7d and 30d moisture trend windows, got %+v", s.MoistureTrends)
	}
	if s.LightHistory == nil || s.LightTrends == nil || s.LightTrends.H24 == nil || s.LightTrends.D7 == nil || s.LightTrends.D30 == nil {
		t.Fatalf("expected 24h/7d/30d light trend windows and light history, got hist=%+v trends=%+v", s.LightHistory, s.LightTrends)
	}
	if s.MoistureTone != "crit" || s.MoistureState != "Too dry" {
		t.Fatalf("expected crit/Too dry at 0%%, got tone=%q state=%q", s.MoistureTone, s.MoistureState)
	}
	if s.TempTone != "ok" || s.LightTone != "" {
		t.Fatalf("expected temp ok and low light neutral, got temp=%q light=%q", s.TempTone, s.LightTone)
	}

	// Test ideal moisture, warm warning, and bright light warning.
	store.HandleMessage("zigbee2mqtt/0xa4c13813c7c1e284", []byte(`{"soil_moisture":45,"temperature":29.0,"illuminance":6000,"last_seen":"`+now.Add(time.Minute).Format(time.RFC3339)+`"}`))
	_, sensors = store.Snapshot()
	s = sensors[0]
	if s.MoistureTone != "ok" || s.MoistureState != "Ideal" {
		t.Fatalf("expected ok/Ideal at 45%%, got tone=%q state=%q", s.MoistureTone, s.MoistureState)
	}
	if s.TempTone != "warn" || s.LightTone != "warn" {
		t.Fatalf("expected temp warn and high light warn, got temp=%q light=%q", s.TempTone, s.LightTone)
	}
	if s.DaytimeAvgIlluminanceToday == nil || *s.DaytimeAvgIlluminanceToday != 3012 || s.DaytimeLightTone != "ok" {
		t.Fatalf("expected daytime avg illuminance 3012 (ok), got avg=%v tone=%q", s.DaytimeAvgIlluminanceToday, s.DaytimeLightTone)
	}

	// Test overwatered critical state and extreme cold.
	store.HandleMessage("zigbee2mqtt/0xa4c13813c7c1e284", []byte(`{"soil_moisture":80,"temperature":12.0,"last_seen":"`+now.Add(2*time.Minute).Format(time.RFC3339)+`"}`))
	_, sensors = store.Snapshot()
	s = sensors[0]
	if s.MoistureTone != "crit" || s.MoistureState != "Too wet" || s.TempTone != "crit" {
		t.Fatalf("expected crit/Too wet and temp crit, got moisture=%q/%q temp=%q", s.MoistureTone, s.MoistureState, s.TempTone)
	}
}

func strconvI64(v int64) string {
	const digits = "0123456789"
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = digits[v%10]
		v /= 10
	}
	return string(buf[i:])
}
