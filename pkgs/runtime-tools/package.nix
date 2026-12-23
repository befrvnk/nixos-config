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
    description = "Runtime helpers (statusline, theme bridge, overview, theme output preparer, lp-weather-dwd)";
    platforms = lib.platforms.all;
  };
}
