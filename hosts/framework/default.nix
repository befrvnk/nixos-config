{
  config,
  inputs,
  lib,
  pkgs,
  hostConfig,
  ...
}:

{
  imports = [
    ./hardware-configuration.nix
    ./agent-signing.nix
    ../../modules
    ../../modules/desktop/umbriel.nix
    ../../modules/profiles/framework.nix
    inputs.agenix.nixosModules.default
    inputs.nixos-hardware.nixosModules.framework-amd-ai-300-series
    inputs.lanzaboote.nixosModules.lanzaboote
    inputs.bootvine.nixosModules.default
  ];

  # Keep module aggregation coherent with the kernel provider: the CachyOS kernel is
  # built by Chaotic-Nyx's pinned nixpkgs, whose module trees do not emit the
  # kmodigest certificates main nixpkgs now expects. Revisit this override when
  # changing the kernel provider or its pinned nixpkgs.
  nixpkgs.overlays = [
    (
      final: prev:
      let
        system = final.stdenv.hostPlatform.system;
        provider = inputs.chaotic.inputs.nixpkgs.legacyPackages.${system};
        cachyos = inputs.chaotic.legacyPackages.${system}."linuxPackages_cachyos-lto-znver4";
      in
      {
        aggregateModules =
          modules:
          let
            kernel = config.boot.kernelPackages.kernel;
          in
          if kernel.outPath == cachyos.kernel.outPath then
            provider.aggregateModules modules
          else
            prev.aggregateModules modules;
      }
    )
  ];

  # Promoted from 7.4-rc to stable CachyOS 7.4.0-1 (`linuxPackages_cachyos-lto-znver4`,
  # Clang ThinLTO + Zen 4 ISA targeting this Ryzen AI 9 HX 370) on 2026-12-23.
  # Verified in `CachyOS/linux` tag `cachyos-7.4.0-1` (`drivers/net/wireless/mediatek/
  # mt76/mt7925/mcu.c`): `mt7925_mcu_sta_mld_tlv()` retains the pending-link MLO fix
  # (`dd3f17ef69ed`, Bugzilla 221884). MGLRU-FG (`7.4/mglru-fg`) and `7.4/zram` are
  # active by default; NAP idle governor is opt-in via `cpuidle.governor=nap`.
  boot = {
    binfmt.emulatedSystems = [ "aarch64-linux" ];
    # Instantiated from Chaotic-Nyx's own nixpkgs pin, so the kernel resolves to the
    # paths their binary cache actually holds (the `pinned`-overlay rule from the old
    # provider, kept here by referencing legacyPackages instead of our overlay pkgs).
    kernelPackages =
      inputs.chaotic.legacyPackages.${pkgs.stdenv.hostPlatform.system}."linuxPackages_cachyos-lto-znver4";
    # Opt in to CachyOS 7.4's experimental NAP cpuidle governor (CachyOS lowers its
    # rating to 18 so `menu` stays default unless requested). Revert here or test
    # live via `/sys/devices/system/cpu/cpuidle/current_governor` (`menu`/`teo`).
    kernelParams = [ "cpuidle.governor=nap" ];
    loader.systemd-boot.enable = lib.mkForce false;
    lanzaboote = {
      enable = true;
      pkiBundle = "/var/lib/sbctl";
      # The ESP is 1 GiB and the default (null) keeps every generation, which
      # eventually fills it. Keep enough entries for rollback without doing so.
      configurationLimit = 10;
    };

    # Blacklist UCSI modules to fix high I/O pressure and blocked kworker processes
    # Bug: Linux 6.9+ queries GET_CABLE_PROPERTY which Framework's EC doesn't support
    # Causes: ucsi_acpi USBC000:00: unknown error 0, blocked kworker/u97:*+events_unbound
    # USB-C charging and DisplayPort Alt Mode still work without these modules
    # Tracking: https://github.com/FrameworkComputer/SoftwareFirmwareIssueTracker/issues/3
    # See: docs/ucsi-usbc-io-pressure.md for full details
    blacklistedKernelModules = [
      "ucsi_acpi"
      "typec_ucsi"
    ];
  };

  networking.hostName = "framework";

  # hermi (Raspberry Pi: dashboard, OpenChamber, LaraPaper) is pinned to
  # 192.168.178.71 via FRITZ!Box fixed lease. DNS (hermi.fritz.box) is NOT used
  # from this machine because the resolver is pinned to NextDNS, so resolve it
  # via /etc/hosts.
  networking.hosts."192.168.178.71" = [
    "hermi"
    "hermi.fritz.box"
  ];

  systemd.services."getty@tty1".enable = false;
  systemd.services."autovt@tty1".enable = false;

  services = {
    bootvine.enable = true;
    fwupd.enable = true;
    # Luciole needs the GIO/GVfs services for Trash and remote folders; the
    # package wrapper alone only supplies the GIO modules. Patch gvfsd-metadata
    # locally (scoped to services.gvfs.package so nothing downstream rebuilds)
    # until upstream GNOME/gvfs fixes the O(N^2) notification list and glibc
    # arena retention; see home-manager/nixos/AGENTS.md (Luciole section).
    gvfs = {
      enable = true;
      package = pkgs.gvfs.overrideAttrs (old: {
        patches = (old.patches or [ ]) ++ [ ./gvfs-metadata-hash-and-trim.patch ];
      });
    };
    hardware.bolt.enable = false;
  };

  # CachyOS' kernel derivation does not expose NixOS' kernel.target/buildDTBs attrs yet.
  # The Framework is x86_64, so use the standard bzImage target and disable DTBs.
  system.boot.loader.kernelFile = "bzImage";

  hardware = {
    deviceTree.enable = false;

    # PSR enabled (2026-10-27): nixos-hardware disables PSR by default for the
    # Framework 13 AMD AI 300 because it caused hangs/sluggishness (amdgpu
    # issue #3647). Initial 6.18.55 validation was clean; roll back this
    # override and restore the dcdebugmask=0x10 workaround if the kworker
    # deadlock or high I/O pressure returns.
    amdgpu.dcDebugMask.disablePsr = lib.mkForce false;

    framework = {
      # Disable kmod to avoid infinite recursion with kernel packages
      enableKmod = false;

      laptop13.audioEnhancement = {
        enable = true;
        hideRawDevice = true;
        # Device name changed from HiFi to analog-stereo after disabling UCM profiles
        # When UCM is re-enabled: "alsa_output.pci-0000_c1_00.6.HiFi__Speaker__sink"
        rawDeviceName = "alsa_output.pci-0000_c1_00.6.analog-stereo";
      };
    };
  };

  # 1Password - Use NixOS modules for proper CLI/GUI integration
  programs._1password.enable = true;
  programs._1password-gui = {
    enable = true;
    polkitPolicyOwners = [ hostConfig.primaryUser ];
    # nixpkgs bug: 8.12.42 (newer Electron) aborts at startup with SIGTRAP because
    # the bundled chrome_crashpad_handler has no RPATH and cannot dlopen libglib-2.0.
    # The package only patches RPATHs for the main binary and a few helpers; the
    # crash handler is spawned with a filtered environment, so LD_LIBRARY_PATH
    # wrappers do not reach it. Patch the crash handlers' RPATH directly.
    # Drop once upstream nixpkgs fixes this: https://github.com/NixOS/nixpkgs/issues/576668
    package = pkgs._1password-gui.overrideAttrs (old: {
      postFixup = (old.postFixup or "") + ''
        for f in chrome_crashpad_handler 1Password-Crash-Handler; do
          patchelf --set-rpath $out/share/1password:${pkgs.glib.out}/lib $out/share/1password/$f
        done
      '';
    });
  };

  environment.etc = {
    "1password/custom_allowed_browsers" = {
      text = ''
        .zen-wrapped
      '';
      mode = "0755";
    };
  };
}
