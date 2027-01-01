package hermidashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	pluginKindWeather    = "lp-weather"
	pluginKindMVG        = "mvg-munich"
	pluginKindCFStats    = "cf-stats"
	pluginKindGooglePlay = "google-play-stats"
	pluginKindPlant      = "plant-monitor"

	// Never select or export polling_url, polling_header, polling_body,
	// configuration, or arbitrary raw JSON payloads.
	defaultPluginsSQLiteQuery = `SELECT
  p.id AS id,
  COALESCE(NULLIF(TRIM(p.name), ''), 'Plugin #' || p.id) AS name,
  COALESCE(p.trmnlp_id, '') AS trmnlp_id,
  COALESCE(p.data_strategy, '') AS data_strategy,
  COALESCE(p.data_stale_minutes, 0) AS refresh_interval,
  COALESCE(p.data_payload_updated_at, '') AS data_updated_at,
  CASE
    WHEN INSTR(COALESCE(p.render_markup, ''), 'gps-header') > 0 THEN 'google-play-stats'
    WHEN INSTR(COALESCE(p.render_markup, ''), 'cfs-header') > 0 THEN 'cf-stats'
    WHEN INSTR(COALESCE(p.render_markup, ''), 'lpw-hero') > 0 THEN 'lp-weather'
    WHEN INSTR(COALESCE(p.render_markup, ''), 'realtimeDepartureTime') > 0 THEN 'mvg-munich'
    WHEN INSTR(COALESCE(p.render_markup, ''), 'moisture_percent') > 0 OR INSTR(COALESCE(p.polling_url, ''), '/api/plants/') > 0 THEN 'plant-monitor'
    ELSE ''
  END AS markup_hint,
  COALESCE(
    (SELECT GROUP_CONCAT(DISTINCT d.name)
     FROM playlist_items pi
     JOIN playlists pl ON pl.id = pi.playlist_id
     JOIN devices d ON d.id = pl.device_id
     WHERE pi.plugin_id = p.id AND pi.is_active = 1 AND pl.is_active = 1),
    ''
  ) AS assigned_devices,
  COALESCE(p.data_payload, '') AS data_payload
FROM plugins p
WHERE COALESCE(p.plugin_type, 'recipe') = 'recipe'
  AND p.data_payload IS NOT NULL
  AND TRIM(p.data_payload) != ''
  AND TRIM(p.data_payload) != 'null'
ORDER BY p.id ASC;`
)

// TRMNLPlugin holds sanitized, whitelisted data extracted from a LaraPaper plugin.
type TRMNLPlugin struct {
	ID              int                   `json:"id"`
	Name            string                `json:"name"`
	Kind            string                `json:"kind"`
	TRMNLPID        string                `json:"trmnlp_id,omitempty"`
	AssignedDevices []string              `json:"assigned_devices,omitempty"`
	RefreshInterval int                   `json:"refresh_interval,omitempty"`
	DataUpdatedAt   string                `json:"data_updated_at,omitempty"`
	Weather         *WeatherPluginData    `json:"weather,omitempty"`
	MVG             *MVGPluginData        `json:"mvg,omitempty"`
	CFStats         *CFStatsPluginData    `json:"cf_stats,omitempty"`
	GooglePlay      *GooglePlayPluginData `json:"google_play,omitempty"`
}

// WeatherPluginData holds forecast data for the LP Weather plugin.
type WeatherPluginData struct {
	PlaceName string               `json:"place_name,omitempty"`
	Admin1    string               `json:"admin1,omitempty"`
	Current   WeatherCurrent       `json:"current"`
	Hourly    []WeatherHourlyEntry `json:"hourly,omitempty"`
	Daily     []WeatherDailyEntry  `json:"daily,omitempty"`
	MinTemp   int                  `json:"min_temp"`
	MaxTemp   int                  `json:"max_temp"`
}

// WeatherCurrent holds current conditions from LP Weather.
type WeatherCurrent struct {
	Time                string  `json:"time,omitempty"`
	Temperature         int     `json:"temperature"`
	ApparentTemperature int     `json:"apparent_temperature"`
	RelativeHumidity    int     `json:"relative_humidity"`
	Precipitation       float64 `json:"precipitation"`
	Condition           string  `json:"condition,omitempty"`
	IconClass           string  `json:"icon_class,omitempty"`
	WindSpeed           int     `json:"wind_speed"`
	WindDirection       string  `json:"wind_direction,omitempty"`
	IsDay               bool    `json:"is_day"`
}

// WeatherHourlyEntry holds one hourly forecast point.
type WeatherHourlyEntry struct {
	Time                     string `json:"time,omitempty"`
	Label                    string `json:"label,omitempty"`
	Temperature              int    `json:"temperature"`
	PrecipitationProbability int    `json:"precipitation_probability"`
	IconClass                string `json:"icon_class,omitempty"`
	IsDay                    bool   `json:"is_day,omitempty"`
}

// WeatherDailyEntry holds one daily forecast entry.
type WeatherDailyEntry struct {
	Date                     string `json:"date"`
	DayLabel                 string `json:"day_label"`
	High                     int    `json:"high"`
	Low                      int    `json:"low"`
	Condition                string `json:"condition,omitempty"`
	IconClass                string `json:"icon_class,omitempty"`
	PrecipitationProbability int    `json:"precipitation_probability"`
	Sunrise                  string `json:"sunrise,omitempty"`
	Sunset                   string `json:"sunset,omitempty"`
}

