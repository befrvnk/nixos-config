package hermidashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExportTRMNLScreensAndPrune(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "database.sqlite")
	storageDir := filepath.Join(root, "storage")
	outDir := filepath.Join(root, "out")

	writeFile(t, dbPath, "placeholder")
	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-png")
	bmpBytes := []byte("BMfake-bmp")
	writeFile(t, filepath.Join(storageDir, "uuid-1.png"), string(pngBytes))
	writeFile(t, filepath.Join(storageDir, "uuid-2.bmp"), string(bmpBytes))
	// Pre-populate an obsolete image and ensure non-matching files stay untouched.
	writeFile(t, filepath.Join(outDir, "device-99-old.png"), "old")
	writeFile(t, filepath.Join(outDir, "keep-me.txt"), "ok")

	fixedNow := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)
	sqliteJSON := `[
  {
    "id": 1,
    "name": "TRMNL X",
    "model_label": "TRMNL X",
    "width": 1872,
    "height": 1404,
    "preview_rotation": 0,
    "image_uuid": "uuid-1",
    "active_plugin": "LP Weather",
    "battery_voltage": 3.9,
    "rssi": -55,
    "last_refreshed_at": "2026-12-31 14:55:00"
  },
  {
    "id": 2,
    "name": "TRMNL OG",
    "model_label": "TRMNL OG",
    "width": 800,
    "height": 480,
    "preview_rotation": 180,
    "image_uuid": "uuid-2",
    "active_plugin": "MVG Munich",
    "battery_voltage": 0,
    "rssi": 0,
    "last_refreshed_at": "2026-12-31 14:50:00"
  },
  {
    "id": 3,
    "name": "Traversal",
    "model_label": "Custom",
    "width": 1072,
    "height": 1448,
    "preview_rotation": 0,
    "image_uuid": "../etc/passwd",
    "active_plugin": "",
    "battery_voltage": null,
    "rssi": -82,
    "last_refreshed_at": ""
  }
]`

	err := ExportTRMNLScreens(context.Background(), TRMNLExportConfig{
		DBPath:     dbPath,
		StorageDir: storageDir,
		OutDir:     outDir,
		RunSQLiteFn: func(ctx context.Context, args ...string) ([]byte, error) {
			query := args[len(args)-1]
			if strings.Contains(query, "p.data_payload") {
				return []byte("[]"), nil
			}
			return []byte(sqliteJSON), nil
		},
		Now: func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("ExportTRMNLScreens failed: %v", err)
	}

	// Verify obsolete image was pruned while unrelated files stay.
	if _, err := os.Stat(filepath.Join(outDir, "device-99-old.png")); !os.IsNotExist(err) {
		t.Fatalf("expected obsolete image to be pruned")
	}
	if _, err := os.Stat(filepath.Join(outDir, "keep-me.txt")); err != nil {
		t.Fatalf("expected unrelated file to remain: %v", err)
	}

	// Verify manifest contents.
	data, err := os.ReadFile(filepath.Join(outDir, trmnlManifestFile))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var manifest TRMNLManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	if len(manifest.Devices) != 3 {
		t.Fatalf("expected 3 devices, got %d", len(manifest.Devices))
	}

	d1 := manifest.Devices[0]
	if d1.ImageFile != "device-1-uuid-1.png" || d1.ImageUUID != "uuid-1" {
		t.Fatalf("unexpected device 1 image: %+v", d1)
	}
	if d1.BatteryPercent == nil || *d1.BatteryPercent != 75 {
		t.Fatalf("expected battery 75%% for 3.9V, got %v", d1.BatteryPercent)
	}
	if d1.RSSI == nil || *d1.RSSI != -55 || d1.WifiBars != 3 {
		t.Fatalf("expected rssi -55 / 3 bars, got rssi=%v bars=%d", d1.RSSI, d1.WifiBars)
	}

	d2 := manifest.Devices[1]
	if d2.ImageFile != "device-2-uuid-2.bmp" || d2.PreviewRotation != 180 {
		t.Fatalf("unexpected device 2: %+v", d2)
	}
	if d2.BatteryVoltage != nil || d2.BatteryPercent != nil {
		t.Fatalf("expected nil battery for 0V, got %v / %v", d2.BatteryVoltage, d2.BatteryPercent)
	}
	if d2.RSSI != nil || d2.WifiBars != 0 {
		t.Fatalf("expected nil rssi / 0 bars for 0, got %v / %d", d2.RSSI, d2.WifiBars)
	}

	d3 := manifest.Devices[2]
	if d3.ImageFile != "" || d3.ImageUUID != "" {
		t.Fatalf("expected path-traversal uuid to be rejected, got %+v", d3)
	}
	if d3.WifiBars != 1 {
		t.Fatalf("expected 1 bar for -82 dBm, got %d", d3.WifiBars)
	}

	// Re-run export and confirm existing image files remain intact.
	if err := ExportTRMNLScreens(context.Background(), TRMNLExportConfig{
		DBPath:     dbPath,
		StorageDir: storageDir,
		OutDir:     outDir,
		RunSQLiteFn: func(ctx context.Context, args ...string) ([]byte, error) {
			query := args[len(args)-1]
			if strings.Contains(query, "p.data_payload") {
				return []byte("[]"), nil
			}
			return []byte(sqliteJSON), nil
		},
		Now: func() time.Time { return fixedNow },
	}); err != nil {
		t.Fatalf("second ExportTRMNLScreens failed: %v", err)
	}

	gotPNG, err := os.ReadFile(filepath.Join(outDir, "device-1-uuid-1.png"))
	if err != nil || !bytes.Equal(gotPNG, pngBytes) {
		t.Fatalf("exported PNG mismatch: err=%v", err)
	}
}

