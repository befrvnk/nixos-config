package hermidashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFeedStoreDirectPollingAndStaleFallback(t *testing.T) {
	var failWeather atomic.Bool

	wxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failWeather.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{
			"place":{"name":"Daglfing","admin1":"BY"},
			"current":{"temperature":5,"apparent_temperature":1,"relative_humidity":52,"condition":"Mainly Clear","wind_speed":13,"wind_direction":"SW","is_day":true},
			"hourly":{"entries":[{"time":"2027-01-01T12:00","label":"12:00","temperature":5,"precipitation_probability":10}]},
			"daily":{"entries":[{"date":"2027-01-01","high":7,"low":2,"precipitation_probability":80,"sunrise":"2027-01-01T08:03","sunset":"2027-01-01T16:29"}]}
		}`))
	}))
	defer wxSrv.Close()

	mvgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"label":"S8","transportType":"SBAHN","destination":"Herrsching","platform":3,"platformChanged":false,"realtimeDepartureTime":1798805340000,"delayInMinutes":0,"cancelled":false},
			{"label":"S8","transportType":"SBAHN","destination":"Flughafen München","platform":2,"platformChanged":false,"realtimeDepartureTime":1798804320000,"delayInMinutes":2,"cancelled":false}
		]`))
	}))
	defer mvgSrv.Close()

	lvmaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"site":"lvma.app",
			"source":"HTTP Analytics",
			"updated_at":"Dec 31 · 14:51",
			"last_24h":{"visitors":264,"delta_pct":42,"page_views":187},
			"last_7d":{"visitors":1431,"delta_pct":1,"page_views":1563,"requests":11612},
			"hourly":[{"label":"14h","visitors":18},{"label":"15h","visitors":28}],
			"daily":[{"label":"Thu","visitors":404,"is_today":false},{"label":"Fri","visitors":206,"is_today":true}],
			"countries":[{"code":"US","name":"United States","share_pct":34}],
			"google_play":{
				"latest_date":"2026-12-26",
				"active_devices":452,
				"last_7d_installs":17,
				"last_7d_delta_pct":70,
				"last_7d_uninstalls":24,
				"last_7d_net_installs":-7,
				"store_listing":{"last_7d_visitors":27,"last_7d_acquisitions":10,"conversion_rate_pct":37}
			}
		}`))
	}))
	defer lvmaSrv.Close()

	paperzineSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"site":"paperzine.app",
			"source":"HTTP Analytics",
			"updated_at":"Dec 31 · 14:51",
			"last_24h":{"visitors":113,"delta_pct":3,"page_views":104},
			"last_7d":{"visitors":534,"delta_pct":2,"page_views":662,"requests":2392}
		}`))
	}))
	defer paperzineSrv.Close()

	brunoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"site":"bruno-on-tour.de",
			"source":"HTTP Analytics",
			"updated_at":"Dec 31 · 14:51",
			"last_24h":{"visitors":117,"delta_pct":17,"page_views":73},
			"last_7d":{"visitors":708,"delta_pct":-4,"page_views":522,"requests":8220}
		}`))
	}))
	defer brunoSrv.Close()

	fixedNow := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	store := NewFeedStore(&FeedsConfig{
		Weather: &WeatherFeedConfig{URL: wxSrv.URL, RefreshSeconds: 300},
		Transit: &TransitFeedConfig{Name: "Daglfing (S8)", URL: mvgSrv.URL, RefreshSeconds: 60},
		Analytics: &AnalyticsFeedConfig{
			Sites:          []string{lvmaSrv.URL, paperzineSrv.URL, brunoSrv.URL},
			RefreshSeconds: 900,
		},
	}, nil, func() time.Time { return fixedNow })

	store.RefreshNow(context.Background())
	snap := store.Snapshot()
	if snap.Weather == nil || snap.Weather.Data.PlaceName != "Daglfing" || snap.Weather.Data.Current.Temperature != 5 {
		t.Fatalf("unexpected weather snapshot: %+v", snap.Weather)
	}
	if snap.Transit == nil || snap.Transit.Name != "Daglfing (S8)" || len(snap.Transit.Data.Departures) != 2 {
		t.Fatalf("unexpected transit snapshot: %+v", snap.Transit)
	}
	if snap.Transit.Data.Departures[0].Destination != "Flughafen München" {
		t.Fatalf("expected departures sorted ascending, got %+v", snap.Transit.Data.Departures)
	}
	if snap.Analytics == nil || len(snap.Analytics.Websites) != 3 || len(snap.Analytics.GooglePlay) != 1 {
		t.Fatalf("unexpected analytics snapshot: %+v", snap.Analytics)
	}

	// Verify lvma.app combines Website + Google Play into one card first, then bruno-on-tour.de + paperzine.app.
	cards := buildAnalyticsCards(snap.Analytics)
	want := []struct{ kind, site string }{
		{"combined", "lvma.app"},
		{"website", "bruno-on-tour.de"},
		{"website", "paperzine.app"},
	}
	if len(cards) != len(want) {
		t.Fatalf("expected %d analytics cards, got %d", len(want), len(cards))
	}
	for i, w := range want {
		if cards[i].Kind != w.kind || cards[i].Site != w.site {
			t.Errorf("cards[%d] = {%s %s}, want {%s %s}", i, cards[i].Kind, cards[i].Site, w.kind, w.site)
		}
	}
	if cards[0].Website == nil || cards[0].GooglePlay == nil {
		t.Fatalf("expected combined card to contain both Website and GooglePlay data, got %+v", cards[0])
	}

	// Stale-on-error fallback retains previous weather data when upstream returns 500.
	failWeather.Store(true)
	store.RefreshNow(context.Background())
	snap2 := store.Snapshot()
	if snap2.Weather == nil || snap2.Weather.Data.Current.Temperature != 5 {
		t.Fatalf("expected stale weather to be retained on HTTP 500, got %+v", snap2.Weather)
	}
}

func TestMergeFeedsWithTRMNLFallbackPrecedence(t *testing.T) {
	direct := DashboardFeeds{
		Weather: &WeatherFeed{
			UpdatedAt: "2027-01-01T12:00:00Z",
			Data:      WeatherPluginData{PlaceName: "Direct Place", Current: WeatherCurrent{Temperature: 9}},
		},
		Analytics: &AnalyticsSnapshot{
			Websites: []CFStatsPluginData{
				{Site: "lvma.app", Last24h: CFStatsSummary{Visitors: 300}},
			},
		},
	}

	plugins := []TRMNLPlugin{
		{
			Kind:          pluginKindWeather,
			DataUpdatedAt: "2027-01-01 11:00:00",
			Weather:       &WeatherPluginData{PlaceName: "Plugin Place", Current: WeatherCurrent{Temperature: 1}},
		},
		{
			Kind:          pluginKindMVG,
			Name:          "MVG Fallback",
			DataUpdatedAt: "2027-01-01 11:00:00",
			MVG:           &MVGPluginData{Departures: []MVGDeparture{{Line: "S8", Destination: "Herrsching"}}},
		},
		{
			Kind:    pluginKindCFStats,
			CFStats: &CFStatsPluginData{Site: "lvma.app", Last24h: CFStatsSummary{Visitors: 111}},
		},
		{
			Kind:    pluginKindCFStats,
			CFStats: &CFStatsPluginData{Site: "fallback.example", Last24h: CFStatsSummary{Visitors: 50}},
		},
	}

	merged := mergeFeedsWithTRMNL(direct, plugins)
	if merged.Weather == nil || merged.Weather.Data.PlaceName != "Direct Place" {
		t.Fatalf("expected direct weather to win, got %+v", merged.Weather)
	}
	if merged.Transit == nil || merged.Transit.Name != "MVG Fallback" {
		t.Fatalf("expected plugin transit fallback, got %+v", merged.Transit)
	}
	if merged.Analytics == nil || len(merged.Analytics.Websites) != 2 {
		t.Fatalf("expected 2 merged websites, got %+v", merged.Analytics)
	}
	// lvma.app should keep direct visitor count 300.
	foundDirect := false
	for _, w := range merged.Analytics.Websites {
		if w.Site == "lvma.app" && w.Last24h.Visitors == 300 {
			foundDirect = true
		}
	}
	if !foundDirect {
		t.Fatalf("expected direct lvma.app count 300 to win, got %+v", merged.Analytics.Websites)
	}
}

func TestFeedsEndpointAndDashboardSectionOrder(t *testing.T) {
	root := t.TempDir()
	trmnlDir := filepath.Join(root, "trmnl")
	if err := os.MkdirAll(trmnlDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := writeManifestAtomic(trmnlDir, TRMNLManifest{
		ExportedAt: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC),
		Devices: []TRMNLDevice{
			{ID: 1, Name: "TRMNL OG", ModelLabel: "TRMNL OG (2-bit)", Width: 800, Height: 480, ActivePlugin: "MVG Daglfing"},
			{ID: 2, Name: "TRMNL X", ModelLabel: "TRMNL X", Width: 1872, Height: 1404, ActivePlugin: "LP Weather"},
			{ID: 3, Name: "Kindle Voyage", ModelLabel: "Kindle Voyage", Width: 1072, Height: 1448, ActivePlugin: "Website Stats lvma.app"},
		},
	}); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	wxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"place":{"name":"Daglfing","admin1":"BY"},"current":{"temperature":5,"apparent_temperature":1,"relative_humidity":52,"condition":"Clear","wind_speed":10,"wind_direction":"W"},"daily":[{"date":"2027-01-01","high":7,"low":2}]}`))
	}))
	defer wxSrv.Close()
	// Wrap daily cleanly in {"entries":[...]}.
	wxSrv.Close()
	wxSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"place":{"name":"Daglfing","admin1":"BY"},"current":{"temperature":5,"apparent_temperature":1,"relative_humidity":52,"condition":"Clear","wind_speed":10,"wind_direction":"W"},"daily":{"entries":[{"date":"2027-01-01","high":7,"low":2,"precipitation_probability":20}]}}`))
	}))
	defer wxSrv.Close()

	lvmaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"site":"lvma.app",
			"source":"HTTP Analytics",
			"updated_at":"Dec 31 · 14:51",
			"last_24h":{"visitors":264,"delta_pct":42,"page_views":187},
			"last_7d":{"visitors":1431,"delta_pct":1,"page_views":1563,"requests":11612}
		}`))
	}))
	defer lvmaSrv.Close()

	srv := NewServer(Config{
		ProcRoot: filepath.Join(root, "missing-proc"),
		SysRoot:  filepath.Join(root, "missing-sys"),
		TRMNLDir: trmnlDir,
		Feeds: &FeedsConfig{
			Weather:   &WeatherFeedConfig{URL: wxSrv.URL, RefreshSeconds: 300},
			Analytics: &AnalyticsFeedConfig{Sites: []string{lvmaSrv.URL}, RefreshSeconds: 900},
		},
		Services:    []ServiceTarget{},
		HostnameFn:  func() (string, error) { return "hermi", nil },
		ReadlinkFn:  func(string) (string, error) { return "", os.ErrNotExist },
		DiskUsageFn: func(path string) (DiskStats, error) { return DiskStats{Mount: path}, nil },
		RunSystemctlFn: func(ctx context.Context, args ...string) ([]byte, error) {
			return []byte("ActiveState=waiting\n"), nil
		},
	})
	srv.feeds.RefreshNow(context.Background())
	srv.RefreshNow(context.Background())
	handler := srv.Handler()

	// GET /api/feeds
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/feeds", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/feeds: code=%d", rec.Code)
	}
	var feeds DashboardFeeds
	if err := json.Unmarshal(rec.Body.Bytes(), &feeds); err != nil {
		t.Fatalf("decode /api/feeds: %v", err)
	}
	if feeds.Weather == nil || feeds.Analytics == nil || len(feeds.Analytics.Websites) != 1 {
		t.Fatalf("unexpected /api/feeds payload: %+v", feeds)
	}

	// POST /api/feeds -> 405
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/feeds", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/feeds: code=%d, want 405", rec.Code)
	}

	// GET / section ordering: local -> sensors -> analytics -> trmnl displays.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /: code=%d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "ZgotmplZ") {
		t.Fatalf("unexpected ZgotmplZ in HTML")
	}

	localIdx := strings.Index(body, `id="local-section"`)
	sensorsIdx := strings.Index(body, `id="sensors-section"`)
	analyticsIdx := strings.Index(body, `id="analytics-section"`)
	trmnlIdx := strings.Index(body, `id="trmnl-section"`)
	servicesIdx := strings.Index(body, `id="services-section"`)
	if !(localIdx > 0 && sensorsIdx > localIdx && analyticsIdx > sensorsIdx && trmnlIdx > analyticsIdx && servicesIdx > trmnlIdx) {
		t.Fatalf("unexpected section order: local=%d sensors=%d analytics=%d trmnl=%d services=%d", localIdx, sensorsIdx, analyticsIdx, trmnlIdx, servicesIdx)
	}
	if !strings.Contains(body, `data-layout="strip"`) {
		t.Fatalf("expected compact strip layout for 3 TRMNL displays")
	}
	if strings.Contains(body, "187 views · 0 req") {
		t.Fatalf("expected 24h KPI to omit '0 req' when requests is omitted")
	}
	if !strings.Contains(body, "1,563 views · 11,612 req") {
		t.Fatalf("expected 7d KPI to include formatted requests")
	}
}

