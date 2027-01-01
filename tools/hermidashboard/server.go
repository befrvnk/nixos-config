package hermidashboard

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed web/* web/widgets/*.html
var webAssets embed.FS

//go:embed assets/*.jpg
var plantAssets embed.FS

var (
	validHostnameRe   = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)
	validPlantImageRe = regexp.MustCompile(`^[a-z0-9-]+$`)
	validStaticFileRe = regexp.MustCompile(`^[a-z0-9._-]+\.(css|js)$`)
)

// Server caches host snapshots and serves the dashboard HTML, JSON API, and healthz endpoint.
type Server struct {
	cfg          Config
	tmpl         *template.Template
	assetVersion string
	registry     *WidgetRegistry
	history      *HistoryStore
	hwHistory    *HardwareHistoryStore
	sensors      *SensorStore
	feeds        *FeedStore

	cpuMu      sync.Mutex
	prevCPU    cpuSample
	hasPrevCPU bool

	mu   sync.RWMutex
	snap Snapshot
}

type serviceView struct {
	ServiceStatus
	URL string
}

type pageData struct {
	Snapshot
	Services       []serviceView
	CPUUsage       string
	CPUTemp        string
	TempTone       string
	AssetVersion   string
	ActiveWindow   string
	ActiveHWWindow string
	IsDevMode      bool
	Sections       []RenderedSection
}

func dashboardTemplateFuncs() template.FuncMap {
	return template.FuncMap{
		"deref": func(p *float64) float64 {
			if p == nil {
				return 0
			}
			return *p
		},
		"formatBytes": formatBytes,
		"formatPct":   func(v float64) string { return fmt.Sprintf("%.1f%%", v) },
		"formatLoad":  func(v float64) string { return fmt.Sprintf("%.2f", v) },
		"formatBattery": func(pct *int, volts *float64) string {
			if pct == nil || volts == nil {
				return ""
			}
			return fmt.Sprintf("%d%% (%.2fV)", *pct, *volts)
		},
		"formatRSSI": func(rssi *int) string {
			if rssi == nil {
				return ""
			}
			return fmt.Sprintf("%d dBm", *rssi)
		},
		"formatTime": func(t time.Time) string {
			if t.IsZero() {
				return "n/a"
			}
			return t.Local().Format("15:04:05")
		},
		"barWidth": func(v float64) template.CSS {
			if v < 0 {
				v = 0
			}
			if v > 100 {
				v = 100
			}
			return template.CSS(fmt.Sprintf("%.1f%%", v))
		},
		"barPos": func(v float64) template.CSS {
			if v < 0 {
				v = 0
			}
			if v > 100 {
				v = 100
			}
			return template.CSS(fmt.Sprintf("%.1f%%", v))
		},
		"barSpan": func(minVal, maxVal float64) template.CSS {
			if minVal < 0 {
				minVal = 0
			}
			if maxVal > 100 {
				maxVal = 100
			}
			span := maxVal - minVal
			if span < 0 {
				span = 0
			}
			return template.CSS(fmt.Sprintf("%.1f%%", span))
		},
		"formatRangePct":       formatRangePct,
		"formatRangeTemp":      formatRangeTemp,
		"formatRangeLux":       formatRangeLux,
		"sensorSubtitle":       sensorSubtitle,
		"moistureChart":        moistureChart,
		"tempChart":            tempChart,
		"lightChart":           lightChart,
		"moistureChartWin":     moistureChartWin,
		"tempChartWin":         tempChartWin,
		"lightChartWin":        lightChartWin,
		"hwCPUChart":           hwCPUChart,
		"hwTempChart":          hwTempChart,
		"hwMemChart":           hwMemChart,
		"hwLoadChart":          hwLoadChart,
		"cpuTone":              cpuTone,
		"loadTone":             loadTone,
		"weatherDetailedChart": buildWeatherDetailedChart,
		"weatherIconSymbol":    weatherIconSymbol,
		"weatherNowPos":        weatherNowPos,
		"plantImageURL":        plantImageURL,
		"lightHint":            lightHint,
		"usageTone":            usageTone,
		"batteryTone": func(p *float64) string {
			if p == nil {
				return "ok"
			}
			switch {
			case *p <= 10:
				return "crit"
			case *p <= 20:
				return "warn"
			default:
				return "ok"
			}
		},
		"formatTemp":      func(v float64) string { return fmt.Sprintf("%.1f °C", v) },
		"formatInt":       func(v float64) string { return fmt.Sprintf("%.0f", v) },
		"sparklinePoints": sparklinePoints,
		"trmnlLayout":     trmnlLayout,
		"trmnlCardClass":  trmnlCardClass,
		"trmnlEffWidth":   func(d TRMNLDevice) int { return d.EffectiveWidth() },
		"trmnlEffHeight":  func(d TRMNLDevice) int { return d.EffectiveHeight() },
		"trmnlIsPixelCrisp": func(d TRMNLDevice) bool {
			return d.EffectiveWidth() <= 800
		},
		"trmnlBatteryTone":    trmnlBatteryTone,
		"formatTRMNLUpdated":  formatTRMNLUpdated,
		"visibleTRMNLPlugins": visibleTRMNLPlugins,
		"analyticsCards":      buildAnalyticsCards,
		"weatherHourlyChart":  weatherHourlyChart,
		"cfHourlyChart":       cfHourlyChart,
		"weatherRangeLeft":    weatherRangeLeft,
		"weatherRangeWidth":   weatherRangeWidth,
		"barHeightPct":        barHeightPct,
		"barWidthInt":         barWidthInt,
		"formatSignedInt":     formatSignedInt,
		"deltaTone":           deltaTone,
		"intVal":              intVal,
		"formatNumber":        formatNumber,
		"formatSunClock":      formatSunClock,
		"mvgDelayText":        mvgDelayText,
		"mvgDelayTone":        mvgDelayTone,
		"cfDailyMax":          cfDailyMax,
		"gpDailyMax":          gpDailyMax,
		"joinComma":           func(items []string) string { return strings.Join(items, ", ") },
		"zigbeeBadgeClass": func(z ZigbeeStatus) string {
			if !z.Enabled {
				return "ds-pill"
			}
			if z.MQTTConnected && z.BridgeState == "online" {
				return "ds-pill ok"
			}
			if z.MQTTConnected {
				return "ds-pill warn"
			}
			return "ds-pill crit"
		},
		"zigbeeBadgeText": func(z ZigbeeStatus) string {
			if !z.Enabled {
				return "Zigbee disabled"
			}
			if !z.MQTTConnected {
				return "MQTT offline"
			}
			if z.BridgeState == "online" {
				return "Bridge online"
			}
			if z.BridgeState == "offline" {
				return "Bridge offline"
			}
			return "MQTT connected"
		},
	}
}

func computeWebAssetVersion() string {
	var paths []string
	_ = fs.WalkDir(webAssets, "web", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		paths = append(paths, p)
		return nil
	})
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		data, err := fs.ReadFile(webAssets, p)
		if err != nil {
			continue
		}
		_, _ = io.WriteString(h, p)
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(data)
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// NewServer constructs a Server with normalized defaults, widget registry, and parsed templates.
func NewServer(cfg Config) *Server {
	fileCfg, err := loadDashboardConfigFile(cfg.ConfigFile)
	if err != nil {
		log.Printf("dashboard config: %v", err)
	}
	if fileCfg != nil {
		if cfg.DefaultHost == "" && fileCfg.DefaultHost != "" {
			cfg.DefaultHost = fileCfg.DefaultHost
		}
		if cfg.Layout == nil && fileCfg.Layout != nil {
			cfg.Layout = fileCfg.Layout
		}
		if cfg.Services == nil && len(fileCfg.Services) > 0 {
			cfg.Services = toServiceTargets(fileCfg.Services)
		}
		if cfg.FeedsFile == "" && cfg.Feeds == nil && fileCfg.Feeds != nil {
			cfg.Feeds = fileCfg.Feeds
		}
		if cfg.WidgetConfigs == nil && len(fileCfg.Widgets) > 0 {
			cfg.WidgetConfigs = fileCfg.Widgets
		}
	}

	cfg = normalizeConfig(cfg)
	tmpl := template.Must(template.New("index.html").Funcs(dashboardTemplateFuncs()).ParseFS(webAssets, "web/widgets/*.html", "web/index.html"))
	assetVersion := computeWebAssetVersion()

	history := NewHistoryStore(cfg.StateDir, cfg.Now)
	hwHistory := NewHardwareHistoryStore(cfg.StateDir, cfg.Now)
	sensors := NewSensorStore(cfg.MQTTBaseTopic, cfg.MQTTAddr != "", history, cfg.Now)

	filePlants, err := loadPlantsFile(cfg.PlantsFile)
	if err != nil {
		log.Printf("plants config: %v", err)
	}
	var configPlants map[string]PlantProfile
	if fileCfg != nil {
		configPlants = fileCfg.Plants
	}
	if merged := mergePlants(mergePlants(configPlants, filePlants), cfg.Plants); len(merged) > 0 {
		sensors.SetPlants(merged)
	}

	var feedsCfg *FeedsConfig
	if cfg.FeedsFile != "" {
		loaded, err := loadFeedsFile(cfg.FeedsFile)
		if err != nil {
			log.Printf("feeds config: %v", err)
		} else {
			feedsCfg = loaded
		}
	}
	if cfg.Feeds != nil {
		feedsCfg = cfg.Feeds
	}
	feeds := NewFeedStore(feedsCfg, cfg.FeedHTTPClient, cfg.Now)

	s := &Server{
		cfg:          cfg,
		tmpl:         tmpl,
		assetVersion: assetVersion,
		history:      history,
		hwHistory:    hwHistory,
		sensors:      sensors,
		feeds:        feeds,
	}
	s.registry = NewWidgetRegistry(s.builtinWidgets(), cfg.Layout)
	return s
}

// Start runs an immediate collection, a quick follow-up so CPU usage populates
// right after startup, starts enabled widgets (unless in dev snapshot mode), and
// polls on PollInterval until ctx is canceled.
func (s *Server) Start(ctx context.Context) {
	devSnapshotMode := s.cfg.ProxyHermiURL != "" || s.cfg.FixtureFile != ""
	if !devSnapshotMode {
		for _, w := range s.registry.Widgets() {
			w.Start(ctx)
		}
	}
	s.refresh(ctx)

	go func() {
		warmup := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			warmup.Stop()
			return
		case <-warmup.C:
			s.refresh(ctx)
		}

		ticker := time.NewTicker(s.cfg.PollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.refresh(ctx)
			}
		}
	}()
}

// RefreshNow collects a fresh snapshot synchronously (useful in tests and startup).
func (s *Server) RefreshNow(ctx context.Context) Snapshot {
	return s.refresh(ctx)
}

func (s *Server) refresh(ctx context.Context) Snapshot {
	snap := s.collect(ctx)
	s.mu.Lock()
	s.snap = snap
	s.mu.Unlock()
	return snap
}

func (s *Server) snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap
}

// Handler returns the HTTP handler for /, /static/, /api/*, and /healthz.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/static/", s.handleStatic)
	mux.HandleFunc("/design-system", s.handleDesignSystem)
	mux.HandleFunc("/api/widgets", s.handleWidgets)
	mux.HandleFunc("/api/stats", s.handleStats)
	for _, w := range s.registry.Widgets() {
		w.RegisterRoutes(mux)
	}
	mux.HandleFunc("/", s.handleIndex)
	return mux
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/static/")
	if !validStaticFileRe.MatchString(name) {
		http.NotFound(w, r)
		return
	}

	var (
		data []byte
		err  error
	)
	if s.cfg.DevAssetsDir != "" {
		data, err = os.ReadFile(filepath.Join(s.cfg.DevAssetsDir, name))
	} else {
		data, err = fs.ReadFile(webAssets, "web/"+name)
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}

	contentType := "application/javascript; charset=utf-8"
	if strings.HasSuffix(name, ".css") {
		contentType = "text/css; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if s.cfg.DevAssetsDir != "" {
		w.Header().Set("Cache-Control", "no-store")
	} else if r.URL.Query().Get("v") == s.assetVersion {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = io.WriteString(w, "ok\n")
	}
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	setSecurityHeaders(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_ = json.NewEncoder(w).Encode(s.snapshot())
}

func (s *Server) handlePlantImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	slug := strings.TrimPrefix(r.URL.Path, "/api/plants/images/")
	if !validPlantImageRe.MatchString(slug) {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(plantAssets, "assets/"+slug+".jpg")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func (s *Server) handleTRMNLScreen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	rawID := strings.TrimPrefix(r.URL.Path, "/api/trmnl/screens/")
	if rawID == "" || strings.Contains(rawID, "/") {
		http.NotFound(w, r)
		return
	}
	deviceID, err := strconv.Atoi(rawID)
	if err != nil || deviceID <= 0 {
		http.NotFound(w, r)
		return
	}

	if s.cfg.TRMNLDir == "" {
		if s.cfg.ProxyHermiURL != "" {
			upstreamPath := fmt.Sprintf("/api/trmnl/screens/%d", deviceID)
			if v := strings.TrimSpace(r.URL.Query().Get("v")); v != "" && validImageUUIDRe.MatchString(v) {
				upstreamPath += "?v=" + v
			}
			s.proxyGET(w, r, upstreamPath)
			return
		}
		http.NotFound(w, r)
		return
	}

	var matched *TRMNLDevice
	snap := s.snapshot()
	for i := range snap.TRMNLDevices {
		if snap.TRMNLDevices[i].ID == deviceID {
			matched = &snap.TRMNLDevices[i]
			break
		}
	}
	if matched == nil || !isValidTRMNLImageFile(matched.ImageFile) {
		http.NotFound(w, r)
		return
	}

	data, err := os.ReadFile(filepath.Join(s.cfg.TRMNLDir, matched.ImageFile))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	contentType := "image/png"
	if strings.HasSuffix(strings.ToLower(matched.ImageFile), ".bmp") {
		contentType = "image/bmp"
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if matched.ImageUUID != "" && r.URL.Query().Get("v") == matched.ImageUUID {
		w.Header().Set("Cache-Control", "public, max-age=300")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func (s *Server) handleTRMNLPlugins(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	setSecurityHeaders(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	plugins := s.snapshot().TRMNLPlugins
	if plugins == nil {
		plugins = []TRMNLPlugin{}
	}
	_ = json.NewEncoder(w).Encode(struct {
		Plugins []TRMNLPlugin `json:"plugins"`
	}{Plugins: plugins})
}

func (s *Server) handleFeeds(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	setSecurityHeaders(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	snap := s.snapshot()
	_ = json.NewEncoder(w).Encode(DashboardFeeds{
		Weather:   snap.Weather,
		Transit:   snap.Transit,
		Analytics: snap.Analytics,
	})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	window, ok := parsePlantWindowParam(r.URL.Query().Get("window"))
	if !ok {
		window = ""
	}
	hwWindow, ok := parseHardwareWindowParam(r.URL.Query().Get("hw_window"))
	if !ok {
		hwWindow = ""
	}

	tmpl, assetVersion, err := s.loadTemplates()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	data := s.buildPageData(r, window, hwWindow)
	data.AssetVersion = assetVersion
	sections := make([]RenderedSection, 0, len(s.registry.Widgets()))
	for _, widget := range s.registry.Widgets() {
		htmlStr, hash, err := renderWidget(tmpl, widget, data)
		if err != nil {
			http.Error(w, fmt.Sprintf("render widget %s: %v", widget.ID(), err), http.StatusInternalServerError)
			return
		}
		sections = append(sections, RenderedSection{
			ID:        widget.ID(),
			SectionID: widget.SectionID(),
			HeadingID: widget.HeadingID(),
			Hash:      hash,
			Visible:   widget.Visible(data),
			HTML:      template.HTML(htmlStr),
		})
	}
	data.Sections = sections

	setSecurityHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_ = tmpl.Execute(w, data)
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
}

// sanitizeRequestHost extracts the host from an HTTP Host header, validates it
// strictly as an IP literal or ASCII hostname, and falls back to defaultHost.
func sanitizeRequestHost(rawHost, defaultHost string) string {
	h := strings.TrimSpace(rawHost)
	if h == "" {
		return defaultHost
	}

	// Strip port if present; handle bare IPv6 literals like "::1" as well as "[::1]:80".
	if strings.HasPrefix(h, "[") {
		if hostOnly, _, err := net.SplitHostPort(h); err == nil {
			h = hostOnly
		} else if strings.HasSuffix(h, "]") {
			h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
		} else {
			return defaultHost
		}
	} else if hostOnly, _, err := net.SplitHostPort(h); err == nil {
		h = hostOnly
	}

	if ip := net.ParseIP(h); ip != nil {
		if ip.To4() != nil {
			return ip.String()
		}
		return "[" + ip.String() + "]"
	}

	if len(h) > 253 || !validHostnameRe.MatchString(h) {
		return defaultHost
	}
	if strings.HasPrefix(h, ".") || strings.HasSuffix(h, ".") || strings.Contains(h, "..") {
		return defaultHost
	}
	return h
}

func formatBytes(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTP"[exp])
}

func temperatureTone(c float64) string {
	switch {
	case c >= 75:
		return "crit"
	case c >= 62:
		return "warn"
	default:
		return "ok"
	}
}

func usageTone(pct float64) string {
	switch {
	case pct >= 90:
		return "crit"
	case pct >= 75:
		return "warn"
	default:
		return "ok"
	}
}

func formatCompactNum(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func formatRangePct(r *MetricRange) string {
	if r == nil {
		return ""
	}
	return fmt.Sprintf("%s–%s%%", formatCompactNum(r.Min), formatCompactNum(r.Max))
}

func formatRangeTemp(r *MetricRange) string {
	if r == nil {
		return ""
	}
	return fmt.Sprintf("%s–%s °C", formatCompactNum(r.Min), formatCompactNum(r.Max))
}

func formatRangeLux(r *MetricRange) string {
	if r == nil {
		return ""
	}
	return fmt.Sprintf("%s–%s lx", formatCompactNum(r.Min), formatCompactNum(r.Max))
}

func sensorSubtitle(s SensorStatus) string {
	var parts []string
	if s.Plant != nil {
		if s.Plant.Location != "" {
			parts = append(parts, s.Plant.Location)
		}
		if s.Plant.Species != "" {
			parts = append(parts, s.Plant.Species)
		}
	}
	if hw := strings.TrimSpace(strings.TrimSpace(s.Vendor) + " " + strings.TrimSpace(s.Model)); hw != "" {
		parts = append(parts, hw)
	}
	return strings.Join(parts, " · ")
}

func plantImageURL(s SensorStatus) string {
	if s.Plant == nil || !validPlantImageRe.MatchString(s.Plant.Image) {
		return ""
	}
	if _, err := fs.Stat(plantAssets, "assets/"+s.Plant.Image+".jpg"); err != nil {
		return ""
	}
	return "/api/plants/images/" + s.Plant.Image
}

func moistureChart(s SensorStatus) *ChartView {
	var ideal *MetricRange
	if s.Plant != nil {
		ideal = s.Plant.Moisture
	}
	return buildChartView(s.MoistureHistory, ideal, "moisture")
}

func tempChart(s SensorStatus) *ChartView {
	var ideal *MetricRange
	if s.Plant != nil {
		ideal = s.Plant.Temperature
	}
	return buildChartView(s.TempHistory, ideal, "temperature")
}

func lightChart(s SensorStatus) *ChartView {
	var ideal *MetricRange
	if s.Plant != nil {
		ideal = s.Plant.Illuminance
	}
	return buildChartView(s.LightHistory, ideal, "light")
}

func moistureChartWin(s SensorStatus, win string) *ChartView {
	var ideal *MetricRange
	if s.Plant != nil {
		ideal = s.Plant.Moisture
	}
	series := selectTrendWindow(s.MoistureTrends, win)
	if series == nil {
		series = s.MoistureHistory
	}
	return buildChartView(series, ideal, "moisture")
}

func tempChartWin(s SensorStatus, win string) *ChartView {
	var ideal *MetricRange
	if s.Plant != nil {
		ideal = s.Plant.Temperature
	}
	series := selectTrendWindow(s.TempTrends, win)
	if series == nil {
		series = s.TempHistory
	}
	return buildChartView(series, ideal, "temperature")
}

func lightChartWin(s SensorStatus, win string) *ChartView {
	var ideal *MetricRange
	if s.Plant != nil {
		ideal = s.Plant.Illuminance
	}
	series := selectTrendWindow(s.LightTrends, win)
	if series == nil {
		series = s.LightHistory
	}
	return buildChartView(series, ideal, "light")
}

func hwCPUChart(trends *HardwareTrends, win string) *ChartView {
	if trends == nil {
		return nil
	}
	return buildChartViewSized(selectHardwareTrendWindow(trends.CPU, win), nil, "percent", hwChartWidth, hwChartHeight)
}

func hwTempChart(trends *HardwareTrends, win string) *ChartView {
	if trends == nil {
		return nil
	}
	return buildChartViewSized(selectHardwareTrendWindow(trends.Temp, win), nil, "cpu_temp", hwChartWidth, hwChartHeight)
}

func hwMemChart(trends *HardwareTrends, win string) *ChartView {
	if trends == nil {
		return nil
	}
	return buildChartViewSized(selectHardwareTrendWindow(trends.Memory, win), nil, "percent", hwChartWidth, hwChartHeight)
}

func hwLoadChart(trends *HardwareTrends, win string) *ChartView {
	if trends == nil {
		return nil
	}
	return buildChartViewSized(selectHardwareTrendWindow(trends.Load, win), nil, "load", hwChartWidth, hwChartHeight)
}

func cpuTone(p *float64) string {
	if p == nil {
		return ""
	}
	return usageTone(*p)
}

func loadTone(load1 float64, cores int) string {
	if cores <= 0 {
		cores = 1
	}
	ratio := load1 / float64(cores)
	switch {
	case ratio >= 1.25:
		return "crit"
	case ratio >= 0.75:
		return "warn"
	default:
		return "ok"
	}
}

func lightHint(s SensorStatus) string {
	if s.Illuminance == nil {
		return ""
	}
	lux := *s.Illuminance
	switch {
	case lux >= 10000:
		return "Direct sun"
	case lux >= 1500:
		return "Bright"
	case lux >= 500:
		return "Bright indirect"
	case lux >= 100:
		return "Low light"
	default:
		return "Dark"
	}
}

func sparklinePoints(series *SeriesSummary, width, height int) string {
	if series == nil || len(series.Points) == 0 {
		return ""
	}
	w := float64(width)
	h := float64(height)
	const (
		padX = 2.0
		padY = 3.0
	)
	if len(series.Points) == 1 {
		midY := h / 2
		return fmt.Sprintf("%.1f,%.1f %.1f,%.1f", padX, midY, w-padX, midY)
	}

	startTS := series.Points[0].Timestamp
	endTS := series.Points[len(series.Points)-1].Timestamp
	tsSpan := float64(endTS - startTS)
	valSpan := series.Max - series.Min
	usableW := w - 2*padX
	usableH := h - 2*padY

	var b strings.Builder
	for i, pt := range series.Points {
		var x float64
		if tsSpan > 0 {
			x = padX + float64(pt.Timestamp-startTS)/tsSpan*usableW
		} else {
			x = padX + float64(i)/float64(len(series.Points)-1)*usableW
		}
		var y float64
		if valSpan > 0 {
			y = padY + (1-(pt.Value-series.Min)/valSpan)*usableH
		} else {
			y = h / 2
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		_, _ = fmt.Fprintf(&b, "%.1f,%.1f", x, y)
	}
	return b.String()
}

func trmnlLayout(devices []TRMNLDevice) string {
	n := len(devices)
	switch {
	case n == 0:
		return "empty"
	case n == 1:
		return "single"
	case n == 2:
		return "pair"
	default:
		return "strip"
	}
}

func trmnlCardClass(devices []TRMNLDevice, idx int) string {
	if idx < 0 || idx >= len(devices) {
		return ""
	}
	if devices[idx].IsPortrait() {
		return "is-portrait"
	}
	return "is-landscape"
}

func trmnlBatteryTone(pct *int, volts *float64) string {
	if pct == nil {
		return ""
	}
	// KOReader reports placeholder 3.0V / 0% when voltage isn't available.
	if *pct == 0 && volts != nil && *volts <= 3.01 {
		return ""
	}
	switch {
	case *pct <= 10:
		return "crit"
	case *pct <= 25:
		return "warn"
	default:
		return "ok"
	}
}

func formatTRMNLUpdated(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04",
	} {
		var (
			t   time.Time
			err error
		)
		if strings.Contains(layout, "Z") || strings.Contains(layout, "07:00") {
			t, err = time.Parse(layout, s)
		} else {
			t, err = time.ParseInLocation(layout, s, time.Local)
		}
		if err == nil {
			now := time.Now()
			lt := t.Local()
			if lt.Year() == now.Year() && lt.YearDay() == now.YearDay() {
				return lt.Format("15:04")
			}
			return lt.Format("Jan 2, 15:04")
		}
	}
	return s
}

func visibleTRMNLPlugins(plugins []TRMNLPlugin, sensors []SensorStatus) []TRMNLPlugin {
	_ = sensors
	var out []TRMNLPlugin
	for _, p := range plugins {
		if p.Kind == pluginKindPlant {
			continue
		}
		if p.Weather == nil && p.MVG == nil && p.CFStats == nil && p.GooglePlay == nil {
			continue
		}
		out = append(out, p)
	}
	return out
}

func weatherRangeLeft(low, overallMin, overallMax int) template.CSS {
	span := overallMax - overallMin
	if span <= 0 {
		return template.CSS("0.0%")
	}
	pct := clampVal(float64(low-overallMin)/float64(span)*100.0, 0, 100)
	return template.CSS(fmt.Sprintf("%.1f%%", pct))
}

func weatherRangeWidth(low, high, overallMin, overallMax int) template.CSS {
	span := overallMax - overallMin
	if span <= 0 {
		return template.CSS("100.0%")
	}
	pct := clampVal(float64(high-low)/float64(span)*100.0, 6, 100)
	return template.CSS(fmt.Sprintf("%.1f%%", pct))
}

func barHeightPct(val, maxVal int) template.CSS {
	if maxVal <= 0 || val <= 0 {
		return template.CSS("4.0%")
	}
	pct := clampVal(float64(val)/float64(maxVal)*100.0, 6, 100)
	return template.CSS(fmt.Sprintf("%.1f%%", pct))
}

func barWidthInt(pct int) template.CSS {
	return template.CSS(fmt.Sprintf("%d%%", clampInt(pct, 0, 100)))
}

func formatSignedInt(p *int) string {
	if p == nil {
		return ""
	}
	if *p > 0 {
		return fmt.Sprintf("+%d", *p)
	}
	return strconv.Itoa(*p)
}

func deltaTone(p *int) string {
	if p == nil {
		return ""
	}
	if *p > 0 {
		return "ok"
	}
	if *p < 0 {
		return "warn"
	}
	return ""
}

func intVal(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func formatNumber(n int) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		if len(s) > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(s); i += 3 {
		b.WriteString(s[i : i+3])
		if i+3 < len(s) {
			b.WriteByte(',')
		}
	}
	return b.String()
}

func formatSunClock(raw string) string {
	s := strings.TrimSpace(raw)
	if _, clock, ok := strings.Cut(s, "T"); ok && len(clock) >= 5 {
		return clock[:5]
	}
	if len(s) >= 5 {
		return s[:5]
	}
	return s
}

func mvgDelayText(d MVGDeparture) string {
	if d.Cancelled {
		return "Cancelled"
	}
	if d.DelayMinutes != nil && *d.DelayMinutes > 0 {
		return fmt.Sprintf("+%dm", *d.DelayMinutes)
	}
	return "On time"
}

func mvgDelayTone(d MVGDeparture) string {
	if d.Cancelled {
		return "crit"
	}
	if d.DelayMinutes != nil && *d.DelayMinutes >= 5 {
		return "crit"
	}
	if d.DelayMinutes != nil && *d.DelayMinutes > 0 {
		return "warn"
	}
	return "ok"
}

func cfDailyMax(daily []CFDailyEntry) int {
	m := 1
	for _, d := range daily {
		if d.Visitors > m {
			m = d.Visitors
		}
	}
	return m
}

func gpDailyMax(daily []PlayDailyEntry) int {
	m := 1
	for _, d := range daily {
		if d.Installs > m {
			m = d.Installs
		}
		if d.Uninstalls > m {
			m = d.Uninstalls
		}
	}
	return m
}
