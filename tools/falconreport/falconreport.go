// Package falconreport aggregates falcon-observer session summaries and
// continuous minute JSONL windows into Markdown reports.
package falconreport

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const (
	defaultSourceDir = "/var/log/falcon-observer"
	defaultMinutes   = 60
	maxMinutes       = 999999
	bytesPerMiB      = 1048576.0
	bytesPerGiB      = 1073741824.0
)

// Package-level seams overridden in unit tests.
var (
	coresFunc           = runtime.NumCPU
	stdout    io.Writer = os.Stdout
	stderr    io.Writer = os.Stderr
)

const usageText = `usage: falcon-report [--source DIR] [--output FILE] [--continuous [--minutes N]]

  --source DIR   falcon-observer output directory (default /var/log/falcon-observer)
  --output FILE  write the report to FILE with mode 0644 instead of stdout
  --continuous   show Falcon activity during and outside builds
  --minutes N    show the latest N recorded minute summaries (default 60)
`

func roundFormat(v float64, scale float64) string {
	r := math.Round(v*scale) / scale
	if r == 0 {
		r = 0 // normalize -0 to 0
	}
	return strconv.FormatFloat(r, 'f', -1, 64)
}

func f1(v float64) string  { return roundFormat(v, 10) }
func f2(v float64) string  { return roundFormat(v, 100) }
func gib(b float64) string { return f2(b / bytesPerGiB) }
func mib(b float64) string { return f2(b / bytesPerMiB) }
func mibPtr(b *float64) string {
	if b == nil {
		return "-"
	}
	return mib(*b)
}
func numPtr(v *float64) string {
	if v == nil {
		return "-"
	}
	return f2(*v)
}
func textOrDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func shortTimestamp(ts string) string {
	if len(ts) >= 16 {
		return strings.ReplaceAll(ts[:16], "T", " ")
	}
	return textOrDash(ts)
}

func mean(values []float64) (float64, bool) {
	if len(values) == 0 {
		return 0, false
	}
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	return sum / float64(len(values)), true
}

func median(values []float64) (float64, bool) {
	if len(values) == 0 {
		return 0, false
	}
	s := slices.Clone(values)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2], true
	}
	return (s[n/2-1] + s[n/2]) / 2, true
}

func weightedMean(pairs [][2]float64) (float64, bool) {
	totalW := 0.0
	totalVW := 0.0
	for _, p := range pairs {
		totalVW += p[0] * p[1]
		totalW += p[1]
	}
	if totalW == 0 {
		return 0, false
	}
	return totalVW / totalW, true
}

type continuousComponent struct {
	PIDs                  []int   `json:"pids"`
	MeanCPUPercent        float64 `json:"mean_cpu_percent"`
	PeakCPUPercent        float64 `json:"peak_cpu_percent"`
	SecondsAboveOneCore   float64 `json:"seconds_above_one_core"`
	CPUSeconds            float64 `json:"cpu_seconds"`
	CPUObservedSeconds    float64 `json:"cpu_observed_seconds"`
	IOObservedSeconds     float64 `json:"io_observed_seconds"`
	ReadBytes             float64 `json:"read_bytes"`
	WrittenBytes          float64 `json:"written_bytes"`
	ProcessAppearances    int     `json:"process_appearances"`
	ProcessDisappearances int     `json:"process_disappearances"`
}

type continuousWindow struct {
	StartedAt        string                         `json:"started_at"`
	EndedAt          string                         `json:"ended_at"`
	DurationSeconds  float64                        `json:"duration_seconds"`
	GapBeforeSeconds float64                        `json:"gap_before_seconds"`
	Components       map[string]continuousComponent `json:"components"`
}

