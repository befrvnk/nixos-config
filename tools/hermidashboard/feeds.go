package hermidashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultWeatherRefresh   = 300
	defaultTransitRefresh   = 60
	defaultAnalyticsRefresh = 900
	defaultFeedTimeout      = 8 * time.Second
	maxFeedResponseBytes    = 512 << 10
)

// FeedsConfig declaratively configures direct upstream data feeds so the
// dashboard does not depend on TRMNL plugins for Weather, Transit, or Analytics.
type FeedsConfig struct {
	Weather   *WeatherFeedConfig   `json:"weather,omitempty"`
	Transit   *TransitFeedConfig   `json:"transit,omitempty"`
	Analytics *AnalyticsFeedConfig `json:"analytics,omitempty"`
}

// WeatherFeedConfig configures direct polling of the DWD ICON forecast adapter.
type WeatherFeedConfig struct {
	URL            string `json:"url"`
	RefreshSeconds int    `json:"refresh_seconds,omitempty"`
}

// TransitFeedConfig configures direct polling of an MVG departures endpoint.
type TransitFeedConfig struct {
	Name           string `json:"name,omitempty"`
	URL            string `json:"url"`
	RefreshSeconds int    `json:"refresh_seconds,omitempty"`
}

// AnalyticsFeedConfig configures direct polling of public stats.json endpoints.
type AnalyticsFeedConfig struct {
	Sites          []string `json:"sites"`
	RefreshSeconds int      `json:"refresh_seconds,omitempty"`
}

// WeatherFeed wraps parsed weather data with its fetch timestamp.
type WeatherFeed struct {
	UpdatedAt string            `json:"updated_at,omitempty"`
	Data      WeatherPluginData `json:"data"`
}

// TransitFeed wraps parsed MVG departure data with stop name and fetch timestamp.
type TransitFeed struct {
	Name      string        `json:"name,omitempty"`
	UpdatedAt string        `json:"updated_at,omitempty"`
	Data      MVGPluginData `json:"data"`
}

// AnalyticsSnapshot groups website traffic and Google Play Console metrics.
type AnalyticsSnapshot struct {
	Websites   []CFStatsPluginData    `json:"websites,omitempty"`
	GooglePlay []GooglePlayPluginData `json:"google_play,omitempty"`
}

// DashboardFeeds bundles all categorized live dashboard feeds.
type DashboardFeeds struct {
	Weather   *WeatherFeed       `json:"weather,omitempty"`
	Transit   *TransitFeed       `json:"transit,omitempty"`
	Analytics *AnalyticsSnapshot `json:"analytics,omitempty"`
}

// AnalyticsCard represents one rendered card in the Web & App Analytics grid.
// Sites with both website and Google Play metrics are combined into a single
// wide card ("combined"); solo entries keep "website" or "google-play".
type AnalyticsCard struct {
	Kind       string
	Site       string
	Website    *CFStatsPluginData
	GooglePlay *GooglePlayPluginData
}

// FeedStore polls configured direct feeds in the background and caches their
// latest valid snapshots with stale-on-error fallback.
type FeedStore struct {
	cfg       *FeedsConfig
	client    *http.Client
	now       func() time.Time
	startOnce sync.Once

	mu         sync.RWMutex
	weather    *WeatherFeed
	transit    *TransitFeed
	websites   map[string]CFStatsPluginData
	googlePlay map[string]GooglePlayPluginData
}

func loadFeedsFile(path string) (*FeedsConfig, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read feeds file: %w", err)
	}
	var cfg FeedsConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("decode feeds file: %w", err)
	}
	return &cfg, nil
}

