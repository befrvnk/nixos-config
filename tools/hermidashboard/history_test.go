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
	// Sample older than 7 days ignored.
	if hs.Record(HistorySample{DeviceID: "0xabc", Timestamp: now.Add(-8 * 24 * time.Hour).Unix(), SoilMoisture: f64(40)}) {
		t.Fatalf("expected sample older than 7 days to be rejected")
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
	if series.Min != 45.0 || series.Max != 48.5 || series.SpanLabel != "6m" {
		t.Fatalf("unexpected series summary: %+v", series)
	}

	// Advance time past retention and compact.
	now = now.Add(8 * 24 * time.Hour)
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
	if series.SpanLabel != "4d" {
		t.Fatalf("expected span 4d, got %q", series.SpanLabel)
	}
}
