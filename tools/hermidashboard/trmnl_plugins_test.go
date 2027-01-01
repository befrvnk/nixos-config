package hermidashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExportTRMNLPluginsAllKindsDedupAndSynthesis(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "database.sqlite")
	storageDir := filepath.Join(root, "storage")
	outDir := filepath.Join(root, "out")
	writeFile(t, dbPath, "placeholder")

	weatherPayload, _ := json.Marshal(map[string]any{
		"place": map[string]any{"name": "Daglfing", "admin1": "BY"},
		"current": map[string]any{
			"time":                 "2027-01-01T11:45",
			"temperature":          5,
			"apparent_temperature": 1,
			"relative_humidity":    52,
			"precipitation":        0.0,
			"condition":            "Mainly Clear",
			"icon_class":           "wi-day-sunny-overcast",
			"wind_speed":           13,
			"wind_direction":       "SW",
			"is_day":               true,
		},
		"hourly": map[string]any{
			"entries": []map[string]any{
				{"time": "2027-01-01T11:00", "label": "11:00", "temperature": 5, "precipitation_probability": 0},
				{"time": "2027-01-01T14:00", "label": "14:00", "temperature": 6, "precipitation_probability": 25},
				{"time": "2027-01-01T17:00", "label": "17:00", "temperature": 4, "precipitation_probability": 60},
			},
		},
		"daily": map[string]any{
			"entries": []map[string]any{
				{"date": "2027-01-01", "high": 7, "low": 2, "condition": "Showers", "precipitation_probability": 80, "sunrise": "2027-01-01T08:03", "sunset": "2027-01-01T16:29"},
				{"date": "2027-01-02", "high": 6, "low": 0, "condition": "Cloudy", "precipitation_probability": 23, "sunrise": "2027-01-02T08:03", "sunset": "2027-01-02T16:30"},
			},
		},
	})

	// Test numeric platform (3), string platform ("2"), and planned fallback when realtime=0.
	mvgArrayPayload := `[
		{"label":"S8","transportType":"SBAHN","destination":"Flughafen München","platform":2,"platformChanged":true,"realtimeDepartureTime":1798801920000,"delayInMinutes":3,"cancelled":false},
		{"label":"S8","transportType":"SBAHN","destination":"Herrsching","platform":"3","platformChanged":false,"realtimeDepartureTime":0,"plannedDepartureTime":1798801740000,"delayInMinutes":0,"cancelled":false}
	]`

	// Unassigned cf-stats template vs assigned duplicate for lvma.app containing google_play (to test synthesis).
	cfPayloadStr, _ := json.Marshal(map[string]any{
		"site":       "lvma.app",
		"source":     "HTTP Analytics",
		"updated_at": "Dec 31 · 14:51",
		"last_24h":   map[string]any{"visitors": 264, "delta_pct": 42, "page_views": 187, "requests": 1900},
		"last_7d":    map[string]any{"visitors": 1431, "delta_pct": 1, "page_views": 1563, "requests": 11612},
		"hourly": []map[string]any{
			{"label": "14h", "visitors": 10},
			{"label": "18h", "visitors": 28},
			{"label": "22h", "visitors": 12},
		},
		"daily": []map[string]any{
			{"label": "Thu", "visitors": 404, "page_views": 300, "is_today": false},
			{"label": "Fri", "visitors": 206, "page_views": 150, "is_today": true},
		},
		"countries": []map[string]any{
			{"code": "US", "name": "United States", "share_pct": 34},
			{"code": "NL", "name": "Netherlands", "share_pct": 24},
		},
		"google_play": map[string]any{
			"latest_date":              "2026-12-26",
			"latest_day_installs":      6,
			"last_7d_installs":         17,
			"last_7d_delta_pct":        70,
			"last_7d_uninstalls":       24,
			"last_7d_net_installs":     -7,
			"active_devices":           452,
			"active_devices_delta":     5,
			"active_devices_delta_pct": 1,
			"daily": []map[string]any{
				{"label": "Fri", "installs": 2, "uninstalls": 3, "is_today": false},
				{"label": "Sat", "installs": 6, "uninstalls": 7, "is_today": true},
			},
			"countries": []map[string]any{
				{"code": "IN", "name": "India", "share_pct": 25, "active_devices": 115},
			},
			"store_listing": map[string]any{
				"latest_date":                   "2026-12-24",
				"last_7d_visitors":              27,
				"last_7d_visitors_delta_pct":    -10,
				"last_7d_acquisitions":          10,
				"last_7d_acquisitions_delta_pct": -29,
				"conversion_rate_pct":           37,
			},
		},
	})

	// sqlite3 -json emits TEXT columns as JSON strings.
	encodeRow := func(id int, name, trmnlpID, hint, updated, devices, payload string) map[string]any {
		return map[string]any{
			"id":               id,
			"name":             name,
			"trmnlp_id":        trmnlpID,
			"data_strategy":    "polling",
			"refresh_interval": 30,
			"data_updated_at":  updated,
			"markup_hint":      hint,
			"assigned_devices": devices,
			"data_payload":     payload,
		}
	}

	rows := []map[string]any{
		encodeRow(1, "LP Weather", "249564", "lp-weather", "2027-01-01 11:45:00", "TRMNL X", string(weatherPayload)),
		encodeRow(2, "MVG Daglfing", "37373", "mvg-munich", "2027-01-01 11:00:00", "TRMNL OG", mvgArrayPayload),
		encodeRow(3, "CF Template (unassigned)", "cf-stats", "cf-stats", "2027-01-01 10:00:00", "", string(cfPayloadStr)),
		encodeRow(4, "Website Stats lvma.app", "", "cf-stats", "2026-12-31 14:51:00", "Kindle Voyage", string(cfPayloadStr)),
		encodeRow(5, "Plant Monitor", "plant-monitor", "plant-monitor", "2027-01-01 11:00:00", "", `{"moisture_percent":55}`),
		encodeRow(6, "Unknown Secret Plugin", "", "", "2027-01-01 11:00:00", "", `{"secret_token":"SUPER_SECRET_DO_NOT_LEAK"}`),
	}
	pluginsJSON, _ := json.Marshal(rows)

	// Verify query never selects sensitive columns for export.
	if strings.Contains(defaultPluginsSQLiteQuery, "polling_header") ||
		strings.Contains(defaultPluginsSQLiteQuery, "polling_body") ||
		strings.Contains(defaultPluginsSQLiteQuery, "configuration") {
		t.Fatalf("plugin query must never select credentials or configuration columns")
	}

	err := ExportTRMNLScreens(context.Background(), TRMNLExportConfig{
		DBPath:     dbPath,
		StorageDir: storageDir,
		OutDir:     outDir,
		RunSQLiteFn: func(ctx context.Context, args ...string) ([]byte, error) {
			query := args[len(args)-1]
			if strings.Contains(query, "p.data_payload") {
				return pluginsJSON, nil
			}
			return []byte(`[{"id":1,"name":"TRMNL X","width":1872,"height":1404,"preview_rotation":0}]`), nil
		},
		Now: func() time.Time { return time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("ExportTRMNLScreens failed: %v", err)
	}

	rawManifest, err := os.ReadFile(filepath.Join(outDir, trmnlManifestFile))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	if strings.Contains(string(rawManifest), "SUPER_SECRET_DO_NOT_LEAK") {
		t.Fatalf("manifest leaked unknown plugin payload")
	}

	_, plugins := loadTRMNLManifest(outDir)
	if len(plugins) != 5 {
		t.Fatalf("expected 5 plugins (weather, mvg, deduped cf-stats, synthesized google-play-stats, plant-monitor), got %d: %+v", len(plugins), plugins)
	}

	// Verify deterministic ordering.
	wantOrder := []string{pluginKindWeather, pluginKindMVG, pluginKindCFStats, pluginKindGooglePlay, pluginKindPlant}
	for i, want := range wantOrder {
		if plugins[i].Kind != want {
			t.Errorf("plugins[%d].Kind = %q, want %q", i, plugins[i].Kind, want)
		}
	}

	// Verify MVG sorted by departure time ascending and parsed numeric/string platforms.
	mvg := plugins[1].MVG
	if mvg == nil || len(mvg.Departures) != 2 {
		t.Fatalf("unexpected MVG data: %+v", mvg)
	}
	if mvg.Departures[0].Destination != "Herrsching" || mvg.Departures[0].Platform != "3" {
		t.Fatalf("expected Herrsching (platform 3) first via planned fallback, got %+v", mvg.Departures[0])
	}
	if mvg.Departures[1].Destination != "Flughafen München" || mvg.Departures[1].Platform != "2" || !mvg.Departures[1].PlatformChanged {
		t.Fatalf("expected Flughafen München (platform 2 changed) second, got %+v", mvg.Departures[1])
	}

	// Verify dedup picked assigned Kindle Voyage copy over newer unassigned template.
	if plugins[2].ID != 4 {
		t.Fatalf("expected assigned cf-stats plugin id 4 to win dedup, got id %d", plugins[2].ID)
	}

	// Verify synthesized google-play-stats has store listing & active devices.
	gp := plugins[3].GooglePlay
	if gp == nil || gp.ActiveDevices != 452 || gp.StoreListing == nil || gp.StoreListing.ConversionRatePct != 37 {
		t.Fatalf("unexpected synthesized google-play-stats: %+v", gp)
	}
}

func TestExportTRMNLPluginsWrappedMVGAndGracefulError(t *testing.T) {
	// Wrapped {"data": [...]} MVG fallback.
	wrapped := `{"data":[{"label":"U4","transportType":"UBAHN","destination":"Arabellapark","platform":1,"realtimeDepartureTime":1798801920000,"delayInMinutes":0,"cancelled":false}]}`
	m, ok := parseMVGPayload([]byte(wrapped))
	if !ok || len(m.Departures) != 1 || m.Departures[0].TransportKind != "ubahn" || m.Departures[0].Platform != "1" {
		t.Fatalf("unexpected wrapped MVG parse: ok=%v data=%+v", ok, m)
	}

	// Plugin query failure should still export devices without returning an error.
	root := t.TempDir()
	dbPath := filepath.Join(root, "database.sqlite")
	outDir := filepath.Join(root, "out")
	writeFile(t, dbPath, "placeholder")

	err := ExportTRMNLScreens(context.Background(), TRMNLExportConfig{
		DBPath:     dbPath,
		StorageDir: filepath.Join(root, "storage"),
		OutDir:     outDir,
		RunSQLiteFn: func(ctx context.Context, args ...string) ([]byte, error) {
			query := args[len(args)-1]
			if strings.Contains(query, "p.data_payload") {
				return nil, errors.New("simulated schema drift")
			}
			return []byte(`[{"id":1,"name":"TRMNL OG","width":800,"height":480,"preview_rotation":0}]`), nil
		},
	})
	if err != nil {
		t.Fatalf("expected graceful degradation on plugin query error, got: %v", err)
	}
	devs, plugins := loadTRMNLManifest(outDir)
	if len(devs) != 1 || len(plugins) != 0 {
		t.Fatalf("expected 1 device and 0 plugins, got %d devices / %d plugins", len(devs), len(plugins))
	}
}

func TestTRMNLPluginsEndpointAndSSR(t *testing.T) {
	root := t.TempDir()
	trmnlDir := filepath.Join(root, "trmnl")
	if err := os.MkdirAll(trmnlDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	d24 := 42
	d7 := 1
	gpDelta := 70
	gpUninst := 24
	gpNet := -7
	delay := 4

	manifest := TRMNLManifest{
		ExportedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Devices: []TRMNLDevice{
			{ID: 1, Name: "TRMNL OG", ModelLabel: "TRMNL OG (2-bit)", Width: 800, Height: 480, ActivePlugin: "MVG Daglfing"},
			{ID: 2, Name: "TRMNL X", ModelLabel: "TRMNL X", Width: 1872, Height: 1404, ActivePlugin: "LP Weather"},
			{ID: 3, Name: "Kindle Voyage", ModelLabel: "Kindle Voyage", Width: 1072, Height: 1448, ActivePlugin: "Website Stats lvma.app"},
		},
		Plugins: []TRMNLPlugin{
			{
				ID:              1,
				Name:            "LP Weather",
				Kind:            pluginKindWeather,
				AssignedDevices: []string{"TRMNL X"},
				DataUpdatedAt:   "2027-01-01 11:45:00",
				Weather: &WeatherPluginData{
					PlaceName: "Daglfing",
					Admin1:    "BY",
					Current: WeatherCurrent{
						Temperature:         5,
						ApparentTemperature: 1,
						RelativeHumidity:    52,
						Condition:           "Mainly Clear",
						WindSpeed:           13,
						WindDirection:       "SW",
					},
					Hourly: []WeatherHourlyEntry{
						{Label: "11:00", Temperature: 5, PrecipitationProbability: 0},
						{Label: "14:00", Temperature: 6, PrecipitationProbability: 30},
					},
					Daily: []WeatherDailyEntry{
						{Date: "2027-01-01", DayLabel: "Today", Low: 2, High: 7, PrecipitationProbability: 80, Sunrise: "2027-01-01T08:03", Sunset: "2027-01-01T16:29"},
					},
					MinTemp: 2,
					MaxTemp: 7,
				},
			},
			{
				ID:              2,
				Name:            "MVG Daglfing",
				Kind:            pluginKindMVG,
				AssignedDevices: []string{"TRMNL OG"},
				MVG: &MVGPluginData{
					Departures: []MVGDeparture{
						{Line: "S8", TransportKind: "sbahn", Destination: "Herrsching <test>", Platform: "3", DepartureTime: "12:09", DepartureUnixMs: 1798801740000, DelayMinutes: &delay},
					},
				},
			},
			{
				ID:              3,
				Name:            "Website Stats lvma.app",
				Kind:            pluginKindCFStats,
				AssignedDevices: []string{"Kindle Voyage"},
				CFStats: &CFStatsPluginData{
					Site:       "lvma.app",
					Source:     "HTTP Analytics",
					UpdatedAt:  "Dec 31 · 14:51",
					Last24h:    CFStatsSummary{Visitors: 264, DeltaPct: &d24, PageViews: 187, Requests: 1900},
					Last7d:     CFStatsSummary{Visitors: 1431, DeltaPct: &d7, PageViews: 1563, Requests: 11612},
					PeakHourly: 28,
					Hourly:     []CFHourlyEntry{{Label: "14h", Visitors: 10}, {Label: "18h", Visitors: 28}},
					Daily:      []CFDailyEntry{{Label: "Thu", Visitors: 404}, {Label: "Fri", Visitors: 206, IsToday: true}},
					Countries:  []CountryStat{{Code: "US", Name: "United States", SharePct: 34}},
				},
			},
			{
				ID:              4,
				Name:            "Google Play · lvma.app",
				Kind:            pluginKindGooglePlay,
				AssignedDevices: []string{"Kindle Voyage"},
				GooglePlay: &GooglePlayPluginData{
					Site:             "lvma.app",
					LatestDate:       "2026-12-26",
					ActiveDevices:    452,
					Last7dInstalls:   17,
					Last7dDeltaPct:   &gpDelta,
					Last7dUninstalls: &gpUninst,
					Last7dNetInstalls: &gpNet,
					Daily:            []PlayDailyEntry{{Label: "Sat", Installs: 6, Uninstalls: 7, IsToday: true}},
					Countries:        []PlayCountryStat{{Code: "IN", Name: "India", SharePct: 25, ActiveDevices: 115}},
					StoreListing:     &PlayStoreListing{Last7dVisitors: 27, Last7dAcquisitions: 10, ConversionRatePct: 37},
				},
			},
		},
	}
	if err := writeManifestAtomic(trmnlDir, manifest); err != nil {
		t.Fatalf("writeManifestAtomic: %v", err)
	}

	srv := NewServer(Config{
		ProcRoot:    filepath.Join(root, "missing-proc"),
		SysRoot:     filepath.Join(root, "missing-sys"),
		TRMNLDir:    trmnlDir,
		Services:    []ServiceTarget{},
		HostnameFn:  func() (string, error) { return "hermi", nil },
		ReadlinkFn:  func(string) (string, error) { return "", os.ErrNotExist },
		DiskUsageFn: func(path string) (DiskStats, error) { return DiskStats{Mount: path}, nil },
		RunSystemctlFn: func(ctx context.Context, args ...string) ([]byte, error) {
			return []byte("ActiveState=waiting\n"), nil
		},
	})
	srv.RefreshNow(context.Background())
	handler := srv.Handler()

	// /api/trmnl/plugins
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/trmnl/plugins", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/trmnl/plugins: code=%d", rec.Code)
	}
	var payload struct {
		Plugins []TRMNLPlugin `json:"plugins"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode /api/trmnl/plugins: %v", err)
	}
	if len(payload.Plugins) != 4 {
		t.Fatalf("expected 4 plugins, got %d", len(payload.Plugins))
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/trmnl/plugins", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/trmnl/plugins: code=%d, want 405", rec.Code)
	}

	// /api/stats includes trmnl_plugins
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stats", nil))
	var stats Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatalf("decode /api/stats: %v", err)
	}
	if len(stats.TRMNLPlugins) != 4 {
		t.Fatalf("expected 4 trmnl_plugins in /api/stats, got %d", len(stats.TRMNLPlugins))
	}

	// GET / renders all 4 plugin cards cleanly with escaping and no ZgotmplZ.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /: code=%d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "ZgotmplZ") {
		t.Fatalf("unexpected ZgotmplZ in HTML")
	}
	for _, want := range []string{
		`id="local-section"`,
		`id="analytics-section"`,
		`href="/api/feeds"`,
		"Daglfing, BY",
		"Mainly Clear",
		"Herrsching &lt;test&gt;",
		"mvg-line sbahn",
		"lvma.app",
		"11,612 requests",
		"Google Play Console",
		"37%",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("expected %q in rendered HTML", want)
		}
	}
}
