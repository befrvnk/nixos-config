package hermidashboard

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	historyRetention       = 30 * 24 * time.Hour
	historyMinInterval     = 5 * time.Minute
	historyChangeInterval  = 60 * time.Second
	historyCompactInterval = 6 * time.Hour
	historyFileName        = "history.jsonl"
	sparklineMaxPoints     = 84
	trendPoints24h         = 96
	trendPoints7d          = 84
	trendPoints30d         = 90
	daytimeLuxThreshold    = 20.0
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

// SeriesSummary holds downsampled trend points and window/range metadata.
type SeriesSummary struct {
	Points      []SparkPoint `json:"points"`
	Min         float64      `json:"min"`
	Max         float64      `json:"max"`
	SpanLabel   string       `json:"span_label"`
	WindowStart int64        `json:"window_start"`
	WindowEnd   int64        `json:"window_end"`
}

// HistoryStore keeps up to 30 days of throttled sensor history on disk (or in memory).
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
		if !hasNewMetric(last, s) && dt < historyMinInterval && !(significant && dt >= historyChangeInterval) {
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

// OldestTimestamp returns the oldest retained Unix timestamp for deviceID, or 0 if none exist.
func (hs *HistoryStore) OldestTimestamp(deviceID string) int64 {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	cutoff := hs.now().Add(-historyRetention).Unix()
	for _, s := range hs.samples[deviceID] {
		if s.Timestamp >= cutoff {
			return s.Timestamp
		}
	}
	return 0
}

// Series returns up to maxPoints downsampled points over the last 7 days for deviceID.
func (hs *HistoryStore) Series(deviceID string, extract func(HistorySample) *float64, maxPoints int) *SeriesSummary {
	return hs.SeriesWindow(deviceID, 7*24*time.Hour, "7d", extract, maxPoints)
}

// SeriesWindow returns up to maxPoints downsampled points for deviceID over the trailing window.
func (hs *HistoryStore) SeriesWindow(deviceID string, window time.Duration, spanLabel string, extract func(HistorySample) *float64, maxPoints int) *SeriesSummary {
	if maxPoints <= 0 {
		maxPoints = sparklineMaxPoints
	}
	if window <= 0 {
		window = 7 * 24 * time.Hour
	}

	now := hs.now()
	winEnd := now.Unix()
	winStart := now.Add(-window).Unix()
	maxTS := now.Add(5 * time.Minute).Unix()

	hs.mu.Lock()
	raw := hs.samples[deviceID]
	var pts []SparkPoint
	for _, s := range raw {
		if s.Timestamp < winStart || s.Timestamp > maxTS {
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

	return &SeriesSummary{
		Points:      sampled,
		Min:         round1(minVal),
		Max:         round1(maxVal),
		SpanLabel:   spanLabel,
		WindowStart: winStart,
		WindowEnd:   winEnd,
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

func hasNewMetric(prev, cur HistorySample) bool {
	return (prev.SoilMoisture == nil && cur.SoilMoisture != nil) ||
		(prev.Humidity == nil && cur.Humidity != nil) ||
		(prev.Temperature == nil && cur.Temperature != nil) ||
		(prev.Illuminance == nil && cur.Illuminance != nil) ||
		(prev.Conductivity == nil && cur.Conductivity != nil)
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

// PlantHourlyBucket aggregates sensor readings for a single trailing hour.
type PlantHourlyBucket struct {
	Hour           string   `json:"hour"`
	Label          string   `json:"label"`
	HasData        bool     `json:"has_data"`
	Samples        int      `json:"samples"`
	MoistureAvg    *float64 `json:"moisture_avg,omitempty"`
	TempAvg        *float64 `json:"temp_avg,omitempty"`
	IlluminanceAvg *float64 `json:"illuminance_avg,omitempty"`
}

// PlantDailyBucket aggregates sensor readings for a single calendar day.
type PlantDailyBucket struct {
	Date        string   `json:"date"`
	Label       string   `json:"label"`
	IsToday     bool     `json:"is_today"`
	HasData     bool     `json:"has_data"`
	Samples     int      `json:"samples"`
	MoistureAvg *float64 `json:"moisture_avg,omitempty"`
	MoistureMin *float64 `json:"moisture_min,omitempty"`
	MoistureMax *float64 `json:"moisture_max,omitempty"`
	TempAvg               *float64 `json:"temp_avg,omitempty"`
	TempMin               *float64 `json:"temp_min,omitempty"`
	TempMax               *float64 `json:"temp_max,omitempty"`
	IlluminanceDaytimeAvg *float64 `json:"illuminance_daytime_avg,omitempty"`
	IlluminanceMax        *float64 `json:"illuminance_max,omitempty"`
}

// HourlyBuckets returns the trailing hours of aggregated sensor readings in loc.
func (hs *HistoryStore) HourlyBuckets(deviceID string, hours int, loc *time.Location) []PlantHourlyBucket {
	if hours <= 0 {
		hours = 24
	}
	if loc == nil {
		loc = time.Local
	}

	now := hs.now()
	nowLocal := now.In(loc)
	currentHour := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), nowLocal.Hour(), 0, 0, 0, loc)
	startHour := currentHour.Add(-time.Duration(hours-1) * time.Hour)

	type agg struct {
		startUnix int64
		endUnix   int64
		samples   int
		mSum      float64
		mCnt      int
		tSum      float64
		tCnt      int
		lSum      float64
		lCnt      int
	}
	out := make([]PlantHourlyBucket, hours)
	aggs := make([]agg, hours)
	for i := 0; i < hours; i++ {
		bStart := startHour.Add(time.Duration(i) * time.Hour)
		bEnd := bStart.Add(time.Hour)
		out[i] = PlantHourlyBucket{
			Hour:  bStart.Format(time.RFC3339),
			Label: bStart.Format("15h"),
		}
		aggs[i].startUnix = bStart.Unix()
		aggs[i].endUnix = bEnd.Unix()
	}

	rangeStart := aggs[0].startUnix
	rangeEnd := aggs[hours-1].endUnix

	hs.mu.Lock()
	raw := hs.samples[deviceID]
	for _, s := range raw {
		if s.Timestamp < rangeStart || s.Timestamp >= rangeEnd {
			continue
		}
		for i := range aggs {
			if s.Timestamp >= aggs[i].startUnix && s.Timestamp < aggs[i].endUnix {
				aggs[i].samples++
				mVal := s.SoilMoisture
				if mVal == nil {
					mVal = s.Humidity
				}
				if mVal != nil && !math.IsNaN(*mVal) && !math.IsInf(*mVal, 0) {
					aggs[i].mSum += *mVal
					aggs[i].mCnt++
				}
				if s.Temperature != nil && !math.IsNaN(*s.Temperature) && !math.IsInf(*s.Temperature, 0) {
					aggs[i].tSum += *s.Temperature
					aggs[i].tCnt++
				}
				if s.Illuminance != nil && !math.IsNaN(*s.Illuminance) && !math.IsInf(*s.Illuminance, 0) {
					aggs[i].lSum += *s.Illuminance
					aggs[i].lCnt++
				}
				break
			}
		}
	}
	hs.mu.Unlock()

	for i := range aggs {
		if aggs[i].samples == 0 {
			continue
		}
		out[i].HasData = true
		out[i].Samples = aggs[i].samples
		if aggs[i].mCnt > 0 {
			v := round1(aggs[i].mSum / float64(aggs[i].mCnt))
			out[i].MoistureAvg = &v
		}
		if aggs[i].tCnt > 0 {
			v := round1(aggs[i].tSum / float64(aggs[i].tCnt))
			out[i].TempAvg = &v
		}
		if aggs[i].lCnt > 0 {
			v := round1(aggs[i].lSum / float64(aggs[i].lCnt))
			out[i].IlluminanceAvg = &v
		}
	}
	return out
}

// DailyBuckets returns the trailing days of aggregated sensor readings in loc.
func (hs *HistoryStore) DailyBuckets(deviceID string, days int, loc *time.Location) []PlantDailyBucket {
	if days <= 0 {
		days = 7
	}
	if loc == nil {
		loc = time.Local
	}

	now := hs.now()
	nowLocal := now.In(loc)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	startDay := todayStart.AddDate(0, 0, -(days - 1))

	type agg struct {
		startUnix int64
		endUnix   int64
		samples   int
		mSum      float64
		mMin      float64
		mMax      float64
		mCnt      int
		tSum      float64
		tMin      float64
		tMax      float64
		tCnt      int
		lDaySum   float64
		lDayCnt   int
		lMax      float64
		lHas      bool
	}
	out := make([]PlantDailyBucket, days)
	aggs := make([]agg, days)
	for i := 0; i < days; i++ {
		dStart := startDay.AddDate(0, 0, i)
		dEnd := dStart.AddDate(0, 0, 1)
		isToday := i == days-1
		label := dStart.Format("Mon")
		if isToday {
			label = "Today"
		}
		out[i] = PlantDailyBucket{
			Date:    dStart.Format("2006-01-02"),
			Label:   label,
			IsToday: isToday,
		}
		aggs[i].startUnix = dStart.Unix()
		aggs[i].endUnix = dEnd.Unix()
	}

	rangeStart := aggs[0].startUnix
	rangeEnd := aggs[days-1].endUnix

	hs.mu.Lock()
	raw := hs.samples[deviceID]
	for _, s := range raw {
		if s.Timestamp < rangeStart || s.Timestamp >= rangeEnd {
			continue
		}
		for i := range aggs {
			if s.Timestamp >= aggs[i].startUnix && s.Timestamp < aggs[i].endUnix {
				aggs[i].samples++
				mVal := s.SoilMoisture
				if mVal == nil {
					mVal = s.Humidity
				}
				if mVal != nil && !math.IsNaN(*mVal) && !math.IsInf(*mVal, 0) {
					v := *mVal
					aggs[i].mSum += v
					if aggs[i].mCnt == 0 || v < aggs[i].mMin {
						aggs[i].mMin = v
					}
					if aggs[i].mCnt == 0 || v > aggs[i].mMax {
						aggs[i].mMax = v
					}
					aggs[i].mCnt++
				}
				if s.Temperature != nil && !math.IsNaN(*s.Temperature) && !math.IsInf(*s.Temperature, 0) {
					v := *s.Temperature
					aggs[i].tSum += v
					if aggs[i].tCnt == 0 || v < aggs[i].tMin {
						aggs[i].tMin = v
					}
					if aggs[i].tCnt == 0 || v > aggs[i].tMax {
						aggs[i].tMax = v
					}
					aggs[i].tCnt++
				}
				if s.Illuminance != nil && !math.IsNaN(*s.Illuminance) && !math.IsInf(*s.Illuminance, 0) {
					v := *s.Illuminance
					if v >= daytimeLuxThreshold {
						aggs[i].lDaySum += v
						aggs[i].lDayCnt++
					}
					if !aggs[i].lHas || v > aggs[i].lMax {
						aggs[i].lMax = v
						aggs[i].lHas = true
					}
				}
				break
			}
		}
	}
	hs.mu.Unlock()

	for i := range aggs {
		if aggs[i].samples == 0 {
			continue
		}
		out[i].HasData = true
		out[i].Samples = aggs[i].samples
		if aggs[i].mCnt > 0 {
			avg := round1(aggs[i].mSum / float64(aggs[i].mCnt))
			minV := round1(aggs[i].mMin)
			maxV := round1(aggs[i].mMax)
			out[i].MoistureAvg = &avg
			out[i].MoistureMin = &minV
			out[i].MoistureMax = &maxV
		}
		if aggs[i].tCnt > 0 {
			avg := round1(aggs[i].tSum / float64(aggs[i].tCnt))
			minV := round1(aggs[i].tMin)
			maxV := round1(aggs[i].tMax)
			out[i].TempAvg = &avg
			out[i].TempMin = &minV
			out[i].TempMax = &maxV
		}
		if aggs[i].lDayCnt > 0 {
			avgL := round1(aggs[i].lDaySum / float64(aggs[i].lDayCnt))
			out[i].IlluminanceDaytimeAvg = &avgL
		}
		if aggs[i].lHas {
			maxL := round1(aggs[i].lMax)
			out[i].IlluminanceMax = &maxL
		}
	}
	return out
}

// PeakIlluminanceToday returns the highest recorded illuminance since local midnight in loc.
func (hs *HistoryStore) PeakIlluminanceToday(deviceID string, loc *time.Location) *float64 {
	if loc == nil {
		loc = time.Local
	}
	nowLocal := hs.now().In(loc)
	dayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	dayEnd := dayStart.AddDate(0, 0, 1)
	startUnix := dayStart.Unix()
	endUnix := dayEnd.Unix()

	hs.mu.Lock()
	raw := hs.samples[deviceID]
	var maxVal float64
	found := false
	for _, s := range raw {
		if s.Timestamp < startUnix || s.Timestamp >= endUnix || s.Illuminance == nil {
			continue
		}
		v := *s.Illuminance
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		if !found || v > maxVal {
			maxVal = v
			found = true
		}
	}
	hs.mu.Unlock()

	if !found {
		return nil
	}
	v := round1(maxVal)
	return &v
}

// DaytimeAvgIlluminanceToday returns the mean illuminance of today's daytime samples (>= 20 lx) in loc.
func (hs *HistoryStore) DaytimeAvgIlluminanceToday(deviceID string, loc *time.Location) *float64 {
	if loc == nil {
		loc = time.Local
	}
	nowLocal := hs.now().In(loc)
	dayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	dayEnd := dayStart.AddDate(0, 0, 1)
	startUnix := dayStart.Unix()
	endUnix := dayEnd.Unix()

	hs.mu.Lock()
	raw := hs.samples[deviceID]
	var sum float64
	count := 0
	for _, s := range raw {
		if s.Timestamp < startUnix || s.Timestamp >= endUnix || s.Illuminance == nil {
			continue
		}
		v := *s.Illuminance
		if math.IsNaN(v) || math.IsInf(v, 0) || v < daytimeLuxThreshold {
			continue
		}
		sum += v
		count++
	}
	hs.mu.Unlock()

	if count == 0 {
		return nil
	}
	v := round1(sum / float64(count))
	return &v
}

// DaytimeLightSeries returns a daily trend series of daytime average illuminance (>= 20 lx)
// over the trailing days in loc, falling back to raw illuminance samples when no daytime readings exist.
func (hs *HistoryStore) DaytimeLightSeries(deviceID string, days int, spanLabel string, loc *time.Location) *SeriesSummary {
	if days <= 0 {
		days = 7
	}
	if loc == nil {
		loc = time.Local
	}

	now := hs.now()
	winEnd := now.Unix()
	winStart := now.Add(-time.Duration(days) * 24 * time.Hour).Unix()
	buckets := hs.DailyBuckets(deviceID, days, loc)

	nowLocal := now.In(loc)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	startDay := todayStart.AddDate(0, 0, -(days - 1))

	var pts []SparkPoint
	for i, b := range buckets {
		if b.IlluminanceDaytimeAvg == nil {
			continue
		}
		ts := startDay.AddDate(0, 0, i).Add(12 * time.Hour).Unix()
		if ts < winStart {
			ts = winStart
		}
		if ts > winEnd {
			ts = winEnd
		}
		pts = append(pts, SparkPoint{
			Timestamp: ts,
			Value:     round1(*b.IlluminanceDaytimeAvg),
		})
	}

	if len(pts) == 0 {
		maxPts := trendPoints7d
		if days >= 30 {
			maxPts = trendPoints30d
		}
		return hs.SeriesWindow(deviceID, time.Duration(days)*24*time.Hour, spanLabel, func(s HistorySample) *float64 { return s.Illuminance }, maxPts)
	}

	minVal := pts[0].Value
	maxVal := pts[0].Value
	for _, p := range pts[1:] {
		if p.Value < minVal {
			minVal = p.Value
		}
		if p.Value > maxVal {
			maxVal = p.Value
		}
	}

	return &SeriesSummary{
		Points:      pts,
		Min:         round1(minVal),
		Max:         round1(maxVal),
		SpanLabel:   spanLabel,
		WindowStart: winStart,
		WindowEnd:   winEnd,
	}
}
