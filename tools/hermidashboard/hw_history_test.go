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
	"time"
)

func floatPtr(v float64) *float64 { return &v }

func countJSONLLines(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	lines := 0
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) != "" {
			lines++
		}
	}
	return lines
}

func TestHardwareHistoryStoreThrottleBackfillAndPersistence(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	hs := NewHardwareHistoryStore(dir, clock)
	path := filepath.Join(dir, hwHistoryFileName)

	// Initial sample without CPU percent (first /proc/stat poll).
	if !hs.Record(HardwareSample{
		Timestamp:   now.Unix(),
		TempC:       floatPtr(45.0),
		MemPercent:  floatPtr(30.0),
		Load1:       floatPtr(0.25),
		DiskPercent: floatPtr(27.0),
	}) {
		t.Fatal("expected initial sample to be recorded")
	}

	// Same-second warmup backfill populates CPUPercent.
	if !hs.Record(HardwareSample{
		Timestamp:  now.Unix(),
		CPUPercent: floatPtr(12.5),
		TempC:      floatPtr(45.0),
		MemPercent: floatPtr(30.0),
		Load1:      floatPtr(0.25),
	}) {
		t.Fatal("expected same-second CPU backfill to be recorded")
	}
	if hs.samples[0].CPUPercent == nil || *hs.samples[0].CPUPercent != 12.5 {
		t.Fatalf("expected backfilled CPUPercent 12.5, got %v", hs.samples[0].CPUPercent)
	}

	// Duplicate same-second sample with CPU already set is ignored.
	if hs.Record(HardwareSample{Timestamp: now.Unix(), CPUPercent: floatPtr(15.0)}) {
		t.Fatal("expected duplicate same-second sample to be rejected")
	}

	// 4s later: throttled in memory even on a big spike.
	now = now.Add(4 * time.Second)
	if hs.Record(HardwareSample{Timestamp: now.Unix(), CPUPercent: floatPtr(90.0), TempC: floatPtr(60.0), MemPercent: floatPtr(45.0), Load1: floatPtr(3.0)}) {
		t.Fatal("expected 4s sample to be throttled")
	}

	// 5s after last (1s more): spike bypasses memory throttle (15s) but not disk throttle (15s).
	now = now.Add(1 * time.Second)
	if !hs.Record(HardwareSample{Timestamp: now.Unix(), CPUPercent: floatPtr(40.0), TempC: floatPtr(46.0), MemPercent: floatPtr(30.0), Load1: floatPtr(0.5)}) {
		t.Fatal("expected 5s spike sample to be recorded in memory")
	}
	// Backfill appended a second JSONL line at t=0, and the 5s spike should not persist yet.
	linesAfterMemSpike := countJSONLLines(t, path)
	if linesAfterMemSpike != 2 {
		t.Fatalf("expected 2 disk lines (initial + backfill) before 15s disk change throttle, got %d", linesAfterMemSpike)
	}

	// 15s after start: significant delta bypasses disk change throttle.
	now = now.Add(10 * time.Second)
	if !hs.Record(HardwareSample{Timestamp: now.Unix(), CPUPercent: floatPtr(60.0), TempC: floatPtr(50.0), MemPercent: floatPtr(35.0), Load1: floatPtr(1.5)}) {
		t.Fatal("expected 15s spike sample to be recorded")
	}
	if got := countJSONLLines(t, path); got != 3 {
		t.Fatalf("expected 3 disk lines after 15s spike, got %d", got)
	}

	// 15s later (30s total): small change recorded in memory but NOT persisted to disk (<60s).
	now = now.Add(15 * time.Second)
	if !hs.Record(HardwareSample{Timestamp: now.Unix(), CPUPercent: floatPtr(61.0), TempC: floatPtr(50.2), MemPercent: floatPtr(35.1), Load1: floatPtr(1.52)}) {
		t.Fatal("expected 15s quiet sample to be recorded in memory")
	}
	if got := countJSONLLines(t, path); got != 3 {
		t.Fatalf("expected disk line count to stay 3 for small change at 30s, got %d", got)
	}

	// 45s later (75s total, 60s since last persisted): persisted to disk.
	now = now.Add(45 * time.Second)
	if !hs.Record(HardwareSample{Timestamp: now.Unix(), CPUPercent: floatPtr(20.0), TempC: floatPtr(46.0), MemPercent: floatPtr(30.5), Load1: floatPtr(0.4)}) {
		t.Fatal("expected 60s disk interval sample to be recorded")
	}
	if got := countJSONLLines(t, path); got != 4 {
		t.Fatalf("expected 4 disk lines after 60s elapsed, got %d", got)
	}

	// Advance strictly past 24h retention from the last earlier sample, add a fresh one, and compact.
	now = now.Add(24*time.Hour + time.Minute)
	if !hs.Record(HardwareSample{Timestamp: now.Unix(), CPUPercent: floatPtr(14.0), TempC: floatPtr(44.5), MemPercent: floatPtr(29.0), Load1: floatPtr(0.3)}) {
		t.Fatal("expected fresh sample after 24h to be recorded")
	}
	if err := hs.Compact(); err != nil {
		t.Fatalf("compact: %v", err)
	}
	if got := countJSONLLines(t, path); got != 1 {
		t.Fatalf("expected 1 disk line after compaction past 24h retention, got %d", got)
	}

	// Reloading from disk retains the fresh sample and drops expired entries.
	reloaded := NewHardwareHistoryStore(dir, clock)
	if len(reloaded.samples) != 1 || reloaded.samples[0].CPUPercent == nil || *reloaded.samples[0].CPUPercent != 14.0 {
		t.Fatalf("unexpected reloaded samples: %+v", reloaded.samples)
	}
	if !reloaded.hasPersisted {
		t.Fatal("expected reloaded store to mark last sample as persisted")
	}
}