// NewFeedStore constructs a FeedStore for the given config. Returns nil when
// no feeds are configured.
func NewFeedStore(cfg *FeedsConfig, client *http.Client, now func() time.Time) *FeedStore {
	if cfg == nil {
		return nil
	}
	hasWeather := cfg.Weather != nil && strings.TrimSpace(cfg.Weather.URL) != ""
	hasTransit := cfg.Transit != nil && strings.TrimSpace(cfg.Transit.URL) != ""
	hasAnalytics := cfg.Analytics != nil && len(cfg.Analytics.Sites) > 0
	if !hasWeather && !hasTransit && !hasAnalytics {
		return nil
	}
	if client == nil {
		client = &http.Client{Timeout: defaultFeedTimeout}
	}
	if now == nil {
		now = time.Now
	}
	return &FeedStore{
		cfg:        cfg,
		client:     client,
		now:        now,
		websites:   make(map[string]CFStatsPluginData),
		googlePlay: make(map[string]GooglePlayPluginData),
	}
}

// Start launches independent polling goroutines for each configured feed.
func (fs *FeedStore) Start(ctx context.Context) {
	if fs == nil {
		return
	}
	fs.startOnce.Do(func() {
		if fs.cfg.Weather != nil && strings.TrimSpace(fs.cfg.Weather.URL) != "" {
			interval := refreshDuration(fs.cfg.Weather.RefreshSeconds, defaultWeatherRefresh)
			go fs.pollLoop(ctx, interval, fs.refreshWeather)
		}
		if fs.cfg.Transit != nil && strings.TrimSpace(fs.cfg.Transit.URL) != "" {
			interval := refreshDuration(fs.cfg.Transit.RefreshSeconds, defaultTransitRefresh)
			go fs.pollLoop(ctx, interval, fs.refreshTransit)
		}
		if fs.cfg.Analytics != nil && len(fs.cfg.Analytics.Sites) > 0 {
			interval := refreshDuration(fs.cfg.Analytics.RefreshSeconds, defaultAnalyticsRefresh)
			go fs.pollLoop(ctx, interval, fs.refreshAnalytics)
		}
	})
}

// RefreshNow fetches all configured feeds synchronously.
func (fs *FeedStore) RefreshNow(ctx context.Context) {
	if fs == nil {
		return
	}
	if fs.cfg.Weather != nil && strings.TrimSpace(fs.cfg.Weather.URL) != "" {
		fs.refreshWeather(ctx)
	}
	if fs.cfg.Transit != nil && strings.TrimSpace(fs.cfg.Transit.URL) != "" {
		fs.refreshTransit(ctx)
	}
	if fs.cfg.Analytics != nil && len(fs.cfg.Analytics.Sites) > 0 {
		fs.refreshAnalytics(ctx)
	}
}

func (fs *FeedStore) pollLoop(ctx context.Context, interval time.Duration, fn func(context.Context)) {
	fn(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fn(ctx)
		}
	}
}

func (fs *FeedStore) fetchJSON(ctx context.Context, targetURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "hermi-dashboard/1.0")
	req.Header.Set("Accept", "application/json")

	resp, err := fs.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedResponseBytes))
	if err != nil {
		return nil, err
	}
	return body, nil
}

func (fs *FeedStore) refreshWeather(ctx context.Context) {
	body, err := fs.fetchJSON(ctx, strings.TrimSpace(fs.cfg.Weather.URL))
	if err != nil {
		log.Printf("feed weather: %v", err)
		return
	}
	data, ok := parseWeatherPayload(body)
	if !ok {
		log.Printf("feed weather: unexpected payload shape")
		return
	}
	updatedAt := fs.now().UTC().Format(time.RFC3339)
	fs.mu.Lock()
	fs.weather = &WeatherFeed{UpdatedAt: updatedAt, Data: *data}
	fs.mu.Unlock()
}

func (fs *FeedStore) refreshTransit(ctx context.Context) {
	body, err := fs.fetchJSON(ctx, strings.TrimSpace(fs.cfg.Transit.URL))
	if err != nil {
		log.Printf("feed transit: %v", err)
		return
	}
	data, ok := parseMVGPayload(body)
	if !ok {
		log.Printf("feed transit: unexpected payload shape")
		return
	}
	name := strings.TrimSpace(fs.cfg.Transit.Name)
	if name == "" {
		name = "MVG Departures"
	}
	updatedAt := fs.now().UTC().Format(time.RFC3339)
	fs.mu.Lock()
	fs.transit = &TransitFeed{Name: name, UpdatedAt: updatedAt, Data: *data}
	fs.mu.Unlock()
}

