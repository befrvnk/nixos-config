{
  lib,
  pkgs,
  ...
}:

{
  home.packages =
    (with pkgs; [
      adw-bluetooth
      antigravity-ide
      celluloid
      chromium
      ddcutil
      domain-check
      github-copilot-app
      gnome-disk-utility
      google-antigravity
      mission-center
      nautilus
      openchamber
      # Icon theme for the bar
      papirus-icon-theme
      powertop
      sushi # nautilus preview
    ])
    # x86_64-only packages (no ARM64 builds available)
    ++ lib.optionals pkgs.stdenv.hostPlatform.isx86_64 [
      pkgs.discord
      pkgs.obsidian
      pkgs.slack
      pkgs.spotify
      (import ./elecwhat.nix { inherit pkgs; })
      (import ./ticktick.nix { inherit pkgs; })
      (import ./upscayl.nix { inherit pkgs; })
    ];
}