// RenderContinuous renders the continuous Markdown report from minute-*.jsonl files.
func RenderContinuous(sourceDir string, minutes int) (string, error) {
	entries, err := os.ReadDir(sourceDir)
	if err != nil {
		return "", err
	}
	var files []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() {
			continue
		}
		if strings.HasPrefix(name, "minute-") && strings.HasSuffix(name, ".jsonl") {
			files = append(files, filepath.Join(sourceDir, name))
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return "", fmt.Errorf("No continuous Falcon summaries in %s", sourceDir)
	}

	var windows []continuousWindow
	for _, file := range files {
		f, err := os.Open(file)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			var w continuousWindow
			if err := json.Unmarshal(scanner.Bytes(), &w); err != nil {
				continue
			}
			if w.Components == nil {
				continue
			}
			windows = append(windows, w)
		}
		_ = f.Close()
	}
	if len(windows) == 0 {
		return "", errors.New("No readable continuous Falcon summaries")
	}

	sort.SliceStable(windows, func(i, j int) bool {
		return windows[i].StartedAt < windows[j].StartedAt
	})
	if len(windows) > minutes {
		windows = windows[len(windows)-minutes:]
	}

	totalSeconds := 0.0
	type aggComp struct {
		cpuObs  float64
		ioObs   float64
		cpuSec  float64
		peak    float64
		hasPeak bool
		above   float64
		read    float64
		written float64
	}
	agg := make(map[string]*aggComp)
	for _, w := range windows {
		totalSeconds += w.DurationSeconds
		for name, c := range w.Components {
			a, ok := agg[name]
			if !ok {
				a = &aggComp{}
				agg[name] = a
			}
			a.cpuObs += c.CPUObservedSeconds
			a.ioObs += c.IOObservedSeconds
			a.cpuSec += c.CPUSeconds
			if !a.hasPeak || c.PeakCPUPercent > a.peak {
				a.peak = c.PeakCPUPercent
				a.hasPeak = true
			}
			a.above += c.SecondsAboveOneCore
			a.read += c.ReadBytes
			a.written += c.WrittenBytes
		}
	}

	compNames := make([]string, 0, len(agg))
	for name := range agg {
		compNames = append(compNames, name)
	}
	sort.Strings(compNames)

	var b strings.Builder
	b.WriteString("# Continuous Falcon activity (UTC)\n\n")
	fmt.Fprintf(&b, "%d recorded windows, %s to %s; %s s across the recorded windows.\n\n",
		len(windows), windows[0].StartedAt, windows[len(windows)-1].EndedAt, f2(totalSeconds))
	b.WriteString("| Component | Avg CPU % | Peak CPU % | Seconds above 100% | Read MiB | Written MiB | CPU / disk coverage % |\n")
	b.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, name := range compNames {
		a := agg[name]
		avgCPU, peakCPU, above := "-", "-", "-"
		if a.cpuObs > 0 {
			avgCPU = f2(a.cpuSec / a.cpuObs * 100)
			peakCPU = f2(a.peak)
			above = f2(a.above)
		}
		readMiB, writtenMiB := "-", "-"
		if a.ioObs > 0 {
			readMiB = mib(a.read)
			writtenMiB = mib(a.written)
		}
		cpuCov, ioCov := "0", "0"
		if totalSeconds > 0 {
			cpuCov = f2(a.cpuObs / totalSeconds * 100)
			ioCov = f2(a.ioObs / totalSeconds * 100)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s / %s |\n",
			name, avgCPU, peakCPU, above, readMiB, writtenMiB, cpuCov, ioCov)
	}

	b.WriteString("\n100% CPU is one core. Coverage applies to recorded windows; time when the daemon was not recording is excluded. Disk totals are observed physical I/O.\n\n")
	b.WriteString("| Window start (UTC) | Duration s | Prior sampling gap s | Component | Observed PIDs | Avg / peak CPU % | Seconds above 100% | Read / written MiB | CPU / disk coverage s | Appear / disappear |\n")
	b.WriteString("| --- | ---: | ---: | --- | --- | ---: | ---: | ---: | ---: | ---: |\n")
	for _, w := range windows {
		wNames := make([]string, 0, len(w.Components))
		for name := range w.Components {
			wNames = append(wNames, name)
		}
		sort.Strings(wNames)
		for _, name := range wNames {
			c := w.Components[name]
			pidsStr := "-"
			if len(c.PIDs) > 0 {
				parts := make([]string, len(c.PIDs))
				for i, pid := range c.PIDs {
					parts[i] = strconv.Itoa(pid)
				}
				pidsStr = strings.Join(parts, ", ")
			}
			avgCPU, peakCPU, above := "-", "-", "-"
			if c.CPUObservedSeconds > 0 {
				avgCPU = f2(c.MeanCPUPercent)
				peakCPU = f2(c.PeakCPUPercent)
				above = f2(c.SecondsAboveOneCore)
			}
			readMiB, writtenMiB := "-", "-"
			if c.IOObservedSeconds > 0 {
				readMiB = mib(c.ReadBytes)
				writtenMiB = mib(c.WrittenBytes)
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s / %s | %s | %s / %s | %s / %s | %d / %d |\n",
				w.StartedAt, f2(w.DurationSeconds), f2(w.GapBeforeSeconds), name, pidsStr,
				avgCPU, peakCPU, above, readMiB, writtenMiB,
				f2(c.CPUObservedSeconds), f2(c.IOObservedSeconds),
				c.ProcessAppearances, c.ProcessDisappearances)
		}
	}
	return b.String(), nil
}

