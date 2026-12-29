{
  pkgs,
  lib,
  hostConfig,
  ...
}:
let
  lidMonitorScript = pkgs.writeShellScript "fprintd-lid-monitor" ''
    export PATH="${
      lib.makeBinPath [
        pkgs.coreutils
        pkgs.glib
        pkgs.systemd
      ]
    }:$PATH"
    exec ${pkgs.runtime-tools}/bin/fprintd-lid-monitor "$@"
  '';
in
# Only enable lid management on hosts that have fingerprint readers
lib.mkIf (hostConfig.hasFingerprint or false) {
  # Systemd service to manage fprintd based on lid state
  # Stops fprintd when lid is closed, starts it on-demand when opened
  systemd.services.fprintd-lid-manager = {
    description = "Manage fprintd service based on laptop lid state";
    wantedBy = [ "multi-user.target" ];
    wants = [ "upower.service" ];
    after = [ "upower.service" ];

    serviceConfig = {
      Type = "simple";
      Restart = "always";
      RestartSec = "5s";
      ExecStart = "${lidMonitorScript}";
    };
  };
}
