// Package lpweather translates Open-Meteo DWD ICON forecast responses into the
// JSON schema expected by the TRMNL LP Weather recipe so LaraPaper can render
// LP Weather directly from DWD ICON without depending on lucasp.net.
package lpweather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultUpstreamBaseURL is Open-Meteo's DWD ICON endpoint (ICON-D2/EU/Global).
	DefaultUpstreamBaseURL = "https://api.open-meteo.com/v1/dwd-icon"
	defaultHours           = 25
	maxHours               = 72
	defaultDays            = 6
	maxDays                = 7
	defaultCacheTTL        = 10 * time.Minute
	providerName           = "open-meteo-dwd-icon"
)

// Place describes the displayed location metadata in LP Weather responses.
type Place struct {
	Name        string  `json:"name"`
	Admin1      string  `json:"admin1"`
	Country     string  `json:"country"`
	CountryCode string  `json:"country_code"`
	Latitude    float64 `json:"latitude"`
	Longitude   float64 `json:"longitude"`
}

// Config configures the LP Weather DWD HTTP adapter.
type Config struct {
	UpstreamBaseURL string
	DefaultPlace    Place
	CacheTTL        time.Duration
	HTTPClient      *http.Client
	Now             func() time.Time
}

// ForecastResponse matches the JSON contract consumed by LP Weather's template.
type ForecastResponse struct {
	Current CurrentWeather `json:"current"`
	Hourly  HourlyForecast `json:"hourly"`
	Daily   DailyForecast  `json:"daily"`
	Meta    Meta           `json:"meta"`
	Place   Place          `json:"place"`
}

type CurrentWeather struct {
	Time                string  `json:"time"`
	Temperature         int     `json:"temperature"`
	ApparentTemperature int     `json:"apparent_temperature"`
	RelativeHumidity    int     `json:"relative_humidity"`
	Precipitation       float64 `json:"precipitation"`
	Condition           string  `json:"condition"`
	IconClass           string  `json:"icon_class"`
	WindSpeed           int     `json:"wind_speed"`
	WindDirectionDeg    int     `json:"wind_direction_deg"`
	WindDirection       string  `json:"wind_direction"`
	IsDay               bool    `json:"is_day"`
}

type HourlyForecast struct {
	Entries []HourlyEntry `json:"entries"`
}

type HourlyEntry struct {
	Time                     string `json:"time"`
	Label                    string `json:"label"`
	Temperature              int    `json:"temperature"`
	PrecipitationProbability int    `json:"precipitation_probability"`
	IconClass                string `json:"icon_class"`
	IsDay                    bool   `json:"is_day"`
}

type DailyForecast struct {
	Entries []DailyEntry `json:"entries"`
}

type DailyEntry struct {
	Date                     string `json:"date"`
	High                     int    `json:"high"`
	Low                      int    `json:"low"`
	Condition                string `json:"condition"`
	IconClass                string `json:"icon_class"`
	PrecipitationProbability int    `json:"precipitation_probability"`
	Sunrise                  string `json:"sunrise"`
	Sunset                   string `json:"sunset"`
}

type Meta struct {
	Cache             string `json:"cache"`
	Provider          string `json:"provider"`
	RequestedProvider string `json:"requested_provider"`
	FetchedAt         string `json:"fetched_at"`
	DataTime          string `json:"data_time"`
	ServedAt          string `json:"served_at"`
	AgeSeconds        int    `json:"age_seconds"`
	TimeFormat        string `json:"time_format"`
	AbbreviateDays    bool   `json:"abbreviate_days"`
}