type rawMetric struct {
	Mean    *float64 `json:"mean"`
	P95     *float64 `json:"p95"`
	Maximum *float64 `json:"maximum"`
	Samples *float64 `json:"samples"`
}

type rawDelta struct {
	CPUSeconds   *float64 `json:"cpu_seconds"`
	ReadBytes    *float64 `json:"read_bytes"`
	WrittenBytes *float64 `json:"written_bytes"`
}

type rawSessionComponent struct {
	CPUSeconds         float64 `json:"cpu_seconds"`
	CPUObservedSeconds float64 `json:"cpu_observed_seconds"`
	IOObservedSeconds  float64 `json:"io_observed_seconds"`
	ReadBytes          float64 `json:"read_bytes"`
	WrittenBytes       float64 `json:"written_bytes"`
}

type rawPhase struct {
	DurationSeconds        float64                        `json:"duration_seconds"`
	BuildCPUPercent        rawMetric                      `json:"build_cpu_percent"`
	SystemCPUPercent       rawMetric                      `json:"system_cpu_percent"`
	FalconCPUPercent       rawMetric                      `json:"falcon_cpu_percent"`
	FalconDelta            rawDelta                       `json:"falcon_delta"`
	MaximumCompressedBytes *float64                       `json:"maximum_compressed_bytes"`
	MaximumSwapBytes       *float64                       `json:"maximum_swap_bytes"`
	FalconComponents       map[string]rawSessionComponent `json:"falcon_components"`
}

type rawSummary struct {
	StartedAt           string   `json:"started_at"`
	Project             string   `json:"project"`
	BuildSystem         string   `json:"build_system"`
	Baseline            rawPhase `json:"baseline"`
	Build               rawPhase `json:"build"`
	FalconCPUMultiplier *float64 `json:"falcon_cpu_multiplier"`
	FalconStatsDelta    struct {
		QueueProcessed            float64 `json:"queue_processed"`
		QueueMaximumDepthIncrease float64 `json:"queue_maximum_depth_increase"`
		CacheReadHits             float64 `json:"cache_read_hits"`
		CacheReadMisses           float64 `json:"cache_read_misses"`
		EndpointSecurityAuthExec  float64 `json:"endpoint_security_auth_exec"`
		StaticAnalysisRequests    float64 `json:"static_analysis_requests"`
		StaticAnalysisTooLarge    float64 `json:"static_analysis_too_large"`
		EventsSentRolling1hNet    float64 `json:"events_sent_rolling_1h_net"`
	} `json:"falcon_stats_delta"`
	Powermetrics struct {
		Falcon struct {
			Samples             float64  `json:"samples"`
			MeanCPUPercent      *float64 `json:"mean_cpu_percent"`
			P95CPUPercent       *float64 `json:"p95_cpu_percent"`
			MaximumCPUPercent   *float64 `json:"maximum_cpu_percent"`
			MeanReadBytesPerSec *float64 `json:"mean_read_bytes_per_second"`
			MeanEnergyImpact    *float64 `json:"mean_energy_impact"`
		} `json:"falcon"`
	} `json:"powermetrics"`
	Collectors struct {
		DeepTrace             bool `json:"deep_trace"`
		FalconSampled         bool `json:"falcon_sampled"`
		PowermetricsTruncated bool `json:"powermetrics_truncated"`
		FSUsageTruncated      bool `json:"fs_usage_truncated"`
	} `json:"collectors"`
	RawDataRetained     bool `json:"raw_data_retained"`
	CollectorErrorsSeen bool `json:"collector_errors_seen"`
}