// MVGPluginData holds upcoming public transport departures for MVG Munich.
type MVGPluginData struct {
	Departures []MVGDeparture `json:"departures"`
}

// MVGDeparture holds one normalized MVG departure row.
type MVGDeparture struct {
	Line            string `json:"line"`
	TransportType   string `json:"transport_type,omitempty"`
	TransportKind   string `json:"transport_kind"`
	Destination     string `json:"destination"`
	Platform        string `json:"platform,omitempty"`
	PlatformChanged bool   `json:"platform_changed,omitempty"`
	DepartureTime   string `json:"departure_time"`
	DepartureUnixMs int64  `json:"departure_unix_ms"`
	DelayMinutes    *int   `json:"delay_minutes,omitempty"`
	Cancelled       bool   `json:"cancelled,omitempty"`
}

// CFStatsPluginData holds Cloudflare Zone HTTP Analytics data.
type CFStatsPluginData struct {
	Site       string          `json:"site"`
	Source     string          `json:"source,omitempty"`
	UpdatedAt  string          `json:"updated_at,omitempty"`
	Last24h    CFStatsSummary  `json:"last_24h"`
	Last7d     CFStatsSummary  `json:"last_7d"`
	PeakHourly int             `json:"peak_hourly"`
	Hourly     []CFHourlyEntry `json:"hourly,omitempty"`
	Daily      []CFDailyEntry  `json:"daily,omitempty"`
	Countries  []CountryStat   `json:"countries,omitempty"`
}

// CFStatsSummary holds aggregated visitor/view/request metrics.
type CFStatsSummary struct {
	Visitors  int  `json:"visitors"`
	DeltaPct  *int `json:"delta_pct,omitempty"`
	PageViews int  `json:"page_views"`
	Requests  int  `json:"requests"`
}

// CFHourlyEntry holds one hourly visitor bucket.
type CFHourlyEntry struct {
	Label    string `json:"label"`
	Visitors int    `json:"visitors"`
}

// CFDailyEntry holds one daily visitor bucket.
type CFDailyEntry struct {
	Label     string `json:"label"`
	Visitors  int    `json:"visitors"`
	PageViews int    `json:"page_views"`
	IsToday   bool   `json:"is_today,omitempty"`
}

// CountryStat holds one country traffic share entry.
type CountryStat struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	SharePct int    `json:"share_pct"`
}

// GooglePlayPluginData holds Google Play Console metrics.
type GooglePlayPluginData struct {
	Site                  string            `json:"site"`
	UpdatedAt             string            `json:"updated_at,omitempty"`
	LatestDate            string            `json:"latest_date,omitempty"`
	LatestDayInstalls     int               `json:"latest_day_installs"`
	Last7dInstalls        int               `json:"last_7d_installs"`
	Last7dDeltaPct        *int              `json:"last_7d_delta_pct,omitempty"`
	Last7dUninstalls      *int              `json:"last_7d_uninstalls,omitempty"`
	Last7dNetInstalls     *int              `json:"last_7d_net_installs,omitempty"`
	ActiveDevices         int               `json:"active_devices"`
	ActiveDevicesDelta    *int              `json:"active_devices_delta,omitempty"`
	ActiveDevicesDeltaPct *int              `json:"active_devices_delta_pct,omitempty"`
	Daily                 []PlayDailyEntry  `json:"daily,omitempty"`
	Countries             []PlayCountryStat `json:"countries,omitempty"`
	StoreListing          *PlayStoreListing `json:"store_listing,omitempty"`
}

// PlayDailyEntry holds one day of Google Play installs and uninstalls.
type PlayDailyEntry struct {
	Label      string `json:"label"`
	Installs   int    `json:"installs"`
	Uninstalls int    `json:"uninstalls"`
	IsToday    bool   `json:"is_today,omitempty"`
}

// PlayCountryStat holds one Google Play country distribution row.
type PlayCountryStat struct {
	Code          string `json:"code"`
	Name          string `json:"name"`
	SharePct      int    `json:"share_pct"`
	ActiveDevices int    `json:"active_devices"`
}

// PlayStoreListing holds store listing funnel metrics.
type PlayStoreListing struct {
	LatestDate                 string `json:"latest_date,omitempty"`
	Last7dVisitors             int    `json:"last_7d_visitors"`
	Last7dVisitorsDeltaPct     *int   `json:"last_7d_visitors_delta_pct,omitempty"`
	Last7dAcquisitions         int    `json:"last_7d_acquisitions"`
	Last7dAcquisitionsDeltaPct *int   `json:"last_7d_acquisitions_delta_pct,omitempty"`
	ConversionRatePct          int    `json:"conversion_rate_pct"`
}

// PluginMiniChart holds precomputed SVG geometry for compact plugin sparklines.
type PluginMiniChart struct {
	Width      int
	Height     int
	PlotX      string
	PlotRight  string
	PlotW      string
	AxisLabelX string
	XMidX      string
	XAxisY     string
	LinePoints string
	AreaPoints string
	RainPoints string
	LastX      string
	LastY      string
	XLeft      string
	XMid       string
	XRight     string
	TopLabel   string
	BotLabel   string
	HasRain    bool
	BaselineY  string
}

