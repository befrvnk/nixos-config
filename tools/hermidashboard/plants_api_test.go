package hermidashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPlantsAPIEndpoints(t *testing.T) {
	now := time.Date(2027, 1, 1, 10, 30, 0, 0, time.UTC)
	srv := NewServer(Config{
		ProcRoot:      filepath.Join(t.TempDir(), "missing"),
		SysRoot:       filepath.Join(t.TempDir(), "missing"),
		MQTTAddr:      "127.0.0.1:1883",
		MQTTBaseTopic: "zigbee2mqtt",
		Plants: map[string]PlantProfile{
			"0xa4c13813c7c1e284": {
				Name:        "Monstera",
				Species:     "Monstera deliciosa",
				Location:    "Living Room",
				Image:       "monstera",
				Moisture:    &MetricRange{Min: 30, Max: 60},
				Temperature: &MetricRange{Min: 18, Max: 27},
				Illuminance: &MetricRange{Min: 500, Max: 5000},
			},
		},
		ReadlinkFn:  func(string) (string, error) { return "", os.ErrNotExist },
		DiskUsageFn: func(path string) (DiskStats, error) { return DiskStats{Mount: path}, nil },
		Now:         func() time.Time { return now },
	})

	srv.sensors.SetMQTTConnected(true)
	srv.sensors.HandleMessage("zigbee2mqtt/bridge/state", []byte(`{"state":"online"}`))
	srv.sensors.HandleMessage("zigbee2mqtt/bridge/devices", []byte(`[
		{"ieee_address":"0xa4c13813c7c1e284","friendly_name":"0xa4c13813c7c1e284","type":"EndDevice","disabled":false,"definition":{"model":"HZ-SL10","vendor":"Haozee"}}
	]`))

	// Readings across two days, including a dark (< 20 lx) sample today that must not skew daytime avg.
	day1 := now.Add(-26 * time.Hour).Format(time.RFC3339)
	todayDark := now.Add(-6 * time.Hour).Format(time.RFC3339)
	todayBright := now.Add(-3 * time.Hour).Format(time.RFC3339)
	today := now.Add(-15 * time.Minute).Format(time.RFC3339)
	srv.sensors.HandleMessage("zigbee2mqtt/0xa4c13813c7c1e284", []byte(`{"soil_moisture":55,"temperature":22.4,"illuminance":900,"battery":100,"linkquality":88,"last_seen":"`+day1+`"}`))
	srv.sensors.HandleMessage("zigbee2mqtt/0xa4c13813c7c1e284", []byte(`{"soil_moisture":48,"temperature":20.5,"illuminance":5,"battery":100,"linkquality":90,"last_seen":"`+todayDark+`"}`))
	srv.sensors.HandleMessage("zigbee2mqtt/0xa4c13813c7c1e284", []byte(`{"soil_moisture":48,"temperature":22.1,"illuminance":1050,"battery":100,"linkquality":91,"last_seen":"`+todayBright+`"}`))
	srv.sensors.HandleMessage("zigbee2mqtt/0xa4c13813c7c1e284", []byte(`{"soil_moisture":48,"temperature":23.1,"illuminance":750,"battery":100,"linkquality":92,"last_seen":"`+today+`"}`))

	handler := srv.Handler()

	// GET /api/plants with explicit timezone
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plants?tz=Europe/Berlin", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/plants: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}

	var list PlantsAPIResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode /api/plants: %v", err)
	}
	if list.Count != 1 || len(list.Plants) != 1 || list.UpdatedAt != "11:30" || list.Timezone != "Europe/Berlin" {
		t.Fatalf("unexpected /api/plants header: %+v", list)
	}
	p := list.Plants[0]
	if p.Slug != "monstera" || p.Name != "Monstera" || p.ImageURL != "/api/plants/images/monstera" {
		t.Fatalf("unexpected plant identity: %+v", p)
	}
	if p.LastSeenLocal != "11:15" {
		t.Fatalf("expected LastSeenLocal 11:15 in Europe/Berlin, got %q", p.LastSeenLocal)
	}
	if p.Moisture == nil || p.Moisture.Value != 48 || p.Moisture.InRange == nil || !*p.Moisture.InRange || p.Moisture.State != "Ideal" {
		t.Fatalf("unexpected moisture metric: %+v", p.Moisture)
	}
	if p.Illuminance == nil || p.Illuminance.Hint != "Bright indirect" || p.Illuminance.InRange == nil || !*p.Illuminance.InRange {
		t.Fatalf("unexpected illuminance metric: %+v", p.Illuminance)
	}
	if p.Illuminance.DaytimeAvgToday == nil || *p.Illuminance.DaytimeAvgToday != 900 || p.Illuminance.DaytimeAvgTone != "ok" {
		t.Fatalf("expected illuminance daytime_avg_today=900 ok, got %+v", p.Illuminance)
	}
	if p.Illuminance.PeakToday == nil || *p.Illuminance.PeakToday != 1050 || p.Illuminance.PeakTone != "ok" {
		t.Fatalf("expected illuminance peak_today=1050 ok, got %+v", p.Illuminance)
	}
	if len(p.Hourly) != 24 || len(p.Daily) != 7 || !p.Daily[len(p.Daily)-1].IsToday || p.Daily[len(p.Daily)-1].Label != "Today" {
		t.Fatalf("unexpected buckets: hourly=%d daily=%d last=%+v", len(p.Hourly), len(p.Daily), p.Daily[len(p.Daily)-1])
	}
	if !p.Daily[len(p.Daily)-1].HasData || p.Daily[len(p.Daily)-1].MoistureAvg == nil || *p.Daily[len(p.Daily)-1].MoistureAvg != 48 {
		t.Fatalf("expected today bucket moisture_avg=48, got %+v", p.Daily[len(p.Daily)-1])
	}
	if p.Daily[len(p.Daily)-1].IlluminanceDaytimeAvg == nil || *p.Daily[len(p.Daily)-1].IlluminanceDaytimeAvg != 900 {
		t.Fatalf("expected today bucket illuminance_daytime_avg=900, got %+v", p.Daily[len(p.Daily)-1])
	}
	if p.Daily[len(p.Daily)-1].IlluminanceMax == nil || *p.Daily[len(p.Daily)-1].IlluminanceMax != 1050 {
		t.Fatalf("expected today bucket illuminance_max=1050, got %+v", p.Daily[len(p.Daily)-1])
	}

	// GET /api/plants/monstera?window=30d (slug lookup + 30 daily buckets)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plants/monstera?window=30d", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/plants/monstera?window=30d: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var single PlantSingleAPIResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &single); err != nil {
		t.Fatalf("decode single plant: %v", err)
	}
	if single.Window != "30d" || single.Trends.Window != "30d" || len(single.Daily) != 30 {
		t.Fatalf("unexpected 30d single plant response: window=%q daily=%d", single.Window, len(single.Daily))
	}
	if single.Trends.Moisture == nil || single.Trends.Moisture.SpanLabel != "30d" || len(single.Trends.Moisture.Points) != 4 {
		t.Fatalf("unexpected 30d moisture trend: %+v", single.Trends.Moisture)
	}
	if single.Trends.Illuminance == nil || single.Trends.Illuminance.SpanLabel != "30d" || len(single.Trends.Illuminance.Points) != 2 {
		t.Fatalf("unexpected 30d illuminance trend: %+v", single.Trends.Illuminance)
	}

	// GET /api/plants/<ieee>
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plants/0xa4c13813c7c1e284", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/plants/<ieee>: code=%d", rec.Code)
	}

	// Invalid window -> 400
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plants?window=5m", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("GET /api/plants?window=5m: code=%d, want 400", rec.Code)
	}

	// Unknown plant & nested path -> 404
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plants/unknown", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/plants/unknown: code=%d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plants/monstera/extra", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/plants/monstera/extra: code=%d, want 404", rec.Code)
	}

	// Method not allowed -> 405
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/plants", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/plants: code=%d, want 405", rec.Code)
	}

	// Trailing slash delegates to list
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plants/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/plants/: code=%d, want 200", rec.Code)
	}

	// Confirm /api/plants/images/ route still takes precedence
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plants/images/monstera", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("GET /api/plants/images/monstera: code=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
}