func TestExportTRMNLEmptyAndMissingDB(t *testing.T) {
	root := t.TempDir()
	outDir := filepath.Join(root, "out")

	// Missing DB produces empty manifest without error.
	if err := ExportTRMNLScreens(context.Background(), TRMNLExportConfig{
		DBPath:     filepath.Join(root, "missing.sqlite"),
		StorageDir: filepath.Join(root, "storage"),
		OutDir:     outDir,
		RunSQLiteFn: func(ctx context.Context, args ...string) ([]byte, error) {
			t.Fatal("sqlite should not be called when DB is missing")
			return nil, nil
		},
	}); err != nil {
		t.Fatalf("missing DB export failed: %v", err)
	}
	if got, _ := loadTRMNLManifest(outDir); len(got) != 0 {
		t.Fatalf("expected 0 devices for missing DB, got %d", len(got))
	}

	// Empty sqlite3 -json output (0 rows) produces valid empty manifest.
	dbPath := filepath.Join(root, "empty.sqlite")
	writeFile(t, dbPath, "placeholder")
	if err := ExportTRMNLScreens(context.Background(), TRMNLExportConfig{
		DBPath:     dbPath,
		StorageDir: filepath.Join(root, "storage"),
		OutDir:     outDir,
		RunSQLiteFn: func(ctx context.Context, args ...string) ([]byte, error) {
			return []byte("   \n"), nil
		},
	}); err != nil {
		t.Fatalf("empty sqlite export failed: %v", err)
	}
	if got, _ := loadTRMNLManifest(outDir); len(got) != 0 {
		t.Fatalf("expected 0 devices for empty output, got %d", len(got))
	}
}

