{ pkgs, lib, ... }:
let
  inherit (pkgs.stdenv.hostPlatform) isLinux isDarwin;
  # nh resolves its inner `sudo` through PATH (there is no hardcoded path in the
  # nh binary), and /run/current-system/sw/bin holds an unwrapped sudo that fails
  # with "must be owned by uid 0 and have the setuid bit set". Environments that
  # rebuild PATH (devenv replaces the whole list on the Nu side via _DEVENV_PATH)
  # can order it ahead of /run/wrappers/bin, which breaks elevation only through
  # the spawned sudo path. Pinning the wrapper dir first in the scripts keeps
  # elevation working regardless of the inherited shell state.
  wrapperFirst = "export PATH=/run/wrappers/bin:$PATH";
  rubyWithLiquid = pkgs.ruby.withPackages (ps: [
    ps.bigdecimal
    ps.liquid
  ]);
  runtimeTools = pkgs.callPackage ./pkgs/runtime-tools/package.nix { };
in
{
  # Enable Claude Code integration
  claude.code = {
    enable = true;

    # Custom slash commands for NixOS workflows
    commands = {
      rebuild = ''
        Rebuild system configuration and switch to it using nh

        ```bash
        rebuild switch
        ```
      '';

      boot = ''
        Rebuild NixOS configuration and activate on next boot

        ```bash
        nh os boot --accept-flake-config .
        ```
      '';

      test = ''
        Test NixOS configuration without persisting

        ```bash
        nh os test --accept-flake-config .
        ```
      '';

      update = ''
        Update all flake inputs

        ```bash
        nix flake update --accept-flake-config
        ```
      '';

      check = ''
        Check flake for errors

        ```bash
        nix flake check --accept-flake-config
        ```
      '';

      format = ''
        Format all Nix files with nixfmt-tree

        ```bash
        nix fmt
        ```
      '';

      lint = ''
        Run statix linter on Nix files

        ```bash
        statix check .
        ```
      '';

      clean = ''
        Clean up old NixOS generations (keeps last 5 by default)

        ```bash
        nh clean all --keep 5
        ```
      '';

      firewall = ''
        Analyze refused firewall connections and identify their sources

        First, get the external refused connections (filtering out local network):
        ```bash
        journalctl -k -b --no-pager | grep "refused" | grep -v 'SRC=192\.168\.' | grep -v 'SRC=10\.' | grep -v 'SRC=172\.1[6-9]\.' | grep -v 'SRC=172\.2[0-9]\.' | grep -v 'SRC=172\.3[0-1]\.' | tail -20
        ```

        Then for each unique external IP, look up who owns it:
        ```bash
        journalctl -k -b --no-pager | grep "refused" | grep -v 'SRC=192\.168\.' | grep -v 'SRC=10\.' | grep -v 'SRC=172\.1[6-9]\.' | grep -v 'SRC=172\.2[0-9]\.' | grep -v 'SRC=172\.3[0-1]\.' | grep -oP 'SRC=\K[0-9a-fA-F.:]+' | sort -u | head -10 | while read ip; do echo "=== $ip ==="; curl -s "https://ipinfo.io/$ip" 2>/dev/null | jq -r '"  Org: \(.org // "unknown")\n  City: \(.city // "unknown"), \(.country // "unknown")"'; done
        ```

        Analyze the results and explain:
        1. How many external connections were refused
        2. Who owns the source IPs (CDN, ISP, cloud provider, etc.)
        3. What ports they were targeting
        4. Whether the traffic looks malicious or benign (e.g., CDN responses, port scans)
        5. Any recommendations
      '';

      commit = ''
        Format, lint, and create a git commit

        Follow these steps:
        1. Stage all changed files with `git add -A`
        2. Get list of staged .nix files: `git diff --cached --name-only --diff-filter=ACMR '*.nix'`
        3. Run `statix check` only on staged Nix files (skip if none). Fix any warnings in those files.
        4. Run `shellcheck` on any staged shell scripts (fix any issues found)
        5. Stage any lint fixes with `git add -A`
        6. Check `git status` to see all staged changes
        7. Check `git diff --cached` to understand what will be committed
        8. Check `git log --oneline -5` for recent commit style
        9. Create commit with message: $ARGUMENTS (or generate appropriate message if none provided)

        Note: The pre-commit hook automatically runs nixfmt, shellcheck and statix on commit, so manual formatting/linting is not needed.

        Commit message format:
        ```
        <type>: <short summary>

        <optional detailed explanation>
        ```

        Types: Add, Update, Fix, Refactor, Remove, Document
      '';
    };

    # Custom workflow hooks for automation
    hooks = {
      # Protect sensitive files from being edited
      protect-secrets = {
        enable = true;
        name = "Protect sensitive files";
        hookType = "PreToolUse";
        matcher = "^(Edit|MultiEdit|Write)$";
        command = ''
          json=$(cat)
          file_path=$(echo "$json" | ${pkgs.jq}/bin/jq -r '.file_path // empty')

          # Block editing of sensitive files
          if [[ "$file_path" =~ \.(env|secret|key|pem)$ ]]; then
            echo "❌ Error: Cannot edit sensitive files (.env, .secret, .key, .pem)"
            exit 1
          fi

          # Allow the operation
          echo "$json"
        '';
      };

      # Inform user after editing Nix files
      nix-file-edited = {
        enable = true;
        name = "Nix file change notification";
        hookType = "PostToolUse";
        matcher = "^(Edit|MultiEdit|Write)$";
        command = ''
          json=$(cat)
          file_path=$(echo "$json" | ${pkgs.jq}/bin/jq -r '.file_path // empty')

          if [[ "$file_path" =~ \.nix$ ]]; then
            echo "ℹ️  Nix file edited. Run /rebuild to apply changes or /check to validate."
          fi
        '';
      };
    };

    # MCP Servers - Model Context Protocol for extended capabilities
    mcpServers = {
      # Context7: Documentation and code examples for libraries
      context7 = {
        type = "http";
        url = "https://mcp.context7.com/mcp";
      };

      # Devenv MCP: Provides devenv-specific context and capabilities
      devenv = {
        type = "stdio";
        command = "${pkgs.devenv}/bin/devenv";
        args = [ "mcp" ];
      };
    };
  };

  # Packages available in the development environment
  packages =
    with pkgs;
    [
      deadnix # Find dead Nix code
      git
      go # Stdlib-only Go toolchain for tools/
      jq # JSON parsing for update scripts
      nh # NixOS helper
      nixfmt
      nix-init # Scaffold package expressions for sources not in nixpkgs
      nurl # Generate repo fetchers and hashes for package updates
      shellcheck # Shell script linter
      statix # Nix linter
      unzip # Unpack zip release archives for update scripts
    ]
    ++ lib.optionals isLinux [
      # Screenshot tool - Linux only
      imagemagick # Image processing (for thumbnails) - Linux only
    ];

  # Git hooks configuration - runs automatically on commit
  git-hooks.hooks = {
    # git-hooks.nix already passes --fail, so unused code blocks the commit.
    deadnix = {
      enable = true;
      package = pkgs.deadnix;
    };
    nixfmt = {
      enable = true;
      package = pkgs.nixfmt;
    };
    shellcheck.enable = true;
    statix.enable = true;
  };

  # Environment variables
  env = {
    # tools/ is stdlib-only; avoid requiring gcc in dev shell
    CGO_ENABLED = "0";
    # Ensure nixfmt uses RFC style
    NIXFMT_STYLE = "rfc";
  };

  # Shell initialization — runs via both direnv and devenv shell/test
  enterShell = ''
    echo "🚀 Nix Config Development Environment"
    echo ""
    echo "Available commands:"
    ${lib.optionalString isLinux ''
      echo "  rebuild [switch]          - Rebuild NixOS (default: boot)"
    ''}
    ${lib.optionalString isDarwin ''
      echo "  rebuild                   - Rebuild Darwin and switch"
      echo "  brew-update               - Update Homebrew casks explicitly"
      echo "  zen-update                - Update Zen Browser cask explicitly"
    ''}
    ${lib.optionalString isLinux ''
      echo "  sysinfo                   - Show system information"
      echo "  generations               - List NixOS generations"
      echo "  tpm-rekey                 - Re-enroll TPM key for LUKS auto-unlock"
      echo "  wifi-debug                - Capture WiFi debug logs (run if WiFi fails)"
      echo "  hermi-deploy              - Build locally and deploy hermi config via nh"
      echo "  hermi-image               - Build hermi SD image"
      echo "  trmnl-preview [plugin]    - Render local TRMNL plugin screenshots (screenshots/trmnl/)"
    ''}
    echo "  hermi-dashboard-dev       - Run hermi-dashboard locally with hot-reloaded web assets"
    echo "  hermi-dashboard-try       - Cross-compile and smoke-test hermi-dashboard on hermi"
    echo "  hermi-status [host]       - Show hermi generation, kernel, uptime & hardware stats"
    echo "  hermi-update [host]       - Trigger hermi's cached nixos-upgrade over SSH"
    echo "  clean [N]                 - Clean old generations (default: keep 5)"
    echo "  flake-update              - Update flake inputs and package metadata"
    echo ""
    echo "Slash commands (Claude Code):"
    echo "  /rebuild  - Rebuild and switch configuration"
    ${lib.optionalString isLinux ''
      echo "  /boot     - Rebuild and activate on next boot"
      echo "  /test     - Test configuration without persisting"
      echo "  /firewall - Analyze refused firewall connections"
    ''}
    echo "  /update   - Update flake inputs"
    echo "  /check    - Check flake for errors"
    echo "  /format   - Format Nix files"
    echo "  /lint     - Lint Nix files with statix"
    echo "  /clean    - Clean old generations (keep 5)"
    echo "  /commit   - Format and create git commit"
    echo ""

    # Show git status if in a git repository
    if ${pkgs.git}/bin/git rev-parse --git-dir > /dev/null 2>&1; then
      echo "Git status:"
      ${pkgs.git}/bin/git status --short --branch
      echo ""
    fi

    # Check for uncommitted changes
    if ! ${pkgs.git}/bin/git diff-index --quiet HEAD -- 2>/dev/null; then
      echo "⚠️  You have uncommitted changes"
    fi
  '';

  # Scripts - Additional helper scripts available in PATH
  scripts = {
    # Rebuild system configuration using nh (Nix Helper)
    # Usage: rebuild [switch] [nh-options]
    # Default action is 'switch' on Darwin, 'boot' on NixOS
    # Use 'rebuild switch' to activate immediately on NixOS
    rebuild.exec =
      if isDarwin then
        ''
          ${wrapperFirst}
          flake_dir="''${DEVENV_ROOT:-$PWD}"
          echo "+ ${pkgs.nh}/bin/nh darwin switch --accept-flake-config $flake_dir $*"
          ${pkgs.nh}/bin/nh darwin switch --accept-flake-config "$flake_dir" "$@"
        ''
      else
        ''
          ${wrapperFirst}
          flake_dir="''${DEVENV_ROOT:-$PWD}"
          action="boot"

          # If first arg is 'switch', change action
          if [ "$1" = "switch" ]; then
            action="switch"
            shift
          fi

          echo "+ ${pkgs.nh}/bin/nh os $action --accept-flake-config $flake_dir $*"
          ${pkgs.nh}/bin/nh os "$action" --accept-flake-config "$flake_dir" "$@"
        '';

    # Clean up old generations using nh
    # Usage: clean [keep-count]
    # Default keeps 5 generations
    clean.exec = ''
      keep="''${1:-5}"
      echo "+ ${pkgs.nh}/bin/nh clean all --keep $keep"
      ${pkgs.nh}/bin/nh clean all --keep "$keep"
    '';

    flake-update.exec = ''
      PATH="${pkgs.gh}/bin:$PATH" ./scripts/flake-update.sh
    '';

    # Run hermi-dashboard locally with hot-reloaded templates, CSS, and JS.
    # Auto-proxies http://hermi.fritz.box when reachable, else uses dev-snapshot.json.
    # Usage: hermi-dashboard-dev [--port 8090] [--proxy URL | --fixture [PATH]] [--record-fixture [PATH]]
    hermi-dashboard-dev.exec = ''
      GO_BIN="${pkgs.go}/bin/go" \
      PATH="${
        lib.makeBinPath [
          pkgs.coreutils
          pkgs.curl
          pkgs.jq
        ]
      }:$PATH" \
      exec ${pkgs.bash}/bin/bash ./scripts/hermi-dashboard-dev.sh "$@"
    '';

    # Cross-compile hermi-dashboard for linux/arm64 and run a temporary instance on hermi.
    # Usage: hermi-dashboard-try [user@host] [--port 8088]
    hermi-dashboard-try.exec = ''
      GO_BIN="${pkgs.go}/bin/go" \
      PATH="${
        lib.makeBinPath [
          pkgs.coreutils
        ]
      }:$PATH" \
      exec ${pkgs.bash}/bin/bash ./scripts/hermi-dashboard-try.sh "$@"
    '';

    # Show hermi's running generation, kernel, uptime, hardware stats, and service status.
    # Usage: hermi-status [host]  (default target: hermi)
    hermi-status.exec = ''
      ./scripts/hermi-status.sh "$@"
    '';

    # Trigger hermi's cached nixos-upgrade.service over SSH and show status.
    # Works from both NixOS and Darwin without building locally.
    # Usage: hermi-update [host]  (default target: hermi)
    hermi-update.exec = ''
      target="''${1:-hermi}"
      echo "+ ssh $target 'sudo systemctl start nixos-upgrade.service ...'"
      ssh "$target" 'sudo systemctl start nixos-upgrade.service; rc=$?; journalctl -u nixos-upgrade -n 30 --no-pager; echo "openchamber: $(systemctl is-active openchamber.service)"; exit $rc'
    '';

  }
  // lib.optionalAttrs isDarwin {
    # Update Homebrew casks explicitly, outside nix-darwin activation.
    brew-update.exec = ''
      if [ ! -x /opt/homebrew/bin/brew ]; then
        echo "Homebrew not found at /opt/homebrew/bin/brew" >&2
        exit 1
      fi

      echo "+ /opt/homebrew/bin/brew update"
      /opt/homebrew/bin/brew update

      echo "+ /opt/homebrew/bin/brew upgrade --cask --greedy"
      /opt/homebrew/bin/brew upgrade --cask --greedy
    '';

    # Zen's cask is marked auto_updates, but Zen does not expose an in-app updater.
    zen-update.exec = ''
      if [ ! -x /opt/homebrew/bin/brew ]; then
        echo "Homebrew not found at /opt/homebrew/bin/brew" >&2
        exit 1
      fi

      if /usr/bin/pgrep -f '/Applications/Zen\.app/Contents/MacOS/zen|/Zen\.app/Contents/MacOS/zen' >/dev/null; then
        echo "Zen Browser is running; close it before updating." >&2
        exit 1
      fi

      echo "+ /opt/homebrew/bin/brew update"
      /opt/homebrew/bin/brew update

      echo "+ /opt/homebrew/bin/brew upgrade --cask --greedy zen"
      /opt/homebrew/bin/brew upgrade --cask --greedy zen
    '';
  }
  // lib.optionalAttrs isLinux {
    # NixOS-specific scripts

    # Quick system info
    sysinfo.exec = ''
      echo "System: $(${pkgs.coreutils}/bin/uname -a)"
      echo "NixOS version: $(${pkgs.coreutils}/bin/cat /etc/os-release | ${pkgs.gnugrep}/bin/grep VERSION= | ${pkgs.coreutils}/bin/cut -d'"' -f2)"
      echo "Generation: $(sudo ${pkgs.nix}/bin/nix-env --list-generations --profile /nix/var/nix/profiles/system | ${pkgs.coreutils}/bin/tail -1)"
    '';

    # List all available NixOS generations
    generations.exec = ''
      sudo ${pkgs.nix}/bin/nix-env --list-generations --profile /nix/var/nix/profiles/system
    '';

    # Capture WiFi debug logs when WiFi fails to initialize
    # Run this BEFORE rebooting if WiFi is not working
    wifi-debug.exec = ''
      output_dir="$HOME/wifi-debug-$(${pkgs.coreutils}/bin/date +%Y%m%d-%H%M%S)"
      ${pkgs.coreutils}/bin/mkdir -p "$output_dir"

      echo "📡 Capturing WiFi debug information to $output_dir"
      echo ""

      echo "→ Capturing kernel messages (dmesg)..."
      ${pkgs.util-linux}/bin/dmesg > "$output_dir/dmesg.log" 2>&1

      echo "→ Capturing boot kernel logs (iwlwifi/wifi related)..."
      ${pkgs.systemd}/bin/journalctl -b 0 -k | ${pkgs.gnugrep}/bin/grep -i -E "(iwl|wifi|wlan|firmware|network)" > "$output_dir/kernel-wifi.log" 2>&1

      echo "→ Capturing NetworkManager logs..."
      ${pkgs.systemd}/bin/journalctl -b 0 -u NetworkManager > "$output_dir/networkmanager.log" 2>&1

      echo "→ Capturing full boot log..."
      ${pkgs.systemd}/bin/journalctl -b 0 > "$output_dir/full-boot.log" 2>&1

      echo "→ Capturing network interface state..."
      ${pkgs.iproute2}/bin/ip a > "$output_dir/ip-addr.log" 2>&1
      ${pkgs.iproute2}/bin/ip link > "$output_dir/ip-link.log" 2>&1

      echo "→ Capturing loaded modules..."
      ${pkgs.kmod}/bin/lsmod | ${pkgs.gnugrep}/bin/grep -i -E "(iwl|wifi|cfg80211|mac80211)" > "$output_dir/modules.log" 2>&1

      echo "→ Capturing PCI devices..."
      ${pkgs.pciutils}/bin/lspci | ${pkgs.gnugrep}/bin/grep -i network > "$output_dir/pci-network.log" 2>&1

      echo ""
      echo "✅ Debug logs captured to: $output_dir"
      echo ""
      echo "Files captured:"
      ${pkgs.coreutils}/bin/ls -la "$output_dir"
      echo ""
      echo "💡 Share these files when reporting WiFi issues."
    '';

    # Print the WiFi state snapshots captured around each suspend/resume cycle
    # by the wifi-wakeup-log systemd unit. Use -f to follow live.
    wifi-wakeup-log.exec = ''
      echo "📊 WiFi wake-up logs (sudo journalctl -u wifi-wakeup-log)"
      echo "  Add -f to follow live; this shows the last 200 lines."
      sudo ${pkgs.systemd}/bin/journalctl -u wifi-wakeup-log -n 200 "$@"
    '';

    # Re-enroll TPM key for LUKS auto-unlock after kernel/bootloader updates
    # Run this after rebuilding if boot asks for the encryption password
    tpm-rekey.exec = ''
      echo "Re-enrolling TPM key for LUKS auto-unlock..."
      echo "This is needed after kernel or bootloader updates change PCR measurements."
      echo ""
      echo "+ sudo systemd-cryptenroll --tpm2-device=auto --tpm2-pcrs=0+2+7+12 --wipe-slot=tpm2 /dev/nvme0n1p2"
      sudo systemd-cryptenroll --tpm2-device=auto --tpm2-pcrs=0+2+7+12 --wipe-slot=tpm2 /dev/nvme0n1p2
    '';

    # Build and deploy the hermi Raspberry Pi configuration directly from this machine.
    # The build runs locally (aarch64 via QEMU/binfmt emulation), the closure
    # is copied to the Pi and activated there under its passwordless sudo.
    # Usage: hermi-deploy [user@host]  (default target: frank@hermi)
    hermi-deploy.exec = ''
      flake_dir="''${DEVENV_ROOT:-$PWD}"
      target="''${1:-frank@hermi}"
      echo "+ ${pkgs.nh}/bin/nh os switch --hostname hermi --target-host $target --elevation-strategy passwordless --accept-flake-config $flake_dir"
      ${pkgs.nh}/bin/nh os switch \
        --hostname hermi \
        --target-host "$target" \
        --elevation-strategy passwordless \
        --accept-flake-config \
        "$flake_dir"
    '';

    # Render local TRMNL plugin screenshots (Chromium + ImageMagick) into screenshots/trmnl/.
    # Usage: trmnl-preview [lp-weather|mvg-munich|all] [--device x|og|kindle-voyage] [--data file.json]
    trmnl-preview.exec = ''
      RUBY_LIQUID_BIN="${rubyWithLiquid}/bin/ruby" \
      LP_WEATHER_DWD_BIN="${runtimeTools}/bin/lp-weather-dwd" \
      MAGICK_BIN="${pkgs.imagemagick}/bin/magick" \
      exec ${pkgs.bash}/bin/bash ./scripts/trmnl-preview.sh "$@"
    '';

    # Build the hermi Raspberry Pi SD image on this machine.
    # Uses the nixos-raspberrypi Cachix cache for the vendor kernel/firmware
    # so nothing is compiled through QEMU/binfmt emulation.
    # Usage: hermi-image
    hermi-image.exec = ''
      flake_dir="''${DEVENV_ROOT:-$PWD}"
      flake="$flake_dir#nixosConfigurations.hermi.config.system.build.sdImage"
      echo "+ nix build $flake (with nixos-raspberrypi cachix)"
      ${pkgs.nix}/bin/nix build "$flake" \
        --accept-flake-config \
        --option extra-substituters https://nixos-raspberrypi.cachix.org \
        --option extra-trusted-public-keys nixos-raspberrypi.cachix.org-1:4iMO9LXa8BqhU+Rpg6LQKiGa2lsNh/j2oiYLNOQ5sPI=
      ${pkgs.coreutils}/bin/ls -lh "$PWD/result/sd-image/"*.img.zst
    '';
  };

  # Language support (optional - uncomment if needed for scripts)
  # languages.nix.enable = true;
}
