{
  lib,
  buildGoModule,
  git,
}:
buildGoModule {
  pname = "runtime-tools";
  version = "0.1.0";

  src = ../../tools;
  vendorHash = null;

  nativeCheckInputs = [ git ];

  meta = {
    description = "Runtime helpers and event-driven watchers";
    platforms = lib.platforms.all;
  };
}
