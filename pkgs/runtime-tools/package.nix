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
    description = "Runtime helpers ported from Python (statusline, later theme bridge, overview, theme output preparer)";
    platforms = lib.platforms.all;
  };
}
