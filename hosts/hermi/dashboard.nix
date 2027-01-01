{
  pkgs,
  ...
}:

let
  dashboardPort = 80;
  hermiTools = pkgs.callPackage ./hermi-tools.nix { };
  dashboardConfig = {
    layout = {
      order = [
        "local"
        "sensors"
        "analytics"
        "trmnl"
        "hardware"
        "system"
        "services"
      ];
    };
    services = [
      {
        id = "openchamber";
        name = "OpenChamber";
        description = "AI agent workspace";
        port = 3000;
        linkable = true;
        probe_url = "http://127.0.0.1:3000/";
      }
      {
        id = "t3code";
        name = "T3 Code";
        description = "AI coding agent control plane";
        port = 3773;
        linkable = true;
        probe_url = "http://127.0.0.1:3773/";
      }
      {
        id = "larapaper";
        name = "LaraPaper";
        description = "TRMNL e-ink display server";
        port = 4567;
        linkable = true;
        probe_url = "http://127.0.0.1:4567/";
      }
      {
        id = "zigbee2mqtt";
        name = "Zigbee2MQTT";
        description = "Zigbee coordinator & device manager";
        port = 8080;
        linkable = true;
        probe_url = "http://127.0.0.1:8080/";
      }
      {
        id = "lp-weather-dwd";
        name = "LP Weather (DWD)";
        description = "Open-Meteo DWD ICON adapter";
        port = 4568;
        linkable = false;
        probe_url = "http://127.0.0.1:4568/healthz";
        require_http_200 = true;
      }
    ];
    plants = {
      "0xa4c13813c7c1e284" = {
        name = "Monstera";
        species = "Monstera deliciosa";
        location = "Living Room";
        image = "monstera";
        moisture = {
          min = 30;
          max = 60;
        };
        temperature = {
          min = 18;
          max = 27;
        };
        illuminance = {
          min = 500;
          max = 5000;
        };
      };
    };
    feeds = {
      weather = {
        url = "http://127.0.0.1:4568/api/v2/forecast?place=48.146,%2011.651&units=metric&hours=25&days=6&time_format=24h&tz=Europe/Berlin";
        refresh_seconds = 300;
      };
      transit = {
        name = "Daglfing (S8)";
        url = "https://www.mvg.de/api/bgw-pt/v3/departures?globalId=de:09162:700&limit=8&transportTypes=SBAHN";
        refresh_seconds = 60;
      };
      analytics = {
        sites = [
          "https://lvma.app/stats.json"
          "https://paperzine.app/stats.json"
          "https://bruno-on-tour.de/stats.json"
        ];
        refresh_seconds = 900;
      };
    };
  };
  configFile = pkgs.writeText "hermi-dashboard.json" (builtins.toJSON dashboardConfig);
in
{
  networking.firewall.allowedTCPPorts = [ dashboardPort ];

  systemd = {
    services = {
      hermi-dashboard = {
        description = "Hermi LAN dashboard";
        wantedBy = [ "multi-user.target" ];
        after = [
          "network-online.target"
          "lp-weather-dwd.service"
          "mosquitto.service"
          "zigbee-bootstrap.service"
        ];
        wants = [
          "network-online.target"
          "lp-weather-dwd.service"
          "mosquitto.service"
          "zigbee-bootstrap.service"
        ];
        serviceConfig = {
          DynamicUser = true;
          StateDirectory = "hermi-dashboard";
          StateDirectoryMode = "0750";
          LoadCredential = [ "mqtt-password:/var/lib/zigbee-secrets/mosquitto-dashboard-password" ];
          ExecStart = "${hermiTools}/bin/hermi-dashboard -listen :${toString dashboardPort} -systemctl ${pkgs.systemd}/bin/systemctl -trmnl-dir /run/hermi-trmnl-screens -mqtt-addr 127.0.0.1:1883 -mqtt-user dashboard -mqtt-password-file %d/mqtt-password -mqtt-topic zigbee2mqtt -state-dir /var/lib/hermi-dashboard -config ${configFile}";
          Restart = "on-failure";
          RestartSec = 5;

          AmbientCapabilities = [ "CAP_NET_BIND_SERVICE" ];
          CapabilityBoundingSet = [ "CAP_NET_BIND_SERVICE" ];
          LockPersonality = true;
          MemoryDenyWriteExecute = true;
          NoNewPrivileges = true;
          PrivateDevices = true;
          PrivateTmp = true;
          ProtectClock = true;
          ProtectControlGroups = true;
          ProtectHome = true;
          ProtectHostname = true;
          ProtectKernelLogs = true;
          ProtectKernelModules = true;
          ProtectKernelTunables = true;
          ProtectProc = "invisible";
          ProtectSystem = "strict";
          RestrictAddressFamilies = [
            "AF_UNIX"
            "AF_INET"
            "AF_INET6"
          ];
          RestrictNamespaces = true;
          RestrictRealtime = true;
          RestrictSUIDSGID = true;
          SystemCallArchitectures = "native";
          SystemCallFilter = [ "@system-service" ];
        };
      };

      larapaper-export-screens = {
        description = "Export read-only TRMNL screen snapshots for hermi-dashboard";
        after = [ "podman-larapaper.service" ];
        serviceConfig = {
          Type = "oneshot";
          ExecStart = "${hermiTools}/bin/larapaper-export-screens -db /var/lib/larapaper/database/database.sqlite -storage /var/lib/larapaper/storage -out /run/hermi-trmnl-screens -sqlite ${pkgs.sqlite}/bin/sqlite3";
          RuntimeDirectory = "hermi-trmnl-screens";
          RuntimeDirectoryMode = "0755";
          RuntimeDirectoryPreserve = "yes";

          CapabilityBoundingSet = [ "CAP_DAC_READ_SEARCH" ];
          InaccessiblePaths = [ "/var/lib/larapaper/env" ];
          LockPersonality = true;
          MemoryDenyWriteExecute = true;
          NoNewPrivileges = true;
          PrivateDevices = true;
          PrivateNetwork = true;
          PrivateTmp = true;
          ProtectClock = true;
          ProtectControlGroups = true;
          ProtectHome = true;
          ProtectHostname = true;
          ProtectKernelLogs = true;
          ProtectKernelModules = true;
          ProtectKernelTunables = true;
          ProtectProc = "invisible";
          ProtectSystem = "strict";
          ReadOnlyPaths = [
            "-/var/lib/larapaper/database"
            "-/var/lib/larapaper/storage"
          ];
          RestrictNamespaces = true;
          RestrictRealtime = true;
          RestrictSUIDSGID = true;
          SystemCallArchitectures = "native";
          SystemCallFilter = [ "@system-service" ];
        };
      };
    };

    timers.larapaper-export-screens = {
      description = "Periodically export TRMNL screen snapshots for hermi-dashboard";
      wantedBy = [ "timers.target" ];
      timerConfig = {
        OnBootSec = "30s";
        OnUnitActiveSec = "60s";
        AccuracySec = "10s";
      };
    };
  };
}
