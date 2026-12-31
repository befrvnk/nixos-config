// Command hermi-dashboard serves a lightweight, read-only LAN dashboard on
// hermi with links to OpenChamber and LaraPaper, device stats, service health
// probes, and nixos-upgrade.timer scheduling info.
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

	"nixos-config/tools/hermidashboard"
)

func main() {
	listenAddr := flag.String("listen", ":80", "TCP address to listen on")
	pollInterval := flag.Duration("poll-interval", 5*time.Second, "Background stats polling interval")
	systemctlPath := flag.String("systemctl", "systemctl", "Path to systemctl binary")
	defaultHost := flag.String("default-host", "hermi.fritz.box", "Fallback hostname for service links")
	openchamberURL := flag.String("openchamber-url", "http://127.0.0.1:3000/", "Local probe URL for OpenChamber")
	larapaperURL := flag.String("larapaper-url", "http://127.0.0.1:4567/", "Local probe URL for LaraPaper")
	weatherURL := flag.String("weather-url", "http://127.0.0.1:4568/healthz", "Local probe URL for lp-weather-dwd")
	flag.Parse()

	services := hermidashboard.DefaultServices()
	for i := range services {
		switch services[i].ID {
		case "openchamber":
			services[i].ProbeURL = *openchamberURL
		case "larapaper":
			services[i].ProbeURL = *larapaperURL
		case "lp-weather-dwd":
			services[i].ProbeURL = *weatherURL
		}
	}

	srv := hermidashboard.NewServer(hermidashboard.Config{
		PollInterval:  *pollInterval,
		SystemctlPath: *systemctlPath,
		DefaultHost:   *defaultHost,
		Services:      services,
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv.Start(ctx)

	httpSrv := &http.Server{
		Addr:              *listenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	log.Printf("hermi-dashboard listening on %s (poll=%s)", *listenAddr, *pollInterval)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server failed: %v", err)
	}
}
