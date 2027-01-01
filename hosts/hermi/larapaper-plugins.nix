{
  lib,
  pkgs,
  ...
}:

let
  mkPluginZip =
    name: src:
    pkgs.runCommand "trmnl-plugin-${name}.zip"
      {
        nativeBuildInputs = [ pkgs.zip ];
      }
      ''
        work=$(mktemp -d)
        cp -r ${src}/. "$work/"
        chmod -R u+w "$work"
        rm -f "$work/sample-data.json"
        find "$work" -exec touch -d @0 {} +
        (cd "$work" && zip -X -q -r "$out" .)
      '';

  managedPlugins = [
    {
      id = "249564";
      zip = mkPluginZip "lp-weather" ./trmnl-plugins/lp-weather;
    }
    {
      id = "37373";
      zip = mkPluginZip "mvg-munich" ./trmnl-plugins/mvg-munich;
    }
    {
      id = "cf-stats";
      zip = mkPluginZip "cf-stats" ./trmnl-plugins/cf-stats;
    }
    {
      id = "google-play-stats";
      zip = mkPluginZip "google-play-stats" ./trmnl-plugins/google-play-stats;
    }
    {
      id = "plant-monitor";
      zip = mkPluginZip "plant-monitor" ./trmnl-plugins/plant-monitor;
    }
  ];

  syncScript = pkgs.writeShellScript "sync-larapaper-plugins" ''
    export PATH="${
      lib.makeBinPath [
        pkgs.coreutils
        pkgs.curl
      ]
    }"
    exec ${pkgs.bash}/bin/bash ${./scripts/sync-larapaper-plugins.sh} "$@"
  '';

  pluginArgs = lib.concatMapStringsSep " " (p: "${p.id}=${p.zip}") managedPlugins;
in
{
  systemd.services.larapaper-sync-plugins = {
    description = "Sync declarative TRMNL plugins into LaraPaper";
    wantedBy = [ "multi-user.target" ];
    after = [ "podman-larapaper.service" ];
    wants = [ "podman-larapaper.service" ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      EnvironmentFile = "-/var/lib/larapaper/env";
      ExecStart = "${syncScript} ${pluginArgs}";

      CapabilityBoundingSet = "";
      LockPersonality = true;
      NoNewPrivileges = true;
      PrivateDevices = true;
      PrivateTmp = true;
      ProtectControlGroups = true;
      ProtectHome = true;
      ProtectKernelModules = true;
      ProtectKernelTunables = true;
      ProtectSystem = "strict";
      RestrictAddressFamilies = [
        "AF_INET"
        "AF_INET6"
      ];
      RestrictNamespaces = true;
      RestrictSUIDSGID = true;
    };
  };
}
