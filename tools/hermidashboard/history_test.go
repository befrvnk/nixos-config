package hermidashboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func f64(v float64) *float64 { return &v }

func TestHistoryStoreThrottleDedupAndPersistence(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	hs := NewHistoryStore(dir, func() time.Time { return now })

	t0 := now.Add(-2 * time.Hour).Unix()
	if !hs.Record(HistorySample{DeviceID: "0xabc", Timestamp: t0, SoilMoisture: f64(45), Temperature: f64(21.0)}) {
		t.Fatalf("expected initial sample to be recorded")
	}
	// Duplicate timestamp (e.g. retained MQTT replay) rejected.
	if hs.Record(HistorySample{DeviceID: "0xabc", Timestamp: t0, SoilMoisture: f64(46), Temperature: f64(22.0)}) {
		t.Fatalf("expected duplicate timestamp to be skipped")
	}
	// Too soon (<60s) even with large change.
	if hs.Record(HistorySample{DeviceID: "0xabc", Timestamp: t0 + 30, SoilMoisture: f64(60), Temperature: f64(25.0)}) {
		t.Fatalf("expected sample under 60s to be throttled")
	}
	// Significant change after 60s accepted.
	if !hs.Record(HistorySample{DeviceID: "0xabc", Timestamp: t0 + 60, SoilMoisture: f64(48), Temperature: f64(21.0)}) {
		t.Fatalf("expected significant moisture jump after 60s to be recorded")
	}
	// Small change after 2m rejected.
	if hs.Record(HistorySample{DeviceID: "0xabc", Timestamp: t0 + 180, SoilMoisture: f64(48.5), Temperature: f64(21.1)}) {
		t.Fatalf("expected minor change under 5m to be throttled")
	}
	// Any update after 5m accepted.
	if !hs.Record(HistorySample{DeviceID: "0xabc", Timestamp: t0 + 360, SoilMoisture: f64(48.5), Temperature: f64(21.1)}) {
		t.Fatalf("expected sample after 5m to be recorded")
	}
	// Sample older than 30 days ignored.
	if hs.Record(HistorySample{DeviceID: "0xabc", Timestamp: now.Add(-31 * 24 * time.Hour).Unix(), SoilMoisture: f64(40)}) {
		t.Fatalf("expected sample older than 30 days to be rejected")
	}

	// Simulate corrupt trailing line on disk and reload.
	path := filepath.Join(dir, historyFileName)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		t.Fatalf("open history: %v", err)
	}
	_, _ = f.WriteString("{corrupt truncated\n")
	_ = f.Close()

	hs2 := NewHistoryStore(dir, func() time.Time { return now })
	series := hs2.Series("0xabc", func(s HistorySample) *float64 { return s.SoilMoisture }, 84)
	if series == nil || len(series.Points) != 3 {
		t.Fatalf("expected 3 reloaded points, got %+v", series)
	}
	if series.Min != 45.0 || series.Max != 48.5 || series.SpanLabel != "7d" {
		t.Fatalf("unexpected series summary: %+v", series)
	}
	if series.WindowEnd != now.Unix() || series.WindowStart != now.Add(-7*24*time.Hour).Unix() {
		t.Fatalf("unexpected window bounds: start=%d end=%d", series.WindowStart, series.WindowEnd)
	}
	if got := hs2.OldestTimestamp("0xabc"); got != t0 {
		t.Fatalf("expected oldest timestamp %d, got %d", t0, got)
	}

	// Advance 8 days: still retained under 30-day policy.
	now = now.Add(8 * 24 * time.Hour)
	if err := hs2.Compact(); err != nil {
		t.Fatalf("compact at +8d: %v", err)
	}
	if series30 := hs2.SeriesWindow("0xabc", 30*24*time.Hour, "30d", func(s HistorySample) *float64 { return s.SoilMoisture }, 90); series30 == nil || len(series30.Points) != 3 || series30.SpanLabel != "30d" {
		t.Fatalf("expected 3 points retained in 30d window at +8d, got %+v", series30)
	}

	// Advance past 30-day retention and compact.
	now = now.Add(23 * 24 * time.Hour)
	if err := hs2.Compact(); err != nil {
		t.Fatalf("compact: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read compacted history: %v", err)
	}
	if strings.TrimSpace(string(data)) != "" {
		t.Fatalf("expected empty file after compacting expired samples, got %q", string(data))
	}
}

