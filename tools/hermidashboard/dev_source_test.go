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

func TestStaticAssetsAndCacheHeaders(t *testing.T) {
	srv := NewServer(Config{
		Services:       []ServiceTarget{},
		ReadlinkFn:     func(string) (string, error) { return "", os.ErrNotExist },
		DiskUsageFn:    func(path string) (DiskStats, error) { return DiskStats{Mount: path}, nil },
		RunSystemctlFn: func(ctx context.Context, args ...string) ([]byte, error) { return nil, nil },
	})
	handler := srv.Handler()

	cases := []struct {
		path string
		ct   string
	}{
		{"/static/tokens.css", "text/css; charset=utf-8"},
		{"/static/components.css", "text/css; charset=utf-8"},
		{"/static/dashboard.css", "text/css; charset=utf-8"},
		{"/static/app.js", "application/javascript; charset=utf-8"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path+"?v="+srv.assetVersion, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: code=%d", tc.path, rec.Code)
		}
		if rec.Header().Get("Content-Type") != tc.ct {
			t.Fatalf("GET %s: content-type=%q, want %q", tc.path, rec.Header().Get("Content-Type"), tc.ct)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("GET %s: missing nosniff header", tc.path)
		}
		if !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Fatalf("GET %s: expected immutable cache-control for versioned URL, got %q", tc.path, rec.Header().Get("Cache-Control"))
		}
		if rec.Body.Len() == 0 {
			t.Fatalf("GET %s: empty body", tc.path)
		}
	}

	// Reject unsupported extensions, traversal, and non-GET methods.
	for _, bad := range []string{"/static/index.html", "/static/../server.go", "/static/missing.css", "/static/sub/a.css"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, bad, nil))
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("GET %s: code=%d, want 404 or 307", bad, rec.Code)
		}
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/static/tokens.css", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /static/tokens.css: code=%d, want 405", rec.Code)
	}

	// /design-system is dev-only and returns 404 in production mode.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/design-system", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /design-system in prod: code=%d, want 404", rec.Code)
	}
}

func TestDevAssetsHotReloadAndBrokenTemplate(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "index.html"), `<!doctype html><title>v1 {{.Host}}</title><link rel="stylesheet" href="/static/tokens.css?v={{.AssetVersion}}">`)
	writeFile(t, filepath.Join(dir, "tokens.css"), `:root { --bg: #111; }`)
	writeFile(t, filepath.Join(dir, "design_system.html"), `<!doctype html><title>DS</title><link rel="stylesheet" href="/static/tokens.css?v={{.AssetVersion}}">`)

	srv := NewServer(Config{
		DevAssetsDir:   dir,
		Services:       []ServiceTarget{},
		HostnameFn:     func() (string, error) { return "hermi", nil },
		ReadlinkFn:     func(string) (string, error) { return "", os.ErrNotExist },
		DiskUsageFn:    func(path string) (DiskStats, error) { return DiskStats{Mount: path}, nil },
		RunSystemctlFn: func(ctx context.Context, args ...string) ([]byte, error) { return nil, nil },
		Now:            func() time.Time { return time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC) },
	})
	srv.RefreshNow(context.Background())
	handler := srv.Handler()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "v1 hermi") {
		t.Fatalf("initial dev GET /: code=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/tokens.css", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "--bg: #111") {
		t.Fatalf("initial dev CSS: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected no-store in dev mode, got %q", rec.Header().Get("Cache-Control"))
	}

	// Modify files on disk without recreating Server.
	writeFile(t, filepath.Join(dir, "index.html"), `<!doctype html><title>v2 {{.Host}}</title>`)
	writeFile(t, filepath.Join(dir, "tokens.css"), `:root { --bg: #222; }`)

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "v2 hermi") {
		t.Fatalf("reloaded dev GET /: code=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/tokens.css", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "--bg: #222") {
		t.Fatalf("reloaded dev CSS: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Dev-only design system showcase returns 200.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/design-system", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>DS</title>") {
		t.Fatalf("GET /design-system in dev: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Broken template returns 500 instead of panicking.
	writeFile(t, filepath.Join(dir, "index.html"), `{{if .Host}}unclosed`)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("broken dev template: code=%d, want 500", rec.Code)
	}
}

func TestFixtureSourceRendersSnapshot(t *testing.T) {
	srv := NewServer(Config{
		FixtureFile: filepath.Join("testdata", "dev-snapshot.json"),
	})
	snap := srv.RefreshNow(context.Background())
	if snap.Host != "hermi" || snap.Weather == nil || snap.Transit == nil || len(snap.Sensors) != 1 {
		t.Fatalf("unexpected fixture snapshot: host=%q weather=%v transit=%v sensors=%d", snap.Host, snap.Weather != nil, snap.Transit != nil, len(snap.Sensors))
	}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /: code=%d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "ZgotmplZ") {
		t.Fatalf("unexpected ZgotmplZ in fixture-rendered HTML")
	}
	for _, want := range []string{
		"Daglfing",
		"Daglfing (S8)",
		"Monstera",
		"lvma.app",
		`data-analytics-kind="combined"`,
		"wx-night-band",
		"wx-sun-line",
		"TRMNL Displays",
		"/static/tokens.css?v=",
		"/static/components.css?v=",
		"/static/dashboard.css?v=",
		"/static/app.js?v=",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in rendered fixture HTML", want)
		}
	}
	if strings.Index(body, `id="services-section"`) <= strings.Index(body, `id="trmnl-section"`) {
		t.Fatalf("expected services-section to appear after trmnl-section")
	}
}

func TestProxyHermiSourceAndStaleFallback(t *testing.T) {
	var failStats atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/stats":
			if failStats.Load() {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(Snapshot{
				Host:   "hermi-remote",
				System: SystemStats{Generation: "99"},
			})
		case "/api/trmnl/screens/1":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("fake-png"))
		case "/api/plants":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"window":"` + r.URL.Query().Get("window") + `","tz":"` + r.URL.Query().Get("tz") + `"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	srv := NewServer(Config{
		ProxyHermiURL: upstream.URL,
	})
	snap1 := srv.RefreshNow(context.Background())
	if snap1.Host != "hermi-remote" || snap1.System.Generation != "99" {
		t.Fatalf("unexpected proxied snapshot: %+v", snap1)
	}

	// Stale snapshot retained on upstream failure.
	failStats.Store(true)
	snap2 := srv.RefreshNow(context.Background())
	if snap2.Host != "hermi-remote" || snap2.System.Generation != "99" {
		t.Fatalf("expected stale proxied snapshot on error, got %+v", snap2)
	}

	handler := srv.Handler()

	// Proxied screen endpoint.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/trmnl/screens/1?v=abc", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || rec.Body.String() != "fake-png" {
		t.Fatalf("proxied screen: code=%d ct=%q body=%q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	// Invalid screen ID rejected before proxying.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/trmnl/screens/not-a-number", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("invalid screen ID: code=%d, want 404", rec.Code)
	}

	// Proxied plants endpoint forwards validated window and tz.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plants?window=7d&tz=Europe/Berlin", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"window":"7d"`) || !strings.Contains(rec.Body.String(), `"tz":"Europe/Berlin"`) {
		t.Fatalf("proxied plants: code=%d body=%s", rec.Code, rec.Body.String())
	}
}
