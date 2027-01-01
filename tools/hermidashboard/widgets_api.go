package hermidashboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// WidgetFragment holds one rendered dashboard section partial and its content hash.
type WidgetFragment struct {
	ID        string `json:"id"`
	Hash      string `json:"hash"`
	Visible   bool   `json:"visible"`
	Unchanged bool   `json:"unchanged,omitempty"`
	HTML      string `json:"html,omitempty"`
}

// WidgetsAPIResponse is returned by GET /api/widgets for incremental SSR updates.
type WidgetsAPIResponse struct {
	Host          string           `json:"host"`
	CollectedAt   string           `json:"collected_at"`
	Generation    string           `json:"generation"`
	RebootPending bool             `json:"reboot_pending"`
	Window        string           `json:"window"`
	HWWindow      string           `json:"hw_window,omitempty"`
	Sections      []WidgetFragment `json:"sections"`
}

func (s *Server) loadTemplates() (*template.Template, string, error) {
	if s.cfg.DevAssetsDir == "" {
		return s.tmpl, s.assetVersion, nil
	}

	rawIndex, err := os.ReadFile(filepath.Join(s.cfg.DevAssetsDir, "index.html"))
	if err != nil {
		return nil, "", fmt.Errorf("read dev index.html: %w", err)
	}

	tmpl := template.New("index.html").Funcs(dashboardTemplateFuncs())

	widgetMatches, _ := filepath.Glob(filepath.Join(s.cfg.DevAssetsDir, "widgets", "*.html"))
	if len(widgetMatches) > 0 {
		for _, path := range widgetMatches {
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil, "", fmt.Errorf("read dev widget %s: %w", filepath.Base(path), err)
			}
			if _, err := tmpl.Parse(string(raw)); err != nil {
				return nil, "", fmt.Errorf("parse dev widget %s: %w", filepath.Base(path), err)
			}
		}
	} else {
		// Allow minimal dev asset dirs (such as tests overriding only index.html)
		// to reuse embedded widget templates.
		entries, err := fs.ReadDir(webAssets, "web/widgets")
		if err != nil {
			return nil, "", fmt.Errorf("read embedded widgets dir: %w", err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".html") {
				continue
			}
			raw, err := fs.ReadFile(webAssets, "web/widgets/"+entry.Name())
			if err != nil {
				return nil, "", fmt.Errorf("read embedded widget %s: %w", entry.Name(), err)
			}
			if _, err := tmpl.Parse(string(raw)); err != nil {
				return nil, "", fmt.Errorf("parse embedded widget %s: %w", entry.Name(), err)
			}
		}
	}

	if _, err := tmpl.Parse(string(rawIndex)); err != nil {
		return nil, "", fmt.Errorf("parse dev index.html: %w", err)
	}
	return tmpl, fmt.Sprintf("dev-%d", s.cfg.Now().UnixNano()), nil
}

func (s *Server) buildPageData(r *http.Request, activeWindow, activeHWWindow string) pageData {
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

	if activeWindow == "" {
		if len(snap.Sensors) > 0 && snap.Sensors[0].DefaultWindow != "" {
			activeWindow = snap.Sensors[0].DefaultWindow
		} else {
			activeWindow = "24h"
		}
	}

	if activeHWWindow == "" {
		activeHWWindow = "1h"
	}

	return pageData{
		Snapshot:       snap,
		Services:       services,
		CPUUsage:       cpuUsage,
		CPUTemp:        cpuTemp,
		TempTone:       tempTone,
		ActiveWindow:   activeWindow,
		ActiveHWWindow: activeHWWindow,
		IsDevMode:      s.cfg.DevAssetsDir != "",
	}
}

func renderWidget(tmpl *template.Template, w Widget, data pageData) (string, string, error) {
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, w.TemplateName(), data); err != nil {
		return "", "", err
	}
	html := buf.String()
	sum := sha256.Sum256(buf.Bytes())
	return html, hex.EncodeToString(sum[:])[:12], nil
}

func parseHashesParam(raw string) map[string]string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	out := make(map[string]string)
	for _, pair := range strings.Split(raw, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(pair), ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

func (s *Server) handleWidgets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	window, ok := parsePlantWindowParam(r.URL.Query().Get("window"))
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "invalid window; use 24h, 7d, or 30d")
		return
	}
	hwWindow, ok := parseHardwareWindowParam(r.URL.Query().Get("hw_window"))
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "invalid hw_window; use 1h, 6h, or 24h")
		return
	}

	tmpl, _, err := s.loadTemplates()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	data := s.buildPageData(r, window, hwWindow)
	clientHashes := parseHashesParam(r.URL.Query().Get("hashes"))
	widgets := s.registry.Widgets()
	fragments := make([]WidgetFragment, 0, len(widgets))

	for _, widget := range widgets {
		html, hash, err := renderWidget(tmpl, widget, data)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("render %s: %v", widget.ID(), err))
			return
		}
		frag := WidgetFragment{
			ID:      widget.ID(),
			Hash:    hash,
			Visible: widget.Visible(data),
		}
		if clientHashes[widget.ID()] == hash {
			frag.Unchanged = true
		} else {
			frag.HTML = html
		}
		fragments = append(fragments, frag)
	}

	resp := WidgetsAPIResponse{
		Host:          data.Host,
		CollectedAt:   data.CollectedAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
		Generation:    data.System.Generation,
		RebootPending: data.System.RebootPending,
		Window:        data.ActiveWindow,
		HWWindow:      data.ActiveHWWindow,
		Sections:      fragments,
	}

	setSecurityHeaders(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleDesignSystem(w http.ResponseWriter, r *http.Request) {
	if s.cfg.DevAssetsDir == "" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	raw, err := os.ReadFile(filepath.Join(s.cfg.DevAssetsDir, "design_system.html"))
	if err != nil {
		http.Error(w, fmt.Sprintf("read design_system.html: %v", err), http.StatusNotFound)
		return
	}
	parsed, err := template.New("design_system.html").Funcs(dashboardTemplateFuncs()).Parse(string(raw))
	if err != nil {
		http.Error(w, fmt.Sprintf("parse design_system.html: %v", err), http.StatusInternalServerError)
		return
	}

	setSecurityHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_ = parsed.Execute(w, struct {
		AssetVersion string
	}{
		AssetVersion: fmt.Sprintf("dev-%d", s.cfg.Now().UnixNano()),
	})
}