func TestHistoryDownsample(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	hs := NewHistoryStore("", func() time.Time { return now })

	start := now.Add(-6 * 24 * time.Hour).Unix()
	for i := 0; i < 200; i++ {
		ts := start + int64(i)*30*60
		v := 30.0 + float64(i%20)
		hs.Record(HistorySample{DeviceID: "0x1", Timestamp: ts, SoilMoisture: f64(v)})
	}

	series := hs.Series("0x1", func(s HistorySample) *float64 { return s.SoilMoisture }, 84)
	if series == nil {
		t.Fatalf("expected non-nil series")
	}
	if len(series.Points) == 0 || len(series.Points) > 84 {
		t.Fatalf("expected 1..84 downsampled points, got %d", len(series.Points))
	}
	if series.SpanLabel != "7d" {
		t.Fatalf("expected span 7d, got %q", series.SpanLabel)
	}
	// Samples span [-6d, -1d20h], so trailing 24h has no points.
	if s24 := hs.SeriesWindow("0x1", 24*time.Hour, "24h", func(s HistorySample) *float64 { return s.SoilMoisture }, 96); s24 != nil {
		t.Fatalf("expected nil 24h series for samples ending >24h ago, got %+v", s24)
	}
	// Add a recent sample and verify trailing 24h returns it with label "24h".
	hs.Record(HistorySample{DeviceID: "0x1", Timestamp: now.Add(-1 * time.Hour).Unix(), SoilMoisture: f64(42)})
	if s24 := hs.SeriesWindow("0x1", 24*time.Hour, "24h", func(s HistorySample) *float64 { return s.SoilMoisture }, 96); s24 == nil || s24.SpanLabel != "24h" || len(s24.Points) != 1 {
		t.Fatalf("expected 1-point 24h series, got %+v", s24)
	}
}

func TestHistoryRecordsFirstAppearanceOfMetric(t *testing.T) {
	now := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	hs := NewHistoryStore("", func() time.Time { return now })

	t0 := now.Add(-5 * time.Minute).Unix()
	if !hs.Record(HistorySample{DeviceID: "0xa4c13813c7c1e284", Timestamp: t0, Temperature: f64(24.3)}) {
		t.Fatalf("expected initial temperature-only sample to be recorded")
	}
	if !hs.Record(HistorySample{DeviceID: "0xa4c13813c7c1e284", Timestamp: t0 + 30, SoilMoisture: f64(0), Temperature: f64(24.3)}) {
		t.Fatalf("expected first soil_moisture appearance after 30s to bypass throttle")
	}
	// Repeat 30s later with no new metric and no change: should now be throttled.
	if hs.Record(HistorySample{DeviceID: "0xa4c13813c7c1e284", Timestamp: t0 + 60, SoilMoisture: f64(0), Temperature: f64(24.3)}) {
		t.Fatalf("expected unchanged repeat after 30s to be throttled")
	}

	series := hs.Series("0xa4c13813c7c1e284", func(s HistorySample) *float64 { return s.SoilMoisture }, 84)
	if series == nil || len(series.Points) != 1 || series.Points[0].Value != 0 {
		t.Fatalf("expected single 0.0 soil moisture point, got %+v", series)
	}
}