func TestFeedStoreStartIsIdempotent(t *testing.T) {
	var hits atomic.Int64
	wxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"place":{"name":"Daglfing"},"current":{"temperature":5}}`))
	}))
	defer wxSrv.Close()

	store := NewFeedStore(&FeedsConfig{
		Weather: &WeatherFeedConfig{URL: wxSrv.URL, RefreshSeconds: 3600},
	}, nil, time.Now)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store.Start(ctx)
	store.Start(ctx)
	store.Start(ctx)

	time.Sleep(50 * time.Millisecond)
	if got := hits.Load(); got != 1 {
		t.Fatalf("expected Start to launch polling once (1 hit), got %d", got)
	}
}

func TestServerStartDoesNotRestartFeedsOnPoll(t *testing.T) {
	var hits atomic.Int64
	wxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"place":{"name":"Daglfing"},"current":{"temperature":5}}`))
	}))
	defer wxSrv.Close()

	root := t.TempDir()
	srv := NewServer(Config{
		ProcRoot:     filepath.Join(root, "missing-proc"),
		SysRoot:      filepath.Join(root, "missing-sys"),
		PollInterval: 15 * time.Millisecond,
		Feeds: &FeedsConfig{
			Weather: &WeatherFeedConfig{URL: wxSrv.URL, RefreshSeconds: 3600},
		},
		Services:       []ServiceTarget{},
		HostnameFn:     func() (string, error) { return "hermi", nil },
		ReadlinkFn:     func(string) (string, error) { return "", os.ErrNotExist },
		DiskUsageFn:    func(path string) (DiskStats, error) { return DiskStats{Mount: path}, nil },
		RunSystemctlFn: func(ctx context.Context, args ...string) ([]byte, error) { return nil, nil },
	})

	ctx, cancel := context.WithCancel(context.Background())
	srv.Start(ctx)
	time.Sleep(100 * time.Millisecond)
	cancel()
	time.Sleep(20 * time.Millisecond)

	if got := hits.Load(); got != 1 {
		t.Fatalf("expected Server.Start to poll feed once across multiple ticks, got %d", got)
	}
}
