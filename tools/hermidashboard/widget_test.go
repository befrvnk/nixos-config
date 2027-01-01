package hermidashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnifiedConfigFileLayoutOrderingAndDisabling(t *testing.T) {
	probeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer probeSrv.Close()

	cfgPath := filepath.Join(t.TempDir(), "dashboard.json")
	cfgJSON := `{
		"default_host": "custom.local",
		"layout": {
			"order": ["services", "local"],
			"disabled": ["trmnl"]
		},
		"services": [
			{
				"id": "demo",
				"name": "Demo Service",
				"description": "Custom probe",
				"port": 9001,
				"linkable": true,
				"probe_url": "` + probeSrv.URL + `",
				"require_http_200": true
			}
		],
		"plants": {
			"0xabc": {
				"name": "Fern",
				"location": "Office"
			}
		},
		"widgets": {
			"demo_widget": {
				"enabled": true,
				"interval_seconds": 30
			}
		}
	}`
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	parsed, err := loadDashboardConfigFile(cfgPath)
	if err != nil {
		t.Fatalf("loadDashboardConfigFile: %v", err)
	}
	var demoCfg struct {
		Enabled         bool `json:"enabled"`
		IntervalSeconds int  `json:"interval_seconds"`
	}
	found, err := parsed.WidgetConfig("demo_widget", &demoCfg)
	if err != nil || !found || !demoCfg.Enabled || demoCfg.IntervalSeconds != 30 {
		t.Fatalf("unexpected WidgetConfig result: found=%v err=%v cfg=%+v", found, err, demoCfg)
	}

	srv := NewServer(Config{
		ConfigFile:     cfgPath,
		ProcRoot:       filepath.Join(t.TempDir(), "missing"),
		SysRoot:        filepath.Join(t.TempDir(), "missing"),
		ReadlinkFn:     func(string) (string, error) { return "", os.ErrNotExist },
		DiskUsageFn:    func(path string) (DiskStats, error) { return DiskStats{Mount: path}, nil },
		RunSystemctlFn: func(ctx context.Context, args ...string) ([]byte, error) { return nil, nil },
	})
	srv.RefreshNow(context.Background())

	handler := srv.Handler()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /: code=%d", rec.Code)
	}
	body := rec.Body.String()
	servicesIdx := strings.Index(body, `id="services-section"`)
	localIdx := strings.Index(body, `id="local-section"`)
	if !(servicesIdx > 0 && localIdx > servicesIdx) {
		t.Fatalf("expected services-section before local-section, got services=%d local=%d", servicesIdx, localIdx)
	}
	if strings.Contains(body, `id="trmnl-section"`) {
		t.Fatalf("expected disabled trmnl-section to be omitted")
	}
	if !strings.Contains(body, "Demo Service") {
		t.Fatalf("expected custom service from unified config in HTML")
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/widgets", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/widgets: code=%d", rec.Code)
	}
	var resp WidgetsAPIResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode /api/widgets: %v", err)
	}
	if len(resp.Sections) < 2 || resp.Sections[0].ID != "services" || resp.Sections[1].ID != "local" {
		t.Fatalf("unexpected widget order: %+v", resp.Sections)
	}
	for _, sec := range resp.Sections {
		if sec.ID == "trmnl" {
			t.Fatalf("disabled trmnl widget must not appear in /api/widgets")
		}
	}
}

func TestDisablingLocalDoesNotBreakAnalytics(t *testing.T) {
	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"site":"example.test",
			"source":"HTTP Analytics",
			"last_24h":{"visitors":42,"page_views":55},
			"last_7d":{"visitors":300,"page_views":410}
		}`))
	}))
	defer siteSrv.Close()

	srv := NewServer(Config{
		Layout: &LayoutConfig{
			Disabled: []string{"local"},
		},
		Feeds: &FeedsConfig{
			Analytics: &AnalyticsFeedConfig{
				Sites:          []string{siteSrv.URL},
				RefreshSeconds: 3600,
			},
		},
		ProcRoot:       filepath.Join(t.TempDir(), "missing"),
		SysRoot:        filepath.Join(t.TempDir(), "missing"),
		Services:       []ServiceTarget{},
		ReadlinkFn:     func(string) (string, error) { return "", os.ErrNotExist },
		DiskUsageFn:    func(path string) (DiskStats, error) { return DiskStats{Mount: path}, nil },
		RunSystemctlFn: func(ctx context.Context, args ...string) ([]byte, error) { return nil, nil },
	})

	srv.feeds.RefreshNow(context.Background())
	srv.RefreshNow(context.Background())

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /: code=%d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, `id="local-section"`) {
		t.Fatalf("expected disabled local-section to be omitted")
	}
	if !strings.Contains(body, `id="analytics-section"`) || !strings.Contains(body, "example.test") {
		t.Fatalf("expected analytics-section with example.test even when local is disabled")
	}
}
