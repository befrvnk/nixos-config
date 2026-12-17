{ inputs, pkgs, ... }:
let
  service = inputs.self.nixosConfigurations.hermi.config.systemd.services.openchamber.serviceConfig;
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
}
