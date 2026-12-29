{
  patches,
  pkgs,
  source,
}:
let
  patched = pkgs.applyPatches {
    name = "noctalia-tray-anchor-source";
    src = source;
    inherit patches;
    patchFlags = [
      "-p1"
      "--fuzz=0"
    ];
  };
in
pkgs.runCommandCC "noctalia-tray-anchor-check" { } ''
  mkdir -p $out/bin
  ${pkgs.runtime-tools}/bin/extract-tray-anchor ${source} ${patched} > native-tray-anchor.h
  $CXX -std=c++23 -I. ${./test_tray_anchor.cpp} -o $out/bin/probe
  $out/bin/probe
''