func TestHistoryPeakIlluminanceTodayAndDailyMax(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	now := time.Date(2027, 1, 1, 19, 0, 0, 0, loc)
	hs := NewHistoryStore("", func() time.Time { return now })

	// Yesterday's higher peak must not leak into today's peak or daytime average.
	hs.Record(HistorySample{DeviceID: "0x1", Timestamp: now.Add(-26 * time.Hour).Unix(), Illuminance: f64(3200)})
	hs.Record(HistorySample{DeviceID: "0x1", Timestamp: now.Add(-7 * time.Hour).Unix(), Illuminance: f64(1450)})
	hs.Record(HistorySample{DeviceID: "0x1", Timestamp: now.Add(-5 * time.Hour).Unix(), Illuminance: f64(550)})
	// Below daytime threshold (20 lx): must not drag down daytime average.
	hs.Record(HistorySample{DeviceID: "0x1", Timestamp: now.Add(-30 * time.Minute).Unix(), Illuminance: f64(12)})

	peak := hs.PeakIlluminanceToday("0x1", loc)
	if peak == nil || *peak != 1450 {
		t.Fatalf("expected today's peak illuminance 1450, got %v", peak)
	}
	dayAvg := hs.DaytimeAvgIlluminanceToday("0x1", loc)
	if dayAvg == nil || *dayAvg != 1000 {
		t.Fatalf("expected today's daytime avg illuminance 1000, got %v", dayAvg)
	}

	daily := hs.DailyBuckets("0x1", 2, loc)
	if len(daily) != 2 {
		t.Fatalf("expected 2 daily buckets, got %d", len(daily))
	}
	if daily[0].IlluminanceMax == nil || *daily[0].IlluminanceMax != 3200 {
		t.Fatalf("expected yesterday illuminance_max 3200, got %+v", daily[0])
	}
	if daily[0].IlluminanceDaytimeAvg == nil || *daily[0].IlluminanceDaytimeAvg != 3200 {
		t.Fatalf("expected yesterday illuminance_daytime_avg 3200, got %+v", daily[0])
	}
	if daily[1].IlluminanceMax == nil || *daily[1].IlluminanceMax != 1450 {
		t.Fatalf("expected today illuminance_max 1450, got %+v", daily[1])
	}
	if daily[1].IlluminanceDaytimeAvg == nil || *daily[1].IlluminanceDaytimeAvg != 1000 {
		t.Fatalf("expected today illuminance_daytime_avg 1000, got %+v", daily[1])
	}

	// Dark-only day should have nil daytime average while still reporting peak.
	hs.Record(HistorySample{DeviceID: "0xdark", Timestamp: now.Add(-15 * time.Minute).Unix(), Illuminance: f64(10)})
	if got := hs.DaytimeAvgIlluminanceToday("0xdark", loc); got != nil {
		t.Fatalf("expected nil daytime avg for dark-only day, got %v", *got)
	}
	darkDaily := hs.DailyBuckets("0xdark", 1, loc)
	if darkDaily[0].IlluminanceDaytimeAvg != nil {
		t.Fatalf("expected nil daily daytime avg for dark-only day, got %+v", darkDaily[0])
	}
	if darkDaily[0].IlluminanceMax == nil || *darkDaily[0].IlluminanceMax != 10 {
		t.Fatalf("expected daily peak 10 for dark-only day, got %+v", darkDaily[0])
	}

	light7 := hs.DaytimeLightSeries("0x1", 7, "7d", loc)
	if light7 == nil || light7.SpanLabel != "7d" || len(light7.Points) != 2 {
		t.Fatalf("expected 2 daily daytime points for 0x1, got %+v", light7)
	}
	if light7.Points[0].Value != 3200 || light7.Points[1].Value != 1000 || light7.Min != 1000 || light7.Max != 3200 {
		t.Fatalf("unexpected daytime light series: %+v", light7)
	}
	if light7.Points[1].Timestamp > now.Unix() {
		t.Fatalf("expected today point timestamp clamped to <= now (%d), got %d", now.Unix(), light7.Points[1].Timestamp)
	}

	darkSeries := hs.DaytimeLightSeries("0xdark", 7, "7d", loc)
	if darkSeries == nil || len(darkSeries.Points) != 1 || darkSeries.Points[0].Value != 10 {
		t.Fatalf("expected dark-only fallback series with raw 10 lx point, got %+v", darkSeries)
	}
}
