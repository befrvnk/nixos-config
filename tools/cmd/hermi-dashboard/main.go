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
	trmnlDir := flag.String("trmnl-dir", "", "Directory containing exported TRMNL devices.json and screen images")
	openchamberURL := flag.String("openchamber-url", "http://127.0.0.1:3000/", "Local probe URL for OpenChamber")
	t3codeURL := flag.String("t3code-url", "http://127.0.0.1:3773/", "Local probe URL for T3 Code")
	larapaperURL := flag.String("larapaper-url", "http://127.0.0.1:4567/", "Local probe URL for LaraPaper")
	zigbee2mqttURL := flag.String("zigbee2mqtt-url", "http://127.0.0.1:8080/", "Local probe URL for Zigbee2MQTT")
	weatherURL := flag.String("weather-url", "http://127.0.0.1:4568/healthz", "Local probe URL for lp-weather-dwd")
	mqttAddr := flag.String("mqtt-addr", "", "MQTT broker address (host:port) for Zigbee sensor readings")
	mqttUser := flag.String("mqtt-user", "", "MQTT username")
	mqttPasswordFile := flag.String("mqtt-password-file", "", "Path to file containing MQTT password")
	mqttTopic := flag.String("mqtt-topic", "zigbee2mqtt", "Zigbee2MQTT MQTT base topic")
	stateDir := flag.String("state-dir", "", "Directory for persisted 7-day sensor history")
	plantsFile := flag.String("plants-file", "", "Optional JSON file mapping Zigbee sensor IDs to plant names and ideal ranges")
	feedsFile := flag.String("feeds-file", "", "Optional JSON file configuring direct weather, transit, and website/app analytics feeds")
	configFile := flag.String("config", "", "Optional unified JSON config file for layout, services, plants, feeds, and widget configs")
	devAssets := flag.String("dev-assets", "", "Load web templates and static assets from this directory on each request")
	proxyHermi := flag.String("proxy-hermi", "", "Dev mode: fetch snapshots and proxy TRMNL/plant endpoints from a running hermi dashboard URL")
	fixtureFile := flag.String("fixture", "", "Dev mode: load dashboard Snapshot JSON from a local file")
	flag.Parse()

	if *proxyHermi != "" && *fixtureFile != "" {
		log.Fatalf("-proxy-hermi and -fixture are mutually exclusive")
	}

	explicit := make(map[string]bool)
	flag.Visit(func(f *flag.Flag) {
		explicit[f.Name] = true
	})

	var services []hermidashboard.ServiceTarget
	hasProbeOverride := explicit["openchamber-url"] || explicit["t3code-url"] || explicit["larapaper-url"] || explicit["zigbee2mqtt-url"] || explicit["weather-url"]
	if *configFile == "" || hasProbeOverride {
		services = hermidashboard.DefaultServices()
		for i := range services {
			switch services[i].ID {
			case "openchamber":
				services[i].ProbeURL = *openchamberURL
			case "t3code":
				services[i].ProbeURL = *t3codeURL
			case "larapaper":
				services[i].ProbeURL = *larapaperURL
			case "zigbee2mqtt":
				services[i].ProbeURL = *zigbee2mqttURL
			case "lp-weather-dwd":
				services[i].ProbeURL = *weatherURL
			}
		}
	}

	resolvedDefaultHost := ""
	if *configFile == "" || explicit["default-host"] {
		resolvedDefaultHost = *defaultHost
	}

	srv := hermidashboard.NewServer(hermidashboard.Config{
		PollInterval:     *pollInterval,
		SystemctlPath:    *systemctlPath,
		DefaultHost:      resolvedDefaultHost,
		TRMNLDir:         *trmnlDir,
		MQTTAddr:         *mqttAddr,
		MQTTUsername:     *mqttUser,
		MQTTPasswordFile: *mqttPasswordFile,
		MQTTBaseTopic:    *mqttTopic,
		StateDir:         *stateDir,
		PlantsFile:       *plantsFile,
		FeedsFile:        *feedsFile,
		ConfigFile:       *configFile,
		DevAssetsDir:     *devAssets,
		ProxyHermiURL:    *proxyHermi,
		FixtureFile:      *fixtureFile,
		Services:         services,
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
