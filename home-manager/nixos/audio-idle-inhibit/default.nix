{ lib, pkgs, ... }:

let
  hmLib = import ../lib.nix { inherit lib pkgs; };
  audioIdleInhibitScript = pkgs.writeShellScript "audio-idle-inhibit" ''
    export PATH="${
      lib.makeBinPath [
        pkgs.coreutils
        pkgs.pipewire
        pkgs.systemd
        pkgs.wireplumber
      ]
    }:$PATH"
    exec ${pkgs.runtime-tools}/bin/audio-idle-inhibit "$@"
  '';
in
{
  # Prevent idle/suspend while audio is actually playing
  # Uses wpctl to detect actual audio activity (not just connected streams)
  # This solves the clamshell mode issue where browser streams stay "connected"
  systemd.user.services.audio-idle-inhibit = hmLib.mkGraphicalUserService {
    description = "Prevent idle/suspend when audio is playing";
    execStart = "${audioIdleInhibitScript}";
    restartSec = "10";
  };
}
