{
  lib,
  osConfig,
  pkgs,
  ...
}:
let
  enabled = osConfig.programs.umbriel.enable;
  hmLib = import ../lib.nix { inherit lib pkgs; };

  powerModeScript = pkgs.writeShellScript "umbriel-power-mode" ''
    export PATH="${
      lib.makeBinPath [
        osConfig.programs.umbriel.package
        pkgs.coreutils
        pkgs.glib
        pkgs.systemd
      ]
    }:$PATH"
    exec ${pkgs.runtime-tools}/bin/umbriel-power-mode "$@"
  '';
in
{
  config = lib.mkIf enabled {
    systemd.user.services.umbriel-power-mode = hmLib.mkGraphicalUserService {
      description = "Disable Umbriel eDP-1 VRR on power-saver profile";
      execStart = "${powerModeScript}";
      unit.ConditionEnvironment = [
        "WAYLAND_DISPLAY"
        "|UMBRIEL_SOCKET"
      ];
    };
  };
}
