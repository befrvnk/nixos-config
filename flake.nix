{
  description = "NixOS from Scratch";

  inputs = {
    # Main package set for Framework and macOS; hermi uses the Raspberry Pi input below.
    nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";
    home-manager = {
      url = "github:nix-community/home-manager";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    nix-index-database = {
      url = "github:nix-community/nix-index-database";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    android-nixpkgs = {
      url = "github:tadfisher/android-nixpkgs/stable";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    nixos-hardware.url = "github:NixOS/nixos-hardware/master";
    nixos-raspberrypi = {
      url = "github:nvmd/nixos-raspberrypi/main";
      # Drop this override once upstream main moves off 26.05.
      inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.11";
    };
    zen-browser = {
      url = "github:0xc000022070/zen-browser-flake";
      inputs.nixpkgs.follows = "nixpkgs";
      inputs.home-manager.follows = "home-manager";
    };
    lanzaboote = {
      url = "github:nix-community/lanzaboote";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    stylix = {
      url = "github:nix-community/stylix";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    # Keep upstream nixpkgs for Vicinae's binary cache; match the macOS cask release.
    vicinae.url = "github:vicinaehq/vicinae/v0.29.2";
    vicinae-extensions = {
      url = "github:vicinaehq/extensions/ee117bc64f341ed71b4a27e311f343b12a75f43d";
      inputs.vicinae.follows = "vicinae";
    };
    # Native C++ Noctalia V5; keep its nixpkgs pin for upstream cache hits.
    # Pinned to a commit on upstream's `cachix` branch (VERSION 5.6.0 + 101 commits):
    # the local patches in home-manager/nixos/noctalia are verified against it.
    # Switch to a release tag once one contains them. Bump with scripts/update-noctalia.sh.
    noctalia.url = "github:noctalia-dev/noctalia/65ad12fdebd0afa9ca7e101048442e00f348667a";
    noctalia-community-plugins = {
      url = "github:noctalia-dev/community-plugins/bd834815ee5da2ed744a9cbf1425342a4eecba6f";
      flake = false;
    };
    noctalia-community-templates = {
      url = "github:noctalia-dev/community-templates/7c4a2cce97479bf209198d5746714fe1b2c311b8";
      flake = false;
    };
    # Umbriel compositor, portal and Home Manager module from upstream. Track the
    # `cachix` ref: CI force-pushes it to the latest commit for which it has pushed
    # x86_64/aarch64 builds to umbriel.cachix.org, so bumps substitute instead of
    # compiling. flake.lock still pins the exact revision.
    # Do not add an inputs.nixpkgs.follows: the cache paths are built against the
    # flake's own nixpkgs pin and would otherwise miss.
    umbriel.url = "github:noctalia-dev/umbriel/cachix";
    # Native Wayland file manager from the Noctalia family. Track the `cachix`
    # ref: CI moves it to the last commit pushed to noctalia.cachix.org, so bumps
    # substitute instead of compiling. Do not add an inputs.nixpkgs.follows:
    # the cached paths are built against the flake's own nixpkgs pin.
    luciole.url = "github:noctalia-dev/luciole/cachix";
    claude-code = {
      url = "github:sadjow/claude-code-nix";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    cliamp = {
      url = "github:bjarneo/cliamp/main";
      flake = false;
    };
    # CachyOS kernels with a maintained binary cache (nyx-cache.chaotic.cx), replacing
    # nix-cachyos-kernel whose only cache died with the Lantian endpoint (see
    # docs/security-hardening.md). No inputs.nixpkgs.follows: the kernel must be
    # instantiated from Chaotic-Nyx's own nixpkgs pin or its prebuilt paths never match.
    chaotic.url = "github:chaotic-cx/nyx/nyxpkgs-unstable";
    # User-local project development environment registry
    shellpin = {
      url = "github:befrvnk/shellpin";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    # Review-first terminal diff viewer
    hunk = {
      url = "github:modem-dev/hunk";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    # Git worktree management CLI
    worktrunk = {
      url = "github:max-sixty/worktrunk/v0.36.0";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    # Live systemd boot dependency tree on the boot console
    bootvine = {
      url = "git+https://codeberg.org/wvhulle/bootvine";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    # Decrypts repo-stored secrets to tmpfs at activation (Framework agent signing key)
    agenix = {
      url = "github:ryantm/agenix";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    # macOS system configuration
    nix-darwin = {
      url = "github:nix-darwin/nix-darwin";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  # NOTE: nixConfig values must be literal (Nix rejects thunks here), so these
  # lists are kept in sync manually with the single source of truth in
  # ./shared/caches.nix (used by modules/system/core.nix at runtime).
  # Keys must stay `extra-substituters` / `extra-trusted-public-keys`: Nix does not
  # know `trusted-extra-*` and ignores those silently, so the caches would never be
  # used (checks.cache-trust cannot catch a wrong key name, only a wrong list).
  nixConfig = {
    extra-substituters = [
      "https://nixos.snix.store"
      "https://claude-code.cachix.org"
      "https://devenv.cachix.org"
      "https://nix-community.cachix.org"
      "https://noctalia.cachix.org"
      "https://nixos-raspberrypi.cachix.org"
      # Upstream Umbriel compositor/portal builds; only the current `cachix` tip is
      # retained, so older pinned revisions fall back to a local compile.
      "https://umbriel.cachix.org"
      "https://vicinae.cachix.org"
      "https://nyx-cache.chaotic.cx/?priority=45"
    ];
    extra-trusted-public-keys = [
      "claude-code.cachix.org-1:YeXf2aNu7UTX8Vwrze0za1WEDS+4DuI2kVeWEE4fsRk="
      "devenv.cachix.org-1:w1cLUi8dv3hnoSPGAuibQv+f9TZLr6cv/Hm9XgU50cw="
      "nix-community.cachix.org-1:mB9FSh9qf2dCimDSUo8Zy7bkq5CX+/rkCWyvRCYg3Fs="
      "nixos-raspberrypi.cachix.org-1:4iMO9LXa8BqhU+Rpg6LQKiGa2lsNh/j2oiYLNOQ5sPI="
      "umbriel.cachix.org-1:JfNq/2yg2S6D6z4Z2dVSZrZlDPQTKtexB6GAVLD98nw="
      "noctalia.cachix.org-1:pCOR47nnMEo5thcxNDtzWpOxNFQsBRglJzxWPp3dkU4="
      "nyx-cache.chaotic.cx:dJxTrgMC3V3cFfyIiBQDQorG6k1LsqurH/srpMSq7qk="
      "vicinae.cachix.org-1:1kDrfienkGHPYbkpNj1mWTr7Fm1+zcenzgTizIcI3oc="
    ];
  };

  outputs =
    inputs:
    let
      systems = [
        "x86_64-linux"
        "aarch64-darwin"
      ];
      forAllSystems = inputs.nixpkgs.lib.genAttrs systems;

      # Host configuration helpers
      hostLib = import ./lib/hosts.nix { inherit inputs; };
      darwinLib = import ./lib/darwin.nix { inherit inputs; };
      hostInventory = import ./lib/host-inventory.nix;
    in
    {
      # System configurations generated from the host inventory.
      darwinConfigurations = inputs.nixpkgs.lib.mapAttrs (_: darwinLib.mkDarwinHost) hostInventory.darwin;

      nixosConfigurations = (inputs.nixpkgs.lib.mapAttrs (_: hostLib.mkHost) hostInventory.nixos) // {
        hermi = inputs.nixos-raspberrypi.lib.nixosSystem {
          system = "aarch64-linux";
          specialArgs = {
            inherit inputs;
            inherit (inputs) nixos-raspberrypi;
          };
          modules = [
            ./hosts/hermi
          ];
        };
      };

      checks = forAllSystems (system: import ./checks { inherit inputs system; });

      # Formatters for `nix fmt` command on supported development systems
      # Use nixfmt-tree so `nix fmt -- --check .` works on the whole repository.
      formatter = forAllSystems (system: inputs.nixpkgs.legacyPackages.${system}.nixfmt-tree);
    };
}
