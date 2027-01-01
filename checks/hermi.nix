{ inputs, pkgs, ... }:
let
  hermi = inputs.self.nixosConfigurations.hermi.config;
  service = hermi.systemd.services.openchamber.serviceConfig;
  t3codeService = hermi.systemd.services.t3code;
  t3codeCfg = t3codeService.serviceConfig;
  inherit (hermi.networking.firewall) allowedTCPPorts;
  podmanAllowedTCPPorts = hermi.networking.firewall.interfaces.podman0.allowedTCPPorts;
  inherit (hermi.system) autoUpgrade;
  inherit (hermi.virtualisation) oci-containers podman;
  inherit (oci-containers.containers) larapaper;
  larapaperBackup = hermi.systemd.timers.larapaper-backup;
  dashboardService = hermi.systemd.services.hermi-dashboard.serviceConfig;
  exportService = hermi.systemd.services.larapaper-export-screens.serviceConfig;
  exportTimer = hermi.systemd.timers.larapaper-export-screens;
  weatherService = hermi.systemd.services.lp-weather-dwd.serviceConfig;
  pluginSyncService = hermi.systemd.services.larapaper-sync-plugins.serviceConfig;
  mosquitto = hermi.services.mosquitto;
  mosquittoListener = builtins.head mosquitto.listeners;
  zigbee = hermi.services.zigbee2mqtt;
  zigbeeUnit = hermi.systemd.services.zigbee2mqtt;
  zigbeeBootstrap = hermi.systemd.services.zigbee-bootstrap;
  udevRules = hermi.services.udev.extraRules;
  nixSettings = hermi.nix.settings;
  substituters = nixSettings.extra-substituters or [ ];
  publicKeys = nixSettings.trusted-public-keys or [ ];
  ciPublicKey = "nix-cache.befrvnk.dev-1:GV3GIMduyAOH+SEGNr6kCS8xxQnjAYfhFg0IMJM2XBo=";