type rawPluginRow struct {
	ID              int             `json:"id"`
	Name            string          `json:"name"`
	TRMNLPID        string          `json:"trmnlp_id"`
	DataStrategy    string          `json:"data_strategy"`
	RefreshInterval int             `json:"refresh_interval"`
	DataUpdatedAt   string          `json:"data_updated_at"`
	MarkupHint      string          `json:"markup_hint"`
	AssignedDevices string          `json:"assigned_devices"`
	DataPayload     json.RawMessage `json:"data_payload"`
}

type flexString string

func (f *flexString) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = ""
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*f = flexString(strings.TrimSpace(s))
		return nil
	}
	var num json.Number
	if err := json.Unmarshal(trimmed, &num); err == nil {
		*f = flexString(strings.TrimSpace(num.String()))
		return nil
	}
	*f = flexString(strings.TrimSpace(string(trimmed)))
	return nil
}

func exportTRMNLPlugins(ctx context.Context, cfg TRMNLExportConfig) ([]TRMNLPlugin, error) {
	out, err := cfg.RunSQLiteFn(
		ctx,
		"-cmd", ".timeout 2000",
		"-readonly",
		"-json",
		cfg.DBPath,
		defaultPluginsSQLiteQuery,
	)
	if err != nil {
		return nil, fmt.Errorf("query plugins sqlite: %w", err)
	}

	trimmed := bytes.TrimSpace(out)
	if len(trimmed) == 0 {
		return nil, nil
	}

	var rows []rawPluginRow
	if err := json.Unmarshal(trimmed, &rows); err != nil {
		return nil, fmt.Errorf("decode plugins sqlite json: %w", err)
	}

	var parsed []TRMNLPlugin
	synthesizedGP := make(map[string]TRMNLPlugin)
	hasGPForSite := make(map[string]bool)

	for _, row := range rows {
		payload := unwrapJSONPayload(row.DataPayload)
		if len(payload) == 0 {
			continue
		}

		kind := detectPluginKind(row, payload)
		if kind == "" {
			continue
		}

		p := TRMNLPlugin{
			ID:              row.ID,
			Name:            strings.TrimSpace(row.Name),
			Kind:            kind,
			TRMNLPID:        strings.TrimSpace(row.TRMNLPID),
			AssignedDevices: splitAssignedDevices(row.AssignedDevices),
			RefreshInterval: row.RefreshInterval,
			DataUpdatedAt:   strings.TrimSpace(row.DataUpdatedAt),
		}
		if p.Name == "" {
			p.Name = fmt.Sprintf("Plugin #%d", row.ID)
		}

		switch kind {
		case pluginKindWeather:
			w, ok := parseWeatherPayload(payload)
			if !ok {
				continue
			}
			p.Weather = w
		case pluginKindMVG:
			m, ok := parseMVGPayload(payload)
			if !ok {
				continue
			}
			p.MVG = m
		case pluginKindCFStats:
			c, gpFallback, ok := parseCFStatsPayload(payload)
			if !ok {
				continue
			}
			p.CFStats = c
			if gpFallback != nil {
				siteKey := strings.ToLower(strings.TrimSpace(gpFallback.Site))
				if _, exists := synthesizedGP[siteKey]; !exists {
					gpPlugin := TRMNLPlugin{
						ID:              -row.ID,
						Name:            "Google Play · " + gpFallback.Site,
						Kind:            pluginKindGooglePlay,
						AssignedDevices: p.AssignedDevices,
						RefreshInterval: p.RefreshInterval,
						DataUpdatedAt:   p.DataUpdatedAt,
						GooglePlay:      gpFallback,
					}
					synthesizedGP[siteKey] = gpPlugin
				}
			}
		case pluginKindGooglePlay:
			gp, ok := parseGooglePlayPayload(payload)
			if !ok {
				continue
			}
			p.GooglePlay = gp
			hasGPForSite[strings.ToLower(strings.TrimSpace(gp.Site))] = true
		case pluginKindPlant:
			// Plant Monitor is already shown live in the Sensors section.
		default:
			continue
		}

		parsed = append(parsed, p)
	}

	for siteKey, gpPlugin := range synthesizedGP {
		if !hasGPForSite[siteKey] {
			parsed = append(parsed, gpPlugin)
		}
	}

	deduped := deduplicatePlugins(parsed)
	sortTRMNLPlugins(deduped)
	return deduped, nil
}

func unwrapJSONPayload(raw json.RawMessage) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return nil
		}
		inner := bytes.TrimSpace([]byte(s))
		if len(inner) == 0 || bytes.Equal(inner, []byte("null")) {
			return nil
		}
		return inner
	}
	return trimmed
}

