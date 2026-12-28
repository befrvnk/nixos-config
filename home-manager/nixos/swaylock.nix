_: {
  # Rollback-only fallback pending the remaining recovery/output security review.
  programs.swaylock = {
    enable = true;
    settings = {
      color = "1e1e2e";
      font-size = 24;
      indicator-idle-visible = false;
      indicator-radius = 100;
      indicator-thickness = 12;
      inside-color = "1e1e2e";
      inside-clear-color = "1e1e2e";
      inside-ver-color = "1e1e2e";
      inside-wrong-color = "1e1e2e";
      key-hl-color = "a6e3a1";
      ring-color = "89b4fa";
      ring-clear-color = "f9e2af";
      ring-ver-color = "cba6f7";
      ring-wrong-color = "f38ba8";
      show-failed-attempts = true;
      text-color = "cdd6f4";
      text-clear-color = "f9e2af";
      text-ver-color = "cba6f7";
      text-wrong-color = "f38ba8";
    };
  };

  services.swayidle.enable = false;
}
