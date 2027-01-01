package hermidashboard

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	hwHistoryRetention   = 24 * time.Hour
	hwMemMinInterval     = 15 * time.Second
	hwMemChangeInterval  = 5 * time.Second
	hwDiskMinInterval    = 60 * time.Second
	hwDiskChangeInterval = 15 * time.Second
	hwCompactInterval    = 6 * time.Hour
	hwHistoryFileName    = "hardware-history.jsonl"
	hwPoints1h           = 60
	hwPoints6h           = 72
	hwPoints24h          = 96
)

// HardwareSample stores a single throttled host resource observation in JSONL format.
type HardwareSample struct {
	Timestamp   int64    `json:"ts"`
	CPUPercent  *float64 `json:"cpu_pct,omitempty"`
	TempC       *float64 `json:"temp_c,omitempty"`
	MemPercent  *float64 `json:"mem_pct,omitempty"`
	Load1       *float64 `json:"load1,omitempty"`
	DiskPercent *float64 `json:"disk_pct,omitempty"`
}

// HardwareTrendWindows holds downsampled trend series across short, medium, and daily spans.
type HardwareTrendWindows struct {
	H1  *SeriesSummary `json:"1h,omitempty"`
	H6  *SeriesSummary `json:"6h,omitempty"`
	H24 *SeriesSummary `json:"24h,omitempty"`
}

// HardwareTrends groups historical series for the Device Stats widget.
type HardwareTrends struct {
	CPU    *HardwareTrendWindows `json:"cpu,omitempty"`
	Temp   *HardwareTrendWindows `json:"temp,omitempty"`
	Memory *HardwareTrendWindows `json:"memory,omitempty"`
	Load   *HardwareTrendWindows `json:"load,omitempty"`
}

// HardwareHistoryStore keeps up to 24 hours of host stat samples in memory and
// persists SD-card-friendly throttled snapshots to disk when stateDir is set.
type HardwareHistoryStore struct {
	mu            sync.Mutex
	path          string
	samples       []HardwareSample
	lastPersisted HardwareSample
	hasPersisted  bool
	lastCompact   time.Time
	now           func() time.Time
}

// NewHardwareHistoryStore constructs a HardwareHistoryStore rooted at stateDir
// (or memory-only if stateDir is empty).
func NewHardwareHistoryStore(stateDir string, now func() time.Time) *HardwareHistoryStore {
	if now == nil {
		now = time.Now
	}
	hs := &HardwareHistoryStore{
		lastCompact: now(),
		now:         now,
	}
	if stateDir != "" {
		hs.path = filepath.Join(stateDir, hwHistoryFileName)
		hs.load()
	}
	return hs
}

func (hs *HardwareHistoryStore) load() {
	f, err := os.Open(hs.path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()

	cutoff := hs.now().Add(-hwHistoryRetention).Unix()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var s HardwareSample
		if err := json.Unmarshal(line, &s); err != nil {
			continue
		}
		if s.Timestamp < cutoff || !s.hasMetric() {
			continue
		}
		if len(hs.samples) > 0 && s.Timestamp <= hs.samples[len(hs.samples)-1].Timestamp {
			continue
		}
		hs.samples = append(hs.samples, s)
		hs.lastPersisted = s
		hs.hasPersisted = true
	}
}

func (s HardwareSample) hasMetric() bool {
	return s.CPUPercent != nil ||
		s.TempC != nil ||
		s.MemPercent != nil ||
		s.Load1 != nil ||
		s.DiskPercent != nil
}

