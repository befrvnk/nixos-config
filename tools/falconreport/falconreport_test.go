package falconreport

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormattingAndStats(t *testing.T) {
	if got := f1(-0.001); got != "0" {
		t.Fatalf("f1(-0.001) = %q, want 0", got)
	}
	if got := f2(12.345); got != "12.35" {
		t.Fatalf("f2(12.345) = %q, want 12.35", got)
	}
	if got := f2(12.0); got != "12" {
		t.Fatalf("f2(12.0) = %q, want 12", got)
	}
	if got, ok := median([]float64{3, 1, 2}); !ok || got != 2 {
		t.Fatalf("odd median = (%v, %v)", got, ok)
	}
	if got, ok := median([]float64{4, 1, 3, 2}); !ok || got != 2.5 {
		t.Fatalf("even median = (%v, %v)", got, ok)
	}
	if got, ok := weightedMean([][2]float64{{10, 1}, {20, 3}}); !ok || got != 17.5 {
		t.Fatalf("weightedMean = (%v, %v), want 17.5", got, ok)
	}
	if _, ok := weightedMean(nil); ok {
		t.Fatal("expected false for empty weightedMean")
	}
}

func TestContinuousReport(t *testing.T) {
	dir := t.TempDir()
	lines := strings.Join([]string{
		"not json",
		`{"started_at":"2026-12-29T08:00:00Z","ended_at":"2026-12-29T08:01:00Z","duration_seconds":60,"components":{"falcond":{"pids":[10],"mean_cpu_percent":12,"peak_cpu_percent":20,"seconds_above_one_core":0,"cpu_seconds":7.2,"cpu_observed_seconds":60,"io_observed_seconds":60,"read_bytes":1048576,"written_bytes":2097152,"process_appearances":0,"process_disappearances":0}}}`,
		`{"started_at":"2026-12-29T08:01:00Z","ended_at":"2026-12-29T08:02:00Z","duration_seconds":60,"components":{"falcond":{"pids":[],"mean_cpu_percent":0,"peak_cpu_percent":0,"seconds_above_one_core":0,"cpu_seconds":0,"cpu_observed_seconds":0,"io_observed_seconds":0,"read_bytes":0,"written_bytes":0,"process_appearances":0,"process_disappearances":0}}}`,
		`{"started_at":"2026-12-29T08:02:00Z","ended_at":"2026-12-29T08:03:00Z","duration_seconds":60,"components":{"falcond":{"pids":[10,11],"mean_cpu_percent":50,"peak_cpu_percent":120,"seconds_above_one_core":5,"cpu_seconds":30,"cpu_observed_seconds":60,"io_observed_seconds":60,"read_bytes":2097152,"written_bytes":1048576,"process_appearances":1,"process_disappearances":0}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "minute-20261229.jsonl"), []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}

	report, err := RenderContinuous(dir, 2)
	if err != nil {
		t.Fatalf("RenderContinuous error = %v", err)
	}
	if !strings.Contains(report, "2 recorded windows, 2026-12-29T08:01:00Z to 2026-12-29T08:03:00Z; 120 s") {
		t.Fatalf("unexpected header:\n%s", report)
	}
	// Window with 0 coverage renders '-' rather than '0'.
	if !strings.Contains(report, "| - | - / - | - | - / - | 0 / 0 |") {
		t.Fatalf("expected '-' for zero coverage window:\n%s", report)
	}
	if !strings.Contains(report, "| 10, 11 | 50 / 120 | 5 | 2 / 1 | 60 / 60 | 1 / 0 |") {
		t.Fatalf("expected third window metrics:\n%s", report)
	}
}

func TestSessionReport(t *testing.T) {
	dir := t.TempDir()
	s1Dir := filepath.Join(dir, "01-session")
	s2Dir := filepath.Join(dir, "02-corrupt")
	s3Dir := filepath.Join(dir, "03-session")
	for _, d := range []string{s1Dir, s2Dir, s3Dir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	s1 := `{
		"started_at": "2026-12-28T10:00:00+01:00",
		"project": "alpha",
		"build_system": "gradle",
		"baseline": {"duration_seconds": 60, "falcon_cpu_percent": {"mean": 10, "samples": 10}, "falcon_delta": {"cpu_seconds": 6, "read_bytes": 1048576, "written_bytes": 0}},
		"build": {
			"duration_seconds": 120,
			"build_cpu_percent": {"mean": 400, "p95": 600},
			"system_cpu_percent": {"mean": 50, "p95": 80},
			"falcon_cpu_percent": {"mean": 50, "p95": 80, "maximum": 120, "samples": 20},
			"falcon_delta": {"cpu_seconds": 60, "read_bytes": 10485760, "written_bytes": 2097152},
			"falcon_components": {
				"falcond": {"cpu_seconds": 60, "cpu_observed_seconds": 120, "io_observed_seconds": 120, "read_bytes": 10485760, "written_bytes": 2097152}
			}
		},
		"falcon_cpu_multiplier": 5.0,
		"falcon_stats_delta": {"queue_processed": 100, "queue_maximum_depth_increase": 4, "cache_read_hits": 80, "cache_read_misses": 20},
		"powermetrics": {"falcon": {"samples": 10, "mean_cpu_percent": 45, "p95_cpu_percent": 70, "maximum_cpu_percent": 90, "mean_read_bytes_per_second": 1048576, "mean_energy_impact": 12.5}},
		"collectors": {"deep_trace": true, "falcon_sampled": false, "powermetrics_truncated": false, "fs_usage_truncated": false},
		"collector_errors_seen": true
	}`
	s3 := `{
		"started_at": "2026-12-29T11:00:00+01:00",
		"project": "beta",
		"build_system": "nix",
		"baseline": {"duration_seconds": 60, "falcon_cpu_percent": {"mean": 20, "samples": 10}, "falcon_delta": {"cpu_seconds": 12}},
		"build": {"duration_seconds": 60, "falcon_cpu_percent": {"mean": 40, "samples": 10}, "falcon_delta": {"cpu_seconds": 24}},
		"falcon_cpu_multiplier": 2.0
	}`
	_ = os.WriteFile(filepath.Join(s1Dir, "summary.json"), []byte(s1), 0o644)
	_ = os.WriteFile(filepath.Join(s2Dir, "summary.json"), []byte("{bad"), 0o644)
	_ = os.WriteFile(filepath.Join(s3Dir, "summary.json"), []byte(s3), 0o644)

	var errBuf bytes.Buffer
	report, err := RenderSessions(dir, 10, &errBuf)
	if err != nil {
		t.Fatalf("RenderSessions error = %v", err)
	}
	if !strings.Contains(errBuf.String(), "warning: skipping unreadable summary") {
		t.Fatalf("expected corrupt summary warning, got %q", errBuf.String())
	}
	for _, want := range []string{
		"- Sessions: 2 across 2 project(s): alpha, beta",
		"- Machine cores: 10",
		"## Falcon components during builds",
		"| falcond | 50 | 2 |",
		"80 hits / 20 misses (80% hit rate)",
		"| Collector errors | 1 |",
		"| Deep traces | 1 |",
		"| 2026-12-28 10:00 | alpha | gradle | 2 | 1 | 10 -> 50 | 5x | 66 | 1 -> 10 | 70 | errors deep |",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report missing %q:\n%s", want, report)
		}
	}
}

func TestOutputAtomicWriteAndFlagValidation(t *testing.T) {
	dir := t.TempDir()
	sDir := filepath.Join(dir, "01")
	_ = os.MkdirAll(sDir, 0o755)
	_ = os.WriteFile(filepath.Join(sDir, "summary.json"), []byte(`{"started_at":"2026-12-29T10:00:00Z","project":"p"}`), 0o644)

	var outBuf bytes.Buffer
	oldOut := stdout
	oldErr := stderr
	stdout = &outBuf
	stderr = &bytes.Buffer{}
	t.Cleanup(func() {
		stdout = oldOut
		stderr = oldErr
	})

	outFile := filepath.Join(dir, "report.md")
	if err := Run([]string{"--source", dir, "--output", outFile}); err != nil {
		t.Fatalf("Run(--output) error = %v", err)
	}
	info, err := os.Stat(outFile)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("output mode = %o, want 0644", info.Mode().Perm())
	}

	if err := Run([]string{"--source", dir, "--minutes", "0"}); err == nil {
		t.Fatal("expected error for --minutes 0")
	}
	if err := Run([]string{"--source", dir, "--output", filepath.Join(dir, "missing", "out.md")}); err == nil {
		t.Fatal("expected error for missing output dir")
	}
}