type openMeteoResponse struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Current   struct {
		Time                string  `json:"time"`
		Temperature2m       float64 `json:"temperature_2m"`
		ApparentTemperature float64 `json:"apparent_temperature"`
		RelativeHumidity2m  float64 `json:"relative_humidity_2m"`
		Precipitation       float64 `json:"precipitation"`
		WeatherCode         int     `json:"weather_code"`
		WindSpeed10m        float64 `json:"wind_speed_10m"`
		WindDirection10m    float64 `json:"wind_direction_10m"`
		IsDay               int     `json:"is_day"`
	} `json:"current"`
	Hourly struct {
		Time                     []string   `json:"time"`
		Temperature2m            []float64  `json:"temperature_2m"`
		PrecipitationProbability []*float64 `json:"precipitation_probability"`
		WeatherCode              []int      `json:"weather_code"`
		IsDay                    []int      `json:"is_day"`
	} `json:"hourly"`
	Daily struct {
		Time                        []string   `json:"time"`
		WeatherCode                 []int      `json:"weather_code"`
		Temperature2mMax            []float64  `json:"temperature_2m_max"`
		Temperature2mMin            []float64  `json:"temperature_2m_min"`
		PrecipitationProbabilityMax []*float64 `json:"precipitation_probability_max"`
		Sunrise                     []string   `json:"sunrise"`
		Sunset                      []string   `json:"sunset"`
	} `json:"daily"`
}

type queryParams struct {
	lat            float64
	lon            float64
	units          string
	hours          int
	days           int
	timeFormat     string
	abbreviateDays bool
	timezone       string
	place          Place
}

type cacheEntry struct {
	resp      ForecastResponse
	fetchedAt time.Time
}

// Server serves LP Weather compatible endpoints backed by Open-Meteo DWD ICON.
type Server struct {
	cfg   Config
	mu    sync.Mutex
	cache map[string]cacheEntry
}

// NewServer creates a Server with sensible defaults for unset Config fields.
func NewServer(cfg Config) *Server {
	if cfg.UpstreamBaseURL == "" {
		cfg.UpstreamBaseURL = DefaultUpstreamBaseURL
	}
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = defaultCacheTTL
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Server{
		cfg:   cfg,
		cache: make(map[string]cacheEntry),
	}
}

// Handler returns an http.Handler serving /api/v2/forecast and /healthz.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/api/v2/forecast", s.handleForecast)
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

