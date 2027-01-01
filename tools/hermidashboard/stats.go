// Package hermidashboard collects host stats and serves a lightweight LAN
// dashboard with links to hermi's services and live health probes.
package hermidashboard

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPollInterval = 5 * time.Second
	defaultHostFallback = "hermi.fritz.box"
	probeTimeout        = 1500 * time.Millisecond
	systemctlTimeout    = 2 * time.Second
)

var (
	nixHashPrefixRe = regexp.MustCompile(`^[0-9a-z]{32}-`)
	generationRe    = regexp.MustCompile(`^system-(\d+)-link$`)
	cpuCoreLineRe   = regexp.MustCompile(`^cpu[0-9]+\s`)
)

// Config configures the dashboard collector and HTTP server.
type Config struct {
	ProcRoot          string
	SysRoot           string
	NixProfilePath    string
	CurrentSystemPath string
	BootedSystemPath  string
	DiskPath          string
	SystemctlPath     string
	PollInterval      time.Duration
	DefaultHost       string
	TRMNLDir          string
	MQTTAddr          string
	MQTTUsername      string
	MQTTPasswordFile  string
	MQTTBaseTopic     string
	StateDir          string
	PlantsFile        string
	Plants            map[string]PlantProfile
	FeedsFile         string
	Feeds             *FeedsConfig
	FeedHTTPClient    *http.Client
	Services          []ServiceTarget

	// Test seams.
	HostnameFn     func() (string, error)
	DiskUsageFn    func(path string) (DiskStats, error)
	ReadlinkFn     func(path string) (string, error)
	RunSystemctlFn func(ctx context.Context, args ...string) ([]byte, error)
	HTTPClient     *http.Client
	Now            func() time.Time
}

// ServiceTarget describes a local service probed on each poll cycle.
type ServiceTarget struct {
	ID             string
	Name           string
	Description    string
	Port           int
	Linkable       bool
	ProbeURL       string
	RequireHTTP200 bool
}

// Snapshot is the JSON and template view of hermi's state.
type Snapshot struct {
	Host        string          `json:"host"`
	CollectedAt time.Time       `json:"collected_at"`
	Uptime      UptimeStats     `json:"uptime"`
	Load        LoadStats       `json:"load"`
	CPU         CPUStats        `json:"cpu"`
	Memory      MemoryStats     `json:"memory"`
	Swap        SwapStats       `json:"swap"`
	Disk        DiskStats       `json:"disk"`
	System      SystemStats     `json:"system"`
	Upgrade      UpgradeStats    `json:"upgrade"`
	Services     []ServiceStatus    `json:"services"`
	Weather      *WeatherFeed       `json:"weather,omitempty"`
	Transit      *TransitFeed       `json:"transit,omitempty"`
	Analytics    *AnalyticsSnapshot `json:"analytics,omitempty"`
	TRMNLDevices []TRMNLDevice      `json:"trmnl_devices,omitempty"`
	TRMNLPlugins []TRMNLPlugin      `json:"trmnl_plugins,omitempty"`
	Zigbee       ZigbeeStatus       `json:"zigbee"`
	Sensors      []SensorStatus  `json:"sensors,omitempty"`
}

// UptimeStats reports host uptime.
type UptimeStats struct {
	Seconds   float64 `json:"seconds"`
	Formatted string  `json:"formatted"`
}

// LoadStats reports 1, 5, and 15 minute load averages.
type LoadStats struct {
	One     float64 `json:"one"`
	Five    float64 `json:"five"`
	Fifteen float64 `json:"fifteen"`
}

// CPUStats reports CPU usage, temperature, and core count.
type CPUStats struct {
	UsagePercent *float64 `json:"usage_percent"`
	TempC        *float64 `json:"temp_c"`
	Cores        int      `json:"cores"`
}

// MemoryStats reports RAM usage in bytes.
type MemoryStats struct {
	TotalBytes     uint64  `json:"total_bytes"`
	UsedBytes      uint64  `json:"used_bytes"`
	AvailableBytes uint64  `json:"available_bytes"`
	UsedPercent    float64 `json:"used_percent"`
}

