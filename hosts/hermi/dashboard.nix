{
  pkgs,
  ...
}:

let
  dashboardPort = 80;
  runtimeTools = pkgs.callPackage ../../pkgs/runtime-tools/package.nix { };
in
{
  networking.firewall.allowedTCPPorts = [ dashboardPort ];

  systemd.services.hermi-dashboard = {
    description = "Hermi LAN dashboard";
    wantedBy = [ "multi-user.target" ];
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    serviceConfig = {
      DynamicUser = true;
      ExecStart = "${runtimeTools}/bin/hermi-dashboard -listen :${toString dashboardPort} -systemctl ${pkgs.systemd}/bin/systemctl";
      Restart = "on-failure";
      RestartSec = 5;

      AmbientCapabilities = [ "CAP_NET_BIND_SERVICE" ];
      CapabilityBoundingSet = [ "CAP_NET_BIND_SERVICE" ];
      LockPersonality = true;
      MemoryDenyWriteExecute = true;
      NoNewPrivileges = true;
      PrivateDevices = true;
      PrivateTmp = true;
      ProtectClock = true;
      ProtectControlGroups = true;
      ProtectHome = true;
      ProtectHostname = true;
      ProtectKernelLogs = true;
      ProtectKernelModules = true;
      ProtectKernelTunables = true;
      ProtectProc = "invisible";
      ProtectSystem = "strict";
      RestrictAddressFamilies = [
        "AF_UNIX"
        "AF_INET"
        "AF_INET6"
      ];
      RestrictNamespaces = true;
      RestrictRealtime = true;
      RestrictSUIDSGID = true;
      SystemCallArchitectures = "native";
      SystemCallFilter = [ "@system-service" ];
    };
  };
}
