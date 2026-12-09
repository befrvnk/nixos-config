{ inputs, hostConfig, ... }:

{
  imports = [
    # Shared modules (cross-platform)
    ../shared

    # NixOS-specific modules
    inputs.zen-browser.homeModules.beta
    ./1password-app.nix
    ./1password-session
    ./agent-signing.nix
    ./android
    ./audio-idle-inhibit
    ./audio-keep-alive
    ./emacs.nix
    ./gammastep.nix
    ./antigravity-cli.nix
    ./ghostty.nix

    ./desktop-tools
    ./intellij
    ./luciole.nix
    ./noctalia
    ./nushell.nix
    ./obsidian.nix
    ./packages.nix
    ./pi.nix
    ./polkit-agent.nix
    ./profile-sync-daemon.nix
    ./signal.nix
    ./spotify-suspend
    ./stylix.nix
    ./swaylock.nix
    ./udiskie.nix
    ./vicinae.nix
    ./zen-browser
  ];

  home = {
    username = hostConfig.primaryUser;
    inherit (hostConfig) homeDirectory;
    stateVersion = "25.05";

    # Enable Wayland support for Electron apps (Discord, Slack, etc.)
    # This tells Electron to use the Ozone platform layer with Wayland flags:
    # --ozone-platform-hint=auto --enable-features=WaylandWindowDecorations --enable-wayland-ime=true
    # Without this, Electron apps may fall back to X11 mode causing rendering issues
    sessionVariables = {
      NIXOS_OZONE_WL = "1";
    };
  };

}
