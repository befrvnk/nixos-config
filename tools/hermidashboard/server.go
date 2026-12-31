package hermidashboard

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed templates/index.html
var indexHTML string

var validHostnameRe = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)

// Server caches host snapshots and serves the dashboard HTML, JSON API, and healthz endpoint.
type Server struct {
	cfg  Config
	tmpl *template.Template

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
	Services []serviceView
	CPUUsage string
	CPUTemp  string
	TempTone string
}

// NewServer constructs a Server with normalized defaults and parsed template.
func NewServer(cfg Config) *Server {
	cfg = normalizeConfig(cfg)
	tmpl := template.Must(template.New("index.html").Funcs(template.FuncMap{
		"deref": func(p *float64) float64 {
			if p == nil {
				return 0
			}
			return *p
		},
		"formatBytes": formatBytes,
		"formatPct":   func(v float64) string { return fmt.Sprintf("%.1f%%", v) },
		"formatLoad":  func(v float64) string { return fmt.Sprintf("%.2f", v) },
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
		"usageTone": usageTone,
	}).Parse(indexHTML))

	return &Server{
		cfg:  cfg,
		tmpl: tmpl,
	}
}

// Start runs an immediate collection, a quick follow-up so CPU usage populates
// right after startup, and then polls on PollInterval until ctx is canceled.
func (s *Server) Start(ctx context.Context) {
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

// Handler returns the HTTP handler for /, /api/stats, and /healthz.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/api/stats", s.handleStats)
	mux.HandleFunc("/", s.handleIndex)
	return mux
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

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	snap := s.snapshot()
	linkHost := sanitizeRequestHost(r.Host, s.cfg.DefaultHost)
	services := make([]serviceView, 0, len(snap.Services))
	for _, svc := range snap.Services {
		sv := serviceView{ServiceStatus: svc}
		if svc.Linkable {
			sv.URL = fmt.Sprintf("http://%s:%d", linkHost, svc.Port)
		}
		services = append(services, sv)
	}

	cpuUsage := "—"
	if snap.CPU.UsagePercent != nil {
		cpuUsage = fmt.Sprintf("%.1f%%", *snap.CPU.UsagePercent)
	}
	cpuTemp := "n/a"
	tempTone := "ok"
	if snap.CPU.TempC != nil {
		cpuTemp = fmt.Sprintf("%.1f °C", *snap.CPU.TempC)
		tempTone = temperatureTone(*snap.CPU.TempC)
	}

	data := pageData{
		Snapshot: snap,
		Services: services,
		CPUUsage: cpuUsage,
		CPUTemp:  cpuTemp,
		TempTone: tempTone,
	}

	setSecurityHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_ = s.tmpl.Execute(w, data)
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
