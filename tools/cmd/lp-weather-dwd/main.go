// Command lp-weather-dwd serves an LP Weather-compatible /api/v2/forecast
// endpoint backed directly by Open-Meteo's DWD ICON API.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"nixos-config/tools/lpweather"
)

func main() {
	listenAddr := flag.String("listen", ":4568", "TCP address to listen on")
	upstream := flag.String("upstream", lpweather.DefaultUpstreamBaseURL, "Open-Meteo DWD ICON endpoint URL")
	placeName := flag.String("place-name", "Daglfing", "Default place name for coordinate queries")
	placeAdmin1 := flag.String("place-admin1", "BY", "Default administrative region")
	placeCountry := flag.String("place-country", "Germany", "Default country name")
	placeCountryCode := flag.String("place-country-code", "DE", "Default ISO country code")
	defaultLat := flag.Float64("lat", 48.146, "Default latitude")
	defaultLon := flag.Float64("lon", 11.651, "Default longitude")
	cacheTTL := flag.Duration("cache-ttl", 10*time.Minute, "In-memory forecast cache TTL")
	flag.Parse()

	adapter := lpweather.NewServer(lpweather.Config{
		UpstreamBaseURL: *upstream,
		DefaultPlace: lpweather.Place{
			Name:        *placeName,
			Admin1:      *placeAdmin1,
			Country:     *placeCountry,
			CountryCode: *placeCountryCode,
			Latitude:    *defaultLat,
			Longitude:   *defaultLon,
		},
		CacheTTL: *cacheTTL,
	})

	httpSrv := &http.Server{
		Addr:              *listenAddr,
		Handler:           adapter.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	log.Printf("lp-weather-dwd listening on %s (upstream=%s)", *listenAddr, *upstream)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server failed: %v", err)
	}
}
