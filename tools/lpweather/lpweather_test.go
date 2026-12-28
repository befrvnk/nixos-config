package lpweather

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const sampleOpenMeteoPayload = `{
  "latitude": 48.146618,
  "longitude": 11.647061,
  "timezone": "Europe/Berlin",
  "current": {
    "time": "2026-12-23T15:30",
    "temperature_2m": 5.2,
    "apparent_temperature": 1.7,
    "relative_humidity_2m": 83,
    "precipitation": 0.0,
    "weather_code": 3,
    "wind_speed_10m": 12.7,
    "wind_direction_10m": 263,
    "is_day": 1
  },
  "hourly": {
    "time": [
      "2026-12-23T14:00",
      "2026-12-23T15:00",
      "2026-12-23T16:00",
      "2026-12-23T17:00"
    ],
    "temperature_2m": [4.9, 5.2, 5.0, 4.6],
    "precipitation_probability": [93, 58, 18, null],
    "weather_code": [3, 3, 3, 61],
    "is_day": [1, 1, 1, 0]
  },
  "daily": {
    "time": ["2026-12-23", "2026-12-24", "2026-12-25"],
    "weather_code": [61, 3, 0],
    "temperature_2m_max": [5.5, 8.2, 7.3],
    "temperature_2m_min": [-0.1, 3.5, 5.3],
    "precipitation_probability_max": [98, null, 15],
    "sunrise": ["2026-12-23T08:01", "2026-12-24T08:02", "2026-12-25T08:02"],
    "sunset": ["2026-12-23T16:23", "2026-12-24T16:23", "2026-12-25T16:24"]
  }
}`

func TestForecastTransformAndSchema(t *testing.T) {
	var seenQuery string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(sampleOpenMeteoPayload))
	}))
	defer upstream.Close()

	fixedNow := time.Date(2026, 12, 23, 14, 45, 0, 0, time.UTC)
	srv := NewServer(Config{
		UpstreamBaseURL: upstream.URL,
		DefaultPlace: Place{
			Name:        "Daglfing",
			Admin1:      "BY",
			Country:     "Germany",
			CountryCode: "DE",
			Latitude:    48.146,
			Longitude:   11.651,
		},
		Now: func() time.Time { return fixedNow },
	})

	req := httptest.NewRequest(
		http.MethodGet,
		"/api/v2/forecast?place=48.146%2C+11.651&latitude=&longitude=&units=metric&hours=2&days=2&time_format=24h&show_place=yes&country=Auto&abbreviate_days=no&tz=UTC",
		nil,
	)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%q)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(seenQuery, "timezone=auto") {
		t.Errorf("expected tz=UTC to normalize to timezone=auto, got query %q", seenQuery)
	}

	var got ForecastResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if got.Current.Temperature != 5 || got.Current.ApparentTemperature != 2 {
		t.Errorf("current temps = (%d, %d), want (5, 2)", got.Current.Temperature, got.Current.ApparentTemperature)
	}
	if got.Current.Condition != "Overcast" || got.Current.IconClass != "wi-wmo4680-3" {
		t.Errorf("current condition/icon = (%q, %q), want (Overcast, wi-wmo4680-3)", got.Current.Condition, got.Current.IconClass)
	}
	if got.Current.WindSpeed != 13 || got.Current.WindDirection != "W" || !got.Current.IsDay {
		t.Errorf("current wind/day = (%d, %q, %v), want (13, W, true)", got.Current.WindSpeed, got.Current.WindDirection, got.Current.IsDay)
	}

	// Current time is 15:30, so hourly slice must start at 15:00 (skipping 14:00) and take 2 entries.
	if len(got.Hourly.Entries) != 2 {
		t.Fatalf("hourly len = %d, want 2", len(got.Hourly.Entries))
	}
	if got.Hourly.Entries[0].Time != "2026-12-23T15:00" || got.Hourly.Entries[0].Label != "15:00" || got.Hourly.Entries[0].PrecipitationProbability != 58 {
		t.Errorf("hourly[0] = %+v, unexpected", got.Hourly.Entries[0])
	}
	if got.Hourly.Entries[1].Time != "2026-12-23T16:00" || got.Hourly.Entries[1].PrecipitationProbability != 18 {
		t.Errorf("hourly[1] = %+v, unexpected", got.Hourly.Entries[1])
	}

	if len(got.Daily.Entries) != 2 {
		t.Fatalf("daily len = %d, want 2", len(got.Daily.Entries))
	}
	if got.Daily.Entries[0].High != 6 || got.Daily.Entries[0].Low != 0 || got.Daily.Entries[0].Condition != "Rain" || got.Daily.Entries[0].IconClass != "wi-wmo4680-61" {
		t.Errorf("daily[0] = %+v, unexpected", got.Daily.Entries[0])
	}
	if got.Daily.Entries[1].PrecipitationProbability != 0 {
		t.Errorf("daily[1] null precip prob = %d, want 0", got.Daily.Entries[1].PrecipitationProbability)
	}

	if got.Place.Name != "Daglfing" || got.Place.CountryCode != "DE" {
		t.Errorf("place = %+v, unexpected", got.Place)
	}
	if got.Meta.Cache != "miss" || got.Meta.Provider != providerName {
		t.Errorf("meta = %+v, unexpected", got.Meta)
	}
}

