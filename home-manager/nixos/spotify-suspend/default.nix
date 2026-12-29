{ lib, pkgs, ... }:

let
  hmLib = import ../lib.nix { inherit lib pkgs; };

  # Watch login1 PrepareForSleep on the system bus to pause/resume Spotify
  handleSpotifySuspendScript = pkgs.writeShellScript "handle-spotify-suspend" ''
    export PATH="${
      lib.makeBinPath [
        pkgs.coreutils
        pkgs.glib
        pkgs.playerctl
      ]
    }:$PATH"
    exec ${pkgs.runtime-tools}/bin/spotify-suspend-handler "$@"
  '';
in
{
  # Pause/resume Spotify during any suspend to prevent crashes
  # Spotify can crash when audio devices disconnect during suspend
  systemd.user.services.spotify-suspend-handler = hmLib.mkGraphicalUserService {
    description = "Pause/resume Spotify during suspend to prevent crashes";
    execStart = "${handleSpotifySuspendScript}";
  };
}
