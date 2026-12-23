{
  config,
  hostConfig,
  pkgs,
  lib,
  ...
}:
let
  isAmd = hostConfig.cpuVendor == "amd";
  abmPath = hostConfig.abmPath or null;
  wifiInterface = hostConfig.wifiInterface or null;
  platformProfilePath = hostConfig.platformProfilePath or "/sys/firmware/acpi/platform_profile";

  wifiPowerSave =
    state:
    lib.optionalString (wifiInterface != null) ''
      ${pkgs.iw}/bin/iw dev ${wifiInterface} set power_save ${state} 2>/dev/null || true
    '';

  setAbm =
    level:
    lib.optionalString (abmPath != null) ''
      echo ${toString level} > ${abmPath} 2>/dev/null || true
    '';

  # Script for battery profile extras (boost, WiFi power save, ABM)
  # tuned's [script] plugin runs this when activating the profile
  # Note: tuned's [cpu] boost setting doesn't work, so we set it here
  batteryScript = pkgs.writeShellScript "tuned-battery-extras" ''
    # Disable CPU boost on battery (saves ~2-3W)
    echo 0 > /sys/devices/system/cpu/cpufreq/boost 2>/dev/null || true
    # Enable WiFi power save on battery
    ${wifiPowerSave "on"}
    # Enable ABM (Adaptive Backlight Management) level 3 for power savings
    ${setAbm 3}
  '';

  # Script for full-power profiles (AC and explicit Performance): boost on,
  # WiFi power save off, ABM off for accurate colors and maximum throughput
  fullPowerScript = pkgs.writeShellScript "tuned-full-power-extras" ''
    # Enable CPU boost for better performance
    echo 1 > /sys/devices/system/cpu/cpufreq/boost 2>/dev/null || true
    # Disable WiFi power save for better performance
    ${wifiPowerSave "off"}
    # Disable ABM for accurate color reproduction
    ${setAbm 0}
  '';

  # Script for the explicit Power Saver profile: maximum panel power savings
  # while retaining the same CPU/network savings as the battery profile
  powersaveScript = pkgs.writeShellScript "tuned-powersave-extras" ''
    echo 0 > /sys/devices/system/cpu/cpufreq/boost 2>/dev/null || true
    ${wifiPowerSave "on"}
    ${setAbm 4}
  '';

  powerProfileAutoSwitchScript = pkgs.writeShellScript "power-profile-auto-switch" ''
    export PATH="${
      lib.makeBinPath [
        pkgs.coreutils
        pkgs.systemd
      ]
    }"

    ${builtins.readFile ./power-profile-auto-switch.sh}
  '';
