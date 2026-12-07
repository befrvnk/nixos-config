package observer

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	proc "github.com/befrvnk/nixos-config/pkgs/falcon-observer/internal/process"
)

func TestFalconTimelineRecordsAdjacentWindowsAndHandlesPIDReuse(t *testing.T) {
	root := t.TempDir()
	timeline := falconTimeline{outputDir: root, maximumGap: 5 * time.Second}
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	const helperName = "FXPredictService"
	for second := 0; second <= 120; second++ {
		helperGeneration, helperAge := uint64(1), second
		if second >= 70 {
			helperGeneration, helperAge = 2, second-70
		}
		snapshot := snapshotFalcon([]proc.Process{
			{Identity: proc.Identity{PID: 20, StartTime: 1}, Name: proc.FalconAgent,
				UserNanos: uint64(second) * 1_500_000_000, ReadBytes: uint64(second) * 1024, ResourceUsageAvailable: true},
			{Identity: proc.Identity{PID: 21, StartTime: helperGeneration}, Name: helperName,
				Path: "/Applications/Falcon.app/Contents/MacOS/FXPredictService", ReadBytes: uint64(helperAge) * 64, ResourceUsageAvailable: second != 80},
			{Identity: proc.Identity{PID: 22, StartTime: 1}, Name: "FileAnalysisService",
				Path: "/Applications/Other.app/Contents/MacOS/FileAnalysisService", ResourceUsageAvailable: true},
		})
		if _, err := timeline.observe(start.Add(time.Duration(second)*time.Second), snapshot); err != nil {
			t.Fatal(err)
		}
	}

	file, err := os.Open(filepath.Join(root, "minute-20261207T10.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var windows []falconWindow
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		if len(lines.Bytes()) == 0 {
			continue
		}
		var window falconWindow
		if err := json.Unmarshal(lines.Bytes(), &window); err != nil {
			t.Fatal(err)
		}
		windows = append(windows, window)
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	if len(windows) != 2 || !windows[0].EndedAt.Equal(windows[1].StartedAt) {
		t.Fatalf("expected two adjacent windows, got %+v", windows)
	}
	for _, window := range windows {
		agent := window.Components[proc.FalconAgent]
		if agent.MeanCPUPercent != 150 || agent.PeakCPUPercent != 150 || agent.SecondsAboveOneCore != 60 || agent.ReadBytes != 60*1024 {
			t.Fatalf("agent summary = %+v", agent)
		}
		if len(window.Components["FileAnalysisService"].PIDs) != 0 {
			t.Fatal("unrelated same-name process was counted")
		}
	}
	helper := windows[1].Components[helperName]
	if helper.ProcessAppearances != 1 || helper.ProcessDisappearances != 1 || helper.IOObservedSeconds != 57 || helper.CPUObservedSeconds != 57 || helper.ReadBytes != 57*64 {
		t.Fatalf("helper summary = %+v", helper)
	}
}

func TestFalconTimelineDoesNotAttributeCountersAcrossSamplingGap(t *testing.T) {
	start := time.Now()
	timeline := falconTimeline{outputDir: t.TempDir(), maximumGap: 5 * time.Second}
	observe := func(offset time.Duration, read uint64) falconInterval {
		t.Helper()
		snapshot := snapshotFalcon([]proc.Process{{
			Identity: proc.Identity{PID: 20, StartTime: 1}, Name: proc.FalconAgent,
			ReadBytes: read, ResourceUsageAvailable: true,
		}})
		interval, err := timeline.observe(start.Add(offset), snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return interval
	}
	observe(0, 0)
	observe(time.Second, 10)
	if interval := observe(time.Hour, 1000); interval.components != nil {
		t.Fatal("long gap was measured as an interval")
	}
	observe(time.Hour+time.Second, 1010)
	if timeline.window.GapBeforeSeconds != 3599 || timeline.window.Components[proc.FalconAgent].ReadBytes != 10 {
		t.Fatalf("unexpected window after sampling gap: %+v", timeline.window)
	}
}