// SwapStats reports swap usage in bytes.
type SwapStats struct {
	TotalBytes  uint64  `json:"total_bytes"`
	UsedBytes   uint64  `json:"used_bytes"`
	UsedPercent float64 `json:"used_percent"`
}

// DiskStats reports filesystem usage for the configured mount point.
type DiskStats struct {
	Mount          string  `json:"mount"`
	TotalBytes     uint64  `json:"total_bytes"`
	UsedBytes      uint64  `json:"used_bytes"`
	AvailableBytes uint64  `json:"available_bytes"`
	UsedPercent    float64 `json:"used_percent"`
}

// SystemStats reports NixOS generation and kernel version details.
type SystemStats struct {
	Generation    string `json:"generation"`
	CurrentSystem string `json:"current_system"`
	BootedSystem  string `json:"booted_system"`
	KernelRunning string `json:"kernel_running"`
	KernelCurrent string `json:"kernel_current"`
	KernelBooted  string `json:"kernel_booted"`
	RebootPending bool   `json:"reboot_pending"`
}

// UpgradeStats reports nixos-upgrade.timer scheduling status.
type UpgradeStats struct {
	ActiveState string `json:"active_state"`
	NextRun     string `json:"next_run"`
	LastRun     string `json:"last_run"`
}

// ServiceStatus reports health probe results for a single service.
type ServiceStatus struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Port        int    `json:"port"`
	Linkable    bool   `json:"linkable"`
	Healthy     bool   `json:"healthy"`
	LatencyMs   int64  `json:"latency_ms"`
	StatusText  string `json:"status_text"`
}

type cpuSample struct {
	total uint64
	idle  uint64
}

// DefaultServices returns the standard service probes for hermi.
func DefaultServices() []ServiceTarget {
	return []ServiceTarget{
		{
			ID:          "openchamber",
			Name:        "OpenChamber",
			Description: "AI agent workspace",
			Port:        3000,
			Linkable:    true,
			ProbeURL:    "http://127.0.0.1:3000/",
		},
		{
			ID:          "larapaper",
			Name:        "LaraPaper",
			Description: "TRMNL e-ink display server",
			Port:        4567,
			Linkable:    true,
			ProbeURL:    "http://127.0.0.1:4567/",
		},
		{
			ID:          "zigbee2mqtt",
			Name:        "Zigbee2MQTT",
			Description: "Zigbee coordinator & device manager",
			Port:        8080,
			Linkable:    true,
			ProbeURL:    "http://127.0.0.1:8080/",
		},
		{
			ID:             "lp-weather-dwd",
			Name:           "LP Weather (DWD)",
			Description:    "Open-Meteo DWD ICON adapter",
			Port:           4568,
			Linkable:       false,
			ProbeURL:       "http://127.0.0.1:4568/healthz",
			RequireHTTP200: true,
		},
	}
}

