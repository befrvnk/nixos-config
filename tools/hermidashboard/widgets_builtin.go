package hermidashboard

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
)

func (s *Server) builtinWidgets() []Widget {
	return []Widget{
		&localWidget{srv: s},
		&sensorsWidget{srv: s},
		&analyticsWidget{srv: s},
		&trmnlWidget{srv: s},
		&hardwareWidget{srv: s},
		&systemWidget{srv: s},
		&servicesWidget{srv: s},
	}
}

type localWidget struct{ srv *Server }

func (w *localWidget) ID() string              { return "local" }
func (w *localWidget) Title() string           { return "Weather & Transit" }
func (w *localWidget) SectionID() string       { return "local-section" }
func (w *localWidget) HeadingID() string       { return "local-heading" }
func (w *localWidget) TemplateName() string    { return "widget-local" }
func (w *localWidget) Visible(d pageData) bool { return d.Weather != nil || d.Transit != nil }
func (w *localWidget) Start(ctx context.Context) {
	if w.srv.feeds != nil {
		w.srv.feeds.Start(ctx)
	}
}
func (w *localWidget) Collect(_ context.Context, snap *Snapshot) {
	var direct DashboardFeeds
	if w.srv.feeds != nil {
		direct = w.srv.feeds.Snapshot()
	}
	merged := mergeFeedsWithTRMNL(direct, snap.TRMNLPlugins)
	snap.Weather = merged.Weather
	snap.Transit = merged.Transit
}
func (w *localWidget) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/feeds", w.srv.handleFeeds)
}

type sensorsWidget struct{ srv *Server }

func (w *sensorsWidget) ID() string              { return "sensors" }
func (w *sensorsWidget) Title() string           { return "Plants & Sensors" }
func (w *sensorsWidget) SectionID() string       { return "sensors-section" }
func (w *sensorsWidget) HeadingID() string       { return "sensors-heading" }
func (w *sensorsWidget) TemplateName() string    { return "widget-sensors" }
func (w *sensorsWidget) Visible(d pageData) bool { return d.Zigbee.Enabled || len(d.Sensors) > 0 }
func (w *sensorsWidget) Start(ctx context.Context) {
	if w.srv.cfg.MQTTAddr != "" && w.srv.sensors != nil {
		go runMQTTSubscriber(ctx, MQTTConfig{
			Addr:         w.srv.cfg.MQTTAddr,
			Username:     w.srv.cfg.MQTTUsername,
			PasswordFile: w.srv.cfg.MQTTPasswordFile,
			BaseTopic:    w.srv.cfg.MQTTBaseTopic,
			OnMessage:    w.srv.sensors.HandleMessage,
			OnStatus:     w.srv.sensors.SetMQTTConnected,
		})
	}
}
func (w *sensorsWidget) Collect(_ context.Context, snap *Snapshot) {
	if w.srv.sensors != nil {
		snap.Zigbee, snap.Sensors = w.srv.sensors.Snapshot()
	}
}
func (w *sensorsWidget) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/plants", w.srv.handlePlants)
	mux.HandleFunc("/api/plants/", w.srv.handlePlantByID)
	mux.HandleFunc("/api/plants/images/", w.srv.handlePlantImage)
}

type analyticsWidget struct{ srv *Server }

func (w *analyticsWidget) ID() string              { return "analytics" }
func (w *analyticsWidget) Title() string           { return "Web & App Analytics" }
func (w *analyticsWidget) SectionID() string       { return "analytics-section" }
func (w *analyticsWidget) HeadingID() string       { return "analytics-heading" }
func (w *analyticsWidget) TemplateName() string    { return "widget-analytics" }
func (w *analyticsWidget) Visible(d pageData) bool { return len(buildAnalyticsCards(d.Analytics)) > 0 }
func (w *analyticsWidget) Start(ctx context.Context) {
	// Idempotent via sync.Once, so disabling "local" never stops analytics polling.
	if w.srv.feeds != nil {
		w.srv.feeds.Start(ctx)
	}
}
func (w *analyticsWidget) Collect(_ context.Context, snap *Snapshot) {
	var direct DashboardFeeds
	if w.srv.feeds != nil {
		direct = w.srv.feeds.Snapshot()
	}
	merged := mergeFeedsWithTRMNL(direct, snap.TRMNLPlugins)
	snap.Analytics = merged.Analytics
}
func (w *analyticsWidget) RegisterRoutes(*http.ServeMux) {}

type trmnlWidget struct{ srv *Server }