func optVal(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// RenderSessions renders the completed-session Markdown report from
// <sourceDir>/*/summary.json files.
func RenderSessions(sourceDir string, cores int, errOut io.Writer) (string, error) {
	pattern := filepath.Join(sourceDir, "*", "summary.json")
	matches, _ := filepath.Glob(pattern)
	sort.Strings(matches)

	var sessions []rawSummary
	for _, file := range matches {
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			fmt.Fprintf(errOut, "warning: skipping unreadable summary %s\n", file)
			continue
		}
		var s rawSummary
		if err := json.Unmarshal(data, &s); err != nil {
			fmt.Fprintf(errOut, "warning: skipping unreadable summary %s\n", file)
			continue
		}
		sessions = append(sessions, s)
	}
	if len(sessions) == 0 {
		return "", fmt.Errorf("No completed falcon-observer sessions in %s", sourceDir)
	}

	var (
		totalS, totalBuildS, totalBaselineS float64
		totalCPUS, totalBuildCPUS           float64
		totalReadB, totalWrittenB           float64
		queue, queueDepth                   float64
		cacheHits, cacheMisses              float64
		authExec, staticReq, staticTooLarge float64
		eventsSent                          float64
		maxCompressed, maxSwap              float64
		pmSamples, pmWeighted               float64
		errSessions, rawSessions            int
		deepSessions, sampledSessions       int
		pmTruncSessions, fsTruncSessions    int
		basePairs, buildPairs               [][2]float64
		baseCPUs, buildCPUs                 []float64
		buildP95s, buildMaxs                []float64
		mults                               []float64
		pmP95s, pmMaxs, pmReads, pmEnergies []float64
		projectsSet                         = make(map[string]struct{})
		buildSystemsSet                     = make(map[string]struct{})
		compSessions                        int
		compAgg                             = make(map[string]*rawSessionComponent)
	)

	for _, s := range sessions {
		if s.Project != "" {
			projectsSet[s.Project] = struct{}{}
		}
		if s.BuildSystem != "" {
			buildSystemsSet[s.BuildSystem] = struct{}{}
		}
		totalBaselineS += s.Baseline.DurationSeconds
		totalBuildS += s.Build.DurationSeconds
		totalS += s.Baseline.DurationSeconds + s.Build.DurationSeconds

		baseCPUS := optVal(s.Baseline.FalconDelta.CPUSeconds)
		buildCPUS := optVal(s.Build.FalconDelta.CPUSeconds)
		totalBuildCPUS += buildCPUS
		totalCPUS += baseCPUS + buildCPUS
		totalReadB += optVal(s.Baseline.FalconDelta.ReadBytes) + optVal(s.Build.FalconDelta.ReadBytes)
		totalWrittenB += optVal(s.Baseline.FalconDelta.WrittenBytes) + optVal(s.Build.FalconDelta.WrittenBytes)

		if v := optVal(s.Baseline.MaximumCompressedBytes); v > maxCompressed {
			maxCompressed = v
		}
		if v := optVal(s.Build.MaximumCompressedBytes); v > maxCompressed {
			maxCompressed = v
		}
		if v := optVal(s.Baseline.MaximumSwapBytes); v > maxSwap {
			maxSwap = v
		}
		if v := optVal(s.Build.MaximumSwapBytes); v > maxSwap {
			maxSwap = v
		}

		queue += s.FalconStatsDelta.QueueProcessed
		if s.FalconStatsDelta.QueueMaximumDepthIncrease > queueDepth {
			queueDepth = s.FalconStatsDelta.QueueMaximumDepthIncrease
		}
		cacheHits += s.FalconStatsDelta.CacheReadHits
		cacheMisses += s.FalconStatsDelta.CacheReadMisses
		authExec += s.FalconStatsDelta.EndpointSecurityAuthExec
		staticReq += s.FalconStatsDelta.StaticAnalysisRequests
		staticTooLarge += s.FalconStatsDelta.StaticAnalysisTooLarge
		eventsSent += s.FalconStatsDelta.EventsSentRolling1hNet

		if s.Baseline.FalconCPUPercent.Mean != nil && s.Build.FalconCPUPercent.Mean != nil {
			baseCPUs = append(baseCPUs, *s.Baseline.FalconCPUPercent.Mean)
			buildCPUs = append(buildCPUs, *s.Build.FalconCPUPercent.Mean)
			if s.Baseline.FalconCPUPercent.Samples != nil {
				basePairs = append(basePairs, [2]float64{*s.Baseline.FalconCPUPercent.Mean, *s.Baseline.FalconCPUPercent.Samples})
			}
			if s.Build.FalconCPUPercent.Samples != nil {
				buildPairs = append(buildPairs, [2]float64{*s.Build.FalconCPUPercent.Mean, *s.Build.FalconCPUPercent.Samples})
			}
		}
		if s.Build.FalconCPUPercent.P95 != nil {
			buildP95s = append(buildP95s, *s.Build.FalconCPUPercent.P95)
		}
		if s.Build.FalconCPUPercent.Maximum != nil {
			buildMaxs = append(buildMaxs, *s.Build.FalconCPUPercent.Maximum)
		}
		if s.FalconCPUMultiplier != nil && *s.FalconCPUMultiplier > 0 {
			mults = append(mults, *s.FalconCPUMultiplier)
		}

		if s.Powermetrics.Falcon.MeanCPUPercent != nil {
			pmSamples += s.Powermetrics.Falcon.Samples
			pmWeighted += *s.Powermetrics.Falcon.MeanCPUPercent * s.Powermetrics.Falcon.Samples
		}
		if s.Powermetrics.Falcon.P95CPUPercent != nil {
			pmP95s = append(pmP95s, *s.Powermetrics.Falcon.P95CPUPercent)
		}
		if s.Powermetrics.Falcon.MaximumCPUPercent != nil {
			pmMaxs = append(pmMaxs, *s.Powermetrics.Falcon.MaximumCPUPercent)
		}
		if s.Powermetrics.Falcon.MeanReadBytesPerSec != nil {
			pmReads = append(pmReads, *s.Powermetrics.Falcon.MeanReadBytesPerSec)
		}
		if s.Powermetrics.Falcon.MeanEnergyImpact != nil {
			pmEnergies = append(pmEnergies, *s.Powermetrics.Falcon.MeanEnergyImpact)
		}

		if s.CollectorErrorsSeen {
			errSessions++
		}
		if s.RawDataRetained {
			rawSessions++
		}
		if s.Collectors.DeepTrace {
			deepSessions++
		}
		if s.Collectors.FalconSampled {
			sampledSessions++
		}
		if s.Collectors.PowermetricsTruncated {
			pmTruncSessions++
		}
		if s.Collectors.FSUsageTruncated {
			fsTruncSessions++
		}

		if len(s.Build.FalconComponents) > 0 {
			compSessions++
			for name, c := range s.Build.FalconComponents {
				a, ok := compAgg[name]
				if !ok {
					a = &rawSessionComponent{}
					compAgg[name] = a
				}
				a.CPUSeconds += c.CPUSeconds
				a.CPUObservedSeconds += c.CPUObservedSeconds
				a.IOObservedSeconds += c.IOObservedSeconds
				a.ReadBytes += c.ReadBytes
				a.WrittenBytes += c.WrittenBytes
			}
		}
	}

	sortedKeys := func(m map[string]struct{}) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	projects := sortedKeys(projectsSet)
	buildSystems := sortedKeys(buildSystemsSet)
	projectList := "-"
	if len(projects) > 0 {
		projectList = strings.Join(projects, ", ")
	}
	bsList := "-"
	if len(buildSystems) > 0 {
		bsList = strings.Join(buildSystems, ", ")
	}
	coresStr := "unknown"
	if cores > 0 {
		coresStr = strconv.Itoa(cores)
	}

	multSummary := "-"
	if len(mults) > 0 {
		med, _ := median(mults)
		avg, _ := mean(mults)
		minV := slices.Min(mults)
		maxV := slices.Max(mults)
		multSummary = fmt.Sprintf("median %sx, mean %sx, range %sx-%sx over %d session(s) with a baseline",
			f2(med), f2(avg), f2(minV), f2(maxV), len(mults))
	}

	fmtOpt := func(v float64, ok bool) string {
		if !ok {
			return "-"
		}
		return f2(v)
	}
	baseCPUVal, baseCPUOK := weightedMean(basePairs)
	if !baseCPUOK {
		baseCPUVal, baseCPUOK = mean(baseCPUs)
	}
	buildCPUVal, buildCPUOK := weightedMean(buildPairs)
	if !buildCPUOK {
		buildCPUVal, buildCPUOK = mean(buildCPUs)
	}
	buildP95Val, buildP95OK := mean(buildP95s)
	buildMaxStr := "-"
	if len(buildMaxs) > 0 {
		buildMaxStr = f2(slices.Max(buildMaxs))
	}

	pmMeanStr := "-"
	if pmSamples > 0 {
		pmMeanStr = f2(pmWeighted / pmSamples)
	}
	pmP95Val, pmP95OK := mean(pmP95s)
	pmMaxStr := "-"
	if len(pmMaxs) > 0 {
		pmMaxStr = f2(slices.Max(pmMaxs))
	}
	pmReadStr := "-"
	if v, ok := mean(pmReads); ok {
		pmReadStr = mib(v)
	}
	pmEnergyVal, pmEnergyOK := mean(pmEnergies)

	hitRateStr := "-"
	if cacheHits+cacheMisses > 0 {
		hitRateStr = f1((cacheHits * 100) / (cacheHits + cacheMisses))
	}

	var b strings.Builder
	b.WriteString("# Falcon observer report\n\n")
	fmt.Fprintf(&b, "- Sessions: %d across %d project(s): %s\n", len(sessions), len(projects), projectList)
	fmt.Fprintf(&b, "- Build systems: %s\n", bsList)
	fmt.Fprintf(&b, "- First session: %s\n", shortTimestamp(sessions[0].StartedAt))
	fmt.Fprintf(&b, "- Last session: %s\n", shortTimestamp(sessions[len(sessions)-1].StartedAt))
	b.WriteString("- Timestamps use the observer's local timezone.\n")
	fmt.Fprintf(&b, "- Machine cores: %s\n\n", coresStr)

	b.WriteString("## Totals\n\n")
	b.WriteString("| Metric | Value |\n| --- | ---: |\n")
	fmt.Fprintf(&b, "| Observed session time | %s min (%s min build, %s min baseline) |\n",
		f2(totalS/60), f2(totalBuildS/60), f2(totalBaselineS/60))
	fmt.Fprintf(&b, "| Falcon CPU time | %s s (%s s during builds) |\n", f2(totalCPUS), f2(totalBuildCPUS))
	fmt.Fprintf(&b, "| Falcon physical I/O | %s GiB read, %s GiB written |\n", gib(totalReadB), gib(totalWrittenB))
	fmt.Fprintf(&b, "| Falcon CPU multiplier | %s |\n", multSummary)
	fmt.Fprintf(&b, "| Falcon CPU during builds | baseline mean %s%%, build mean %s%%, build p95 (session avg) %s%%, build max %s%% |\n",
		fmtOpt(baseCPUVal, baseCPUOK), fmtOpt(buildCPUVal, buildCPUOK), fmtOpt(buildP95Val, buildP95OK), buildMaxStr)
	fmt.Fprintf(&b, "| Powermetrics Falcon CPU | weighted mean %s%%, mean p95 %s%%, peak %s%% |\n",
		pmMeanStr, fmtOpt(pmP95Val, pmP95OK), pmMaxStr)
	fmt.Fprintf(&b, "| Powermetrics Falcon read rate | mean %s MiB/s |\n", pmReadStr)
	fmt.Fprintf(&b, "| Powermetrics Falcon energy impact | mean %s |\n", fmtOpt(pmEnergyVal, pmEnergyOK))
	fmt.Fprintf(&b, "| Falcon queue | %.0f entries processed, max depth +%.0f |\n", queue, queueDepth)
	fmt.Fprintf(&b, "| Falcon sensor cache | %.0f hits / %.0f misses (%s%% hit rate) |\n", cacheHits, cacheMisses, hitRateStr)
	fmt.Fprintf(&b, "| Endpoint Security exec authorizations | %.0f |\n", authExec)
	fmt.Fprintf(&b, "| Static analysis requests | %.0f (%.0f too large) |\n", staticReq, staticTooLarge)
	fmt.Fprintf(&b, "| Rolling one-hour event net | %.0f |\n", eventsSent)
	fmt.Fprintf(&b, "| Peak memory pressure | %s GiB compressed, %s GiB swap |\n", gib(maxCompressed), gib(maxSwap))
	b.WriteString("\nLegacy CPU and I/O totals above describe the main agent. Baselines can overlap prior sessions; use --continuous for non-overlapping observed totals.\n")

	if compSessions > 0 {
		b.WriteString("\n## Falcon components during builds\n\n")
		fmt.Fprintf(&b, "Component counters are available for %d newer sessions. Averages and I/O totals cover intervals with complete counters.\n\n", compSessions)
		b.WriteString("| Component | Avg CPU % | CPU coverage (min) | Read GiB | Written GiB | Disk coverage (min) |\n")
		b.WriteString("| --- | ---: | ---: | ---: | ---: | ---: |\n")
		names := make([]string, 0, len(compAgg))
		for name := range compAgg {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			a := compAgg[name]
			avgCPU := "-"
			if a.CPUObservedSeconds > 0 {
				avgCPU = f2(a.CPUSeconds / a.CPUObservedSeconds * 100)
			}
			readGiB, writtenGiB := "-", "-"
			if a.IOObservedSeconds > 0 {
				readGiB = gib(a.ReadBytes)
				writtenGiB = gib(a.WrittenBytes)
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
				name, avgCPU, f2(a.CPUObservedSeconds/60), readGiB, writtenGiB, f2(a.IOObservedSeconds/60))
		}
	}

	b.WriteString("\n## Diagnostics\n\n")
	b.WriteString("| Metric | Sessions |\n| --- | ---: |\n")
	fmt.Fprintf(&b, "| Collector errors | %d |\n", errSessions)
	fmt.Fprintf(&b, "| Raw data retained | %d |\n", rawSessions)
	fmt.Fprintf(&b, "| Deep traces | %d |\n", deepSessions)
	fmt.Fprintf(&b, "| Falcon stack samples | %d |\n", sampledSessions)
	fmt.Fprintf(&b, "| Powermetrics truncated | %d |\n", pmTruncSessions)
	fmt.Fprintf(&b, "| fs_usage truncated | %d |\n", fsTruncSessions)

	b.WriteString("\n## Build capacity\n\n")
	b.WriteString("| Started | Build min | Build CPU (cores, mean / p95) | System CPU (%, mean / p95) | Falcon CPU s (build) | Falcon share of busy CPU (%) | CPU-bound upper bound |\n")
	b.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, s := range sessions {
		buildCPUStr := "-"
		if s.Build.BuildCPUPercent.Mean != nil {
			p95Str := "-"
			if s.Build.BuildCPUPercent.P95 != nil {
				p95Str = f2(*s.Build.BuildCPUPercent.P95 / 100)
			}
			buildCPUStr = fmt.Sprintf("%s / %s", f2(*s.Build.BuildCPUPercent.Mean/100), p95Str)
		}
		falconBuildStr := "-"
		if s.Build.FalconDelta.CPUSeconds != nil {
			falconBuildStr = f1(*s.Build.FalconDelta.CPUSeconds)
		}
		busyShareStr := "-"
		if cores > 0 && s.Build.SystemCPUPercent.Mean != nil && *s.Build.SystemCPUPercent.Mean > 0 &&
			s.Build.FalconDelta.CPUSeconds != nil && s.Build.DurationSeconds > 0 {
			busyShareStr = f1(*s.Build.FalconDelta.CPUSeconds / (*s.Build.SystemCPUPercent.Mean / 100 * float64(cores) * s.Build.DurationSeconds) * 100)
		}
		upperS, upperPct := "-", "-"
		if cores > 0 && s.Build.FalconDelta.CPUSeconds != nil {
			upperS = f1(*s.Build.FalconDelta.CPUSeconds / float64(cores))
			if s.Build.DurationSeconds > 0 {
				upperPct = f1(*s.Build.FalconDelta.CPUSeconds / float64(cores) / s.Build.DurationSeconds * 100)
			}
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s / %s | %s | %s | %s s (%s%%) |\n",
			shortTimestamp(s.StartedAt), f1(s.Build.DurationSeconds/60), buildCPUStr,
			numPtr(s.Build.SystemCPUPercent.Mean), numPtr(s.Build.SystemCPUPercent.P95),
			falconBuildStr, busyShareStr, upperS, upperPct)
	}

	b.WriteString("\nBuild CPU and system CPU are phase means; system CPU is a share of all cores.\n")
	b.WriteString("The upper bound assumes a fully CPU-bound build and spreads Falcon's CPU time over every core.\n\n")

	b.WriteString("## Per session\n\n")
	b.WriteString("| Started (local) | Project | Build | Build min | Base min | Falcon CPU % base->build | CPU x | Falcon CPU s | Falcon read MiB base->build | PM p95 % | Flags |\n")
	b.WriteString("| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- |\n")
	for _, s := range sessions {
		multStr := "-"
		if s.FalconCPUMultiplier != nil {
			multStr = f2(*s.FalconCPUMultiplier) + "x"
		}
		totalSessionCPUS := optVal(s.Baseline.FalconDelta.CPUSeconds) + optVal(s.Build.FalconDelta.CPUSeconds)
		var flags []string
		if s.CollectorErrorsSeen {
			flags = append(flags, "errors")
		}
		if s.RawDataRetained {
			flags = append(flags, "raw")
		}
		if s.Collectors.DeepTrace {
			flags = append(flags, "deep")
		}
		if s.Collectors.FalconSampled {
			flags = append(flags, "sampled")
		}
		if s.Collectors.PowermetricsTruncated || s.Collectors.FSUsageTruncated {
			flags = append(flags, "truncated")
		}
		flagsStr := "-"
		if len(flags) > 0 {
			flagsStr = strings.Join(flags, " ")
		}
		started := s.StartedAt
		if len(started) >= 16 {
			started = strings.ReplaceAll(started[:16], "T", " ")
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s -> %s | %s | %s | %s -> %s | %s | %s |\n",
			started, textOrDash(s.Project), textOrDash(s.BuildSystem),
			f1(s.Build.DurationSeconds/60), f1(s.Baseline.DurationSeconds/60),
			numPtr(s.Baseline.FalconCPUPercent.Mean), numPtr(s.Build.FalconCPUPercent.Mean),
			multStr, f2(totalSessionCPUS),
			mibPtr(s.Baseline.FalconDelta.ReadBytes), mibPtr(s.Build.FalconDelta.ReadBytes),
			numPtr(s.Powermetrics.Falcon.P95CPUPercent), flagsStr)
	}
	return b.String(), nil
}