func normalizeConfig(cfg Config) Config {
	if cfg.ProcRoot == "" {
		cfg.ProcRoot = "/proc"
	}
	if cfg.SysRoot == "" {
		cfg.SysRoot = "/sys"
	}
	if cfg.NixProfilePath == "" {
		cfg.NixProfilePath = "/nix/var/nix/profiles/system"
	}
	if cfg.CurrentSystemPath == "" {
		cfg.CurrentSystemPath = "/run/current-system"
	}
	if cfg.BootedSystemPath == "" {
		cfg.BootedSystemPath = "/run/booted-system"
	}
	if cfg.DiskPath == "" {
		cfg.DiskPath = "/"
	}
	if cfg.SystemctlPath == "" {
		cfg.SystemctlPath = "systemctl"
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = defaultPollInterval
	}
	if cfg.DefaultHost == "" {
		cfg.DefaultHost = defaultHostFallback
	}
	if cfg.MQTTBaseTopic == "" {
		cfg.MQTTBaseTopic = "zigbee2mqtt"
	}
	if cfg.Services == nil {
		cfg.Services = DefaultServices()
	}
	if cfg.HostnameFn == nil {
		cfg.HostnameFn = os.Hostname
	}
	if cfg.DiskUsageFn == nil {
		cfg.DiskUsageFn = defaultDiskUsage
	}
	if cfg.ReadlinkFn == nil {
		cfg.ReadlinkFn = os.Readlink
	}
	if cfg.RunSystemctlFn == nil {
		systemctlPath := cfg.SystemctlPath
		cfg.RunSystemctlFn = func(ctx context.Context, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, systemctlPath, args...).Output()
		}
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{
			Timeout: probeTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return cfg
}

func (s *Server) collect(ctx context.Context) Snapshot {
	snap := Snapshot{
		CollectedAt: s.cfg.Now().UTC(),
		Host:        "hermi",
		CPU:         CPUStats{Cores: runtime.NumCPU()},
		Disk:        DiskStats{Mount: s.cfg.DiskPath},
		Upgrade: UpgradeStats{
			ActiveState: "unknown",
			NextRun:     "n/a",
			LastRun:     "n/a",
		},
	}

	if h, err := s.cfg.HostnameFn(); err == nil && strings.TrimSpace(h) != "" {
		snap.Host = strings.TrimSpace(h)
	}

	if data, err := os.ReadFile(filepath.Join(s.cfg.ProcRoot, "uptime")); err == nil {
		snap.Uptime = parseUptime(string(data))
	}
	if data, err := os.ReadFile(filepath.Join(s.cfg.ProcRoot, "loadavg")); err == nil {
		snap.Load = parseLoadAvg(string(data))
	}
	if data, err := os.ReadFile(filepath.Join(s.cfg.ProcRoot, "stat")); err == nil {
		sample, cores, ok := parseCPUStat(string(data))
		if cores > 0 {
			snap.CPU.Cores = cores
		}
		if ok {
			s.cpuMu.Lock()
			if s.hasPrevCPU {
				if pct, valid := cpuUsagePercent(s.prevCPU, sample); valid {
					v := round1(pct)
					snap.CPU.UsagePercent = &v
				}
			}
			s.prevCPU = sample
			s.hasPrevCPU = true
			s.cpuMu.Unlock()
		}
	}
	if data, err := os.ReadFile(filepath.Join(s.cfg.SysRoot, "class", "thermal", "thermal_zone0", "temp")); err == nil {
		if temp, ok := parseTempMillidegrees(string(data)); ok {
			v := round1(temp)
			snap.CPU.TempC = &v
		}
	}
	if data, err := os.ReadFile(filepath.Join(s.cfg.ProcRoot, "meminfo")); err == nil {
		snap.Memory, snap.Swap = parseMeminfo(string(data))
	}
	if disk, err := s.cfg.DiskUsageFn(s.cfg.DiskPath); err == nil {
		if disk.Mount == "" {
			disk.Mount = s.cfg.DiskPath
		}
		disk.UsedPercent = round1(disk.UsedPercent)
		snap.Disk = disk
	}

	snap.System = collectSystemStats(s.cfg)
	snap.Upgrade = collectUpgradeStats(ctx, s.cfg)
	snap.Services = probeServices(ctx, s.cfg.HTTPClient, s.cfg.Services)
	if s.cfg.TRMNLDir != "" {
		snap.TRMNLDevices, snap.TRMNLPlugins = loadTRMNLManifest(s.cfg.TRMNLDir)
	}
	var direct DashboardFeeds
	if s.feeds != nil {
		direct = s.feeds.Snapshot()
	}
	merged := mergeFeedsWithTRMNL(direct, snap.TRMNLPlugins)
	snap.Weather = merged.Weather
	snap.Transit = merged.Transit
	snap.Analytics = merged.Analytics
	if s.sensors != nil {
		snap.Zigbee, snap.Sensors = s.sensors.Snapshot()
	}
	return snap
}

func parseUptime(raw string) UptimeStats {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return UptimeStats{Formatted: "n/a"}
	}
	secs, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || secs < 0 {
		return UptimeStats{Formatted: "n/a"}
	}
	return UptimeStats{
		Seconds:   secs,
		Formatted: formatUptime(secs),
	}
}

