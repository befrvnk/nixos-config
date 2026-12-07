package observer

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	proc "github.com/befrvnk/nixos-config/pkgs/falcon-observer/internal/process"
)

type falconInterval struct {
	start, end time.Time
	components map[string]falconCounters
}

type falconCounters struct {
	resourceDelta
	pids       []int
	started    int
	exited     int
	cpuMissing bool
	ioMissing  bool
}

// A nil snapshot means the scan failed. An empty snapshot means it succeeded
// but none of the tracked processes were visible.
type falconSnapshot map[string]map[proc.Identity]proc.Process

func snapshotFalcon(processes []proc.Process) falconSnapshot {
	snapshot := make(falconSnapshot)
	for _, process := range processes {
		component := process.FalconComponent()
		if component == "" {
			continue
		}
		if snapshot[component] == nil {
			snapshot[component] = make(map[proc.Identity]proc.Process)
		}
		snapshot[component][process.Identity] = process
	}
	return snapshot
}

func measureFalcon(start, end time.Time, previous, current falconSnapshot) falconInterval {
	interval := falconInterval{start: start, end: end, components: make(map[string]falconCounters)}
	for _, name := range proc.FalconComponents() {
		var counters falconCounters
		unavailable := previous == nil || current == nil
		agentNotVisible := name == proc.FalconAgent && len(previous[name]) == 0 && len(current[name]) == 0
		counters.cpuMissing = unavailable || agentNotVisible
		counters.ioMissing = unavailable || agentNotVisible
		for identity, next := range current[name] {
			counters.pids = append(counters.pids, identity.PID)
			last, exists := previous[name][identity]
			if !exists && !unavailable {
				counters.started++
			}
			if !exists || !last.ResourceUsageAvailable || !next.ResourceUsageAvailable {
				counters.cpuMissing = true
				counters.ioMissing = true
				continue
			}
			if next.UserNanos < last.UserNanos || next.SystemNanos < last.SystemNanos {
				counters.cpuMissing = true
			} else {
				counters.CPUSeconds += float64(next.TotalCPUNanos()-last.TotalCPUNanos()) / 1e9
			}
			if next.ReadBytes < last.ReadBytes || next.WrittenBytes < last.WrittenBytes {
				counters.ioMissing = true
			} else {
				counters.ReadBytes += next.ReadBytes - last.ReadBytes
				counters.WrittenBytes += next.WrittenBytes - last.WrittenBytes
			}
		}
		for identity := range previous[name] {
			if _, exists := current[name][identity]; !exists && !unavailable {
				counters.exited++
				counters.cpuMissing = true
				counters.ioMissing = true
			}
		}
		interval.components[name] = counters
	}
	return interval
}

type falconComponentSummary struct {
	resourceDelta
	PIDs                  []int   `json:"pids"`
	CPUObservedSeconds    float64 `json:"cpu_observed_seconds"`
	IOObservedSeconds     float64 `json:"io_observed_seconds"`
	MeanCPUPercent        float64 `json:"mean_cpu_percent"`
	PeakCPUPercent        float64 `json:"peak_cpu_percent"`
	SecondsAboveOneCore   float64 `json:"seconds_above_one_core"`
	ProcessAppearances    int     `json:"process_appearances"`
	ProcessDisappearances int     `json:"process_disappearances"`
}

type falconComponents map[string]*falconComponentSummary

func (components falconComponents) add(interval falconInterval) {
	seconds := interval.end.Sub(interval.start).Seconds()
	for name, counters := range interval.components {
		value := components[name]
		if value == nil {
			value = &falconComponentSummary{PIDs: []int{}}
			components[name] = value
		}
		// Compare whole components over intervals with complete counters only.
		if !counters.cpuMissing {
			cpu := counters.CPUSeconds / seconds * 100
			value.CPUObservedSeconds += seconds
			value.CPUSeconds += counters.CPUSeconds
			value.MeanCPUPercent = value.CPUSeconds / value.CPUObservedSeconds * 100
			value.PeakCPUPercent = max(value.PeakCPUPercent, cpu)
			if cpu > 100 {
				value.SecondsAboveOneCore += seconds
			}
		}
		if !counters.ioMissing {
			value.IOObservedSeconds += seconds
			value.ReadBytes += counters.ReadBytes
			value.WrittenBytes += counters.WrittenBytes
		}
		for _, pid := range counters.pids {
			if !slices.Contains(value.PIDs, pid) {
				value.PIDs = append(value.PIDs, pid)
				slices.Sort(value.PIDs)
			}
		}
		value.ProcessAppearances += counters.started
		value.ProcessDisappearances += counters.exited
	}
}

type falconWindow struct {
	StartedAt        time.Time        `json:"started_at"`
	EndedAt          time.Time        `json:"ended_at"`
	DurationSeconds  float64          `json:"duration_seconds"`
	GapBeforeSeconds float64          `json:"gap_before_seconds,omitempty"`
	Components       falconComponents `json:"components"`
}

type falconTimeline struct {
	window     falconWindow
	previous   falconSnapshot
	previousAt time.Time
	maximumGap time.Duration
	outputDir  string
}

func (timeline *falconTimeline) observe(at time.Time, current falconSnapshot) (falconInterval, error) {
	var interval falconInterval
	var err error
	if !timeline.previousAt.IsZero() {
		elapsed := at.Sub(timeline.previousAt)
		switch {
		case elapsed > timeline.maximumGap:
			err = timeline.flush()
			timeline.window.GapBeforeSeconds += elapsed.Seconds()
		case elapsed > 0:
			interval = measureFalcon(timeline.previousAt, at, timeline.previous, current)
			window := &timeline.window
			if window.Components == nil {
				window.StartedAt = interval.start.UTC()
				window.Components = make(falconComponents)
			}
			window.EndedAt = interval.end.UTC()
			window.DurationSeconds += elapsed.Seconds()
			window.Components.add(interval)
			if window.DurationSeconds >= time.Minute.Seconds() {
				err = timeline.flush()
			}
		}
	}
	timeline.previousAt, timeline.previous = at, current
	return interval, err
}

func (timeline *falconTimeline) flush() error {
	window := timeline.window
	if window.Components == nil {
		return nil
	}
	timeline.window = falconWindow{}
	data, err := json.Marshal(window)
	if err != nil {
		return err
	}
	path := filepath.Join(timeline.outputDir, "minute-"+window.StartedAt.Format("20060102T15")+".jsonl")
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	// Start with a delimiter so a partial write from a crash cannot corrupt
	// the next record written to this hour's file.
	_, err = file.Write(append(append([]byte{'\n'}, data...), '\n'))
	return errors.Join(err, file.Close())
}