// Record appends a sample if it passes timestamp ordering and throttling rules.
// Same-second samples can backfill a missing CPUPercent from startup warmup.
func (hs *HardwareHistoryStore) Record(s HardwareSample) bool {
	if s.Timestamp <= 0 || !s.hasMetric() {
		return false
	}

	hs.mu.Lock()
	defer hs.mu.Unlock()

	now := hs.now()
	cutoff := now.Add(-hwHistoryRetention).Unix()
	if s.Timestamp < cutoff {
		return false
	}

	hs.samples = pruneHardwareSamples(hs.samples, cutoff)
	if len(hs.samples) > 0 {
		last := &hs.samples[len(hs.samples)-1]
		if s.Timestamp < last.Timestamp {
			return false
		}
		if s.Timestamp == last.Timestamp {
			if last.CPUPercent == nil && s.CPUPercent != nil {
				v := *s.CPUPercent
				last.CPUPercent = &v
				if hs.path != "" && hs.shouldPersistLocked(*last) {
					_ = hs.persistLocked(*last, now, cutoff)
				}
				return true
			}
			return false
		}
		dt := time.Duration(s.Timestamp-last.Timestamp) * time.Second
		newMetric := hasNewHardwareMetric(*last, s)
		significant := hardwareSampleChanged(*last, s)
		if !newMetric && dt < hwMemMinInterval && !(significant && dt >= hwMemChangeInterval) {
			return false
		}
	}

	hs.samples = append(hs.samples, cloneHardwareSample(s))

	if hs.path != "" && hs.shouldPersistLocked(s) {
		_ = hs.persistLocked(s, now, cutoff)
	}
	return true
}

func (hs *HardwareHistoryStore) shouldPersistLocked(s HardwareSample) bool {
	if !hs.hasPersisted {
		return true
	}
	dtSec := s.Timestamp - hs.lastPersisted.Timestamp
	if dtSec >= int64(hwDiskMinInterval/time.Second) {
		return true
	}
	if dtSec == 0 && hs.lastPersisted.CPUPercent == nil && s.CPUPercent != nil {
		return true
	}
	if dtSec >= int64(hwDiskChangeInterval/time.Second) && (hasNewHardwareMetric(hs.lastPersisted, s) || hardwareSampleChanged(hs.lastPersisted, s)) {
		return true
	}
	return false
}

func (hs *HardwareHistoryStore) persistLocked(s HardwareSample, now time.Time, cutoff int64) error {
	if err := hs.appendLocked(s); err != nil {
		return err
	}
	hs.lastPersisted = cloneHardwareSample(s)
	hs.hasPersisted = true
	if now.Sub(hs.lastCompact) >= hwCompactInterval {
		if err := hs.compactLocked(cutoff); err == nil {
			hs.lastCompact = now
		}
	}
	return nil
}

