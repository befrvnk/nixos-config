{ pkgs }:
pkgs.writeShellScriptBin "safe-suspend" ''
  export PATH="${
    pkgs.lib.makeBinPath [
      pkgs.libnotify
      pkgs.systemd
    ]
  }"
  exec ${pkgs.runtime-tools}/bin/safe-suspend "$@"
''