func splitAssignedDevices(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func detectPluginKind(row rawPluginRow, payload []byte) string {
	switch strings.TrimSpace(row.TRMNLPID) {
	case "249564":
		return pluginKindWeather
	case "37373":
		return pluginKindMVG
	case "cf-stats":
		return pluginKindCFStats
	case "google-play-stats":
		return pluginKindGooglePlay
	case "plant-monitor":
		return pluginKindPlant
	}

	switch strings.TrimSpace(row.MarkupHint) {
	case pluginKindWeather, pluginKindMVG, pluginKindCFStats, pluginKindGooglePlay, pluginKindPlant:
		return strings.TrimSpace(row.MarkupHint)
	}

	// Payload/name shape fallback.
	if len(payload) > 0 && payload[0] == '[' {
		var probe []struct {
			Destination string `json:"destination"`
		}
		if json.Unmarshal(payload, &probe) == nil && len(probe) > 0 && probe[0].Destination != "" {
			return pluginKindMVG
		}
		return ""
	}

	if len(payload) > 0 && payload[0] == '{' {
		var obj map[string]json.RawMessage
		if json.Unmarshal(payload, &obj) != nil {
			return ""
		}
		if _, hasData := obj["data"]; hasData && len(obj["data"]) > 0 && bytes.TrimSpace(obj["data"])[0] == '[' {
			var probe []struct {
				Destination string `json:"destination"`
			}
			if json.Unmarshal(obj["data"], &probe) == nil && len(probe) > 0 && probe[0].Destination != "" {
				return pluginKindMVG
			}
		}
		if _, hasCurrent := obj["current"]; hasCurrent {
			if _, hasDaily := obj["daily"]; hasDaily {
				return pluginKindWeather
			}
		}
		_, hasGP := obj["google_play"]
		_, has24h := obj["last_24h"]
		if hasGP && (strings.Contains(strings.ToLower(row.Name), "play") || !has24h) {
			return pluginKindGooglePlay
		}
		if has24h {
			return pluginKindCFStats
		}
	}

	return ""
}

func pluginDedupKey(p TRMNLPlugin) string {
	switch p.Kind {
	case pluginKindCFStats:
		if p.CFStats != nil && p.CFStats.Site != "" {
			return p.Kind + ":" + strings.ToLower(strings.TrimSpace(p.CFStats.Site))
		}
	case pluginKindGooglePlay:
		if p.GooglePlay != nil && p.GooglePlay.Site != "" {
			return p.Kind + ":" + strings.ToLower(strings.TrimSpace(p.GooglePlay.Site))
		}
	case pluginKindWeather:
		if p.Weather != nil && p.Weather.PlaceName != "" {
			return p.Kind + ":" + strings.ToLower(strings.TrimSpace(p.Weather.PlaceName))
		}
	case pluginKindMVG:
		return p.Kind + ":" + strings.ToLower(strings.TrimSpace(p.Name))
	}
	return p.Kind + ":" + strings.ToLower(strings.TrimSpace(p.Name))
}

func preferPlugin(candidate, existing TRMNLPlugin) bool {
	cAssigned := len(candidate.AssignedDevices) > 0
	eAssigned := len(existing.AssignedDevices) > 0
	if cAssigned != eAssigned {
		return cAssigned
	}
	if candidate.DataUpdatedAt != existing.DataUpdatedAt {
		return candidate.DataUpdatedAt > existing.DataUpdatedAt
	}
	return candidate.ID > existing.ID
}

func deduplicatePlugins(plugins []TRMNLPlugin) []TRMNLPlugin {
	byKey := make(map[string]TRMNLPlugin, len(plugins))
	for _, p := range plugins {
		key := pluginDedupKey(p)
		if cur, ok := byKey[key]; ok {
			if preferPlugin(p, cur) {
				byKey[key] = p
			}
			continue
		}
		byKey[key] = p
	}
	out := make([]TRMNLPlugin, 0, len(byKey))
	for _, p := range byKey {
		out = append(out, p)
	}
	return out
}

func pluginSortRank(kind string) int {
	switch kind {
	case pluginKindWeather:
		return 0
	case pluginKindMVG:
		return 1
	case pluginKindCFStats:
		return 2
	case pluginKindGooglePlay:
		return 3
	case pluginKindPlant:
		return 4
	default:
		return 9
	}
}

func pluginSortKey(p TRMNLPlugin) string {
	switch p.Kind {
	case pluginKindCFStats:
		if p.CFStats != nil {
			return strings.ToLower(p.CFStats.Site)
		}
	case pluginKindGooglePlay:
		if p.GooglePlay != nil {
			return strings.ToLower(p.GooglePlay.Site)
		}
	}
	return strings.ToLower(p.Name)
}

func sortTRMNLPlugins(plugins []TRMNLPlugin) {
	sort.Slice(plugins, func(i, j int) bool {
		ri, rj := pluginSortRank(plugins[i].Kind), pluginSortRank(plugins[j].Kind)
		if ri != rj {
			return ri < rj
		}
		ki, kj := pluginSortKey(plugins[i]), pluginSortKey(plugins[j])
		if ki != kj {
			return ki < kj
		}
		ni, nj := strings.ToLower(plugins[i].Name), strings.ToLower(plugins[j].Name)
		if ni != nj {
			return ni < nj
		}
		return plugins[i].ID < plugins[j].ID
	})
}

type rawWeatherPayload struct {
	Place struct {
		Name   string `json:"name"`
		Admin1 string `json:"admin1"`
	} `json:"place"`
	Current struct {
		Time                string  `json:"time"`
		Temperature         *int    `json:"temperature"`
		ApparentTemperature int     `json:"apparent_temperature"`
		RelativeHumidity    int     `json:"relative_humidity"`
		Precipitation       float64 `json:"precipitation"`
		Condition           string  `json:"condition"`
		IconClass           string  `json:"icon_class"`
		WindSpeed           int     `json:"wind_speed"`
		WindDirection       string  `json:"wind_direction"`
		IsDay               bool    `json:"is_day"`
	} `json:"current"`
	Hourly struct {
		Entries []struct {
			Time                     string `json:"time"`
			Label                    string `json:"label"`
			Temperature              int    `json:"temperature"`
			PrecipitationProbability int    `json:"precipitation_probability"`
			IconClass                string `json:"icon_class"`
			IsDay                    bool   `json:"is_day"`
		} `json:"entries"`
	} `json:"hourly"`
	Daily struct {
		Entries []struct {
			Date                     string `json:"date"`
			High                     int    `json:"high"`
			Low                      int    `json:"low"`
			Condition                string `json:"condition"`
			IconClass                string `json:"icon_class"`
			PrecipitationProbability int    `json:"precipitation_probability"`
			Sunrise                  string `json:"sunrise"`
			Sunset                   string `json:"sunset"`
		} `json:"entries"`
	} `json:"daily"`
}

func parseWeatherPayload(payload []byte) (*WeatherPluginData, bool) {
	var raw rawWeatherPayload
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil, false
	}
	if raw.Current.Temperature == nil {
		return nil, false
	}

	out := &WeatherPluginData{
		PlaceName: strings.TrimSpace(raw.Place.Name),
		Admin1:    strings.TrimSpace(raw.Place.Admin1),
		Current: WeatherCurrent{
			Time:                strings.TrimSpace(raw.Current.Time),
			Temperature:         *raw.Current.Temperature,
			ApparentTemperature: raw.Current.ApparentTemperature,
			RelativeHumidity:    raw.Current.RelativeHumidity,
			Precipitation:       raw.Current.Precipitation,
			Condition:           strings.TrimSpace(raw.Current.Condition),
			IconClass:           strings.TrimSpace(raw.Current.IconClass),
			WindSpeed:           raw.Current.WindSpeed,
			WindDirection:       strings.TrimSpace(raw.Current.WindDirection),
			IsDay:               raw.Current.IsDay,
		},
	}

	hourlyLimit := min(len(raw.Hourly.Entries), 25)
	for i := 0; i < hourlyLimit; i++ {
		e := raw.Hourly.Entries[i]
		out.Hourly = append(out.Hourly, WeatherHourlyEntry{
			Time:                     strings.TrimSpace(e.Time),
			Label:                    strings.TrimSpace(e.Label),
			Temperature:              e.Temperature,
			PrecipitationProbability: clampInt(e.PrecipitationProbability, 0, 100),
			IconClass:                strings.TrimSpace(e.IconClass),
			IsDay:                    e.IsDay,
		})
	}

	dailyLimit := min(len(raw.Daily.Entries), 6)
	minT, maxT := *raw.Current.Temperature, *raw.Current.Temperature
	hasBounds := false
	for i := 0; i < dailyLimit; i++ {
		d := raw.Daily.Entries[i]
		if !hasBounds {
			minT, maxT = d.Low, d.High
			hasBounds = true
		} else {
			if d.Low < minT {
				minT = d.Low
			}
			if d.High > maxT {
				maxT = d.High
			}
		}
		out.Daily = append(out.Daily, WeatherDailyEntry{
			Date:                     strings.TrimSpace(d.Date),
			DayLabel:                 weatherDayLabel(d.Date, i),
			High:                     d.High,
			Low:                      d.Low,
			Condition:                strings.TrimSpace(d.Condition),
			IconClass:                strings.TrimSpace(d.IconClass),
			PrecipitationProbability: clampInt(d.PrecipitationProbability, 0, 100),
			Sunrise:                  strings.TrimSpace(d.Sunrise),
			Sunset:                   strings.TrimSpace(d.Sunset),
		})
	}
	if maxT < minT {
		maxT = minT
	}
	out.MinTemp = minT
	out.MaxTemp = maxT
	return out, true
}

