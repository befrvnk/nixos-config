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
      description = "Switch Umbriel eDP-1 refresh rate on power-saver profile";
      execStart = "${powerModeScript}";
      unit.ConditionEnvironment = [
        "WAYLAND_DISPLAY"
        "|UMBRIEL_SOCKET"
      ];
    };
  };
}
