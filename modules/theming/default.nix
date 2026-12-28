{ pkgs, ... }:

let
  appearance = import ../../shared/appearance.nix { inherit pkgs; };
  inherit (appearance) fonts;
in
{
  console.colors = appearance.consoleColors;

  # Install qt5ct/qt6ct plugins and export QT_QPA_PLATFORMTHEME=qt5ct so Qt5/Qt6
  # apps read the Noctalia-rendered palettes configured in home-manager/nixos/noctalia/qt.nix.
  qt = {
    enable = true;
    platformTheme = "qt5ct";
  };

  fonts = {
    packages = [
      fonts.serif.package
      fonts.sansSerif.package
      fonts.monospace.package
      fonts.emoji.package
    ];
    fontconfig.defaultFonts = {
      serif = [ fonts.serif.name ];
      sansSerif = [ fonts.sansSerif.name ];
      monospace = [ fonts.monospace.name ];
      emoji = [ fonts.emoji.name ];
    };
  };
}
