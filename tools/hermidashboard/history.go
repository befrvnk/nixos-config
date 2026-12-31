package hermidashboard

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	historyRetention       = 7 * 24 * time.Hour
	historyMinInterval     = 5 * time.Minute
	historyChangeInterval  = 60 * time.Second
	historyCompactInterval = 6 * time.Hour
	historyFileName        = "history.jsonl"
	sparklineMaxPoints     = 84
)

// HistorySample stores a single throttled sensor observation in JSONL format.
type HistorySample struct {
	DeviceID     string   `json:"device_id"`
	Timestamp    int64    `json:"ts"`
	SoilMoisture *float64 `json:"soil_moisture,omitempty"`
	Humidity     *float64 `json:"humidity,omitempty"`
	Temperature  *float64 `json:"temperature,omitempty"`
	Illuminance  *float64 `json:"illuminance,omitempty"`
	Conductivity *float64 `json:"conductivity,omitempty"`
	Battery      *float64 `json:"battery,omitempty"`
}

// SparkPoint is one downsampled point in a 7-day trend sparkline.
type SparkPoint struct {
	Timestamp int64   `json:"ts"`
	Value     float64 `json:"value"`
}

// SeriesSummary holds downsampled sparkline points and range metadata.
type SeriesSummary struct {
	Points    []SparkPoint `json:"points"`
	Min       float64      `json:"min"`
	Max       float64      `json:"max"`
	SpanLabel string       `json:"span_label"`
}

// HistoryStore keeps up to 7 days of throttled sensor history on disk (or in memory).
type HistoryStore struct {
	mu          sync.Mutex
	path        string
	samples     map[string][]HistorySample
	lastCompact time.Time
	now         func() time.Time
}

// NewHistoryStore constructs a HistoryStore rooted at stateDir (or memory-only if empty).
func NewHistoryStore(stateDir string, now func() time.Time) *HistoryStore {
	if now == nil {
		now = time.Now
	}
	hs := &HistoryStore{
		samples:     make(map[string][]HistorySample),
		lastCompact: now(),
		now:         now,
	}
	if stateDir != "" {
		hs.path = filepath.Join(stateDir, historyFileName)
		hs.load()
	}
	return hs
}

func (hs *HistoryStore) load() {
	f, err := os.Open(hs.path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()

	cutoff := hs.now().Add(-historyRetention).Unix()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var s HistorySample
		if err := json.Unmarshal(line, &s); err != nil {
			continue
		}
		if s.DeviceID == "" || s.Timestamp < cutoff || !s.hasMetric() {
			continue
		}
		list := hs.samples[s.DeviceID]
		if len(list) > 0 && s.Timestamp <= list[len(list)-1].Timestamp {
			continue
		}
		hs.samples[s.DeviceID] = append(list, s)
	}
}

func (s HistorySample) hasMetric() bool {
	return s.SoilMoisture != nil ||
		s.Humidity != nil ||
		s.Temperature != nil ||
		s.Illuminance != nil ||
		s.Conductivity != nil ||
		s.Battery != nil
}

// Record appends a sample if it passes timestamp deduplication and write throttling.
func (hs *HistoryStore) Record(s HistorySample) bool {
	if s.DeviceID == "" || s.Timestamp <= 0 || !s.hasMetric() {
		return false
	}

	hs.mu.Lock()
	defer hs.mu.Unlock()

	now := hs.now()
	cutoff := now.Add(-historyRetention).Unix()
	if s.Timestamp < cutoff {
		return false
	}

	list := pruneSamples(hs.samples[s.DeviceID], cutoff)
	if len(list) > 0 {
		last := list[len(list)-1]
		if s.Timestamp <= last.Timestamp {
			hs.samples[s.DeviceID] = list
			return false
		}
		dt := time.Duration(s.Timestamp-last.Timestamp) * time.Second
		significant := floatDiffAtLeast(last.SoilMoisture, s.SoilMoisture, 2.0) ||
			floatDiffAtLeast(last.Humidity, s.Humidity, 2.0) ||
			floatDiffAtLeast(last.Temperature, s.Temperature, 0.5)
		if dt < historyMinInterval && !(significant && dt >= historyChangeInterval) {
			hs.samples[s.DeviceID] = list
			return false
		}
	}

	list = append(list, s)
	hs.samples[s.DeviceID] = list

	if hs.path != "" {
		_ = hs.appendLocked(s)
		if now.Sub(hs.lastCompact) >= historyCompactInterval {
			if err := hs.compactLocked(cutoff); err == nil {
				hs.lastCompact = now
			}
		}
	}
	return true
}

