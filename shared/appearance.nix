{ pkgs }:
{
  fonts = {
    serif = {
      package = pkgs.noto-fonts;
      name = "Noto Serif";
    };
    sansSerif = {
      package = pkgs.noto-fonts;
      name = "Noto Sans";
    };
    monospace = {
      package = pkgs.nerd-fonts.jetbrains-mono;
      name = "JetBrainsMono Nerd Font";
    };
    emoji = {
      package = pkgs.noto-fonts-color-emoji;
      name = "Noto Color Emoji";
    };
    sizes = {
      applications = 11;
      desktop = 11;
      terminal = 11;
    };
  };

  cursor = {
    package = pkgs.quintom-cursor-theme;
    name = "Quintom_Snow";
    size = 24;
  };

  opacity.applications = 1.0;

  # Catppuccin Mocha 16-color palette for the Linux virtual console (TTY).
  consoleColors = [
    "1e1e2e"
    "f38ba8"
    "a6e3a1"
    "f9e2af"
    "89b4fa"
    "cba6f7"
    "94e2d5"
    "cdd6f4"
    "585b70"
    "f38ba8"
    "a6e3a1"
    "f9e2af"
    "89b4fa"
    "cba6f7"
    "94e2d5"
    "f5e0dc"
  ];
}
