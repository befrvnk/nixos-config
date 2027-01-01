{
  lib,
  pkgs,
  ...
}:

let
  t3codePort = 3773;
  stateDir = "/var/lib/t3code";
  t3code = pkgs.callPackage ../../pkgs/t3code/package.nix { };
in
{
  nixpkgs.config.allowUnfreePredicate = pkg: builtins.elem (lib.getName pkg) [ "antigravity-cli" ];

  networking.firewall.allowedTCPPorts = [ t3codePort ];

  users = {
    users.t3code = {
      isSystemUser = true;
      group = "t3code";
      home = stateDir;
      createHome = true;
    };
    groups.t3code = { };
  };

  environment.systemPackages = [
    pkgs.antigravity-cli
    pkgs.gh
    t3code
  ];

  systemd.services.t3code = {
    description = "T3 Code headless server";
    wantedBy = [ "multi-user.target" ];
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    environment = {
      HOME = stateDir;
      T3CODE_HOME = "${stateDir}/.t3";
      PATH = lib.mkForce (
        lib.makeBinPath [
          pkgs.antigravity-cli
          pkgs.bash
          pkgs.coreutils
          pkgs.curl
          pkgs.gh
          pkgs.git
          pkgs.gnugrep
          pkgs.gnused
          pkgs.neovim
          pkgs.nodejs_22
          pkgs.opencode
          t3code
        ]
      );
    };
    serviceConfig = {
      User = "t3code";
      Group = "t3code";
      WorkingDirectory = stateDir;
      StateDirectory = "t3code";
      StateDirectoryMode = "0750";
      EnvironmentFile = "-${stateDir}/env";
      ExecStart = "${t3code}/bin/t3 serve --lan --port ${toString t3codePort}";
      Restart = "on-failure";
      RestartSec = 5;
      UMask = "0077";

      # Keep the system view read-only outside /var/lib/t3code and hide other
      # users' processes (and argv) from /proc and the system D-Bus. Leave
      # RestrictNamespaces unset in case agent CLIs or bundled sandboxes need
      # user namespaces.
      InaccessiblePaths = [ "/run/dbus" ];
      LockPersonality = true;
      NoNewPrivileges = true;
      PrivateTmp = true;
      ProtectControlGroups = true;
      ProtectKernelModules = true;
      ProtectKernelTunables = true;
      ProtectProc = "invisible";
      ProtectSystem = "strict";
      ReadWritePaths = [ stateDir ];
      RestrictAddressFamilies = [
        "AF_UNIX"
        "AF_INET"
        "AF_INET6"
      ];
      RestrictSUIDSGID = true;
    };
  };
}