func (s *Server) handleForecast(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	params, err := parseQuery(r.URL.Query(), s.cfg.DefaultPlace)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	resp, err := s.getForecast(r.Context(), params)
	if err != nil {
		http.Error(w, "upstream weather fetch failed: "+err.Error(), http.StatusBadGateway)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) getForecast(ctx context.Context, params queryParams) (ForecastResponse, error) {
	now := s.cfg.Now().UTC()
	key := cacheKey(params)

	s.mu.Lock()
	cached, hasCached := s.cache[key]
	s.mu.Unlock()

	if hasCached && now.Sub(cached.fetchedAt) < s.cfg.CacheTTL {
		resp := cached.resp
		resp.Meta.Cache = "fresh_hit"
		resp.Meta.ServedAt = now.Format(time.RFC3339)
		resp.Meta.AgeSeconds = int(math.Max(0, now.Sub(cached.fetchedAt).Seconds()))
		return resp, nil
	}

	raw, err := s.fetchUpstream(ctx, params)
	if err != nil {
		if hasCached {
			resp := cached.resp
			resp.Meta.Cache = "stale_fallback"
			resp.Meta.ServedAt = now.Format(time.RFC3339)
			resp.Meta.AgeSeconds = int(math.Max(0, now.Sub(cached.fetchedAt).Seconds()))
			return resp, nil
		}
		return ForecastResponse{}, err
	}

	resp, err := transform(raw, params, now)
	if err != nil {
		return ForecastResponse{}, err
	}

	s.mu.Lock()
	s.cache[key] = cacheEntry{resp: resp, fetchedAt: now}
	s.mu.Unlock()

	return resp, nil
}

func (s *Server) fetchUpstream(ctx context.Context, params queryParams) (openMeteoResponse, error) {
	u, err := url.Parse(s.cfg.UpstreamBaseURL)
	if err != nil {
		return openMeteoResponse{}, fmt.Errorf("invalid upstream URL: %w", err)
	}

	q := u.Query()
	q.Set("latitude", strconv.FormatFloat(params.lat, 'f', 4, 64))
	q.Set("longitude", strconv.FormatFloat(params.lon, 'f', 4, 64))
	q.Set("timezone", params.timezone)
	q.Set("forecast_days", strconv.Itoa(max(params.days, 4)))
	q.Set("current", strings.Join([]string{
		"temperature_2m",
		"apparent_temperature",
		"relative_humidity_2m",
		"precipitation",
		"weather_code",
		"wind_speed_10m",
		"wind_direction_10m",
		"is_day",
	}, ","))
	q.Set("hourly", strings.Join([]string{
		"temperature_2m",
		"precipitation_probability",
		"weather_code",
		"is_day",
	}, ","))
	q.Set("daily", strings.Join([]string{
		"weather_code",
		"temperature_2m_max",
		"temperature_2m_min",
		"precipitation_probability_max",
		"sunrise",
		"sunset",
	}, ","))
	if params.units == "imperial" {
		q.Set("temperature_unit", "fahrenheit")
		q.Set("wind_speed_unit", "mph")
		q.Set("precipitation_unit", "inch")
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return openMeteoResponse{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "hermi-lp-weather-dwd/1.0")

	res, err := s.cfg.HTTPClient.Do(req)
	if err != nil {
		return openMeteoResponse{}, err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return openMeteoResponse{}, fmt.Errorf("status %d: %s", res.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed openMeteoResponse
	if err := json.NewDecoder(res.Body).Decode(&parsed); err != nil {
		return openMeteoResponse{}, fmt.Errorf("decode open-meteo json: %w", err)
	}
	return parsed, nil
}

func parseQuery(q url.Values, defaultPlace Place) (queryParams, error) {
	lat := defaultPlace.Latitude
	lon := defaultPlace.Longitude
	hasCoords := lat != 0 || lon != 0

	if latStr, lonStr := strings.TrimSpace(q.Get("latitude")), strings.TrimSpace(q.Get("longitude")); latStr != "" && lonStr != "" {
		parsedLat, err := strconv.ParseFloat(latStr, 64)
		if err != nil {
			return queryParams{}, fmt.Errorf("invalid latitude %q", latStr)
		}
		parsedLon, err := strconv.ParseFloat(lonStr, 64)
		if err != nil {
			return queryParams{}, fmt.Errorf("invalid longitude %q", lonStr)
		}
		lat, lon, hasCoords = parsedLat, parsedLon, true
	} else if placeStr := strings.TrimSpace(q.Get("place")); placeStr != "" {
		if parsedLat, parsedLon, ok := parseLatLon(placeStr); ok {
			lat, lon, hasCoords = parsedLat, parsedLon, true
		}
	}

	if !hasCoords || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return queryParams{}, errors.New("valid latitude and longitude are required (via latitude/longitude, place='lat, lon', or server defaults)")
	}

	units := strings.ToLower(strings.TrimSpace(q.Get("units")))
	if units != "imperial" {
		units = "metric"
	}

	hours := parseClampedInt(q.Get("hours"), defaultHours, 1, maxHours)
	days := parseClampedInt(q.Get("days"), defaultDays, 1, maxDays)

	timeFormat := strings.ToLower(strings.TrimSpace(q.Get("time_format")))
	if timeFormat != "12h" {
		timeFormat = "24h"
	}

	abbrevRaw := strings.ToLower(strings.TrimSpace(q.Get("abbreviate_days")))
	abbreviateDays := abbrevRaw == "yes" || abbrevRaw == "true" || abbrevRaw == "1"

	// LP Weather's default recipe URL passes tz=UTC even for non-UTC places and
	// expects the backend to resolve local time from coordinates.
	tz := strings.TrimSpace(q.Get("tz"))
	if tz == "" || strings.EqualFold(tz, "UTC") || strings.EqualFold(tz, "auto") {
		tz = "auto"
	}

	place := defaultPlace
	place.Latitude = math.Round(lat*1000) / 1000
	place.Longitude = math.Round(lon*1000) / 1000
	if name := strings.TrimSpace(q.Get("place_name")); name != "" {
		place.Name = name
	} else if place.Name == "" {
		place.Name = fmt.Sprintf("%.3f, %.3f", lat, lon)
	}

	return queryParams{
		lat:            lat,
		lon:            lon,
		units:          units,
		hours:          hours,
		days:           days,
		timeFormat:     timeFormat,
		abbreviateDays: abbreviateDays,
		timezone:       tz,
		place:          place,
	}, nil
}

func parseLatLon(s string) (float64, float64, bool) {
	parts := strings.Split(s, ",")
	if len(parts) != 2 {
		return 0, 0, false
	}
	lat, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	lon, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return lat, lon, true
}

func parseClampedInt(raw string, fallback, minVal, maxVal int) int {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return fallback
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func cacheKey(p queryParams) string {
	return fmt.Sprintf("%.4f|%.4f|%s|%d|%d|%s|%t|%s|%s",
		p.lat, p.lon, p.units, p.hours, p.days, p.timeFormat, p.abbreviateDays, p.timezone, p.place.Name)
}

func transform(raw openMeteoResponse, params queryParams, now time.Time) (ForecastResponse, error) {
	if raw.Current.Time == "" {
		return ForecastResponse{}, errors.New("open-meteo response missing current.time")
	}

	current := CurrentWeather{
		Time:                raw.Current.Time,
		Temperature:         int(math.Round(raw.Current.Temperature2m)),
		ApparentTemperature: int(math.Round(raw.Current.ApparentTemperature)),
		RelativeHumidity:    int(math.Round(raw.Current.RelativeHumidity2m)),
		Precipitation:       math.Round(raw.Current.Precipitation*10) / 10,
		Condition:           wmoCondition(raw.Current.WeatherCode),
		IconClass:           wmoIconClass(raw.Current.WeatherCode, raw.Current.IsDay != 0),
		WindSpeed:           int(math.Round(raw.Current.WindSpeed10m)),
		WindDirectionDeg:    int(math.Round(raw.Current.WindDirection10m)),
		WindDirection:       compassDirection(raw.Current.WindDirection10m),
		IsDay:               raw.Current.IsDay != 0,
	}

	hourlyEntries := buildHourlyEntries(raw, params)
	dailyEntries := buildDailyEntries(raw, params)

	nowStr := now.UTC().Format(time.RFC3339)
	return ForecastResponse{
		Current: current,
		Hourly:  HourlyForecast{Entries: hourlyEntries},
		Daily:   DailyForecast{Entries: dailyEntries},
		Meta: Meta{
			Cache:             "miss",
			Provider:          providerName,
			RequestedProvider: providerName,
			FetchedAt:         nowStr,
			DataTime:          raw.Current.Time,
			ServedAt:          nowStr,
			AgeSeconds:        0,
			TimeFormat:        params.timeFormat,
			AbbreviateDays:    params.abbreviateDays,
		},
		Place: params.place,
	}, nil
}

func buildHourlyEntries(raw openMeteoResponse, params queryParams) []HourlyEntry {
	n := min(len(raw.Hourly.Time), len(raw.Hourly.Temperature2m), len(raw.Hourly.WeatherCode), len(raw.Hourly.IsDay))
	if n == 0 {
		return []HourlyEntry{}
	}

	startHour := truncateToHour(raw.Current.Time)
	startIdx := 0
	for i := 0; i < n; i++ {
		if raw.Hourly.Time[i] >= startHour {
			startIdx = i
			break
		}
	}

	endIdx := min(startIdx+params.hours, n)
	entries := make([]HourlyEntry, 0, endIdx-startIdx)
	for i := startIdx; i < endIdx; i++ {
		precipProb := 0
		if i < len(raw.Hourly.PrecipitationProbability) && raw.Hourly.PrecipitationProbability[i] != nil {
			precipProb = int(math.Round(*raw.Hourly.PrecipitationProbability[i]))
		}
		entries = append(entries, HourlyEntry{
			Time:                     raw.Hourly.Time[i],
			Label:                    formatHourLabel(raw.Hourly.Time[i], params.timeFormat),
			Temperature:              int(math.Round(raw.Hourly.Temperature2m[i])),
			PrecipitationProbability: precipProb,
			IconClass:                wmoIconClass(raw.Hourly.WeatherCode[i], raw.Hourly.IsDay[i] != 0),
			IsDay:                    raw.Hourly.IsDay[i] != 0,
		})
	}
	return entries
}

func buildDailyEntries(raw openMeteoResponse, params queryParams) []DailyEntry {
	n := min(
		len(raw.Daily.Time),
		len(raw.Daily.WeatherCode),
		len(raw.Daily.Temperature2mMax),
		len(raw.Daily.Temperature2mMin),
		len(raw.Daily.Sunrise),
		len(raw.Daily.Sunset),
		params.days,
	)
	entries := make([]DailyEntry, 0, n)
	for i := 0; i < n; i++ {
		precipProb := 0
		if i < len(raw.Daily.PrecipitationProbabilityMax) && raw.Daily.PrecipitationProbabilityMax[i] != nil {
			precipProb = int(math.Round(*raw.Daily.PrecipitationProbabilityMax[i]))
		}
		entries = append(entries, DailyEntry{
			Date:                     raw.Daily.Time[i],
			High:                     int(math.Round(raw.Daily.Temperature2mMax[i])),
			Low:                      int(math.Round(raw.Daily.Temperature2mMin[i])),
			Condition:                wmoCondition(raw.Daily.WeatherCode[i]),
			IconClass:                wmoIconClass(raw.Daily.WeatherCode[i], true),
			PrecipitationProbability: precipProb,
			Sunrise:                  raw.Daily.Sunrise[i],
			Sunset:                   raw.Daily.Sunset[i],
		})
	}
	return entries
}

func truncateToHour(iso string) string {
	// "2026-12-23T15:30" -> "2026-12-23T15:00"
	if len(iso) >= 13 {
		return iso[:13] + ":00"
	}
	return iso
}

func formatHourLabel(iso, timeFormat string) string {
	_, clock, ok := strings.Cut(iso, "T")
	if !ok || len(clock) < 5 {
		return iso
	}
	hhmm := clock[:5]
	if timeFormat != "12h" {
		return hhmm
	}
	h, err := strconv.Atoi(hhmm[:2])
	if err != nil {
		return hhmm
	}
	suffix := "AM"
	if h >= 12 {
		suffix = "PM"
	}
	h12 := h % 12
	if h12 == 0 {
		h12 = 12
	}
	return fmt.Sprintf("%d %s", h12, suffix)
}

func wmoIconClass(code int, isDay bool) string {
	switch code {
	case 0:
		if isDay {
			return "wi-day-sunny"
		}
		return "wi-night-clear"
	case 1:
		if isDay {
			return "wi-day-sunny-overcast"
		}
		return "wi-night-partly-cloudy"
	case 2:
		if isDay {
			return "wi-day-cloudy"
		}
		return "wi-night-cloudy"
	default:
		return "wi-wmo4680-" + strconv.Itoa(code)
	}
}

func wmoCondition(code int) string {
	switch code {
	case 0:
		return "Clear"
	case 1:
		return "Mainly Clear"
	case 2:
		return "Partly Cloudy"
	case 3:
		return "Overcast"
	case 45:
		return "Fog"
	case 48:
		return "Rime Fog"
	case 51:
		return "Light Drizzle"
	case 53:
		return "Drizzle"
	case 55:
		return "Dense Drizzle"
	case 56:
		return "Freezing Drizzle"
	case 57:
		return "Dense Freezing Drizzle"
	case 61:
		return "Rain"
	case 63:
		return "Moderate Rain"
	case 65:
		return "Heavy Rain"
	case 66:
		return "Freezing Rain"
	case 67:
		return "Heavy Freezing Rain"
	case 71:
		return "Light Snow"
	case 73:
		return "Snow"
	case 75:
		return "Heavy Snow"
	case 77:
		return "Snow Grains"
	case 80:
		return "Rain Showers"
	case 81:
		return "Moderate Showers"
	case 82:
		return "Heavy Showers"
	case 85:
		return "Snow Showers"
	case 86:
		return "Heavy Snow Showers"
	case 95:
		return "Thunderstorm"
	case 96, 99:
		return "Severe Thunderstorm"
	default:
		return "Unknown"
	}
}

func compassDirection(deg float64) string {
	dirs := [16]string{
		"N", "NNE", "NE", "ENE",
		"E", "ESE", "SE", "SSE",
		"S", "SSW", "SW", "WSW",
		"W", "WNW", "NW", "NNW",
	}
	norm := math.Mod(math.Mod(deg, 360)+360, 360)
	idx := int(math.Round(norm/22.5)) % 16
	return dirs[idx]
}
