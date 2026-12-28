{
  lib,
  osConfig,
  pkgs,
  ...
}:
let
  enabled = osConfig.programs.umbriel.enable;
  hmLib = import ../lib.nix { inherit lib pkgs; };

  powerModeScript = hmLib.mkPathWrappedScript {
    name = "umbriel-power-mode";
    packages = [
      osConfig.programs.umbriel.package
      pkgs.coreutils
      pkgs.glib
      pkgs.gnused
      pkgs.systemd
    ];
    script = ./power-mode.sh;
  };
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
