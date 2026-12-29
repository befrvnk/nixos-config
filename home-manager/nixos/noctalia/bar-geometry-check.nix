{
  patches,
  pkgs,
  source,
}:
let
  patched = pkgs.applyPatches {
    name = "noctalia-bar-geometry-source";
    src = source;
    inherit patches;
    patchFlags = [
      "-p1"
      "--fuzz=0"
    ];
  };
in
pkgs.runCommandCC "noctalia-bar-geometry-check" { } ''
  mkdir -p $out/bin
  ${pkgs.runtime-tools}/bin/extract-bar-geometry ${source} ${patched} > native-bar-geometry.h
  $CXX -std=c++23 -ffunction-sections -fdata-sections -Wl,--gc-sections \
    -I. -I${patched}/src -I${patched}/lib ${./test_bar_geometry.cpp} \
    ${patched}/lib/ui/surface_shadow.cpp \
    ${patched}/lib/render/animation/animation.cpp -o $out/bin/probe
  $out/bin/probe
''
