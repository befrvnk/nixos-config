{ pkgs, ... }:

let
  appearance = import ../../shared/appearance.nix { inherit pkgs; };
  inherit (appearance) cursor fonts;
in
{
  fonts.fontconfig = {
    enable = true;
    defaultFonts = {
      serif = [ fonts.serif.name ];
      sansSerif = [ fonts.sansSerif.name ];
      monospace = [ fonts.monospace.name ];
      emoji = [ fonts.emoji.name ];
    };
  };

  home = {
    packages = [
      fonts.serif.package
      fonts.sansSerif.package
      fonts.monospace.package
      fonts.emoji.package
    ];
    pointerCursor = {
      enable = true;
      inherit (cursor) name package size;
      gtk.enable = false;
      x11.enable = false;
    };
  };
}