func (hs *HistoryStore) appendLocked(s HistorySample) error {
	if err := os.MkdirAll(filepath.Dir(hs.path), 0o750); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	f, err := os.OpenFile(hs.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

// Compact atomically rewrites the JSONL store containing only samples within the retention window.
func (hs *HistoryStore) Compact() error {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	if hs.path == "" {
		return nil
	}
	cutoff := hs.now().Add(-historyRetention).Unix()
	if err := hs.compactLocked(cutoff); err != nil {
		return err
	}
	hs.lastCompact = hs.now()
	return nil
}

func (hs *HistoryStore) compactLocked(cutoff int64) error {
	if err := os.MkdirAll(filepath.Dir(hs.path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(hs.path), ".history-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	bw := bufio.NewWriter(tmp)
	for id, list := range hs.samples {
		pruned := pruneSamples(list, cutoff)
		if len(pruned) == 0 {
			delete(hs.samples, id)
			continue
		}
		hs.samples[id] = pruned
		for _, s := range pruned {
			data, err := json.Marshal(s)
			if err != nil {
				_ = tmp.Close()
				return err
			}
			if _, err := bw.Write(data); err != nil {
				_ = tmp.Close()
				return err
			}
			if err := bw.WriteByte('\n'); err != nil {
				_ = tmp.Close()
				return err
			}
		}
	}

	if err := bw.Flush(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o640); err != nil {
		return err
	}
	if err := os.Rename(tmpName, hs.path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// Series returns up to maxPoints downsampled points over the last 7 days for deviceID.
func (hs *HistoryStore) Series(deviceID string, extract func(HistorySample) *float64, maxPoints int) *SeriesSummary {
	if maxPoints <= 0 {
		maxPoints = sparklineMaxPoints
	}

	hs.mu.Lock()
	raw := hs.samples[deviceID]
	cutoff := hs.now().Add(-historyRetention).Unix()
	var pts []SparkPoint
	for _, s := range raw {
		if s.Timestamp < cutoff {
			continue
		}
		v := extract(s)
		if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
			continue
		}
		pts = append(pts, SparkPoint{Timestamp: s.Timestamp, Value: *v})
	}
	hs.mu.Unlock()

	if len(pts) == 0 {
		return nil
	}

	sampled := downsamplePoints(pts, maxPoints)
	minVal := sampled[0].Value
	maxVal := sampled[0].Value
	for i := range sampled {
		sampled[i].Value = round1(sampled[i].Value)
		if sampled[i].Value < minVal {
			minVal = sampled[i].Value
		}
		if sampled[i].Value > maxVal {
			maxVal = sampled[i].Value
		}
	}

	spanSec := pts[len(pts)-1].Timestamp - pts[0].Timestamp
	return &SeriesSummary{
		Points:    sampled,
		Min:       round1(minVal),
		Max:       round1(maxVal),
		SpanLabel: formatSpan(spanSec),
	}
}

func pruneSamples(list []HistorySample, cutoff int64) []HistorySample {
	if len(list) == 0 {
		return nil
	}
	i := 0
	for i < len(list) && list[i].Timestamp < cutoff {
		i++
	}
	if i == 0 {
		return list
	}
	if i >= len(list) {
		return nil
	}
	out := make([]HistorySample, len(list)-i)
	copy(out, list[i:])
	return out
}

func floatDiffAtLeast(a, b *float64, threshold float64) bool {
	if a == nil || b == nil {
		return false
	}
	return math.Abs(*a-*b) >= threshold
}

func downsamplePoints(pts []SparkPoint, maxPoints int) []SparkPoint {
	if len(pts) <= maxPoints || maxPoints <= 1 {
		out := make([]SparkPoint, len(pts))
		copy(out, pts)
		return out
	}

	start := pts[0].Timestamp
	end := pts[len(pts)-1].Timestamp
	span := end - start
	if span <= 0 {
		out := make([]SparkPoint, len(pts))
		copy(out, pts)
		return out
	}

	type bucket struct {
		tsSum  int64
		valSum float64
		count  int
	}
	buckets := make([]bucket, maxPoints)
	for _, p := range pts {
		idx := int((p.Timestamp - start) * int64(maxPoints-1) / span)
		if idx < 0 {
			idx = 0
		}
		if idx >= maxPoints {
			idx = maxPoints - 1
		}
		buckets[idx].tsSum += p.Timestamp
		buckets[idx].valSum += p.Value
		buckets[idx].count++
	}

	out := make([]SparkPoint, 0, maxPoints)
	for _, b := range buckets {
		if b.count == 0 {
			continue
		}
		out = append(out, SparkPoint{
			Timestamp: b.tsSum / int64(b.count),
			Value:     b.valSum / float64(b.count),
		})
	}
	return out
}

func formatSpan(seconds int64) string {
	if seconds <= 0 {
		return "now"
	}
	d := seconds / 86400
	h := seconds / 3600
	m := seconds / 60
	switch {
	case d >= 1:
		return fmt.Sprintf("%dd", d)
	case h >= 1:
		return fmt.Sprintf("%dh", h)
	case m >= 1:
		return fmt.Sprintf("%dm", m)
	default:
		return fmt.Sprintf("%ds", seconds)
	}
}