func TestTRMNLHandlers(t *testing.T) {
	root := t.TempDir()
	trmnlDir := filepath.Join(root, "trmnl")
	pngBytes := []byte("\x89PNG\r\n\x1a\nscreen-png")
	bmpBytes := []byte("BMscreen-bmp")

	writeFile(t, filepath.Join(trmnlDir, "device-1-abc.png"), string(pngBytes))
	writeFile(t, filepath.Join(trmnlDir, "device-2-def.bmp"), string(bmpBytes))

	bat := 83
	volt := 4.0
	rssi := -65
	manifest := TRMNLManifest{
		ExportedAt: time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC),
		Devices: []TRMNLDevice{
			{
				ID:              1,
				Name:            "TRMNL X",
				ModelLabel:      "TRMNL X",
				ActivePlugin:    "LP Weather",
				Width:           1872,
				Height:          1404,
				ImageUUID:       "abc",
				ImageFile:       "device-1-abc.png",
				BatteryPercent:  &bat,
				BatteryVoltage:  &volt,
				RSSI:            &rssi,
				WifiBars:        2,
				LastRefreshedAt: "2026-12-31 14:55:00",
			},
			{
				ID:        2,
				Name:      "TRMNL OG",
				Width:     800,
				Height:    480,
				ImageUUID: "def",
				ImageFile: "device-2-def.bmp",
			},
			{
				ID:     3,
				Name:   "Unrendered",
				Width:  1072,
				Height: 1448,
			},
			{
				ID:        4,
				Name:      "BadFile",
				ImageUUID: "bad",
				ImageFile: "../secret.png",
			},
		},
	}
	if err := os.MkdirAll(trmnlDir, 0o755); err != nil {
		t.Fatalf("mkdir trmnlDir: %v", err)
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

	// GET / renders TRMNL cards cleanly without ZgotmplZ.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /: code=%d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "ZgotmplZ") {
		t.Fatalf("unexpected ZgotmplZ in HTML")
	}
	if !strings.Contains(body, `src="/api/trmnl/screens/1?v=abc"`) {
		t.Fatalf("expected TRMNL X image URL in HTML")
	}
	if !strings.Contains(body, `data-layout="strip"`) || !strings.Contains(body, "is-portrait") || !strings.Contains(body, "is-landscape") || !strings.Contains(body, `id="screen-lightbox"`) {
		t.Fatalf("expected compact strip TRMNL layout and lightbox in HTML")
	}
	if !strings.Contains(body, "83% (4.00V)") || !strings.Contains(body, "-65 dBm") {
		t.Fatalf("expected battery and RSSI metadata in HTML")
	}

	// GET /api/stats includes trmnl_devices (with BadFile image cleared).
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stats", nil))
	var stats Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatalf("decode /api/stats: %v", err)
	}
	if len(stats.TRMNLDevices) != 4 {
		t.Fatalf("expected 4 trmnl_devices, got %d", len(stats.TRMNLDevices))
	}
	if stats.TRMNLDevices[3].ImageFile != "" {
		t.Fatalf("expected invalid manifest image_file to be cleared, got %q", stats.TRMNLDevices[3].ImageFile)
	}

	// PNG with matching ?v= caches publicly.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/trmnl/screens/1?v=abc", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("GET screen 1: code=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Cache-Control") != "public, max-age=300" {
		t.Fatalf("unexpected cache-control: %q", rec.Header().Get("Cache-Control"))
	}
	if !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Fatalf("unexpected PNG body")
	}

	// BMP without matching ?v= sends no-store.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/trmnl/screens/2", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/bmp" {
		t.Fatalf("GET screen 2: code=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected cache-control: %q", rec.Header().Get("Cache-Control"))
	}
	if !bytes.Equal(rec.Body.Bytes(), bmpBytes) {
		t.Fatalf("unexpected BMP body")
	}

	// 404 cases and 405 case.
	for _, path := range []string{
		"/api/trmnl/screens/3",
		"/api/trmnl/screens/4",
		"/api/trmnl/screens/999",
		"/api/trmnl/screens/abc",
		"/api/trmnl/screens/1/extra",
	} {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: code=%d, want 404", path, rec.Code)
		}
	}

	// ServeMux cleans path traversal segments with a 307 redirect to /api/trmnl/1 (which 404s).
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/trmnl/screens/../1", nil))
	if rec.Code != http.StatusTemporaryRedirect && rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/trmnl/screens/../1: code=%d, want 307 or 404", rec.Code)
	}
	if rec.Code == http.StatusTemporaryRedirect {
		follow := httptest.NewRecorder()
		handler.ServeHTTP(follow, httptest.NewRequest(http.MethodGet, rec.Header().Get("Location"), nil))
		if follow.Code != http.StatusNotFound {
			t.Fatalf("following traversal redirect %q: code=%d, want 404", rec.Header().Get("Location"), follow.Code)
		}
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/trmnl/screens/1", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST screen 1: code=%d, want 405", rec.Code)
	}
}

func TestTRMNLDeviceOrientationAndQueryFallback(t *testing.T) {
	if !strings.Contains(defaultSQLiteQuery, "playlist_items") || !strings.Contains(defaultSQLiteQuery, "last_displayed_at") {
		t.Fatalf("expected defaultSQLiteQuery to include playlist_items fallback for active_plugin")
	}

	land := TRMNLDevice{Width: 1872, Height: 1404, PreviewRotation: 0}
	if land.IsPortrait() || land.EffectiveWidth() != 1872 || land.EffectiveHeight() != 1404 {
		t.Fatalf("unexpected landscape orientation: w=%d h=%d portrait=%v", land.EffectiveWidth(), land.EffectiveHeight(), land.IsPortrait())
	}

	rotPortrait := TRMNLDevice{Width: 800, Height: 480, PreviewRotation: 90}
	if !rotPortrait.IsPortrait() || rotPortrait.EffectiveWidth() != 480 || rotPortrait.EffectiveHeight() != 800 {
		t.Fatalf("unexpected rotated portrait orientation: w=%d h=%d portrait=%v", rotPortrait.EffectiveWidth(), rotPortrait.EffectiveHeight(), rotPortrait.IsPortrait())
	}

	fallback := TRMNLDevice{}
	if fallback.IsPortrait() || fallback.EffectiveWidth() != 800 || fallback.EffectiveHeight() != 480 {
		t.Fatalf("unexpected default dimensions: w=%d h=%d", fallback.EffectiveWidth(), fallback.EffectiveHeight())
	}

	// Verify 3 devices pick compact strip layout and preserve orientation classes.
	devs := []TRMNLDevice{
		{ID: 1, Width: 800, Height: 480},
		{ID: 2, Width: 1872, Height: 1404},
		{ID: 3, Width: 1072, Height: 1448},
	}
	if got := trmnlLayout(devs); got != "strip" {
		t.Fatalf("expected strip layout, got %q", got)
	}
	if got := trmnlCardClass(devs, 2); got != "is-portrait" {
		t.Fatalf("expected portrait class, got %q", got)
	}
	if got := trmnlCardClass(devs, 0); got != "is-landscape" {
		t.Fatalf("expected landscape class, got %q", got)
	}
}
