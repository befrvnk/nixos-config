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

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestCollectStatsAndCPUPercentDelta(t *testing.T) {
	root := t.TempDir()
	proc := filepath.Join(root, "proc")
	sys := filepath.Join(root, "sys")

	writeFile(t, filepath.Join(proc, "uptime"), "93784.5 180000.0\n")
	writeFile(t, filepath.Join(proc, "loadavg"), "0.42 0.31 0.25 1/120 4321\n")
	writeFile(t, filepath.Join(proc, "stat"), strings.Join([]string{
		"cpu  100 0 50 800 50 0 0 0 0 0",
		"cpu0 25 0 12 200 12 0 0 0 0 0",
		"cpu1 25 0 12 200 12 0 0 0 0 0",
		"cpu2 25 0 13 200 13 0 0 0 0 0",
		"cpu3 25 0 13 200 13 0 0 0 0 0",
	}, "\n"))
	writeFile(t, filepath.Join(proc, "meminfo"), strings.Join([]string{
		"MemTotal:       8000000 kB",
		"MemAvailable:   6000000 kB",
		"SwapTotal:      2000000 kB",
		"SwapFree:       1500000 kB",
	}, "\n"))
	writeFile(t, filepath.Join(proc, "sys/kernel/osrelease"), "6.12.20-rpi\n")
	writeFile(t, filepath.Join(sys, "class/thermal/thermal_zone0/temp"), "47250\n")

	links := map[string]string{
		"/nix/var/nix/profiles/system": "system-42-link",
		"/run/current-system":          "/nix/store/0123456789abcdef0123456789abcdef-nixos-system-hermi-26.11",
		"/run/booted-system":           "/nix/store/fedcba9876543210fedcba9876543210-nixos-system-hermi-26.11",
		"/run/current-system/kernel":   "/nix/store/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-linux-6.12.25/Image",
		"/run/booted-system/kernel":    "/nix/store/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb-linux-6.12.20/Image",
	}

	ocSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer ocSrv.Close()

	lpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer lpSrv.Close()

	wxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer wxSrv.Close()

	fixedNow := time.Date(2026, 12, 31, 14, 15, 0, 0, time.UTC)
	srv := NewServer(Config{
		ProcRoot: proc,
		SysRoot:  sys,
		Services: []ServiceTarget{
			{ID: "openchamber", Name: "OpenChamber", Port: 3000, Linkable: true, ProbeURL: ocSrv.URL},
			{ID: "larapaper", Name: "LaraPaper", Port: 4567, Linkable: true, ProbeURL: lpSrv.URL},
			{ID: "lp-weather-dwd", Name: "LP Weather (DWD)", Port: 4568, Linkable: false, ProbeURL: wxSrv.URL, RequireHTTP200: true},
		},
		HostnameFn: func() (string, error) { return "hermi", nil },
		DiskUsageFn: func(path string) (DiskStats, error) {
			return DiskStats{
				Mount:          path,
				TotalBytes:     64 << 30,
				UsedBytes:      16 << 30,
				AvailableBytes: 48 << 30,
				UsedPercent:    25.0,
			}, nil
		},
		ReadlinkFn: func(path string) (string, error) {
			target, ok := links[path]
			if !ok {
				return "", os.ErrNotExist
			}
			return target, nil
		},
		RunSystemctlFn: func(ctx context.Context, args ...string) ([]byte, error) {
			return []byte(strings.Join([]string{
				"ActiveState=waiting",
				"NextElapseUSecRealtime=Fri 2027-01-01 05:07:12 CET",
				"LastTriggerUSec=Thu 2026-12-31 05:03:00 CET",
			}, "\n")), nil
		},
		Now: func() time.Time { return fixedNow },
	})

	snap1 := srv.RefreshNow(context.Background())
	if snap1.CPU.UsagePercent != nil {
		t.Fatalf("expected nil CPU usage on first sample, got %v", *snap1.CPU.UsagePercent)
	}
	if snap1.CPU.Cores != 4 {
		t.Fatalf("expected 4 CPU cores, got %d", snap1.CPU.Cores)
	}
	if snap1.CPU.TempC == nil || *snap1.CPU.TempC != 47.3 {
		t.Fatalf("expected CPU temp 47.3, got %v", snap1.CPU.TempC)
	}
	if snap1.Uptime.Formatted != "1d 2h 3m" {
		t.Fatalf("unexpected uptime: %q", snap1.Uptime.Formatted)
	}
	if snap1.Load.One != 0.42 || snap1.Load.Five != 0.31 || snap1.Load.Fifteen != 0.25 {
		t.Fatalf("unexpected load: %+v", snap1.Load)
	}
	if snap1.Memory.UsedPercent != 25.0 || snap1.Swap.UsedPercent != 25.0 {
		t.Fatalf("unexpected mem/swap: mem=%+v swap=%+v", snap1.Memory, snap1.Swap)
	}
	if snap1.System.Generation != "42" {
		t.Fatalf("expected generation 42, got %q", snap1.System.Generation)
	}
	if snap1.System.CurrentSystem != "nixos-system-hermi-26.11" {
		t.Fatalf("unexpected current system: %q", snap1.System.CurrentSystem)
	}
	if !snap1.System.RebootPending || snap1.System.KernelCurrent != "linux-6.12.25" || snap1.System.KernelBooted != "linux-6.12.20" {
		t.Fatalf("unexpected system stats: %+v", snap1.System)
	}
	if snap1.Upgrade.ActiveState != "waiting" || snap1.Upgrade.NextRun != "Fri 2027-01-01 05:07:12 CET" {
		t.Fatalf("unexpected upgrade stats: %+v", snap1.Upgrade)
	}

	// Verify probe behavior: 302 healthy for OpenChamber, 500 offline for LaraPaper, 200 healthy for weather.
	if len(snap1.Services) != 3 {
		t.Fatalf("expected 3 services, got %d", len(snap1.Services))
	}
	if !snap1.Services[0].Healthy || snap1.Services[0].StatusText != "Online · HTTP 302" {
		t.Fatalf("unexpected openchamber probe: %+v", snap1.Services[0])
	}
	if snap1.Services[1].Healthy || snap1.Services[1].StatusText != "HTTP 500" {
		t.Fatalf("unexpected larapaper probe: %+v", snap1.Services[1])
	}
	if !snap1.Services[2].Healthy || snap1.Services[2].StatusText != "Online · HTTP 200" {
		t.Fatalf("unexpected weather probe: %+v", snap1.Services[2])
	}

	// Second sample: total delta = 100 (1100-1000), idle+iowait delta = 60 ((850+60)-(800+50)) -> 40.0% usage.
	writeFile(t, filepath.Join(proc, "stat"), strings.Join([]string{
		"cpu  130 0 60 850 60 0 0 0 0 0",
		"cpu0 32 0 15 212 15 0 0 0 0 0",
		"cpu1 32 0 15 212 15 0 0 0 0 0",
		"cpu2 33 0 15 213 15 0 0 0 0 0",
		"cpu3 33 0 15 213 15 0 0 0 0 0",
	}, "\n"))
	snap2 := srv.RefreshNow(context.Background())
	if snap2.CPU.UsagePercent == nil || *snap2.CPU.UsagePercent != 40.0 {
		t.Fatalf("expected CPU usage 40.0%%, got %v", snap2.CPU.UsagePercent)
	}
}