func TestHardwareHistoryTrendsAndCharts(t *testing.T) {
	now := time.Date(2027, 1, 1, 14, 0, 0, 0, time.UTC)
	hs := NewHardwareHistoryStore("", func() time.Time { return now })

	if hs.Trends() != nil {
		t.Fatal("expected nil trends for empty store")
	}

	samples := []HardwareSample{
		{Timestamp: now.Add(-20 * time.Hour).Unix(), CPUPercent: floatPtr(75.44), TempC: floatPtr(68.26), MemPercent: floatPtr(45.64), Load1: floatPtr(2.654)},
		{Timestamp: now.Add(-4 * time.Hour).Unix(), CPUPercent: floatPtr(32.16), TempC: floatPtr(51.14), MemPercent: floatPtr(33.24), Load1: floatPtr(0.846)},
		{Timestamp: now.Add(-20 * time.Minute).Unix(), CPUPercent: floatPtr(14.23), TempC: floatPtr(46.82), MemPercent: floatPtr(30.04), Load1: floatPtr(0.382)},
	}
	for _, s := range samples {
		if !hs.Record(s) {
			t.Fatalf("failed to record sample at %d", s.Timestamp)
		}
	}

	trends := hs.Trends()
	if trends == nil || trends.CPU == nil || trends.Temp == nil || trends.Memory == nil || trends.Load == nil {
		t.Fatalf("expected all trend groups populated, got %+v", trends)
	}
	if trends.CPU.H1 == nil || trends.CPU.H1.SpanLabel != "1h" || len(trends.CPU.H1.Points) != 1 {
		t.Fatalf("unexpected 1h CPU series: %+v", trends.CPU.H1)
	}
	if trends.CPU.H6 == nil || trends.CPU.H6.SpanLabel != "6h" || len(trends.CPU.H6.Points) != 2 {
		t.Fatalf("unexpected 6h CPU series: %+v", trends.CPU.H6)
	}
	if trends.CPU.H24 == nil || trends.CPU.H24.SpanLabel != "24h" || len(trends.CPU.H24.Points) != 3 {
		t.Fatalf("unexpected 24h CPU series: %+v", trends.CPU.H24)
	}
	if trends.CPU.H24.Min != 14.2 || trends.CPU.H24.Max != 75.4 {
		t.Fatalf("expected 1-decimal CPU min/max 14.2/75.4, got %v/%v", trends.CPU.H24.Min, trends.CPU.H24.Max)
	}
	if trends.Load.H24.Min != 0.38 || trends.Load.H24.Max != 2.65 {
		t.Fatalf("expected 2-decimal Load min/max 0.38/2.65, got %v/%v", trends.Load.H24.Min, trends.Load.H24.Max)
	}

	// Single-point 1h percent chart.
	pctCV := buildChartView(trends.CPU.H1, nil, "percent")
	if pctCV == nil || !pctCV.SinglePoint || pctCV.XLeft != "1h ago" || pctCV.XMid != "30m ago" || pctCV.XRight != "now" {
		t.Fatalf("unexpected 1h percent chart view: %+v", pctCV)
	}
	if pctCV.YTicks[0].Label != "0%" || pctCV.YTicks[len(pctCV.YTicks)-1].Label != "100%" {
		t.Fatalf("unexpected percent ticks: %+v", pctCV.YTicks)
	}

	// Dynamic scaling for high CPU temperature.
	highTemp := &SeriesSummary{
		Points:      []SparkPoint{{Timestamp: now.Add(-time.Hour).Unix(), Value: 22}, {Timestamp: now.Unix(), Value: 82}},
		Min:         22,
		Max:         82,
		SpanLabel:   "6h",
		WindowStart: now.Add(-6 * time.Hour).Unix(),
		WindowEnd:   now.Unix(),
	}
	tempCV := buildChartView(highTemp, nil, "cpu_temp")
	if tempCV == nil || tempCV.SinglePoint || tempCV.XLeft != "6h ago" || tempCV.XMid != "3h ago" {
		t.Fatalf("unexpected cpu_temp chart view: %+v", tempCV)
	}
	if tempCV.MinLabel != "22.0 °C" || tempCV.MaxLabel != "82.0 °C" {
		t.Fatalf("unexpected cpu_temp labels: %s / %s", tempCV.MinLabel, tempCV.MaxLabel)
	}

	// Load scaling and label formatting without trailing zeros.
	lowLoad := &SeriesSummary{
		Points:      []SparkPoint{{Timestamp: now.Add(-time.Hour).Unix(), Value: 0.25}, {Timestamp: now.Unix(), Value: 0.6}},
		Min:         0.25,
		Max:         0.6,
		SpanLabel:   "1h",
		WindowStart: now.Add(-time.Hour).Unix(),
		WindowEnd:   now.Unix(),
	}
	loadCV := buildChartView(lowLoad, nil, "load")
	if loadCV == nil || loadCV.YTicks[0].Label != "0" || loadCV.YTicks[len(loadCV.YTicks)-1].Label != "1" {
		t.Fatalf("unexpected low load ticks: %+v", loadCV.YTicks)
	}
	if loadCV.MinLabel != "0.25" || loadCV.MaxLabel != "0.60" {
		t.Fatalf("unexpected load min/max labels: %s / %s", loadCV.MinLabel, loadCV.MaxLabel)
	}
	highLoadCV := buildChartView(trends.Load.H24, nil, "load")
	if highLoadCV == nil || highLoadCV.YTicks[len(highLoadCV.YTicks)-1].Label != "4" {
		t.Fatalf("unexpected high load top tick: %+v", highLoadCV.YTicks)
	}
}