func (fs *FeedStore) refreshAnalytics(ctx context.Context) {
	for _, rawURL := range fs.cfg.Analytics.Sites {
		u := strings.TrimSpace(rawURL)
		if u == "" {
			continue
		}
		body, err := fs.fetchJSON(ctx, u)
		if err != nil {
			log.Printf("feed analytics (%s): %v", u, err)
			continue
		}
		if cf, gp, ok := parseCFStatsPayload(body); ok {
			key := strings.ToLower(strings.TrimSpace(cf.Site))
			if key == "" {
				key = strings.ToLower(u)
			}
			fs.mu.Lock()
			fs.websites[key] = *cf
			if gp != nil {
				gpKey := strings.ToLower(strings.TrimSpace(gp.Site))
				if gpKey == "" {
					gpKey = key
				}
				fs.googlePlay[gpKey] = *gp
			}
			fs.mu.Unlock()
			continue
		}
		if gp, ok := parseGooglePlayPayload(body); ok {
			gpKey := strings.ToLower(strings.TrimSpace(gp.Site))
			if gpKey == "" {
				gpKey = strings.ToLower(u)
			}
			fs.mu.Lock()
			fs.googlePlay[gpKey] = *gp
			fs.mu.Unlock()
			continue
		}
		log.Printf("feed analytics (%s): unexpected payload shape", u)
	}
}

// Snapshot returns a copy of the latest cached direct feeds.
func (fs *FeedStore) Snapshot() DashboardFeeds {
	if fs == nil {
		return DashboardFeeds{}
	}
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	var out DashboardFeeds
	if fs.weather != nil {
		w := *fs.weather
		out.Weather = &w
	}
	if fs.transit != nil {
		t := *fs.transit
		out.Transit = &t
	}
	if len(fs.websites) > 0 || len(fs.googlePlay) > 0 {
		a := &AnalyticsSnapshot{}
		if len(fs.websites) > 0 {
			a.Websites = make([]CFStatsPluginData, 0, len(fs.websites))
			for _, w := range fs.websites {
				a.Websites = append(a.Websites, w)
			}
			sort.Slice(a.Websites, func(i, j int) bool {
				return strings.ToLower(a.Websites[i].Site) < strings.ToLower(a.Websites[j].Site)
			})
		}
		if len(fs.googlePlay) > 0 {
			a.GooglePlay = make([]GooglePlayPluginData, 0, len(fs.googlePlay))
			for _, gp := range fs.googlePlay {
				a.GooglePlay = append(a.GooglePlay, gp)
			}
			sort.Slice(a.GooglePlay, func(i, j int) bool {
				return strings.ToLower(a.GooglePlay[i].Site) < strings.ToLower(a.GooglePlay[j].Site)
			})
		}
		out.Analytics = a
	}
	return out
}

func refreshDuration(seconds, fallback int) time.Duration {
	if seconds <= 0 {
		seconds = fallback
	}
	return time.Duration(seconds) * time.Second
}