func TestParseSystemctlTimerEdgeCases(t *testing.T) {
	disabled := parseSystemctlTimer("ActiveState=inactive\nNextElapseUSecRealtime=\nLastTriggerUSec=n/a\n")
	if disabled.ActiveState != "inactive" || disabled.NextRun != "disabled" || disabled.LastRun != "n/a" {
		t.Fatalf("unexpected disabled timer: %+v", disabled)
	}

	srv := NewServer(Config{
		ProcRoot: filepath.Join(t.TempDir(), "missing"),
		SysRoot:  filepath.Join(t.TempDir(), "missing"),
		Services: []ServiceTarget{},
		RunSystemctlFn: func(ctx context.Context, args ...string) ([]byte, error) {
			return nil, errors.New("dbus unavailable")
		},
		ReadlinkFn:  func(string) (string, error) { return "", os.ErrNotExist },
		DiskUsageFn: func(path string) (DiskStats, error) { return DiskStats{Mount: path}, os.ErrNotExist },
	})
	snap := srv.RefreshNow(context.Background())
	if snap.Upgrade.ActiveState != "unknown" || snap.Upgrade.NextRun != "n/a" {
		t.Fatalf("expected unknown/n/a on error, got %+v", snap.Upgrade)
	}
}

func TestSanitizeRequestHost(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"hermi.fritz.box", "hermi.fritz.box"},
		{"hermi:80", "hermi"},
		{"192.168.178.71:8080", "192.168.178.71"},
		{"[::1]:80", "[::1]"},
		{"::1", "[::1]"},
		{"evil.example/path", "hermi.fritz.box"},
		{"bad host", "hermi.fritz.box"},
		{".leading.dot", "hermi.fritz.box"},
		{"trailing.dot.", "hermi.fritz.box"},
		{"double..dot", "hermi.fritz.box"},
		{"", "hermi.fritz.box"},
	}

	for _, tc := range cases {
		if got := sanitizeRequestHost(tc.raw, "hermi.fritz.box"); got != tc.want {
			t.Errorf("sanitizeRequestHost(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestHandlers(t *testing.T) {
	wxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer wxSrv.Close()

	srv := NewServer(Config{
		ProcRoot:      filepath.Join(t.TempDir(), "missing"),
		SysRoot:       filepath.Join(t.TempDir(), "missing"),
		MQTTAddr:      "127.0.0.1:1883",
		MQTTBaseTopic: "zigbee2mqtt",
		Plants: map[string]PlantProfile{
			"0xplant": {
				Name:        "Monstera",
				Species:     "Monstera deliciosa",
				Location:    "Living Room",
				Image:       "monstera",
				Moisture:    &MetricRange{Min: 30, Max: 60},
				Temperature: &MetricRange{Min: 18, Max: 27},
				Illuminance: &MetricRange{Min: 500, Max: 5000},
			},
		},
		Services: []ServiceTarget{
			{ID: "openchamber", Name: "OpenChamber", Description: "AI agent workspace", Port: 3000, Linkable: true, ProbeURL: wxSrv.URL},
			{ID: "t3code", Name: "T3 Code", Description: "AI coding agent control plane", Port: 3773, Linkable: true, ProbeURL: wxSrv.URL},
			{ID: "larapaper", Name: "LaraPaper", Description: "TRMNL server", Port: 4567, Linkable: true, ProbeURL: wxSrv.URL},
			{ID: "zigbee2mqtt", Name: "Zigbee2MQTT", Description: "Zigbee coordinator & device manager", Port: 8080, Linkable: true, ProbeURL: wxSrv.URL},
		},
		HostnameFn:  func() (string, error) { return "hermi", nil },
		ReadlinkFn:  func(string) (string, error) { return "", os.ErrNotExist },
		DiskUsageFn: func(path string) (DiskStats, error) { return DiskStats{Mount: path}, nil },
		RunSystemctlFn: func(ctx context.Context, args ...string) ([]byte, error) {
			return []byte("ActiveState=waiting\nNextElapseUSecRealtime=tomorrow\nLastTriggerUSec=yesterday\n"), nil
		},
	})
	srv.sensors.SetMQTTConnected(true)
	srv.sensors.HandleMessage("zigbee2mqtt/bridge/state", []byte(`{"state":"online"}`))
	srv.sensors.HandleMessage("zigbee2mqtt/bridge/devices", []byte(`[{"ieee_address":"0xplant","friendly_name":"0xplant","type":"EndDevice","disabled":false,"definition":{"model":"SGS01","vendor":"Tuya"}}]`))
	srv.sensors.HandleMessage("zigbee2mqtt/0xplant", []byte(`{"soil_moisture":41.5,"temperature":22.0,"illuminance":800,"battery":90}`))
	srv.RefreshNow(context.Background())

	handler := srv.Handler()

	// /healthz
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Fatalf("GET /healthz: code=%d body=%q", rec.Code, rec.Body.String())
	}

	// /api/stats
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stats", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/stats: code=%d", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	var got Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode /api/stats: %v", err)
	}
	if got.Host != "hermi" || got.Upgrade.NextRun != "tomorrow" {
		t.Fatalf("unexpected /api/stats payload: %+v", got)
	}
	if !got.Zigbee.Enabled || !got.Zigbee.MQTTConnected || got.Zigbee.BridgeState != "online" || len(got.Sensors) != 1 {
		t.Fatalf("unexpected zigbee/sensors in /api/stats: zigbee=%+v sensors=%+v", got.Zigbee, got.Sensors)
	}

	// / with host-aware links
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "hermi.fritz.box"
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /: code=%d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "ZgotmplZ") {
		t.Fatalf("unexpected ZgotmplZ sanitization marker in HTML")
	}
	if !strings.Contains(body, `href="http://hermi.fritz.box:3000"`) || !strings.Contains(body, `href="http://hermi.fritz.box:3773"`) || !strings.Contains(body, `data-service-id="t3code"`) || !strings.Contains(body, `href="http://hermi.fritz.box:4567"`) || !strings.Contains(body, `href="http://hermi.fritz.box:8080"`) {
		t.Fatalf("expected host-aware links in HTML, got:\n%s", body)
	}
	if !strings.Contains(body, "Monstera") || !strings.Contains(body, "Living Room") || !strings.Contains(body, "Monstera deliciosa") {
		t.Fatalf("expected mapped plant metadata in HTML, got:\n%s", body)
	}
	if !strings.Contains(body, "41.5%") || !strings.Contains(body, "Ideal 30–60%") || !strings.Contains(body, "bar-target") || !strings.Contains(body, "trend-svg") || !strings.Contains(body, "chart-ideal") || !strings.Contains(body, "window-tabs") || !strings.Contains(body, `/api/plants/images/monstera`) {
		t.Fatalf("expected rendered plant sensor card, image, target bands, window tabs, and trend chart in HTML, got:\n%s", body)
	}
	if !strings.Contains(body, `href="/api/plants"`) || !strings.Contains(body, `href="/api/plants/monstera"`) || !strings.Contains(body, "Day avg: 800 lx") || !strings.Contains(body, "Peak 800 lx") {
		t.Fatalf("expected API links and daytime average light in HTML, got:\n%s", body)
	}
	if !strings.Contains(body, "Light · 24h") || !strings.Contains(body, `aria-label="Light 24h trend"`) {
		t.Fatalf("expected Light 24h trend chart in HTML, got:\n%s", body)
	}

	// Embedded plant image endpoint
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plants/images/monstera", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Body.Len() == 0 {
		t.Fatalf("GET /api/plants/images/monstera: code=%d ct=%q len=%d", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plants/images/missing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/plants/images/missing: code=%d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plants/images/bad_name", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/plants/images/bad_name: code=%d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plants/images/../server.go", nil))
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("GET /api/plants/images/../server.go: code=%d, want 404 or 307", rec.Code)
	}

	// 404
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/missing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /missing: code=%d, want 404", rec.Code)
	}

	// 405
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/stats", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/stats: code=%d, want 405", rec.Code)
	}
}

func TestDefaultServicesIncludesT3Code(t *testing.T) {
	for _, svc := range DefaultServices() {
		if svc.ID == "t3code" {
			if svc.Port != 3773 || !svc.Linkable || svc.ProbeURL != "http://127.0.0.1:3773/" {
				t.Fatalf("unexpected t3code default service: %+v", svc)
			}
			return
		}
	}
	t.Fatal("expected DefaultServices to include t3code")
}
