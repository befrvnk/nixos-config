{
  lib,
  buildGoModule,
  git,
  pname ? "runtime-tools",
  source ? ../../tools,
  subPackages ? null,
  doCheck ? true,
}:
buildGoModule (
  {
    inherit doCheck pname;
    src = source;
    version = "0.1.0";
    vendorHash = null;

    nativeCheckInputs = lib.optionals doCheck [ git ];

    meta = {
      description = "Runtime helpers and event-driven watchers";
      platforms = lib.platforms.all;
    };
  }
  // lib.optionalAttrs (subPackages != null) { inherit subPackages; }
)