// mergeFeedsWithTRMNL prefers direct feeds and falls back to exported LaraPaper
// plugin snapshots only when a direct feed is unconfigured or not yet populated.
func mergeFeedsWithTRMNL(direct DashboardFeeds, plugins []TRMNLPlugin) DashboardFeeds {
	out := direct

	seenWeb := make(map[string]bool)
	seenGP := make(map[string]bool)
	if out.Analytics != nil {
		for _, w := range out.Analytics.Websites {
			seenWeb[strings.ToLower(strings.TrimSpace(w.Site))] = true
		}
		for _, gp := range out.Analytics.GooglePlay {
			seenGP[strings.ToLower(strings.TrimSpace(gp.Site))] = true
		}
	}

	var extraWeb []CFStatsPluginData
	var extraGP []GooglePlayPluginData

	for _, p := range plugins {
		switch p.Kind {
		case pluginKindWeather:
			if out.Weather == nil && p.Weather != nil {
				out.Weather = &WeatherFeed{
					UpdatedAt: p.DataUpdatedAt,
					Data:      *p.Weather,
				}
			}
		case pluginKindMVG:
			if out.Transit == nil && p.MVG != nil {
				name := strings.TrimSpace(p.Name)
				if name == "" {
					name = "MVG Departures"
				}
				out.Transit = &TransitFeed{
					Name:      name,
					UpdatedAt: p.DataUpdatedAt,
					Data:      *p.MVG,
				}
			}
		case pluginKindCFStats:
			if p.CFStats != nil {
				key := strings.ToLower(strings.TrimSpace(p.CFStats.Site))
				if !seenWeb[key] {
					seenWeb[key] = true
					extraWeb = append(extraWeb, *p.CFStats)
				}
			}
		case pluginKindGooglePlay:
			if p.GooglePlay != nil {
				key := strings.ToLower(strings.TrimSpace(p.GooglePlay.Site))
				if !seenGP[key] {
					seenGP[key] = true
					extraGP = append(extraGP, *p.GooglePlay)
				}
			}
		}
	}

	if len(extraWeb) > 0 || len(extraGP) > 0 {
		a := &AnalyticsSnapshot{}
		if out.Analytics != nil {
			a.Websites = append(a.Websites, out.Analytics.Websites...)
			a.GooglePlay = append(a.GooglePlay, out.Analytics.GooglePlay...)
		}
		a.Websites = append(a.Websites, extraWeb...)
		a.GooglePlay = append(a.GooglePlay, extraGP...)
		sort.Slice(a.Websites, func(i, j int) bool {
			return strings.ToLower(a.Websites[i].Site) < strings.ToLower(a.Websites[j].Site)
		})
		sort.Slice(a.GooglePlay, func(i, j int) bool {
			return strings.ToLower(a.GooglePlay[i].Site) < strings.ToLower(a.GooglePlay[j].Site)
		})
		out.Analytics = a
	}

	return out
}

// buildAnalyticsCards orders analytics cards so sites with both website and
// Google Play data share a single combined card first, followed by solo website
// and Google Play cards sorted alphabetically.
func buildAnalyticsCards(a *AnalyticsSnapshot) []AnalyticsCard {
	if a == nil || (len(a.Websites) == 0 && len(a.GooglePlay) == 0) {
		return nil
	}

	gpBySite := make(map[string]GooglePlayPluginData, len(a.GooglePlay))
	for _, gp := range a.GooglePlay {
		gpBySite[strings.ToLower(strings.TrimSpace(gp.Site))] = gp
	}

	var combined []AnalyticsCard
	var soloWeb []AnalyticsCard
	usedGP := make(map[string]bool)

	websites := append([]CFStatsPluginData(nil), a.Websites...)
	sort.Slice(websites, func(i, j int) bool {
		return strings.ToLower(websites[i].Site) < strings.ToLower(websites[j].Site)
	})

	for _, w := range websites {
		wc := w
		key := strings.ToLower(strings.TrimSpace(wc.Site))
		if gp, ok := gpBySite[key]; ok {
			gpc := gp
			usedGP[key] = true
			combined = append(combined, AnalyticsCard{
				Kind:       "combined",
				Site:       wc.Site,
				Website:    &wc,
				GooglePlay: &gpc,
			})
		} else {
			soloWeb = append(soloWeb, AnalyticsCard{Kind: "website", Site: wc.Site, Website: &wc})
		}
	}

	var soloGP []AnalyticsCard
	playList := append([]GooglePlayPluginData(nil), a.GooglePlay...)
	sort.Slice(playList, func(i, j int) bool {
		return strings.ToLower(playList[i].Site) < strings.ToLower(playList[j].Site)
	})
	for _, gp := range playList {
		key := strings.ToLower(strings.TrimSpace(gp.Site))
		if usedGP[key] {
			continue
		}
		gpc := gp
		soloGP = append(soloGP, AnalyticsCard{Kind: "google-play", Site: gpc.Site, GooglePlay: &gpc})
	}

	cards := make([]AnalyticsCard, 0, len(combined)+len(soloWeb)+len(soloGP))
	cards = append(cards, combined...)
	cards = append(cards, soloWeb...)
	cards = append(cards, soloGP...)
	return cards
}
