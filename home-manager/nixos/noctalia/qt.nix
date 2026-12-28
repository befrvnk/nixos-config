{
  config,
  pkgs,
  ...
}:
let
  appearance = import ../../../shared/appearance.nix { inherit pkgs; };
  inherit (appearance) fonts;
  versions = [
    "5"
    "6"
  ];
  qtct = version: "qt${version}ct";
in
{
  programs.noctalia.settings.theme.templates.builtin_ids = [ "qt" ];

  xdg.configFile = builtins.listToAttrs (
    map (version: {
      name = "${qtct version}/${qtct version}.conf";
      value.text = ''
        [Appearance]
        color_scheme_path=${config.xdg.configHome}/${qtct version}/colors/noctalia.conf
        custom_palette=true
        icon_theme=${config.gtk.iconTheme.name}
        style=Fusion
        [Fonts]
        fixed="${fonts.monospace.name},${toString fonts.sizes.applications}"
        general="${fonts.sansSerif.name},${toString fonts.sizes.applications}"
      '';
    }) versions
  );

  # Old Noctalia color files may be read-only. As with Ghostty/GTK, back up
  # and privatize only the outputs; keep the main configs declarative.
  noctalia.prepareOutputs = map (version: {
    theme = "${config.xdg.configHome}/${qtct version}/colors/noctalia.conf";
    backup = "${config.xdg.stateHome}/noctalia/${qtct version}.pre-template.conf";
    placeholder = "[ColorScheme]";
  }) versions;
}
