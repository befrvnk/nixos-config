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
        find "$work" -exec touch -d @0 {} +
        (cd "$work" && zip -X -q -r "$out" .)
      '';

  mkCfStatsZip =
    id: zone:
    pkgs.runCommand "trmnl-plugin-${id}.zip"
      {
        nativeBuildInputs = [ pkgs.zip ];
      }
      ''
        work=$(mktemp -d)
        cp -r ${./trmnl-plugins/cf-stats}/. "$work/"
        chmod -R u+w "$work"
        rm -f "$work/sample-data.json"
        substituteInPlace "$work/settings.yml" \
          --replace-fail 'id: cf-stats' 'id: ${id}' \
          --replace-fail 'name: Cloudflare Website Stats' 'name: "Cloudflare: ${zone}"' \
          --replace-fail 'https://lvma.app/stats.json' 'https://${zone}/stats.json'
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
      id = "cf-stats-lvma";
      zip = mkCfStatsZip "cf-stats-lvma" "lvma.app";
    }
    {
      id = "cf-stats-paperzine";
      zip = mkCfStatsZip "cf-stats-paperzine" "paperzine.app";
    }
    {
      id = "cf-stats-bruno";
      zip = mkCfStatsZip "cf-stats-bruno" "bruno-on-tour.de";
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
