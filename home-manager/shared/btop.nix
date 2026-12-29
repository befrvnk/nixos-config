{
  programs.btop = {
    enable = true;
    settings = {
      # NixOS sets the Noctalia theme; Darwin keeps btop's default theme.
      vim_keys = false; # Use default keybindings (arrow keys)
      update_ms = 1000; # Normal update rate (1 second)
    };
  };
}