in
{
  # Power management using tuned (Red Hat's power management daemon)
  # tuned maps Balanced to the battery profile via upower events, eliminating
  # the CPU overhead of udev rules that fire on every battery status update.
  # Plugging in/out changes the selected mode in power-profile-auto-switch.

  services = {
    # Explicitly disable conflicting power management tools
    tlp.enable = false;
    auto-cpufreq.enable = false;

    tuned = {
      enable = true;

      # Enable power-profiles-daemon API compatibility
      # This allows existing tools (GNOME, KDE, powerprofilesctl) to work
      ppdSupport = true;

      # Configure automatic AC/battery profile switching
      ppdSettings = {
        main = {
          default = "balanced";
          battery_detection = true; # Auto-switch on AC/battery via upower
        };
        profiles = {
          power-saver = "framework-powersave";
          balanced = "framework-ac";
          performance = "framework-performance";
        };
        battery = {
          # When on battery with "balanced" PPD profile, use our custom battery profile
          # battery_detection auto-switches from balanced to this when unplugging
          balanced = "framework-battery";
        };
      };

      # Custom tuned profiles for Framework laptop
      profiles = {
        # Battery profile: aggressive power savings
        framework-battery = {
          main = {
            summary = "Framework laptop battery profile";
            include = "powersave";
          };
          acpi = {
            platform_profile = "low-power";
          };
          cpu = {
            energy_performance_preference = "power";
          };
          # Disable audio power saving (causes pops on pause/resume).
          # Override powersave's timeout=10 and AudioPlugin's reset_controller=True
          # default (which otherwise resets power_save_controller back to Y).
          audio = {
            timeout = "0";
            reset_controller = "false";
          };
          # Script must be in profile dir (tuned security restriction)
          script = {
            script = "script.sh";
          };
        };

        # AC profile: balanced performance
        framework-ac = {
          main = {
            summary = "Framework laptop AC profile";
            include = "balanced";
          };
          acpi = {
            platform_profile = "balanced";
          };
          cpu = {
            energy_performance_preference = "balance_performance";
          };
          # Disable audio power saving (causes pops on pause/resume)
          audio = {
            timeout = "0";
            reset_controller = "false";
          };
          # Script must be in profile dir (tuned security restriction)
          script = {
            script = "script.sh";
          };
        };

        # Explicit Power Saver: same compute/network tuning as battery plus
        # maximum ABM, making it distinguishable from Balanced on battery
        framework-powersave = {
          main = {
            summary = "Framework laptop extra power-saving profile";
            include = "powersave";
          };
          acpi = {
            platform_profile = "low-power";
          };
          cpu = {
            energy_performance_preference = "power";
          };
          audio = {
            timeout = "0";
            reset_controller = "false";
          };
          script = {
            script = "script.sh";
          };
        };

        # Explicit Performance: throughput profile plus sysfs extras because
        # tuned's [cpu] boost setting does not work on this host
        framework-performance = {
          main = {
            summary = "Framework laptop performance profile";
            include = "throughput-performance";
          };
          acpi = {
            platform_profile = "performance";
          };
          cpu = {
            energy_performance_preference = "performance";
          };
          audio = {
            timeout = "0";
            reset_controller = "false";
          };
          script = {
            script = "script.sh";
          };
        };
      };
    };

    # Udev rules for device-specific power settings
    # Note: AC/battery switching is handled by tuned via upower events
    udev.extraRules = ''
      # USB autosuspend - enable for all devices except HID (keyboard/mouse)
      # This saves power by putting idle USB devices into suspend mode
      ACTION=="add", SUBSYSTEM=="usb", TEST=="power/control", ATTR{power/control}="auto"
      # Keep HID devices always on to prevent input lag
      # Match when usbhid driver binds (at interface level), then set parent device's power control
      ACTION=="add|bind", SUBSYSTEM=="usb", DRIVERS=="usbhid", ATTR{../power/control}="on"

      # I/O scheduler optimization
      # NVMe: 'none' is optimal (no scheduling overhead, direct submission)
      # SATA SSD: 'mq-deadline' provides fair latency
      # Note: DEVTYPE=="disk" excludes partitions and controllers which don't have schedulers
      ACTION=="add|change", KERNEL=="nvme[0-9]*n[0-9]*", ENV{DEVTYPE}=="disk", ATTR{queue/scheduler}="none"
      ACTION=="add|change", KERNEL=="sd[a-z]", ENV{DEVTYPE}=="disk", ATTR{queue/rotational}=="0", ATTR{queue/scheduler}="mq-deadline"

      # NVMe read-ahead defaults to 8 MiB here, which over-reads on the random access of
      # builds and file indexing: wasted bandwidth, polluted page cache, longer stalls.
      # 256 KiB is the desktop norm for random-heavy workloads.
      ACTION=="add|change", KERNEL=="nvme[0-9]*n[0-9]*", ENV{DEVTYPE}=="disk", ATTR{queue/read_ahead_kb}="256"
    '';
  };

  # Place tuned scripts in profile directories (required by tuned security policy)
  environment.etc = {
    "tuned/profiles/framework-battery/script.sh" = {
      source = batteryScript;
      mode = "0755";
    };
    "tuned/profiles/framework-ac/script.sh" = {
      source = fullPowerScript;
      mode = "0755";
    };
    "tuned/profiles/framework-powersave/script.sh" = {
      source = powersaveScript;
      mode = "0755";
    };
    "tuned/profiles/framework-performance/script.sh" = {
      source = fullPowerScript;
      mode = "0755";
    };
  };

  systemd.services = {
    # Reduce tuned stop timeout to avoid long shutdown delays, and restart tuned
    # when any custom profile or script changes so edits apply on rebuild switch
    # without requiring a manual restart or profile toggle.
    tuned = {
      serviceConfig.TimeoutStopSec = 10;
      restartTriggers = lib.concatMap (name: [
        config.environment.etc."tuned/profiles/${name}/tuned.conf".source
        config.environment.etc."tuned/profiles/${name}/script.sh".source
      ]) (builtins.attrNames config.services.tuned.profiles);
    };

    # tuned-ppd caches ppd.conf at startup and does not watch it. Restart it
    # when the PPD profile mapping changes so Noctalia picks up new mappings
    # without requiring a reboot.
    tuned-ppd.restartTriggers = lib.mkIf config.services.tuned.ppdSupport [
      config.environment.etc."tuned/ppd.conf".source
    ];

    # Plugging in selects Performance, unplugging selects Balanced. Power Saver
    # is never chosen automatically, so it stays a deliberate choice.
    power-profile-auto-switch = {
      description = "Switch power profile when AC power is connected or removed";
      wantedBy = [ "multi-user.target" ];
      wants = [ "tuned-ppd.service" ];
      after = [ "tuned-ppd.service" ];
      serviceConfig = {
        Type = "simple";
        Restart = "always";
        RestartSec = "5s";
        ExecStart = "${powerProfileAutoSwitchScript}";
      };
    };

    # Make ABM sysfs writable by users (for toggle-abm and the bar brightness popup)
    abm-permissions = lib.mkIf (abmPath != null) {
      description = "Set ABM sysfs permissions for user control";
      wantedBy = [ "multi-user.target" ];
      after = [ "systemd-udev-settle.service" ];
      serviceConfig = {
        Type = "oneshot";
        ExecStart = "${pkgs.coreutils}/bin/chmod 0666 ${abmPath}";
        RemainAfterExit = true;
      };
    };

    # Make platform_profile writable by users (for bar power profile switching)
    # Allows manual override via the bar without going through tuned
    platform-profile-permissions = lib.mkIf (platformProfilePath != null) {
      description = "Set platform_profile sysfs permissions for user control";
      wantedBy = [ "multi-user.target" ];
      after = [ "systemd-udev-settle.service" ];
      serviceConfig = {
        Type = "oneshot";
        ExecStart = "${pkgs.coreutils}/bin/chmod 0666 ${platformProfilePath}";
        RemainAfterExit = true;
      };
    };

    # Disable audio codec power save controller at runtime
    # Kernel cmdline param doesn't work (module loads too early), so set via sysfs
    # This eliminates pops/clicks when audio streams start/stop
    audio-power-save-controller = {
      description = "Disable snd_hda_intel power save controller";
      wantedBy = [ "multi-user.target" ];
      after = [ "sound.target" ];
      serviceConfig = {
        Type = "oneshot";
        ExecStart = "${pkgs.bash}/bin/bash -c 'echo N > /sys/module/snd_hda_intel/parameters/power_save_controller'";
        RemainAfterExit = true;
      };
    };
  };

  boot = {
    # Audio power saving DISABLED
    # Enabling power_save causes pipewire/wireplumber to repeatedly handle codec wake/sleep
    # cycles, generating excessive DBUS traffic and CPU overhead. The ~0.1-0.3W savings
    # is offset by the increased CPU usage from constant state transitions.
    # power_save_controller=N disables the controller entirely, preventing pop/click on
    # audio start/stop even when power_save=0 (which only sets the timeout).
    # See: https://www.kernel.org/doc/html/latest/sound/designs/powersave.html
    extraModprobeConfig = ''
      options snd_hda_intel power_save=0 power_save_controller=N
    '';

    # Kernel parameters for power optimization
    kernelParams = [
      # Disable NMI watchdog (saves ~1W)
      # NMI watchdog is used for detecting hard lockups, but not needed for normal use
      "nmi_watchdog=0"
      # PCIe ASPM: powersupersave selected after the 2026-10-27 A/B and the
      # 10-minute soak (boot + two suspends, 0 ping loss, 7.51 MB/s avg, no
      # mt7925 errors). A/B: performance 10.32 W, powersave 7.17 W,
      # powersupersave 5.90 W. It enables the deeper L1 substates, but is still
      # the policy linked to the old MT7925 boot/resume issues
      # (docs/mt7925-wifi-boot-failure.md); keep "powersave" or "performance"
      # as the fallback if the card regresses.
      "pcie_aspm.policy=powersupersave"
      # RCU Lazy: batch RCU callbacks during idle for 5-10% power savings
      # Allows deeper CPU sleep states at idle; no performance downside
      "rcutree.enable_rcu_lazy=1"
    ]
    # AMD-specific: Use P-State active (EPP) mode for hardware-controlled frequency scaling
    # Active mode: hardware autonomously controls frequency based on Energy Performance Preference (EPP)
    # EPP handles frequency; scx_lavd scheduler handles task placement/gating on top of it
    # Better idle efficiency and works well with sched_ext schedulers
    ++ lib.optionals isAmd [ "amd_pstate=active" ];

    # Runtime kernel settings
    # Note: tuned also manages some sysctl settings, these are kept as system-wide defaults
    kernel.sysctl = {
      # VM writeback timeout
      # Default: 500 (5 seconds)
      # PowerTOP recommends: 1500 (15 seconds) for better battery life
      # Delays writing dirty pages to disk, reducing disk wakeups
      "vm.dirty_writeback_centisecs" = 1500;

      # Laptop mode - aggressive power saving for disk I/O
      # Batches disk writes to keep disk spun down longer
      "vm.laptop_mode" = 5;
    };
  };

}
