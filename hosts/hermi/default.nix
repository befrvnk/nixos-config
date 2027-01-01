{
  lib,
  nixos-raspberrypi,
  pkgs,
  ...
}:

let
  openchamber = pkgs.callPackage ../../pkgs/openchamber/package.nix { };
in
{
  imports = [
    ./dashboard.nix
    ./larapaper.nix
    ./t3code.nix
    ./zigbee.nix
    nixos-raspberrypi.nixosModules.raspberry-pi-4.base
    nixos-raspberrypi.nixosModules.sd-image
  ];

  # The sd-image profile enables ZFS support via profiles/base.nix, but hermi is
  # ext4-only. Disable it to silence the boot.zfs.forceImportRoot eval warning and
  # avoid pulling the zfs kernel module, services, and package into the image.
  boot.supportedFilesystems.zfs = lib.mkForce false;

  networking = {
    hostName = "hermi";
    networkmanager.enable = true;
    firewall = {
      enable = true;
      allowedTCPPorts = [
        22
        3000
      ];
    };
  };

  time.timeZone = "Europe/Berlin";

  nix = {
    settings = {
      accept-flake-config = false;
      # NixOS marks the system toplevel (and other trivial builders)
      # allowSubstitutes = false. With autoUpgrade's max-jobs = 0 Nix would then
      # refuse to realise it ("Cannot build") instead of fetching it from
      # nix-cache.befrvnk.dev, where hermi-publish pushes the closure delta.
      always-allow-substitutes = true;
      experimental-features = [
        "nix-command"
        "flakes"
      ];

      # Prefer official caches over the CI cache (cache.nixos.org defaults to 40).
      extra-substituters = [
        "https://nixos-raspberrypi.cachix.org?priority=41"
        "https://nix-cache.befrvnk.dev?priority=50"
      ];

      # Trust the Framework's local deploy key, upstream caches, and the
      # self-managed Cloudflare R2 CI signing key. See docs/hermi-raspberry-pi-setup.md.
      trusted-public-keys = [
        "cache.nixos.org-1:6NCHdD59X431o0gWypbMrAURkbJ16ZPMQFGspcDShjY="
        "hermi-signing:Me8nPXnFEi62cG/h0k4ZjJmnWFT3kzsbWTWpW+YPoHI="
        "nix-cache.befrvnk.dev-1:GV3GIMduyAOH+SEGNr6kCS8xxQnjAYfhFg0IMJM2XBo="
        "nixos-raspberrypi.cachix.org-1:4iMO9LXa8BqhU+Rpg6LQKiGa2lsNh/j2oiYLNOQ5sPI="
      ];
    };

    # The SD card is small and remote deploys add store paths on every switch.
    # Persistent timers catch up after the Pi has been offline.
    gc = {
      automatic = true;
      dates = "weekly";
      options = "--delete-older-than 14d";
      persistent = true;
    };
    optimise.automatic = true;
  };

  services.openssh = {
    enable = true;
    hostKeys = [
      {
        path = "/etc/ssh/ssh_host_ed25519_key";
        type = "ed25519";
      }
    ];
    settings = {
      # Accept TERM from the Framework (SetEnv in home-manager/shared/ssh.nix)
      # so Ghostty's xterm-ghostty value never reaches the Pi's ncurses.
      AcceptEnv = [ "TERM" ];
      AllowAgentForwarding = false;
      AllowUsers = [ "frank" ];
      AuthenticationMethods = "publickey";
      KbdInteractiveAuthentication = false;
      MaxAuthTries = 3;
      PasswordAuthentication = false;
      PermitRootLogin = "no";
      X11Forwarding = false;
    };
  };

  users = {
    users = {
      frank = {
        isNormalUser = true;
        extraGroups = [ "wheel" ];
        openssh.authorizedKeys.keys = [
          "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINORbEqnNt1PuKmKZn0BW/lmbAvy8L6+q1V9PP9W4vQg"
        ];
      };

      # Headless OpenChamber server for mobile and remote agent work.
      openchamber = {
        isSystemUser = true;
        group = "openchamber";
        home = "/var/lib/openchamber";
        createHome = true;
      };
    };
    groups.openchamber = { };
  };

  # The image has no password hash for frank. SSH public-key authentication is
  # therefore the initial administrative credential; require a password only
  # after one has been configured on the Pi.
  security.sudo.wheelNeedsPassword = false;

  systemd.services.openchamber = {
    description = "OpenChamber headless server";
    wantedBy = [ "multi-user.target" ];
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    environment = {
      HOME = "/var/lib/openchamber";
      PATH = lib.mkForce (
        lib.makeBinPath [
          pkgs.bash
          pkgs.coreutils
          pkgs.curl
          pkgs.git
          pkgs.gnugrep
          pkgs.gnused
          pkgs.neovim
          pkgs.opencode
        ]
      );
    };
    serviceConfig = {
      User = "openchamber";
      Group = "openchamber";
      WorkingDirectory = "/var/lib/openchamber";
      StateDirectory = "openchamber";
      StateDirectoryMode = "0750";
      EnvironmentFile = "-/var/lib/openchamber/env";
      ExecStartPre = "${pkgs.gnugrep}/bin/grep -q '^OPENCHAMBER_UI_PASSWORD=.' /var/lib/openchamber/env";
      ExecStart = "${openchamber}/bin/openchamber-web serve --lan --port 3000 --foreground";
      Restart = "on-failure";
      RestartSec = 5;
      UMask = "0077";

      # The server is reachable from the LAN and runs agent sessions; keep its
      # system view read-only except for its own state directory, and hide other
      # users' processes (and their command lines) in /proc and on the system
      # bus, whose unprivileged GetUnitProcesses call returns every unit's argv.
      # Leave RestrictNamespaces unset: even the headless AppImage uses bubblewrap.
      # bwrap shares the PID namespace, so its --proc bind-mounts this hidepid
      # /proc rather than mounting a new procfs instance.
      InaccessiblePaths = [ "/run/dbus" ];
      NoNewPrivileges = true;
      PrivateTmp = true;
      ProtectControlGroups = true;
      ProtectKernelModules = true;
      ProtectKernelTunables = true;
      ProtectProc = "invisible";
      ProtectSystem = "strict";
      ReadWritePaths = [ "/var/lib/openchamber" ];
      RestrictAddressFamilies = [
        "AF_UNIX"
        "AF_INET"
        "AF_INET6"
      ];
      RestrictSUIDSGID = true;
      LockPersonality = true;
    };
  };

  environment.systemPackages = [
    openchamber
  ]
  ++ (with pkgs; [
    bash
    curl
    dix
    git
    neovim
    nodejs_22
    opencode
  ]);

  # Pull prebuilt closures published by GitHub Actions during the overnight
  # window. Omit --accept-flake-config so hermi never inherits desktop caches
  # from flake.nix, and force max-jobs = 0 so cache misses abort instead of
  # compiling on the Pi (needs nix.settings.always-allow-substitutes above).
  system = {
    autoUpgrade = {
      enable = true;
      flake = "github:befrvnk/nixos-config#hermi";
      flags = [
        "--refresh"
        "--option"
        "max-jobs"
        "0"
      ];
      dates = "05:00";
      randomizedDelaySec = "15min";
      persistent = false;
      allowReboot = true;
      rebootWindow = {
        lower = "04:30";
        upper = "06:00";
      };
    };

    stateVersion = "25.05";
  };
}