func (w *trmnlWidget) ID() string              { return "trmnl" }
func (w *trmnlWidget) Title() string           { return "TRMNL Displays" }
func (w *trmnlWidget) SectionID() string       { return "trmnl-section" }
func (w *trmnlWidget) HeadingID() string       { return "trmnl-heading" }
func (w *trmnlWidget) TemplateName() string    { return "widget-trmnl" }
func (w *trmnlWidget) Visible(d pageData) bool { return len(d.TRMNLDevices) > 0 }
func (w *trmnlWidget) Start(context.Context)   {}
func (w *trmnlWidget) Collect(_ context.Context, snap *Snapshot) {
	// Pre-loaded in collect() before widget loop so disabled/reordered trmnl never
	// breaks plugin fallback merging; populate here only if empty.
	if w.srv.cfg.TRMNLDir != "" && len(snap.TRMNLDevices) == 0 && len(snap.TRMNLPlugins) == 0 {
		snap.TRMNLDevices, snap.TRMNLPlugins = loadTRMNLManifest(w.srv.cfg.TRMNLDir)
	}
}
func (w *trmnlWidget) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/trmnl/screens/", w.srv.handleTRMNLScreen)
	mux.HandleFunc("/api/trmnl/plugins", w.srv.handleTRMNLPlugins)
}

type hardwareWidget struct{ srv *Server }

func (w *hardwareWidget) ID() string                    { return "hardware" }
func (w *hardwareWidget) Title() string                 { return "Device Stats" }
func (w *hardwareWidget) SectionID() string             { return "hardware-section" }
func (w *hardwareWidget) HeadingID() string             { return "hardware-heading" }
func (w *hardwareWidget) TemplateName() string          { return "widget-hardware" }
func (w *hardwareWidget) Visible(pageData) bool         { return true }
func (w *hardwareWidget) Start(context.Context)         {}
func (w *hardwareWidget) RegisterRoutes(*http.ServeMux) {}
func (w *hardwareWidget) Collect(_ context.Context, snap *Snapshot) {
	s := w.srv
	hasLoad := false
	if data, err := os.ReadFile(filepath.Join(s.cfg.ProcRoot, "uptime")); err == nil {
		snap.Uptime = parseUptime(string(data))
	}
	if data, err := os.ReadFile(filepath.Join(s.cfg.ProcRoot, "loadavg")); err == nil {
		snap.Load = parseLoadAvg(string(data))
		hasLoad = true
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
	if s.hwHistory != nil {
		sample := HardwareSample{
			Timestamp:  s.cfg.Now().Unix(),
			CPUPercent: snap.CPU.UsagePercent,
			TempC:      snap.CPU.TempC,
		}
		if snap.Memory.TotalBytes > 0 {
			v := round1(snap.Memory.UsedPercent)
			sample.MemPercent = &v
		}
		if hasLoad {
			v := round2(snap.Load.One)
			sample.Load1 = &v
		}
		if snap.Disk.TotalBytes > 0 {
			v := round1(snap.Disk.UsedPercent)
			sample.DiskPercent = &v
		}
		s.hwHistory.Record(sample)
		snap.HardwareTrends = s.hwHistory.Trends()
	}
}

type systemWidget struct{ srv *Server }

func (w *systemWidget) ID() string                    { return "system" }
func (w *systemWidget) Title() string                 { return "System & Upgrades" }
func (w *systemWidget) SectionID() string             { return "system-section" }
func (w *systemWidget) HeadingID() string             { return "system-heading" }
func (w *systemWidget) TemplateName() string          { return "widget-system" }
func (w *systemWidget) Visible(pageData) bool         { return true }
func (w *systemWidget) Start(context.Context)         {}
func (w *systemWidget) RegisterRoutes(*http.ServeMux) {}
func (w *systemWidget) Collect(ctx context.Context, snap *Snapshot) {
	snap.System = collectSystemStats(w.srv.cfg)
	snap.Upgrade = collectUpgradeStats(ctx, w.srv.cfg)
}

type servicesWidget struct{ srv *Server }

func (w *servicesWidget) ID() string                    { return "services" }
func (w *servicesWidget) Title() string                 { return "Services" }
func (w *servicesWidget) SectionID() string             { return "services-section" }
func (w *servicesWidget) HeadingID() string             { return "services-heading" }
func (w *servicesWidget) TemplateName() string          { return "widget-services" }
func (w *servicesWidget) Visible(pageData) bool         { return true }
func (w *servicesWidget) Start(context.Context)         {}
func (w *servicesWidget) RegisterRoutes(*http.ServeMux) {}
func (w *servicesWidget) Collect(ctx context.Context, snap *Snapshot) {
	snap.Services = probeServices(ctx, w.srv.cfg.HTTPClient, w.srv.cfg.Services)
}
