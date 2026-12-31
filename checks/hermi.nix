{ inputs, pkgs, ... }:
let
  hermi = inputs.self.nixosConfigurations.hermi.config;
  service = hermi.systemd.services.openchamber.serviceConfig;
  inherit (hermi.networking.firewall) allowedTCPPorts;
  podmanAllowedTCPPorts = hermi.networking.firewall.interfaces.podman0.allowedTCPPorts;
  inherit (hermi.system) autoUpgrade;
  inherit (hermi.virtualisation) oci-containers podman;
  inherit (oci-containers.containers) larapaper;
  larapaperBackup = hermi.systemd.timers.larapaper-backup;
  dashboardService = hermi.systemd.services.hermi-dashboard.serviceConfig;
  weatherService = hermi.systemd.services.lp-weather-dwd.serviceConfig;
  pluginSyncService = hermi.systemd.services.larapaper-sync-plugins.serviceConfig;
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
        && pkgs.lib.hasInfix "hermi-dashboard" dashboardService.ExecStart
      )
      "hermi dashboard must listen on port 80 as a hardened DynamicUser with CAP_NET_BIND_SERVICE and access to /run/dbus for nixos-upgrade.timer status";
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
        && pluginSyncService.EnvironmentFile == "-/var/lib/larapaper/env"
        && pluginSyncService.NoNewPrivileges
        && pluginSyncService.ProtectSystem == "strict"
        && pluginSyncService.RestrictNamespaces
        && pkgs.lib.hasInfix "cf-stats=" pluginSyncService.ExecStart
        && pkgs.lib.hasInfix "google-play-stats=" pluginSyncService.ExecStart
      )
      "hermi LaraPaper must listen on port 4567 without colliding with OpenChamber, expose lp-weather-dwd only to podman0 on port 4568 with systemd hardening, sync declarative plugins including cf-stats and google-play-stats with hardening, load secrets from /var/lib/larapaper/env, omit --init for s6-overlay PID 1, set memory/shm guardrails, and enable daily SQLite backups";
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
}