func formatUptime(secs float64) string {
	s := int64(secs)
	d := s / 86400
	s %= 86400
	h := s / 3600
	s %= 3600
	m := s / 60
	switch {
	case d > 0:
		return fmt.Sprintf("%dd %dh %dm", d, h, m)
	case h > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	default:
		return fmt.Sprintf("%dm", m)
	}
}

func parseLoadAvg(raw string) LoadStats {
	fields := strings.Fields(raw)
	if len(fields) < 3 {
		return LoadStats{}
	}
	one, _ := strconv.ParseFloat(fields[0], 64)
	five, _ := strconv.ParseFloat(fields[1], 64)
	fifteen, _ := strconv.ParseFloat(fields[2], 64)
	return LoadStats{One: one, Five: five, Fifteen: fifteen}
}

func parseCPUStat(raw string) (cpuSample, int, bool) {
	var (
		sample cpuSample
		ok     bool
		cores  int
	)
	for _, line := range strings.Split(raw, "\n") {
		if cpuCoreLineRe.MatchString(line) {
			cores++
			continue
		}
		if !ok && strings.HasPrefix(line, "cpu ") {
			fields := strings.Fields(line)
			if len(fields) < 5 {
				continue
			}
			var vals []uint64
			for _, f := range fields[1:] {
				v, err := strconv.ParseUint(f, 10, 64)
				if err != nil {
					break
				}
				vals = append(vals, v)
				sample.total += v
			}
			if len(vals) >= 4 {
				// idle (index 3) + iowait (index 4, if present).
				sample.idle = vals[3]
				if len(vals) >= 5 {
					sample.idle += vals[4]
				}
				ok = true
			}
		}
	}
	return sample, cores, ok
}

func cpuUsagePercent(prev, cur cpuSample) (float64, bool) {
	if cur.total <= prev.total {
		return 0, false
	}
	totalDelta := cur.total - prev.total
	var idleDelta uint64
	if cur.idle > prev.idle {
		idleDelta = cur.idle - prev.idle
	}
	if idleDelta > totalDelta {
		idleDelta = totalDelta
	}
	return float64(totalDelta-idleDelta) / float64(totalDelta) * 100, true
}

func parseTempMillidegrees(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	mdeg, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return mdeg / 1000.0, true
}

func parseMeminfo(raw string) (MemoryStats, SwapStats) {
	vals := make(map[string]uint64)
	for _, line := range strings.Split(raw, "\n") {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		kb, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		vals[key] = kb * 1024
	}

	mem := MemoryStats{
		TotalBytes:     vals["MemTotal"],
		AvailableBytes: vals["MemAvailable"],
	}
	if _, hasAvail := vals["MemAvailable"]; !hasAvail {
		mem.AvailableBytes = vals["MemFree"] + vals["Buffers"] + vals["Cached"]
	}
	if mem.TotalBytes > mem.AvailableBytes {
		mem.UsedBytes = mem.TotalBytes - mem.AvailableBytes
	}
	if mem.TotalBytes > 0 {
		mem.UsedPercent = round1(float64(mem.UsedBytes) / float64(mem.TotalBytes) * 100)
	}

	swap := SwapStats{TotalBytes: vals["SwapTotal"]}
	swapFree := vals["SwapFree"]
	if swap.TotalBytes > swapFree {
		swap.UsedBytes = swap.TotalBytes - swapFree
	}
	if swap.TotalBytes > 0 {
		swap.UsedPercent = round1(float64(swap.UsedBytes) / float64(swap.TotalBytes) * 100)
	}
	return mem, swap
}

