package hermidashboard

import (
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
