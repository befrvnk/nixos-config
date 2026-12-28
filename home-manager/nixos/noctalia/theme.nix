{
  pkgs,
  ...
}:
let
  appearance = import ../../../shared/appearance.nix { inherit pkgs; };
  inherit (appearance) fonts;
in
{
  # Keep GNOME font defaults declaratively while letting Noctalia own
  # color-scheme at runtime (light maps to "default").
  dconf.settings."org/gnome/desktop/interface" = {
    font-name = "${fonts.sansSerif.name} ${toString fonts.sizes.applications}";
    document-font-name = "${fonts.serif.name} ${toString (fonts.sizes.applications - 1)}";
    monospace-font-name = "${fonts.monospace.name} ${toString fonts.sizes.applications}";
  };

  programs.noctalia.settings.theme = {
    mode = "auto";
    shell_mode = "follow";
    sync_color_scheme = true;
  };
}