func collectSystemStats(cfg Config) SystemStats {
	var sys SystemStats

	if data, err := os.ReadFile(filepath.Join(cfg.ProcRoot, "sys", "kernel", "osrelease")); err == nil {
		sys.KernelRunning = strings.TrimSpace(string(data))
	}
	if target, err := cfg.ReadlinkFn(cfg.NixProfilePath); err == nil {
		base := filepath.Base(target)
		if m := generationRe.FindStringSubmatch(base); len(m) == 2 {
			sys.Generation = m[1]
		}
	}
	if target, err := cfg.ReadlinkFn(cfg.CurrentSystemPath); err == nil {
		sys.CurrentSystem = stripNixHash(filepath.Base(target))
	}
	if target, err := cfg.ReadlinkFn(cfg.BootedSystemPath); err == nil {
		sys.BootedSystem = stripNixHash(filepath.Base(target))
	}
	if target, err := cfg.ReadlinkFn(filepath.Join(cfg.CurrentSystemPath, "kernel")); err == nil {
		sys.KernelCurrent = stripNixHash(filepath.Base(filepath.Dir(target)))
	}
	if target, err := cfg.ReadlinkFn(filepath.Join(cfg.BootedSystemPath, "kernel")); err == nil {
		sys.KernelBooted = stripNixHash(filepath.Base(filepath.Dir(target)))
	}
	sys.RebootPending = sys.KernelBooted != "" && sys.KernelCurrent != "" && sys.KernelBooted != sys.KernelCurrent
	return sys
}

func stripNixHash(name string) string {
	return nixHashPrefixRe.ReplaceAllString(name, "")
}

func collectUpgradeStats(ctx context.Context, cfg Config) UpgradeStats {
	stats := UpgradeStats{
		ActiveState: "unknown",
		NextRun:     "n/a",
		LastRun:     "n/a",
	}
	cmdCtx, cancel := context.WithTimeout(ctx, systemctlTimeout)
	defer cancel()

	out, err := cfg.RunSystemctlFn(
		cmdCtx,
		"show",
		"nixos-upgrade.timer",
		"-p", "ActiveState",
		"-p", "NextElapseUSecRealtime",
		"-p", "LastTriggerUSec",
	)
	if err != nil {
		return stats
	}

	return parseSystemctlTimer(string(out))
}

func parseSystemctlTimer(raw string) UpgradeStats {
	stats := UpgradeStats{
		ActiveState: "unknown",
		NextRun:     "disabled",
		LastRun:     "n/a",
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch key {
		case "ActiveState":
			if val != "" {
				stats.ActiveState = val
			}
		case "NextElapseUSecRealtime":
			if val != "" && val != "n/a" {
				stats.NextRun = val
			}
		case "LastTriggerUSec":
			if val != "" && val != "n/a" {
				stats.LastRun = val
			}
		}
	}
	if stats.ActiveState != "unknown" && stats.ActiveState != "waiting" && stats.ActiveState != "active" && stats.NextRun == "n/a" {
		stats.NextRun = "disabled"
	}
	return stats
}

func probeServices(ctx context.Context, client *http.Client, targets []ServiceTarget) []ServiceStatus {
	statuses := make([]ServiceStatus, 0, len(targets))
	for _, target := range targets {
		statuses = append(statuses, probeService(ctx, client, target))
	}
	return statuses
}

func probeService(ctx context.Context, client *http.Client, target ServiceTarget) ServiceStatus {
	st := ServiceStatus{
		ID:          target.ID,
		Name:        target.Name,
		Description: target.Description,
		Port:        target.Port,
		Linkable:    target.Linkable,
		StatusText:  "Offline",
	}

	reqCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target.ProbeURL, nil)
	if err != nil {
		return st
	}
	req.Header.Set("User-Agent", "hermi-dashboard/1.0")

	start := time.Now()
	resp, err := client.Do(req)
	st.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		return st
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	if target.RequireHTTP200 {
		st.Healthy = resp.StatusCode == http.StatusOK
	} else {
		st.Healthy = resp.StatusCode > 0 && resp.StatusCode < http.StatusInternalServerError
	}
	if st.Healthy {
		st.StatusText = fmt.Sprintf("Online · HTTP %d", resp.StatusCode)
	} else {
		st.StatusText = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return st
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
