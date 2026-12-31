{
  callPackage,
  lib,
}:
callPackage ../../pkgs/runtime-tools/package.nix {
  pname = "hermi-runtime-tools";
  doCheck = false;
  source = lib.fileset.toSource {
    root = ../../tools;
    fileset = lib.fileset.unions [
      ../../tools/cmd/hermi-dashboard
      ../../tools/cmd/larapaper-export-screens
      ../../tools/cmd/lp-weather-dwd
      ../../tools/go.mod
      ../../tools/hermidashboard
      ../../tools/lpweather
    ];
  };
  subPackages = [
    "cmd/hermi-dashboard"
    "cmd/larapaper-export-screens"
    "cmd/lp-weather-dwd"
  ];
}