// Run implements the `falcon-report` CLI.
func Run(args []string) error {
	sourceDir := defaultSourceDir
	outputPath := ""
	continuous := false
	minutes := defaultMinutes

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--source":
			if i+1 >= len(args) {
				return errors.New("--source needs a directory")
			}
			i++
			sourceDir = args[i]
		case "--output":
			if i+1 >= len(args) {
				return errors.New("--output needs a file")
			}
			i++
			outputPath = args[i]
		case "--continuous":
			continuous = true
		case "--minutes":
			if i+1 >= len(args) {
				return errors.New("--minutes needs a positive number (up to 999999)")
			}
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil || v < 1 || v > maxMinutes {
				return errors.New("--minutes needs a positive number (up to 999999)")
			}
			minutes = v
		case "-h", "--help":
			_, _ = io.WriteString(stdout, usageText)
			return nil
		default:
			_, _ = io.WriteString(stderr, usageText)
			return fmt.Errorf("unknown argument: %s", args[i])
		}
	}

	info, err := os.Stat(sourceDir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("cannot read %s (run with sudo)", sourceDir)
	}

	var report string
	if continuous {
		report, err = RenderContinuous(sourceDir, minutes)
	} else {
		report, err = RenderSessions(sourceDir, coresFunc(), stderr)
	}
	if err != nil {
		return err
	}

	if outputPath == "" {
		_, err = io.WriteString(stdout, report)
		return err
	}

	outDir := filepath.Dir(outputPath)
	outInfo, err := os.Stat(outDir)
	if err != nil || !outInfo.IsDir() {
		return fmt.Errorf("output directory does not exist: %s", outDir)
	}
	tmp, err := os.CreateTemp(outDir, filepath.Base(outputPath)+".*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.WriteString(tmp, report); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return err
	}
	if uidStr, gidStr := os.Getenv("SUDO_UID"), os.Getenv("SUDO_GID"); uidStr != "" && gidStr != "" {
		uid, uerr := strconv.Atoi(uidStr)
		gid, gerr := strconv.Atoi(gidStr)
		if uerr == nil && gerr == nil {
			_ = os.Chown(tmpPath, uid, gid)
		}
	}
	if err := os.Rename(tmpPath, outputPath); err != nil {
		return err
	}
	cleanupTmp = false
	fmt.Fprintf(stdout, "Report written to %s\n", outputPath)
	return nil
}
