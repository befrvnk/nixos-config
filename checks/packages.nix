{ lib, pkgs, ... }:
{
  home-cleanup = pkgs.callPackage ../pkgs/home-cleanup/package.nix { };

  # Building this derivation runs `go test`, which checks the Go ports
  # against the golden files captured from the Python implementations.
  runtime-tools = pkgs.callPackage ../pkgs/runtime-tools/package.nix { };

  inherit (pkgs)
    kleinanzeigen
    kotlin-lsp
    pi-bolt
    ;
}
// lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
  inherit (pkgs)
    idea-community
    t3code
    ;
}
