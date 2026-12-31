{
  pkgs,
  ...
}:

let
  dashboardPort = 80;
  runtimeTools = pkgs.callPackage ../../pkgs/runtime-tools/package.nix { };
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
          "mosquitto.service"
          "zigbee-bootstrap.service"
        ];
        wants = [
          "network-online.target"
          "mosquitto.service"
          "zigbee-bootstrap.service"
        ];
        serviceConfig = {
          DynamicUser = true;
          StateDirectory = "hermi-dashboard";
          StateDirectoryMode = "0750";
          LoadCredential = [ "mqtt-password:/var/lib/zigbee-secrets/mosquitto-dashboard-password" ];
          ExecStart = "${runtimeTools}/bin/hermi-dashboard -listen :${toString dashboardPort} -systemctl ${pkgs.systemd}/bin/systemctl -trmnl-dir /run/hermi-trmnl-screens -zigbee2mqtt-url http://127.0.0.1:8080/ -mqtt-addr 127.0.0.1:1883 -mqtt-user dashboard -mqtt-password-file %d/mqtt-password -mqtt-topic zigbee2mqtt -state-dir /var/lib/hermi-dashboard";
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
          ExecStart = "${runtimeTools}/bin/larapaper-export-screens -db /var/lib/larapaper/database/database.sqlite -storage /var/lib/larapaper/storage -out /run/hermi-trmnl-screens -sqlite ${pkgs.sqlite}/bin/sqlite3";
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