func TestCacheHitAndStaleFallback(t *testing.T) {
	var hits atomic.Int32
	var failUpstream atomic.Bool

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		if failUpstream.Load() {
			http.Error(w, "upstream down", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(sampleOpenMeteoPayload))
	}))
	defer upstream.Close()

	now := time.Date(2026, 12, 23, 14, 0, 0, 0, time.UTC)
	srv := NewServer(Config{
		UpstreamBaseURL: upstream.URL,
		DefaultPlace:    Place{Name: "Daglfing", Latitude: 48.146, Longitude: 11.651},
		CacheTTL:        5 * time.Minute,
		Now:             func() time.Time { return now },
	})

	call := func() ForecastResponse {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/forecast", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var out ForecastResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return out
	}

	r1 := call()
	if r1.Meta.Cache != "miss" || hits.Load() != 1 {
		t.Fatalf("first call: cache=%q hits=%d", r1.Meta.Cache, hits.Load())
	}

	now = now.Add(2 * time.Minute)
	r2 := call()
	if r2.Meta.Cache != "fresh_hit" || r2.Meta.AgeSeconds != 120 || hits.Load() != 1 {
		t.Fatalf("second call: cache=%q age=%d hits=%d", r2.Meta.Cache, r2.Meta.AgeSeconds, hits.Load())
	}

	failUpstream.Store(true)
	now = now.Add(10 * time.Minute)
	r3 := call()
	if r3.Meta.Cache != "stale_fallback" || hits.Load() != 2 {
		t.Fatalf("stale fallback: cache=%q hits=%d", r3.Meta.Cache, hits.Load())
	}
}

func TestFormatHourLabel12hAndCompass(t *testing.T) {
	cases := map[string]string{
		"2026-12-23T00:00": "12 AM",
		"2026-12-23T09:00": "9 AM",
		"2026-12-23T12:00": "12 PM",
		"2026-12-23T15:00": "3 PM",
	}
	for iso, want := range cases {
		if got := formatHourLabel(iso, "12h"); got != want {
			t.Errorf("formatHourLabel(%q, 12h) = %q, want %q", iso, got, want)
		}
	}

	if got := compassDirection(0); got != "N" {
		t.Errorf("compassDirection(0) = %q, want N", got)
	}
	if got := compassDirection(359); got != "N" {
		t.Errorf("compassDirection(359) = %q, want N", got)
	}
	if got := compassDirection(262); got != "W" {
		t.Errorf("compassDirection(262) = %q, want W", got)
	}

	if got := wmoIconClass(0, true); got != "wi-day-sunny" {
		t.Errorf("wmoIconClass(0, true) = %q, want wi-day-sunny", got)
	}
	if got := wmoIconClass(0, false); got != "wi-night-clear" {
		t.Errorf("wmoIconClass(0, false) = %q, want wi-night-clear", got)
	}
	if got := wmoIconClass(61, false); got != "wi-wmo4680-61" {
		t.Errorf("wmoIconClass(61, false) = %q, want wi-wmo4680-61", got)
	}
}

func TestHealthz(t *testing.T) {
	srv := NewServer(Config{})
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "ok" {
		t.Fatalf("healthz = (%d, %q), want (200, ok)", rec.Code, rec.Body.String())
	}
}