func weatherDayLabel(isoDate string, idx int) string {
	if idx == 0 {
		return "Today"
	}
	t, err := time.Parse("2006-01-02", strings.TrimSpace(isoDate))
	if err != nil {
		return isoDate
	}
	return t.Format("Mon")
}

type rawMVGEntry struct {
	Label                 string     `json:"label"`
	TransportType         string     `json:"transportType"`
	Destination           string     `json:"destination"`
	Platform              flexString `json:"platform"`
	PlatformChanged       bool       `json:"platformChanged"`
	RealtimeDepartureTime int64      `json:"realtimeDepartureTime"`
	PlannedDepartureTime  int64      `json:"plannedDepartureTime"`
	DelayInMinutes        *int       `json:"delayInMinutes"`
	Cancelled             bool       `json:"cancelled"`
}

func parseMVGPayload(payload []byte) (*MVGPluginData, bool) {
	var rawList []rawMVGEntry
	if err := json.Unmarshal(payload, &rawList); err != nil {
		var wrapped struct {
			Data []rawMVGEntry `json:"data"`
		}
		if err2 := json.Unmarshal(payload, &wrapped); err2 != nil {
			return nil, false
		}
		rawList = wrapped.Data
	}
	if len(rawList) == 0 {
		return nil, false
	}

	deps := make([]MVGDeparture, 0, len(rawList))
	for _, r := range rawList {
		dest := strings.TrimSpace(r.Destination)
		if dest == "" {
			continue
		}
		tsMs := r.RealtimeDepartureTime
		if tsMs == 0 {
			tsMs = r.PlannedDepartureTime
		}
		depTime := ""
		if tsMs > 0 {
			depTime = time.UnixMilli(tsMs).Local().Format("15:04")
		}
		tt := strings.TrimSpace(r.TransportType)
		deps = append(deps, MVGDeparture{
			Line:            strings.TrimSpace(r.Label),
			TransportType:   tt,
			TransportKind:   normalizeMVGTransportKind(tt),
			Destination:     dest,
			Platform:        strings.TrimSpace(string(r.Platform)),
			PlatformChanged: r.PlatformChanged,
			DepartureTime:   depTime,
			DepartureUnixMs: tsMs,
			DelayMinutes:    r.DelayInMinutes,
			Cancelled:       r.Cancelled,
		})
	}
	if len(deps) == 0 {
		return nil, false
	}

	sort.Slice(deps, func(i, j int) bool {
		if deps[i].DepartureUnixMs != deps[j].DepartureUnixMs {
			return deps[i].DepartureUnixMs < deps[j].DepartureUnixMs
		}
		if deps[i].Line != deps[j].Line {
			return deps[i].Line < deps[j].Line
		}
		return deps[i].Destination < deps[j].Destination
	})
	if len(deps) > 10 {
		deps = deps[:10]
	}
	return &MVGPluginData{Departures: deps}, true
}

