{ inputs, pkgs, ... }:
let
  hermi = inputs.self.nixosConfigurations.hermi.config;
  service = hermi.systemd.services.openchamber.serviceConfig;
  inherit (hermi.system) autoUpgrade;
  nixSettings = hermi.nix.settings;
  substituters = nixSettings.extra-substituters or [ ];
  publicKeys = nixSettings.trusted-public-keys or [ ];
  ciPublicKey = "befrvnk-hermi.cachix.org-1:/TY9OrSSZGxN0AvtjoP5LXYYkt3dIb2Mojqdfvsq+XA=";
in
{
  openchamber-sandbox =
    assert pkgs.lib.assertMsg
      (
        service.ProtectControlGroups
        && service.ProtectKernelModules
        && service.ProtectKernelTunables
        && (service.RestrictNamespaces or false) == false
      )
      "OpenChamber must protect kernel settings, modules and cgroups while allowing bubblewrap namespaces";
    pkgs.runCommand "openchamber-sandbox-check" { } ''
      touch $out
    '';

  hermi-autoupgrade =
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
        && builtins.elem "https://befrvnk-hermi.cachix.org?priority=50" substituters
        && builtins.elem ciPublicKey publicKeys
      )
      "hermi must pin Europe/Berlin timezone, disable flake nixConfig acceptance, and trust prioritized binary caches";
    pkgs.runCommand "hermi-autoupgrade-check" { } ''
      touch $out
    '';
}
