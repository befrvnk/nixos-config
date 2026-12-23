{ config, pkgs, ... }:

let
  hermiStatus = pkgs.writeShellScriptBin "hermi-status" (
    builtins.readFile ../../scripts/hermi-status.sh
  );
in
{
  home.packages = with pkgs; [
    acli
    bat
    cloudflared
    devenv
    eza
    fastfetch
    fd
    config.programs.fzf.package
    helix
    hermiStatus
    htop
    imagemagick
    kleinanzeigen
    lf
    nh
    nmap
    pi-bolt
    rsync
    superfile
    tree
    yazi
  ];
}