func TestHardwareWidgetSSRAndWindowAPI(t *testing.T) {
	procDir := t.TempDir()
	sysDir := filepath.Join(t.TempDir(), "sys")
	if err := os.MkdirAll(filepath.Join(sysDir, "class", "thermal", "thermal_zone0"), 0o750); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(procDir, "uptime"), "12345.0 0.0\n")
	write(filepath.Join(procDir, "loadavg"), "0.42 0.35 0.28 1/120 456\n")
	write(filepath.Join(procDir, "stat"), "cpu  100 0 50 850 0 0 0 0 0 0\ncpu0 50 0 25 425 0 0 0 0 0 0\ncpu1 50 0 25 425 0 0 0 0 0 0\n")
	write(filepath.Join(procDir, "meminfo"), "MemTotal: 8000000 kB\nMemAvailable: 5600000 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n")
	write(filepath.Join(sysDir, "class", "thermal", "thermal_zone0", "temp"), "47200\n")

	now := time.Date(2027, 1, 1, 13, 0, 0, 0, time.UTC)
	srv := NewServer(Config{
		ProcRoot: procDir,
		SysRoot:  sysDir,
		DiskPath: "/",
		Services: []ServiceTarget{},
		StateDir: t.TempDir(),
		HostnameFn: func() (string, error) {
			return "hermi", nil
		},
		DiskUsageFn: func(string) (DiskStats, error) {
			return DiskStats{Mount: "/", TotalBytes: 1000, UsedBytes: 270, AvailableBytes: 730, UsedPercent: 27.0}, nil
		},
		Now: func() time.Time { return now },
	})

	srv.RefreshNow(context.Background())
	// Advance 20s with new CPU counters so CPU usage and multi-point trends populate.
	now = now.Add(20 * time.Second)
	write(filepath.Join(procDir, "stat"), "cpu  140 0 60 1000 0 0 0 0 0 0\ncpu0 70 0 30 500 0 0 0 0 0 0\ncpu1 70 0 30 500 0 0 0 0 0 0\n")
	srv.RefreshNow(context.Background())

	h := srv.Handler()

	// /api/stats contains hardware_trends.
	statsRec := httptest.NewRecorder()
	h.ServeHTTP(statsRec, httptest.NewRequest(http.MethodGet, "/api/stats", nil))
	if statsRec.Code != http.StatusOK {
		t.Fatalf("/api/stats status %d", statsRec.Code)
	}
	var snap Snapshot
	if err := json.Unmarshal(statsRec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode /api/stats: %v", err)
	}
	if snap.HardwareTrends == nil || snap.HardwareTrends.CPU == nil || snap.HardwareTrends.Load == nil || snap.HardwareTrends.Temp == nil || snap.HardwareTrends.Memory == nil {
		t.Fatalf("expected hardware_trends populated in /api/stats, got %+v", snap.HardwareTrends)
	}

	// GET / renders hardware trend SVGs and preserves existing IDs without ZgotmplZ.
	idxRec := httptest.NewRecorder()
	h.ServeHTTP(idxRec, httptest.NewRequest(http.MethodGet, "/", nil))
	if idxRec.Code != http.StatusOK {
		t.Fatalf("/ status %d", idxRec.Code)
	}
	html := idxRec.Body.String()
	if strings.Contains(html, "ZgotmplZ") {
		t.Fatal("rendered HTML contains ZgotmplZ")
	}
	for _, want := range []string{
		`id="hardware-window-tabs"`,
		`id="cpu-usage"`,
		`id="cpu-bar"`,
		`id="load-avg"`,
		`id="cpu-cores"`,
		`id="cpu-temp"`,
		`id="temp-note"`,
		`id="mem-pct"`,
		`id="mem-bar"`,
		`id="mem-detail"`,
		`id="swap-detail"`,
		`id="disk-pct"`,
		`id="disk-bar"`,
		`id="disk-detail"`,
		`aria-label="CPU usage 1h trend"`,
		`aria-label="Load average 1h trend"`,
		`aria-label="CPU temperature 1h trend"`,
		`aria-label="Memory usage 1h trend"`,
		`viewBox="0 0 540 132"`,
		`x2="534.0"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("expected %s in rendered HTML", want)
		}
	}

	// GET /api/widgets?hw_window=6h returns active 6h tab and hardware fragment.
	wRec := httptest.NewRecorder()
	h.ServeHTTP(wRec, httptest.NewRequest(http.MethodGet, "/api/widgets?hw_window=6h", nil))
	if wRec.Code != http.StatusOK {
		t.Fatalf("/api/widgets?hw_window=6h status %d: %s", wRec.Code, wRec.Body.String())
	}
	var wResp WidgetsAPIResponse
	if err := json.Unmarshal(wRec.Body.Bytes(), &wResp); err != nil {
		t.Fatalf("decode /api/widgets: %v", err)
	}
	if wResp.HWWindow != "6h" {
		t.Fatalf("expected hw_window 6h, got %q", wResp.HWWindow)
	}
	var hwHTML string
	for _, sec := range wResp.Sections {
		if sec.ID == "hardware" {
			hwHTML = sec.HTML
		}
	}
	if !strings.Contains(hwHTML, `class="window-tab active" data-hw-window="6h"`) {
		t.Errorf("expected active 6h tab in hardware fragment, got: %s", hwHTML)
	}
	if !strings.Contains(hwHTML, `aria-label="CPU usage 6h trend"`) {
		t.Errorf("expected 6h CPU trend chart in hardware fragment")
	}

	// Invalid hw_window returns 400.
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, "/api/widgets?hw_window=invalid", nil))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid hw_window, got %d", badRec.Code)
	}

	// Fixture renders all 4 hardware trend charts cleanly across 1h, 6h, and 24h.
	fixtureSrv := NewServer(Config{
		FixtureFile: filepath.Join("testdata", "dev-snapshot.json"),
		Services:    []ServiceTarget{},
		Now:         func() time.Time { return time.Date(2027, 1, 1, 13, 45, 0, 0, time.UTC) },
	})
	fixtureSrv.RefreshNow(context.Background())
	fh := fixtureSrv.Handler()
	for _, win := range []string{"1h", "6h", "24h"} {
		rec := httptest.NewRecorder()
		fh.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/widgets?hw_window="+win, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("fixture hw_window=%s status %d", win, rec.Code)
		}
		var resp WidgetsAPIResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode fixture hw_window=%s: %v", win, err)
		}
		var frag, analyticsFrag string
		for _, sec := range resp.Sections {
			if sec.ID == "hardware" {
				frag = sec.HTML
			}
			if sec.ID == "analytics" {
				analyticsFrag = sec.HTML
			}
		}
		if strings.Contains(frag, "ZgotmplZ") {
			t.Fatalf("fixture hw_window=%s contains ZgotmplZ", win)
		}
		for _, label := range []string{
			`aria-label="CPU usage ` + win + ` trend"`,
			`aria-label="Load average ` + win + ` trend"`,
			`aria-label="CPU temperature ` + win + ` trend"`,
			`aria-label="Memory usage ` + win + ` trend"`,
			`viewBox="0 0 540 132"`,
			`x2="534.0"`,
		} {
			if !strings.Contains(frag, label) {
				t.Errorf("fixture hw_window=%s missing %s", win, label)
			}
		}
		if !strings.Contains(analyticsFrag, `viewBox="0 0 540 100"`) || !strings.Contains(analyticsFrag, `x="534.0"`) {
			t.Errorf("fixture analytics missing wide 540x100 chart bounds")
		}
	}
}
