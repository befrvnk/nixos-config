package hermidashboard

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	devProxyTimeout       = 5 * time.Second
	maxDevSnapshotBytes   = 4 << 20
	maxDevProxyAssetBytes = 8 << 20
)

func (s *Server) devHTTPClient() *http.Client {
	if s.cfg.FeedHTTPClient != nil {
		return s.cfg.FeedHTTPClient
	}
	return &http.Client{Timeout: devProxyTimeout}
}

func (s *Server) collectFromFixture() (Snapshot, bool) {
	data, err := os.ReadFile(s.cfg.FixtureFile)
	if err != nil {
		log.Printf("fixture read (%s): %v", s.cfg.FixtureFile, err)
		return s.snapshot(), true
	}
	var snap Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		log.Printf("fixture decode (%s): %v", s.cfg.FixtureFile, err)
		return s.snapshot(), true
	}
	if snap.CollectedAt.IsZero() {
		snap.CollectedAt = s.cfg.Now().UTC()
	}
	return snap, true
}

func (s *Server) collectFromProxy(ctx context.Context) (Snapshot, bool) {
	target := strings.TrimRight(s.cfg.ProxyHermiURL, "/") + "/api/stats"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		log.Printf("proxy request (%s): %v", target, err)
		return s.snapshot(), true
	}
	req.Header.Set("User-Agent", "hermi-dashboard-dev/1.0")
	req.Header.Set("Accept", "application/json")

	resp, err := s.devHTTPClient().Do(req)
	if err != nil {
		log.Printf("proxy fetch (%s): %v", target, err)
		return s.snapshot(), true
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		log.Printf("proxy fetch (%s): HTTP %d", target, resp.StatusCode)
		return s.snapshot(), true
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDevSnapshotBytes))
	if err != nil {
		log.Printf("proxy read (%s): %v", target, err)
		return s.snapshot(), true
	}
	var snap Snapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		log.Printf("proxy decode (%s): %v", target, err)
		return s.snapshot(), true
	}
	if snap.CollectedAt.IsZero() {
		snap.CollectedAt = s.cfg.Now().UTC()
	}
	return snap, true
}

func (s *Server) proxyGET(w http.ResponseWriter, r *http.Request, upstreamPath string) {
	target := strings.TrimRight(s.cfg.ProxyHermiURL, "/") + upstreamPath
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		http.Error(w, "bad proxy request", http.StatusBadGateway)
		return
	}
	req.Header.Set("User-Agent", "hermi-dashboard-dev/1.0")

	resp, err := s.devHTTPClient().Do(req)
	if err != nil {
		log.Printf("proxy GET (%s): %v", target, err)
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, io.LimitReader(resp.Body, maxDevProxyAssetBytes))
}