func (hs *HardwareHistoryStore) appendLocked(s HardwareSample) error {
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
func (hs *HardwareHistoryStore) Compact() error {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	if hs.path == "" {
		return nil
	}
	cutoff := hs.now().Add(-hwHistoryRetention).Unix()
	if err := hs.compactLocked(cutoff); err != nil {
		return err
	}
	hs.lastCompact = hs.now()
	return nil
}

func (hs *HardwareHistoryStore) compactLocked(cutoff int64) error {
	if err := os.MkdirAll(filepath.Dir(hs.path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(hs.path), ".hardware-history-*.tmp")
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

	hs.samples = pruneHardwareSamples(hs.samples, cutoff)
	bw := bufio.NewWriter(tmp)
	for _, s := range hs.samples {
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

// Trends builds downsampled 1h, 6h, and 24h series for CPU, Temp, Memory, and Load.
func (hs *HardwareHistoryStore) Trends() *HardwareTrends {
	hs.mu.Lock()
	snapshot := make([]HardwareSample, len(hs.samples))
	copy(snapshot, hs.samples)
	now := hs.now()
	hs.mu.Unlock()

	if len(snapshot) == 0 {
		return nil
	}

	buildWindows := func(extract func(HardwareSample) *float64, roundFn func(float64) float64) *HardwareTrendWindows {
		h1 := buildHardwareSeries(snapshot, now, time.Hour, "1h", extract, hwPoints1h, roundFn)
		h6 := buildHardwareSeries(snapshot, now, 6*time.Hour, "6h", extract, hwPoints6h, roundFn)
		h24 := buildHardwareSeries(snapshot, now, 24*time.Hour, "24h", extract, hwPoints24h, roundFn)
		if h1 == nil && h6 == nil && h24 == nil {
			return nil
		}
		return &HardwareTrendWindows{H1: h1, H6: h6, H24: h24}
	}

	trends := &HardwareTrends{
		CPU:    buildWindows(func(s HardwareSample) *float64 { return s.CPUPercent }, round1),
		Temp:   buildWindows(func(s HardwareSample) *float64 { return s.TempC }, round1),
		Memory: buildWindows(func(s HardwareSample) *float64 { return s.MemPercent }, round1),
		Load:   buildWindows(func(s HardwareSample) *float64 { return s.Load1 }, round2),
	}
	if trends.CPU == nil && trends.Temp == nil && trends.Memory == nil && trends.Load == nil {
		return nil
	}
	return trends
}

func buildHardwareSeries(samples []HardwareSample, now time.Time, window time.Duration, spanLabel string, extract func(HardwareSample) *float64, maxPoints int, roundFn func(float64) float64) *SeriesSummary {
	winEnd := now.Unix()
	winStart := now.Add(-window).Unix()
	maxTS := now.Add(5 * time.Minute).Unix()

	var pts []SparkPoint
	for _, s := range samples {
		if s.Timestamp < winStart || s.Timestamp > maxTS {
			continue
		}
		v := extract(s)
		if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
			continue
		}
		pts = append(pts, SparkPoint{Timestamp: s.Timestamp, Value: *v})
	}
	if len(pts) == 0 {
		return nil
	}

	sampled := downsamplePoints(pts, maxPoints)
	minVal := roundFn(sampled[0].Value)
	maxVal := minVal
	for i := range sampled {
		sampled[i].Value = roundFn(sampled[i].Value)
		if sampled[i].Value < minVal {
			minVal = sampled[i].Value
		}
		if sampled[i].Value > maxVal {
			maxVal = sampled[i].Value
		}
	}

	return &SeriesSummary{
		Points:      sampled,
		Min:         roundFn(minVal),
		Max:         roundFn(maxVal),
		SpanLabel:   spanLabel,
		WindowStart: winStart,
		WindowEnd:   winEnd,
	}
}

func pruneHardwareSamples(list []HardwareSample, cutoff int64) []HardwareSample {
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
	out := make([]HardwareSample, len(list)-i)
	copy(out, list[i:])
	return out
}

func hasNewHardwareMetric(prev, cur HardwareSample) bool {
	return (prev.CPUPercent == nil && cur.CPUPercent != nil) ||
		(prev.TempC == nil && cur.TempC != nil) ||
		(prev.MemPercent == nil && cur.MemPercent != nil) ||
		(prev.Load1 == nil && cur.Load1 != nil) ||
		(prev.DiskPercent == nil && cur.DiskPercent != nil)
}

func hardwareSampleChanged(prev, cur HardwareSample) bool {
	return floatDiffAtLeast(prev.CPUPercent, cur.CPUPercent, 15.0) ||
		floatDiffAtLeast(prev.TempC, cur.TempC, 2.0) ||
		floatDiffAtLeast(prev.MemPercent, cur.MemPercent, 3.0) ||
		floatDiffAtLeast(prev.Load1, cur.Load1, 0.75)
}

func cloneHardwareSample(s HardwareSample) HardwareSample {
	cp := HardwareSample{Timestamp: s.Timestamp}
	if s.CPUPercent != nil {
		v := *s.CPUPercent
		cp.CPUPercent = &v
	}
	if s.TempC != nil {
		v := *s.TempC
		cp.TempC = &v
	}
	if s.MemPercent != nil {
		v := *s.MemPercent
		cp.MemPercent = &v
	}
	if s.Load1 != nil {
		v := *s.Load1
		cp.Load1 = &v
	}
	if s.DiskPercent != nil {
		v := *s.DiskPercent
		cp.DiskPercent = &v
	}
	return cp
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func parseHardwareWindowParam(raw string) (string, bool) {
	switch strings.TrimSpace(raw) {
	case "":
		return "", true
	case "1h", "6h", "24h":
		return strings.TrimSpace(raw), true
	default:
		return "", false
	}
}

func selectHardwareTrendWindow(tw *HardwareTrendWindows, win string) *SeriesSummary {
	if tw == nil {
		return nil
	}
	switch win {
	case "1h":
		if tw.H1 != nil {
			return tw.H1
		}
	case "6h":
		if tw.H6 != nil {
			return tw.H6
		}
	case "24h":
		if tw.H24 != nil {
			return tw.H24
		}
	}
	if tw.H1 != nil {
		return tw.H1
	}
	if tw.H6 != nil {
		return tw.H6
	}
	return tw.H24
}
