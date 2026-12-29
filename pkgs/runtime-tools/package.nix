{
  lib,
  buildGoModule,
}:
buildGoModule {
  pname = "runtime-tools";
  version = "0.1.0";

  src = ../../tools;
  vendorHash = null;

  meta = {
    description = "Runtime helpers (statusline, overview, theme output preparer, lp-weather-dwd, umbriel-power-mode, audio-idle-inhibit)";
    platforms = lib.platforms.all;
  };
}