in
{
  openchamber-sandbox =
    assert pkgs.lib.assertMsg
      (
        service.ProtectControlGroups
        && service.ProtectKernelModules
        && service.ProtectKernelTunables
        && service.ProtectProc == "invisible"
        && builtins.elem "/run/dbus" (service.InaccessiblePaths or [ ])
        && (service.RestrictNamespaces or false) == false
      )
      "OpenChamber must protect kernel settings, modules and cgroups, hide other users' processes in /proc and on the system bus, and allow bubblewrap namespaces";
    pkgs.runCommand "openchamber-sandbox-check" { } ''
      touch $out
    '';

  hermi-t3code =
    assert pkgs.lib.assertMsg
      (
        builtins.elem 3773 allowedTCPPorts
        && t3codeCfg.NoNewPrivileges
        && t3codeCfg.PrivateTmp
        && t3codeCfg.LockPersonality
        && t3codeCfg.RestrictSUIDSGID
        && t3codeCfg.ProtectControlGroups
        && t3codeCfg.ProtectKernelModules
        && t3codeCfg.ProtectKernelTunables
        && t3codeCfg.ProtectProc == "invisible"
        && t3codeCfg.ProtectSystem == "strict"
        && builtins.elem "/run/dbus" (t3codeCfg.InaccessiblePaths or [ ])
        && builtins.elem "/var/lib/t3code" (t3codeCfg.ReadWritePaths or [ ])
        && pkgs.lib.hasInfix "opencode" t3codeService.environment.PATH
        && pkgs.lib.hasInfix "gh" t3codeService.environment.PATH
        && pkgs.lib.hasInfix "antigravity-cli" t3codeService.environment.PATH
      )
      "hermi T3 Code must listen on port 3773 with systemd hardening, isolate /run/dbus and /var/lib/t3code, and expose opencode, gh, and antigravity-cli on PATH";
    pkgs.runCommand "hermi-t3code-check" { } ''
      touch $out
    '';

  hermi-dashboard =
    assert pkgs.lib.assertMsg
      (
        builtins.elem 80 allowedTCPPorts
        && dashboardService.DynamicUser
        && dashboardService.NoNewPrivileges
        && dashboardService.ProtectSystem == "strict"
        && dashboardService.ProtectHome
        && dashboardService.ProtectProc == "invisible"
        && dashboardService.RestrictNamespaces
        && builtins.elem "CAP_NET_BIND_SERVICE" (dashboardService.AmbientCapabilities or [ ])
        && builtins.elem "CAP_NET_BIND_SERVICE" (dashboardService.CapabilityBoundingSet or [ ])
        && !(builtins.elem "/run/dbus" (dashboardService.InaccessiblePaths or [ ]))
        && pkgs.lib.hasInfix "hermi-runtime-tools" dashboardService.ExecStart
        && pkgs.lib.hasInfix "hermi-dashboard" dashboardService.ExecStart
        && pkgs.lib.hasInfix "-trmnl-dir /run/hermi-trmnl-screens" dashboardService.ExecStart
        && pkgs.lib.hasInfix "-mqtt-addr 127.0.0.1:1883" dashboardService.ExecStart
        && pkgs.lib.hasInfix "-mqtt-password-file %d/mqtt-password" dashboardService.ExecStart
        && pkgs.lib.hasInfix "-state-dir /var/lib/hermi-dashboard" dashboardService.ExecStart
        && pkgs.lib.hasInfix "-config " dashboardService.ExecStart
        && (dashboardService.StateDirectory or "") == "hermi-dashboard"
        && builtins.elem "mqtt-password:/var/lib/zigbee-secrets/mosquitto-dashboard-password" (
          dashboardService.LoadCredential or [ ]
        )
        && exportService.NoNewPrivileges
        && exportService.PrivateNetwork
        && exportService.ProtectSystem == "strict"
        && exportService.RestrictNamespaces
        && exportService.RuntimeDirectory == "hermi-trmnl-screens"
        && exportService.RuntimeDirectoryPreserve == "yes"
        && builtins.elem "/var/lib/larapaper/env" (exportService.InaccessiblePaths or [ ])
        && pkgs.lib.hasInfix "hermi-runtime-tools" exportService.ExecStart
        && pkgs.lib.hasInfix "larapaper-export-screens" exportService.ExecStart
        && builtins.elem "timers.target" exportTimer.wantedBy
      )
      "hermi dashboard must listen on port 80 as a hardened DynamicUser with CAP_NET_BIND_SERVICE, access to /run/dbus for nixos-upgrade.timer status, and consume read-only TRMNL screen snapshots exported to /run/hermi-trmnl-screens without exposing /var/lib/larapaper/env";
    pkgs.runCommand "hermi-dashboard-check" { } ''
      touch $out
    '';

  hermi-larapaper =
    assert pkgs.lib.assertMsg (
      oci-containers.backend == "podman"
      && podman.enable
      && podman.autoPrune.enable
      && pkgs.lib.hasPrefix "ghcr.io/usetrmnl/larapaper:" larapaper.image
      && !(pkgs.lib.hasSuffix ":latest" larapaper.image)
    ) "hermi LaraPaper must run via Podman with auto-prune and a pinned upstream image tag";
    assert pkgs.lib.assertMsg
      (
        builtins.elem 3000 allowedTCPPorts
        && builtins.elem 4567 allowedTCPPorts
        && !(builtins.elem 4568 allowedTCPPorts)
        && builtins.elem 4568 podmanAllowedTCPPorts
        && builtins.elem "4567:8080" larapaper.ports
        && builtins.elem "/var/lib/larapaper/env" larapaper.environmentFiles
        && !(larapaper.environment ? APP_KEY)
        && !(builtins.elem "--init" larapaper.extraOptions)
        && builtins.elem "--add-host=host.containers.internal:host-gateway" larapaper.extraOptions
        && builtins.elem "--memory=2g" larapaper.extraOptions
        && builtins.elem "--shm-size=256m" larapaper.extraOptions
        && builtins.elem "timers.target" larapaperBackup.wantedBy
        && weatherService.DynamicUser
        && weatherService.NoNewPrivileges
        && weatherService.ProtectSystem == "strict"
        && weatherService.RestrictNamespaces
        && pkgs.lib.hasInfix "hermi-runtime-tools" weatherService.ExecStart
        && pluginSyncService.EnvironmentFile == "-/var/lib/larapaper/env"
        && pluginSyncService.NoNewPrivileges
        && pluginSyncService.ProtectSystem == "strict"
        && pluginSyncService.RestrictNamespaces
        && pkgs.lib.hasInfix "cf-stats=" pluginSyncService.ExecStart
        && pkgs.lib.hasInfix "google-play-stats=" pluginSyncService.ExecStart
        && pkgs.lib.hasInfix "plant-monitor=" pluginSyncService.ExecStart
      )
      "hermi LaraPaper must listen on port 4567 without colliding with OpenChamber, expose lp-weather-dwd only to podman0 on port 4568 with systemd hardening, sync declarative plugins including cf-stats, google-play-stats, and plant-monitor with hardening, load secrets from /var/lib/larapaper/env, omit --init for s6-overlay PID 1, set memory/shm guardrails, and enable daily SQLite backups";
    # Other local users can read every process's argv via /proc/<pid>/cmdline.
    # Run the plugin sync against a fake curl that records its argv and stdin.
    pkgs.runCommand "hermi-larapaper-check" { } ''
      mkdir bin
      cat > bin/curl <<'EOF'
      #!${pkgs.runtimeShell}
      printf '%s\n' "$@" >> "$NIX_BUILD_TOP/curl-argv"
      case " $* " in
        *" -w "*) printf 200 ;;
        *) cat >> "$NIX_BUILD_TOP/curl-stdin" ;;
      esac
      EOF
      chmod +x bin/curl

      token='1|hermi-check-token'
      PATH="$PWD/bin:$PATH" LARAPAPER_API_TOKEN="$token" \
        ${pkgs.runtimeShell} ${../hosts/hermi/scripts/sync-larapaper-plugins.sh} 1=/plugin.zip
      if grep -qF "$token" curl-argv; then
        echo "sync-larapaper-plugins.sh must not pass LARAPAPER_API_TOKEN in curl's argv" >&2
        exit 1
      fi
      if ! grep -qF "Authorization: Bearer $token" curl-stdin; then
        echo "sync-larapaper-plugins.sh must send the Authorization header to curl on stdin" >&2
        exit 1
      fi
      touch $out
    '';

  hermi-autoupgrade =
    assert pkgs.lib.assertMsg (
      hermi.system.configurationRevision == null
    ) "hermi must not embed the Git revision: flake-update publishes the system before committing";
    assert pkgs.lib.assertMsg
      (
        autoUpgrade.enable
        && autoUpgrade.flake == "github:befrvnk/nixos-config#hermi"
        && autoUpgrade.allowReboot
        && !autoUpgrade.persistent
        && autoUpgrade.rebootWindow.lower == "04:30"
        && autoUpgrade.rebootWindow.upper == "06:00"
        && builtins.elem "max-jobs" autoUpgrade.flags
        && builtins.elem "0" autoUpgrade.flags
        && (nixSettings.always-allow-substitutes or false)
        && !(builtins.elem "--accept-flake-config" autoUpgrade.flags)
      )
      "hermi autoUpgrade must pull from main overnight with max-jobs=0 and always-allow-substitutes, rebootWindow, and without --accept-flake-config";
    assert pkgs.lib.assertMsg
      (
        hermi.time.timeZone == "Europe/Berlin"
        && !(nixSettings.accept-flake-config or true)
        && builtins.elem "https://nixos-raspberrypi.cachix.org?priority=41" substituters
        && builtins.elem "https://nix-cache.befrvnk.dev?priority=50" substituters
        && builtins.elem ciPublicKey publicKeys
      )
      "hermi must pin Europe/Berlin timezone, disable flake nixConfig acceptance, and trust prioritized binary caches";
    pkgs.runCommand "hermi-autoupgrade-check" { } ''
      touch $out
    '';

  hermi-zigbee =
    assert pkgs.lib.assertMsg
      (
        mosquitto.enable
        && mosquitto.persistence
        && mosquittoListener.address == "127.0.0.1"
        && mosquittoListener.port == 1883
        && (mosquittoListener.settings.allow_anonymous or true) == false
        && !(builtins.elem 1883 allowedTCPPorts)
        &&
          (mosquittoListener.users.zigbee2mqtt.passwordFile or "")
          == "/var/lib/zigbee-secrets/mosquitto-z2m-password"
        && builtins.elem "readwrite zigbee2mqtt/#" (mosquittoListener.users.zigbee2mqtt.acl or [ ])
        &&
          (mosquittoListener.users.dashboard.passwordFile or "")
          == "/var/lib/zigbee-secrets/mosquitto-dashboard-password"
        && builtins.elem "read zigbee2mqtt/#" (mosquittoListener.users.dashboard.acl or [ ])
        && (mosquittoListener.users.zigbee2mqtt.password or null) == null
        && (mosquittoListener.users.dashboard.password or null) == null
      )
      "hermi Mosquitto must enable persistence, listen only on 127.0.0.1:1883 without anonymous access, and configure scoped file-backed users for zigbee2mqtt (rw) and dashboard (ro)";
    assert pkgs.lib.assertMsg
      (
        zigbee.enable
        && builtins.elem 8080 allowedTCPPorts
        && zigbee.settings.serial.port == "/dev/zigbee"
        && zigbee.settings.serial.adapter == "ember"
        && zigbee.settings.permit_join == false
        && (zigbee.settings.device_options.retain or false)
        && (zigbee.settings.advanced.last_seen or "") == "ISO_8601"
        && zigbee.settings.mqtt.password == "!secret.yaml mqtt_password"
        && zigbee.settings.advanced.network_key == "!secret.yaml network_key"
        && (zigbeeUnit.unitConfig.ConditionPathExists or "") == "/dev/zigbee"
        && builtins.elem "dialout" (zigbeeUnit.serviceConfig.SupplementaryGroups or [ ])
        && pkgs.lib.hasInfix "10c4" udevRules
        && pkgs.lib.hasInfix "ea60" udevRules
        && pkgs.lib.hasInfix ''SYMLINK+="zigbee"'' udevRules
        && builtins.elem "mosquitto.service" (zigbeeBootstrap.before or [ ])
        && builtins.elem "zigbee2mqtt.service" (zigbeeBootstrap.before or [ ])
      )
      "hermi Zigbee2MQTT must expose port 8080, use /dev/zigbee with ember adapter, retain messages, keep secrets in secret.yaml, skip cleanly when unplugged via ConditionPathExists, include udev rule for 10c4:ea60, and order zigbee-bootstrap before mosquitto and zigbee2mqtt";
    pkgs.runCommand "hermi-zigbee-check" { } ''
      touch $out
    '';
}
