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
    description = "Runtime helpers and event-driven watchers";
    platforms = lib.platforms.all;
  };
}