func normalizeMVGTransportKind(transportType string) string {
	switch strings.ToUpper(strings.TrimSpace(transportType)) {
	case "SBAHN":
		return "sbahn"
	case "UBAHN":
		return "ubahn"
	case "TRAM":
		return "tram"
	case "BUS", "REGIONAL_BUS":
		return "bus"
	default:
		return "other"
	}
}

type rawCFStatsPayload struct {
	Site      string `json:"site"`
	Source    string `json:"source"`
	UpdatedAt string `json:"updated_at"`
	Last24h   *struct {
		Visitors  int  `json:"visitors"`
		DeltaPct  *int `json:"delta_pct"`
		PageViews int  `json:"page_views"`
		Requests  int  `json:"requests"`
	} `json:"last_24h"`
	Last7d *struct {
		Visitors  int  `json:"visitors"`
		DeltaPct  *int `json:"delta_pct"`
		PageViews int  `json:"page_views"`
		Requests  int  `json:"requests"`
	} `json:"last_7d"`
	Hourly []struct {
		Label    string `json:"label"`
		Visitors int    `json:"visitors"`
	} `json:"hourly"`
	Daily []struct {
		Label     string `json:"label"`
		Visitors  int    `json:"visitors"`
		PageViews int    `json:"page_views"`
		IsToday   bool   `json:"is_today"`
	} `json:"daily"`
	Countries []struct {
		Code     string `json:"code"`
		Name     string `json:"name"`
		SharePct int    `json:"share_pct"`
	} `json:"countries"`
	GooglePlay *rawGooglePlayObject `json:"google_play"`
}

type rawGooglePlayObject struct {
	LatestDate            string `json:"latest_date"`
	LatestDayInstalls     int    `json:"latest_day_installs"`
	Last7dInstalls        int    `json:"last_7d_installs"`
	Last7dDeltaPct        *int   `json:"last_7d_delta_pct"`
	Last7dUninstalls      *int   `json:"last_7d_uninstalls"`
	Last7dNetInstalls     *int   `json:"last_7d_net_installs"`
	ActiveDevices         int    `json:"active_devices"`
	ActiveDevicesDelta    *int   `json:"active_devices_delta"`
	ActiveDevicesDeltaPct *int   `json:"active_devices_delta_pct"`
	Daily                 []struct {
		Label      string `json:"label"`
		Installs   int    `json:"installs"`
		Uninstalls int    `json:"uninstalls"`
		IsToday    bool   `json:"is_today"`
	} `json:"daily"`
	Countries []struct {
		Code          string `json:"code"`
		Name          string `json:"name"`
		SharePct      int    `json:"share_pct"`
		ActiveDevices int    `json:"active_devices"`
	} `json:"countries"`
	StoreListing *struct {
		LatestDate                 string `json:"latest_date"`
		Last7dVisitors             int    `json:"last_7d_visitors"`
		Last7dVisitorsDeltaPct     *int   `json:"last_7d_visitors_delta_pct"`
		Last7dAcquisitions         int    `json:"last_7d_acquisitions"`
		Last7dAcquisitionsDeltaPct *int   `json:"last_7d_acquisitions_delta_pct"`
		ConversionRatePct          int    `json:"conversion_rate_pct"`
	} `json:"store_listing"`
}

