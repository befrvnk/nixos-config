{
  lib,
  pkgs,
  ...
}:

let
  # Pinned release tag so hermi's overnight auto-upgrade never pulls an unexpected
  # breaking image. Bump deliberately after checking upstream release notes.
  larapaperImage = "ghcr.io/usetrmnl/larapaper:0.52.1";
  larapaperPort = 4567;
  weatherPort = 4568;
  stateDir = "/var/lib/larapaper";
  envFile = "${stateDir}/env";
  runtimeTools = pkgs.callPackage ../../pkgs/runtime-tools/package.nix { };
in
{
  imports = [ ./larapaper-plugins.nix ];

  networking.firewall = {
    allowedTCPPorts = [ larapaperPort ];
    interfaces.podman0.allowedTCPPorts = [ weatherPort ];
  };

  virtualisation = {
    podman = {
      enable = true;
      autoPrune = {
        enable = true;
        dates = "weekly";
        flags = [ "--all" ];
      };
    };

    oci-containers = {
      backend = "podman";
      containers.larapaper = {
        image = larapaperImage;
        autoStart = true;
        ports = [ "${toString larapaperPort}:8080" ];
        environment = {
          APP_URL = "http://192.168.178.71:${toString larapaperPort}";
          DB_DATABASE = "database/storage/database.sqlite";
          FORCE_HTTPS = "false";
          PHP_OPCACHE_ENABLE = "1";
          TRMNL_PROXY_REFRESH_MINUTES = "15";
          TZ = "Europe/Berlin";
        };
        environmentFiles = [ envFile ];
        volumes = [
          "${stateDir}/database:/var/www/html/database/storage:U"
          "${stateDir}/storage:/var/www/html/storage/app/public/images/generated:U"
        ];
        # Do not pass `--init`: the ServerSideUp base image uses s6-overlay
        # (`/init`) which requires PID 1 and already reaps child processes.
        extraOptions = [
          "--add-host=host.containers.internal:host-gateway"
          "--memory=2g"
          "--shm-size=256m"
        ];
      };
    };
  };

  systemd = {
    # Use `-` for UID/GID on container-mounted subdirectories so rebuilds do not
    # reset ownership applied by Podman's `:U` volume flag.
    tmpfiles.rules = [
      "d ${stateDir} 0750 root root -"
      "d ${stateDir}/backups 0750 root root -"
      "d ${stateDir}/database - - - -"
      "d ${stateDir}/storage - - - -"
    ];

    services = {
      lp-weather-dwd = {
        description = "LP Weather adapter backed by Open-Meteo DWD ICON";
        wantedBy = [ "multi-user.target" ];
        after = [ "network-online.target" ];
        wants = [ "network-online.target" ];
        serviceConfig = {
          DynamicUser = true;
          ExecStart = "${runtimeTools}/bin/lp-weather-dwd -listen :${toString weatherPort}";
          Restart = "on-failure";
          RestartSec = 5;

          CapabilityBoundingSet = "";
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

      podman-larapaper = {
        after = [ "lp-weather-dwd.service" ];
        wants = [ "lp-weather-dwd.service" ];
        preStart = lib.mkBefore ''
          if ! ${pkgs.gnugrep}/bin/grep -q '^APP_KEY=base64:.' ${envFile} 2>/dev/null; then
            echo "Missing APP_KEY=base64:... in ${envFile} (see docs/hermi-trmnl-setup.md)" >&2
            exit 1
          fi
        '';
      };

      larapaper-backup = {
        description = "Back up LaraPaper SQLite database";
        serviceConfig = {
          Type = "oneshot";
          UMask = "0077";
          ExecStart = pkgs.writeShellScript "larapaper-backup" ''
            set -euo pipefail
            db="${stateDir}/database/database.sqlite"
            [ -f "$db" ] || exit 0
            ${pkgs.sqlite}/bin/sqlite3 "$db" ".backup '${stateDir}/backups/database-$(${pkgs.coreutils}/bin/date +%F).sqlite'"
            ${pkgs.findutils}/bin/find ${stateDir}/backups -maxdepth 1 -name 'database-*.sqlite' -mtime +14 -delete
          '';
        };
      };
    };

    timers.larapaper-backup = {
      description = "Daily backup of LaraPaper SQLite database";
      wantedBy = [ "timers.target" ];
      timerConfig = {
        OnCalendar = "03:30";
        Persistent = true;
        RandomizedDelaySec = "10min";
      };
    };
  };
}
