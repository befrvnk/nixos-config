{ lib, pkgs, ... }:
{
  home-cleanup = pkgs.callPackage ../pkgs/home-cleanup/package.nix { };

  pi-extension-tests = pkgs.runCommand "pi-extension-tests" { } ''
    test_files="$(${pkgs.findutils}/bin/find ${../home-manager/shared/pi/extensions} \( -name '*.test.ts' -o -name '*.test.mjs' \) | ${pkgs.coreutils}/bin/sort | ${pkgs.gnused}/bin/sed ':a;N;$!ba;s/\n/ /g')"
    ${pkgs.tsx}/bin/tsx --test --test-concurrency=1 $test_files
    touch $out
  '';

  pi-package-smoke = pkgs.runCommand "pi-package-smoke" { } ''
    PI_BIN=${pkgs.pi-coding-agent}/bin/pi \
      ${pkgs.bash}/bin/bash ${../scripts/smoke-test-pi-package.sh} ${../home-manager/shared/pi}
    touch $out
  '';

  # Building this derivation runs `go test`, which checks the Go ports
  # against the golden files captured from the Python implementations.
  runtime-tools = pkgs.callPackage ../pkgs/runtime-tools/package.nix { };

  # Keeps the Python statusline pinned to the same goldens; remove together
  # with the .py file once the Go binary is confirmed live on the hosts.
  runtime-tools-statusline-conformance =
    let
      script = ../home-manager/shared/claude-code/statusline.py;
      input = ../tools/statusline/testdata/input;
      golden = ../tools/statusline/testdata/golden;
    in
    pkgs.runCommand "runtime-tools-statusline-conformance"
      {
        nativeBuildInputs = [
          pkgs.diffutils
          pkgs.python3
        ];
      }
      ''
        mkdir -p work/golden-cwd
        cd work/golden-cwd
        for fixture in ${input}/*.json; do
          name=$(basename "$fixture")
          GIT_PATH=/nonexistent python3 ${script} < "$fixture" > actual
          diff -u ${golden}/$name.out actual
        done
        touch $out
      '';

  inherit (pkgs)
    cliamp
    gh-enhance
    kleinanzeigen
    kotlin-lsp
    pi-coding-agent
    user-scanner
    ;
}
// lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
  inherit (pkgs)
    domain-check
    idea-community
    ;
}
