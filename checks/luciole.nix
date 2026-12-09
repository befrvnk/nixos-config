{ inputs, pkgs, ... }:
let
  cfg = inputs.self.nixosConfigurations.framework.config;
  home = cfg.home-manager.users.frank;
  package = inputs.luciole.packages.${pkgs.stdenv.hostPlatform.system}.default;
in
{
  luciole =
    assert pkgs.lib.assertMsg (
      home.programs.luciole.enable
      && home.programs.luciole.package == package
      && pkgs.lib.elem package home.home.packages
      # GUI preferences stay writable in settings.toml.
      && home.programs.luciole.settings == { }
      # Trash and remote folders need the system GVfs service, not just the
      # GIO modules supplied by the package wrapper.
      && cfg.services.gvfs.enable
      # The file picker remains an optional, separately requested step.
      && !(home.xdg.portal.config.umbriel ? "org.freedesktop.impl.portal.FileChooser")
    ) "Luciole must come from the pinned input with GVfs enabled and unchanged portal routing";
    pkgs.runCommand "luciole-check" { } ''
      touch $out
    '';
}
