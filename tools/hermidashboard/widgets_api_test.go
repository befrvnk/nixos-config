package hermidashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestWidgetsAPIEndpointHashCachingAndWindowSwitch(t *testing.T) {
	srv := NewServer(Config{
		FixtureFile: filepath.Join("testdata", "dev-snapshot.json"),
	})
	srv.RefreshNow(context.Background())
	handler := srv.Handler()

	// Full initial fetch returns all 7 sections with non-empty HTML and hashes.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/widgets?window=24h", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/widgets: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp1 WidgetsAPIResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("decode /api/widgets: %v", err)
	}
	if len(resp1.Sections) != len(srv.registry.Widgets()) {
		t.Fatalf("expected %d sections, got %d", len(srv.registry.Widgets()), len(resp1.Sections))
	}

	hashPairs := make([]string, 0, len(resp1.Sections))
	var sensorsHTML24h, sensorsHash24h string
	for _, sec := range resp1.Sections {
		if sec.Hash == "" || sec.HTML == "" {
			t.Fatalf("section %q missing hash or html", sec.ID)
		}
		if strings.Contains(sec.HTML, "ZgotmplZ") {
			t.Fatalf("section %q contained ZgotmplZ", sec.ID)
		}
		hashPairs = append(hashPairs, sec.ID+":"+sec.Hash)
		if sec.ID == "sensors" {
			sensorsHTML24h = sec.HTML
			sensorsHash24h = sec.Hash
		}
	}

	// Passing matching hashes omits unchanged HTML.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/widgets?window=24h&hashes="+strings.Join(hashPairs, ","), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/widgets with hashes: code=%d", rec.Code)
	}
	var resp2 WidgetsAPIResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp2); err != nil {
		t.Fatalf("decode cached /api/widgets: %v", err)
	}
	for _, sec := range resp2.Sections {
		if !sec.Unchanged || sec.HTML != "" {
			t.Fatalf("expected section %q unchanged with empty html, got unchanged=%v len=%d", sec.ID, sec.Unchanged, len(sec.HTML))
		}
	}

	// Switching trend window changes only sensors fragment HTML & hash.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/widgets?window=30d&hashes="+strings.Join(hashPairs, ","), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/widgets?window=30d: code=%d", rec.Code)
	}
	var resp3 WidgetsAPIResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp3); err != nil {
		t.Fatalf("decode 30d /api/widgets: %v", err)
	}
	var gotSensors30d *WidgetFragment
	for i := range resp3.Sections {
		sec := &resp3.Sections[i]
		if sec.ID == "sensors" {
			gotSensors30d = sec
		} else if !sec.Unchanged {
			t.Fatalf("expected non-sensor section %q to stay unchanged on window switch", sec.ID)
		}
	}
	if gotSensors30d == nil || gotSensors30d.Unchanged || gotSensors30d.Hash == sensorsHash24h || gotSensors30d.HTML == sensorsHTML24h {
		t.Fatalf("expected sensors fragment to change between 24h and 30d")
	}
	if !strings.Contains(gotSensors30d.HTML, "30d ago") {
		t.Fatalf("expected 30d trend labels in sensors fragment")
	}

	// Invalid window -> 400; non-GET -> 405.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/widgets?window=99y", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid window: code=%d, want 400", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/widgets", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/widgets: code=%d, want 405", rec.Code)
	}
}

func TestWeatherDetailedChartOverlaysAndFallbacks(t *testing.T) {
	w := &WeatherPluginData{
		PlaceName: "Daglfing",
		Current:   WeatherCurrent{Temperature: 5, IconClass: "wi-day-cloudy"},
		Hourly: []WeatherHourlyEntry{
			{Time: "2027-01-01T15:00", Label: "15:00", Temperature: 6, PrecipitationProbability: 10, IconClass: "wi-day-cloudy"},
			{Time: "2027-01-01T16:00", Label: "16:00", Temperature: 5, PrecipitationProbability: 20, IconClass: "wi-day-cloudy"},
			{Time: "2027-01-01T17:00", Label: "17:00", Temperature: 4, PrecipitationProbability: 30, IconClass: "wi-night-partly-cloudy"},
			{Time: "2027-01-01T18:00", Label: "18:00", Temperature: 3, PrecipitationProbability: 50, IconClass: "wi-wmo4680-61"},
			{Time: "2027-01-01T21:00", Label: "21:00", Temperature: 2, PrecipitationProbability: 40, IconClass: "wi-wmo4680-61"},
			{Time: "2027-01-02T00:00", Label: "00:00", Temperature: 1, PrecipitationProbability: 20, IconClass: "wi-wmo4680-3"},
			{Time: "2027-01-02T03:00", Label: "03:00", Temperature: 0, PrecipitationProbability: 10, IconClass: "wi-night-clear"},
			{Time: "2027-01-02T08:00", Label: "08:00", Temperature: 2, PrecipitationProbability: 0, IconClass: "wi-day-sunny"},
			{Time: "2027-01-02T09:00", Label: "09:00", Temperature: 3, PrecipitationProbability: 0, IconClass: "wi-day-sunny"},
		},
		Daily: []WeatherDailyEntry{
			{Date: "2027-01-01", DayLabel: "Today", Low: 0, High: 7, Sunrise: "2027-01-01T08:03", Sunset: "2027-01-01T16:29"},
			{Date: "2027-01-02", DayLabel: "Sat", Low: 1, High: 7, Sunrise: "2027-01-02T08:03", Sunset: "2027-01-02T16:30"},
		},
		MinTemp: 0,
		MaxTemp: 7,
	}

	chart := buildWeatherDetailedChart(w)
	if chart == nil {
		t.Fatal("expected non-nil detailed weather chart")
	}
	if !strings.Contains(chart.TempPath, "C") {
		t.Fatalf("expected smooth cubic Bezier curve in TempPath, got %q", chart.TempPath)
	}
	if !chart.HasRain || chart.RainPath == "" || chart.RainLine == "" {
		t.Fatalf("expected rain area/line paths")
	}
	if len(chart.SunLines) != 2 || chart.SunLines[0].Kind != "set" || chart.SunLines[1].Kind != "rise" {
		t.Fatalf("expected sunset then sunrise lines, got %+v", chart.SunLines)
	}
	if len(chart.NightBands) != 1 {
		t.Fatalf("expected 1 night band between sunset and sunrise, got %+v", chart.NightBands)
	}
	if len(chart.Annotations) == 0 || chart.Annotations[0].IconID != "wx-partly-day" {
		t.Fatalf("expected annotated icon wx-partly-day, got %+v", chart.Annotations)
	}
	if foundBoundary := func() bool {
		for _, xl := range chart.XLabels {
			if xl.IsDayBoundary && xl.Label == "Sat" {
				return true
			}
		}
		return false
	}(); !foundBoundary {
		t.Fatalf("expected midnight day boundary tick 'Sat' in %+v", chart.XLabels)
	}

	// Single-point fallback without timestamps or icons must not panic or return NaN.
	minimal := buildWeatherDetailedChart(&WeatherPluginData{
		Hourly: []WeatherHourlyEntry{{Label: "now", Temperature: 4}},
	})
	if minimal == nil || strings.Contains(minimal.TempPath, "NaN") || minimal.HasRain {
		t.Fatalf("unexpected minimal chart: %+v", minimal)
	}
	if buildWeatherDetailedChart(nil) != nil {
		t.Fatalf("expected nil for nil weather")
	}
}