func parseCFStatsPayload(payload []byte) (*CFStatsPluginData, *GooglePlayPluginData, bool) {
	var raw rawCFStatsPayload
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil, nil, false
	}
	if raw.Last24h == nil && raw.Last7d == nil {
		return nil, nil, false
	}

	out := &CFStatsPluginData{
		Site:      strings.TrimSpace(raw.Site),
		Source:    strings.TrimSpace(raw.Source),
		UpdatedAt: strings.TrimSpace(raw.UpdatedAt),
	}
	if raw.Last24h != nil {
		out.Last24h = CFStatsSummary{
			Visitors:  raw.Last24h.Visitors,
			DeltaPct:  raw.Last24h.DeltaPct,
			PageViews: raw.Last24h.PageViews,
			Requests:  raw.Last24h.Requests,
		}
	}
	if raw.Last7d != nil {
		out.Last7d = CFStatsSummary{
			Visitors:  raw.Last7d.Visitors,
			DeltaPct:  raw.Last7d.DeltaPct,
			PageViews: raw.Last7d.PageViews,
			Requests:  raw.Last7d.Requests,
		}
	}

	hLimit := min(len(raw.Hourly), 24)
	for i := 0; i < hLimit; i++ {
		h := raw.Hourly[i]
		if h.Visitors > out.PeakHourly {
			out.PeakHourly = h.Visitors
		}
		out.Hourly = append(out.Hourly, CFHourlyEntry{
			Label:    strings.TrimSpace(h.Label),
			Visitors: h.Visitors,
		})
	}

	dLimit := min(len(raw.Daily), 7)
	for i := 0; i < dLimit; i++ {
		d := raw.Daily[i]
		out.Daily = append(out.Daily, CFDailyEntry{
			Label:     strings.TrimSpace(d.Label),
			Visitors:  d.Visitors,
			PageViews: d.PageViews,
			IsToday:   d.IsToday,
		})
	}

	cLimit := min(len(raw.Countries), 5)
	for i := 0; i < cLimit; i++ {
		c := raw.Countries[i]
		out.Countries = append(out.Countries, CountryStat{
			Code:     strings.TrimSpace(c.Code),
			Name:     strings.TrimSpace(c.Name),
			SharePct: clampInt(c.SharePct, 0, 100),
		})
	}

	var gpFallback *GooglePlayPluginData
	if raw.GooglePlay != nil && (raw.GooglePlay.ActiveDevices > 0 || raw.GooglePlay.Last7dInstalls > 0) {
		gpFallback = convertGooglePlayObject(out.Site, out.UpdatedAt, raw.GooglePlay)
	}
	return out, gpFallback, true
}

func parseGooglePlayPayload(payload []byte) (*GooglePlayPluginData, bool) {
	var wrapper struct {
		Site       string               `json:"site"`
		UpdatedAt  string               `json:"updated_at"`
		GooglePlay *rawGooglePlayObject `json:"google_play"`
	}
	if err := json.Unmarshal(payload, &wrapper); err != nil {
		return nil, false
	}
	if wrapper.GooglePlay == nil {
		return nil, false
	}
	return convertGooglePlayObject(strings.TrimSpace(wrapper.Site), strings.TrimSpace(wrapper.UpdatedAt), wrapper.GooglePlay), true
}

func convertGooglePlayObject(site, updatedAt string, raw *rawGooglePlayObject) *GooglePlayPluginData {
	out := &GooglePlayPluginData{
		Site:                  site,
		UpdatedAt:             updatedAt,
		LatestDate:            strings.TrimSpace(raw.LatestDate),
		LatestDayInstalls:     raw.LatestDayInstalls,
		Last7dInstalls:        raw.Last7dInstalls,
		Last7dDeltaPct:        raw.Last7dDeltaPct,
		Last7dUninstalls:      raw.Last7dUninstalls,
		Last7dNetInstalls:     raw.Last7dNetInstalls,
		ActiveDevices:         raw.ActiveDevices,
		ActiveDevicesDelta:    raw.ActiveDevicesDelta,
		ActiveDevicesDeltaPct: raw.ActiveDevicesDeltaPct,
	}

	dLimit := min(len(raw.Daily), 7)
	for i := 0; i < dLimit; i++ {
		d := raw.Daily[i]
		out.Daily = append(out.Daily, PlayDailyEntry{
			Label:      strings.TrimSpace(d.Label),
			Installs:   d.Installs,
			Uninstalls: d.Uninstalls,
			IsToday:    d.IsToday,
		})
	}

	cLimit := min(len(raw.Countries), 5)
	for i := 0; i < cLimit; i++ {
		c := raw.Countries[i]
		out.Countries = append(out.Countries, PlayCountryStat{
			Code:          strings.TrimSpace(c.Code),
			Name:          strings.TrimSpace(c.Name),
			SharePct:      clampInt(c.SharePct, 0, 100),
			ActiveDevices: c.ActiveDevices,
		})
	}

	if raw.StoreListing != nil {
		sl := raw.StoreListing
		out.StoreListing = &PlayStoreListing{
			LatestDate:                 strings.TrimSpace(sl.LatestDate),
			Last7dVisitors:             sl.Last7dVisitors,
			Last7dVisitorsDeltaPct:     sl.Last7dVisitorsDeltaPct,
			Last7dAcquisitions:         sl.Last7dAcquisitions,
			Last7dAcquisitionsDeltaPct: sl.Last7dAcquisitionsDeltaPct,
			ConversionRatePct:          clampInt(sl.ConversionRatePct, 0, 100),
		}
	}
	return out
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func weatherHourlyChart(w *WeatherPluginData) *PluginMiniChart {
	if w == nil || len(w.Hourly) == 0 {
		return nil
	}
	const (
		width  = 420
		height = 104
		padL   = 28.0
		padR   = 8.0
		padT   = 10.0
		padB   = 20.0
	)
	plotW := float64(width) - padL - padR
	plotH := float64(height) - padT - padB
	baseline := padT + plotH

	minT, maxT := w.Hourly[0].Temperature, w.Hourly[0].Temperature
	hasRain := false
	for _, h := range w.Hourly {
		if h.Temperature < minT {
			minT = h.Temperature
		}
		if h.Temperature > maxT {
			maxT = h.Temperature
		}
		if h.PrecipitationProbability > 0 {
			hasRain = true
		}
	}
	yMin := float64(minT) - 1
	yMax := float64(maxT) + 1
	if yMax-yMin < 4 {
		mid := (yMin + yMax) / 2
		yMin = mid - 2
		yMax = mid + 2
	}

	n := len(w.Hourly)
	var lineBuf, areaBuf, rainBuf strings.Builder
	var firstX, lastX, lastY float64
	for i, h := range w.Hourly {
		x := padL + plotW
		if n > 1 {
			x = padL + float64(i)/float64(n-1)*plotW
		}
		frac := clampVal((float64(h.Temperature)-yMin)/(yMax-yMin), 0, 1)
		y := padT + (1-frac)*plotH
		if i == 0 {
			firstX = x
		} else {
			lineBuf.WriteByte(' ')
			areaBuf.WriteByte(' ')
			rainBuf.WriteByte(' ')
		}
		_, _ = fmt.Fprintf(&lineBuf, "%.1f,%.1f", x, y)
		_, _ = fmt.Fprintf(&areaBuf, "%.1f,%.1f", x, y)
		rainY := padT + (1-clampVal(float64(h.PrecipitationProbability)/100.0, 0, 1))*plotH
		_, _ = fmt.Fprintf(&rainBuf, "%.1f,%.1f", x, rainY)
		lastX, lastY = x, y
	}

	xLeft := w.Hourly[0].Label
	xMid := w.Hourly[n/2].Label
	xRight := w.Hourly[n-1].Label
	area := ""
	rainArea := ""
	if n > 1 {
		area = fmt.Sprintf("%.1f,%.1f %s %.1f,%.1f", firstX, baseline, areaBuf.String(), lastX, baseline)
		if hasRain {
			rainArea = fmt.Sprintf("%.1f,%.1f %s %.1f,%.1f", firstX, baseline, rainBuf.String(), lastX, baseline)
		}
	}

	return &PluginMiniChart{
		Width:      width,
		Height:     height,
		PlotX:      fmt1(padL),
		PlotRight:  fmt1(padL + plotW),
		PlotW:      fmt1(plotW),
		AxisLabelX: fmt1(padL - 4.0),
		XMidX:      fmt1(padL + plotW/2),
		XAxisY:     fmt1(float64(height) - 5.0),
		LinePoints: lineBuf.String(),
		AreaPoints: area,
		RainPoints: rainArea,
		LastX:      fmt1(lastX),
		LastY:      fmt1(lastY),
		XLeft:      xLeft,
		XMid:       xMid,
		XRight:     xRight,
		TopLabel:   fmt.Sprintf("%.0f°", math.Round(yMax)),
		BotLabel:   fmt.Sprintf("%.0f°", math.Round(yMin)),
		HasRain:    hasRain && n > 1,
		BaselineY:  fmt1(baseline),
	}
}

func cfHourlyChart(c *CFStatsPluginData) *PluginMiniChart {
	if c == nil || len(c.Hourly) == 0 {
		return nil
	}
	const (
		width  = 540
		height = 100
		padL   = 24.0
		padR   = 6.0
		padT   = 8.0
		padB   = 20.0
	)
	plotW := float64(width) - padL - padR
	plotH := float64(height) - padT - padB
	baseline := padT + plotH

	maxV := 1
	for _, h := range c.Hourly {
		if h.Visitors > maxV {
			maxV = h.Visitors
		}
	}
	n := len(c.Hourly)
	var lineBuf, areaBuf strings.Builder
	var firstX, lastX, lastY float64
	for i, h := range c.Hourly {
		x := padL + plotW
		if n > 1 {
			x = padL + float64(i)/float64(n-1)*plotW
		}
		frac := clampVal(float64(h.Visitors)/float64(maxV), 0, 1)
		y := padT + (1-frac)*plotH
		if i == 0 {
			firstX = x
		} else {
			lineBuf.WriteByte(' ')
			areaBuf.WriteByte(' ')
		}
		_, _ = fmt.Fprintf(&lineBuf, "%.1f,%.1f", x, y)
		_, _ = fmt.Fprintf(&areaBuf, "%.1f,%.1f", x, y)
		lastX, lastY = x, y
	}

	area := ""
	if n > 1 {
		area = fmt.Sprintf("%.1f,%.1f %s %.1f,%.1f", firstX, baseline, areaBuf.String(), lastX, baseline)
	}

	return &PluginMiniChart{
		Width:      width,
		Height:     height,
		PlotX:      fmt1(padL),
		PlotRight:  fmt1(padL + plotW),
		PlotW:      fmt1(plotW),
		AxisLabelX: fmt1(padL - 4.0),
		XMidX:      fmt1(padL + plotW/2),
		XAxisY:     fmt1(float64(height) - 5.0),
		LinePoints: lineBuf.String(),
		AreaPoints: area,
		LastX:      fmt1(lastX),
		LastY:      fmt1(lastY),
		XLeft:      c.Hourly[0].Label,
		XMid:       c.Hourly[n/2].Label,
		XRight:     c.Hourly[n-1].Label,
		TopLabel:   strconv.Itoa(maxV),
		BotLabel:   "0",
		BaselineY:  fmt1(baseline),
	}
}
