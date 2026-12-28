# Nix Configuration

Personal Nix configuration for:
- **NixOS** on a Framework 13 laptop with the Umbriel compositor
- **nix-darwin** on a MacBook Pro M4

## Platform Overview

| Platform | Flake output | Setup doc |
|----------|--------------|-----------|
| NixOS (Framework) | `.#nixosConfigurations.framework` | [README quick start](#quick-start), [docs/structure.md](./docs/structure.md) |
| macOS / nix-darwin (MacBook) | `.#darwinConfigurations.macbook` | [docs/macbook-darwin-setup.md](./docs/macbook-darwin-setup.md) |

## Screenshots

### Light Mode

<table>
  <tr>
    <td align="center">
      <a href="./screenshots/desktop_light.png">
        <img src="./screenshots/desktop_light_thumb.png" alt="Desktop Light" width="400"/>
      </a>
      <br/>
      Desktop
    </td>
    <td align="center">
      <a href="./screenshots/overview_light.png">
        <img src="./screenshots/overview_light_thumb.png" alt="Overview Light" width="400"/>
      </a>
      <br/>
      Overview
    </td>
  </tr>
</table>

### Dark Mode

<table>
  <tr>
    <td align="center">
      <a href="./screenshots/desktop_dark.png">
        <img src="./screenshots/desktop_dark_thumb.png" alt="Desktop Dark" width="400"/>
      </a>
      <br/>
      Desktop
    </td>
    <td align="center">
      <a href="./screenshots/overview_dark.png">
        <img src="./screenshots/overview_dark_thumb.png" alt="Overview Dark" width="400"/>
      </a>
      <br/>
      Overview
    </td>
  </tr>
</table>

## Quick Start

The repository uses **devenv** with **direnv** for automatic environment activation. The development environment provides git hooks, Claude Code integration, and custom rebuild commands.

```bash
# First time setup (install this config and approve direnv)
cd ~/nixos-config
direnv allow
rebuild switch        # NixOS
# or
nh darwin switch .    # macOS

# Daily usage - environment activates automatically
cd ~/nixos-config

# Rebuild system configuration
rebuild switch    # Apply changes immediately on NixOS
rebuild           # Prepare next boot on NixOS
nh darwin switch .

# Update all flake inputs
nix flake update --accept-flake-config

# Format Nix files
nix fmt
```

> **Note:** This configuration uses [nh](https://github.com/nix-community/nh) (Nix Helper) instead of `nixos-rebuild` for better progress output, faster builds, and visual diffs of package changes. The `rebuild` script is available when the devenv environment is active. See [Development Environment](./docs/development-environment.md) for details.

## Desktop Environment

This configuration uses a minimal, keyboard-driven Wayland desktop:

### Umbriel (Window Manager)

[Umbriel](https://github.com/noctalia-dev/umbriel) is a scrollable-tiling Wayland
compositor from the Noctalia project, styled after Niri's PaperWM-like columns.
It is the only configured Wayland session and the greeter default. The compositor,
its portal and the Home Manager module come from the pinned `umbriel` flake input
with its binary cache configured for faster builds.

Key features in this setup:
- Workspaces numbered 1-9, accessible via `Mod+1` through `Mod+9`
- Transparent workspace backgrounds (wallpaper shows through)
- 12px gaps between windows
- Rounded corners (16px radius)
- Variable refresh rate on internal and external monitors
- Overview mode (`Mod+O`) shows all windows

### Vicinae (Application Launcher)

[Vicinae](https://github.com/vicinaehq/vicinae) is the application launcher on
NixOS and macOS. Press `Mod+Space` on NixOS; configure the macOS shortcut in
Vicinae's General Settings.

The macOS setup includes Agenda (iCal feeds), Gemini Text Tools, BetterDisplay
brightness commands, and Rectangle-backed window layouts. Local Apple Calendar
access and the former Asyar theme-toggle extension are not included. See the
[migration checklist](docs/vicinae-migration.md) before rebuilding from Asyar.

### Noctalia V5 (Desktop Shell)

[Noctalia 5.8.0](https://github.com/noctalia-dev/noctalia/tree/102ad37c506cfa11607b041bb1f32e9c1cac1b36)
(pinned release tag) is the native C++ shell, not the older
Quickshell-based release. Its bar appears only during the
Umbriel overview. A continuous floating background with neutral text replaces
widget islands, keeping one gap and animating from the display edge.
The continuous bar and faster exit are [user-accepted](./docs/noctalia-topbar.md);
notifications now sit beside the centered clock, and tray context menus use the
captured icon-click position. That placement is user-confirmed in Umbriel.
User-accepted polish adds a subtle outline, 16px corners, tighter spacing and
native minimum widths for steadier numeric labels.

- **Built-in widgets** — CPU/RAM/temperature, weather, centered date/time, app tray,
  notifications, WiFi next to Bluetooth, volume, brightness and battery.
- **Control center** — interactive network, Bluetooth, audio and display controls.
- **Plugins** — Pinned Udiskie Manager adds storage controls; the Lid Guard trial provides a separate manual lid-close inhibitor. Native Caffeine handles idle inhibition. Existing automount and lock services remain active.
- **Existing tools preserved** — Vicinae, swaylock, Gammastep and tuned; native Noctalia now supplies wallpaper and volume/brightness OSD.

Noctalia replaces dunst for notifications. The previous custom shell and its
domain-specific widgets (OpenRouter, aurora and firewall) were retired. See
[setup notes](./docs/noctalia-overview.md).

Desktop sequence: **Noctalia Greeter → Umbriel session**. Greeter 1.7.0 replaces
tuigreet while retaining greetd and the Umbriel session. Password-only greetd
authentication reuses the login password to unlock GNOME Keyring; that boot/login
flow is user-verified. Other authentication routes remain unchanged. See the
[desktop roadmap and safe cutover](./docs/noctalia-desktop-roadmap.md).

**Umbriel is the only session** and the greeter default (2026-11-07). Niri was
removed after the dual-session trial; the [trial guide](./docs/umbriel-trial.md)
documents the entry launcher wrapper that loads the declarative Home Manager
session environment before the native launcher.

### Luciole (File Manager)

[Luciole](https://github.com/noctalia-dev/luciole) is the native Wayland file
manager, with tabs, split view and fast previews. It comes from the pinned
`luciole` flake input (upstream's cached `cachix` ref) through its Home Manager
module, while `services.gvfs` on the Framework supplies Trash and remote-folder
support. GUI preferences stay writable in `settings.toml`. Selecting Luciole as
the FileChooser portal backend is a separate, optional step.

## Keyboard Shortcuts

### Essential

| Shortcut | Action |
|----------|--------|
| `Mod+Space` | Open application launcher (Vicinae) |
| `Mod+G` | Open terminal (Ghostty) |
| `Mod+Q` | Close focused window |
| `Mod+O` | Toggle overview mode |
| `Mod+Shift+E` | Exit the session |
| `Mod+Shift+S` | Suspend system |
| `Mod+Shift+Slash` | Show hotkey overlay |
| `Mod+A` | Open audio control (pavucontrol) |

### Window Navigation

| Shortcut | Action |
|----------|--------|
| `Mod+H/J/K/L` or `Mod+Arrows` | Focus column/window in direction |
| `Mod+Ctrl+H/J/K/L` | Move window in direction |
| `Mod+Home/End` | Focus first/last column |

### Window Layout

| Shortcut | Action |
|----------|--------|
| `Mod+F` | Maximize column |
| `Mod+Shift+F` | Toggle fullscreen |
| `Mod+V` | Toggle floating mode |
| `Mod+W` | Toggle tabbed column display |
| `Mod+C` | Center column |
| `Mod+R` | Switch preset column widths (75%/50%/25%) |
| `Mod+Shift+R` | Switch preset window heights |
| `Mod+Minus/Equal` | Decrease/increase column width |
| `Mod+Shift+Minus/Equal` | Decrease/increase window height |

### Workspaces

| Shortcut | Action |
|----------|--------|
| `Mod+1-9` | Switch to workspace 1-9 |
| `Mod+Ctrl+1-9` | Move window to workspace 1-9 |
| `Mod+Tab` | Previous workspace |
| `Mod+U/I` or `Mod+PageUp/Down` | Previous/next workspace |

### Multi-Monitor

| Shortcut | Action |
|----------|--------|
| `Mod+Shift+H/L` or `Mod+Shift+Left/Right` | Focus monitor |
| `Mod+Shift+Ctrl+H/L` | Move window to monitor |
| `Mod+Shift+D` | Toggle internal display on/off |
| `Mod+Shift+P` | Power off all monitors |

### Media & Hardware

| Shortcut | Action |
|----------|--------|
| `XF86AudioRaiseVolume/LowerVolume` | Adjust volume (with OSD) |
| `XF86AudioMute` | Toggle mute (with OSD) |
| `XF86MonBrightnessUp/Down` | Adjust brightness (with OSD) |
| `Mod+Shift+B` | Toggle auto-brightness and ABM (for photo editing) |
| `XF86AudioPlay/Prev/Next` | Media controls |

Volume keys use native Noctalia controls in 5% steps (100% cap). Brightness keeps
brightnessctl plus asynchronous external-monitor DDC synchronization, with native
Noctalia bottom-center OSD for the actual value, clear of the topbar. Framework
audio initialization is preserved. On the Framework keyboard, press **Fn+Esc** to
toggle Fn Lock for normal F1–F12 and media actions with Fn (e.g. **Fn+F3** volume-up).
This is a hardware setting; the compositor does not remap plain F-keys.

### Screenshots

| Shortcut | Action |
|----------|--------|
| `Print` | Screenshot area to clipboard |
| `Ctrl+Print` | Screenshot screen to clipboard |
| `Shift+Print` | Screenshot window to clipboard |

## Network Management

WiFi and Bluetooth connections are managed via terminal commands:

### WiFi (NetworkManager)

```bash
# List available networks
nmcli device wifi list

# Connect to a network
nmcli device wifi connect "SSID" password "password"

# Show saved connections
nmcli connection show

# Connect to a saved network
nmcli connection up "connection-name"

# Disconnect
nmcli device disconnect wlan0
```

If the internet is sometimes slow right after waking from suspend, the system
captures radio state around each sleep cycle for diagnosis:

```bash
wifi-wakeup-log        # last captured suspend/resume snapshots
# or: sudo journalctl -u wifi-wakeup-log
```

See [docs/wifi-wakeup-log.md](docs/wifi-wakeup-log.md).

### Bluetooth (bluetoothctl)

```bash
# Open bluetooth control
bluetoothctl

# Inside bluetoothctl:
power on           # Enable bluetooth
scan on            # Start scanning
devices            # List discovered devices
pair XX:XX:XX:XX   # Pair with device
connect XX:XX:XX:XX # Connect to device
disconnect         # Disconnect current device
```

## Shell Environment

This configuration uses **Nushell** as the default shell with several integrations for an enhanced command-line experience.

### Nushell

[Nushell](https://www.nushell.sh/) is a modern shell that treats data as structured tables rather than plain text. This makes it powerful for data manipulation and scripting.

**Key differences from traditional shells:**
- Commands output structured data (tables, records, lists) instead of text
- Pipeline operators work on structured data: `ls | where size > 1mb | sort-by modified`
- Built-in commands for JSON, YAML, CSV, and other formats
- Strong typing with helpful error messages
- Cross-platform consistency

**Basic Nushell commands:**

```nushell
# List files as a table (sortable, filterable)
ls | sort-by size | reverse

# Filter files by extension
ls | where name =~ ".nix$"

# Work with JSON
open package.json | get dependencies

# HTTP requests return structured data
http get https://api.github.com/users/octocat | select login name

# String manipulation
"hello world" | str capitalize

# Math operations
[1 2 3 4 5] | math sum

# System information as structured data
sys | get host
```

**Configuration:** `~/.config/nushell/config.nu` (managed by home-manager)

### Shell Integrations

| Tool | Keybinding | Description |
|------|------------|-------------|
| **Starship** | - | Cross-shell prompt with git status, directory, and more |
| **Atuin** | `Ctrl+R` | Search shell history with fuzzy matching and sync |
| **Carapace** | `Tab` | Completions for 1000+ commands (git, docker, kubectl, etc.) |
| **Navi** | `Ctrl+G` | Interactive cheatsheet browser |
| **Direnv** | - | Auto-loads `.envrc` files after explicit `direnv allow` (per directory/worktree) |

### Shell Keybindings

| Keybinding | Action |
|------------|--------|
| `Ctrl+R` | Search command history (Atuin) |
| `Ctrl+G` | Open cheatsheet browser (Navi) |
| `Ctrl+Left/Right` | Move cursor by word |
| `Alt+B/F` | Move cursor backward/forward by word |
| `Tab` | Trigger completions (Carapace) |
| `Up/Down` | Navigate history |

### Nushell Tips

**Pipelines with structured data:**
```nushell
# Find large files
ls **/* | where type == file | where size > 100mb | sort-by size

# Git log as table
git log --oneline -20 | lines | split column " " hash message

# Process JSON API responses
http get https://api.example.com/data | get items | where active == true
```

**Useful built-in commands:**
```nushell
# Explore data interactively
ls | explore

# Get help for any command
help ls
help str

# View command source
view source some-command

# Benchmark a command
timeit { ls }
```

**Working with the system:**
```nushell
# Process management
ps | where cpu > 10

# Disk usage
df | where mount =~ "home"

# Environment variables
$env.PATH | split row ":"
```

## Installed Software

### System Packages

Core utilities installed at the system level in `modules/system/packages.nix`:

- **Editor:** vim
- **Version Control:** git
- **Networking:** wget, networkmanager
- **Security:** tpm2-tss, sbctl (secure boot)

### User Applications

Installed via Home Manager in the platform-specific package sets:
- `home-manager/nixos/packages.nix`
- `home-manager/darwin/packages.nix`

#### Productivity
- **ticktick** - Task management
- **signal-desktop** - Encrypted messaging
- **zapzap** - WhatsApp client
- **slack** - Team communication
- **discord** - Voice and text chat
- **spotify** - Music streaming

#### Web Browsers
- **zen-browser** - Privacy-focused Firefox fork
- **chromium** - For compatibility testing

#### Development
- **zed-editor** - Modern code editor
- **helix** - Modal terminal editor
- **doom-emacs**, **spacemacs** (NixOS) - Home Manager installs the launchers
  without cloning either profile. Run `emacs-distro-setup` for both, or
  `emacs-distro-setup doom` or `emacs-distro-setup spacemacs` for one.
  Run `doom install` before launching `doom-emacs`; `spacemacs` installs its
  packages on first launch. Setup leaves existing checkouts untouched.
- **jetbrains.idea-community-bin** - Android development
- **gh** - GitHub CLI
- **nil**, **nixd** - Nix language servers

#### AI Tools
- **claude-code** - Anthropic's AI coding assistant
- **gemini-cli** - Google's Gemini AI

#### Shell
- **nushell** - Modern shell with structured data pipelines
- **carapace** - Multi-shell completion engine (1000+ commands)
- **starship** - Cross-shell prompt
- **atuin** - Shell history search with sync
- **navi** - Interactive cheatsheet (`Ctrl+G`)
- **direnv** - Automatic environment loading

#### Terminal & CLI
- **ghostty** - GPU-accelerated terminal
- **bat** - Syntax-highlighted cat
- **eza** - Modern ls replacement
- **fastfetch** - System info display
- **fd** - Fast find alternative
- **fzf** - Fuzzy finder
- **htop** - Process viewer
- **tree** - Directory tree viewer
- **yazi** - Terminal file manager
- **superfile** - Terminal file manager with preview
- **lf** - Terminal file manager
- **powertop** - Monitor system power usage

#### File Management
- **luciole** - Native Wayland file manager (tabs, split view, previews)
- **nautilus** - GNOME file manager
- **sushi** - Quick file previewer

#### Media
- **playerctl** - Media player control
- **pavucontrol** - PulseAudio volume control
- **upscayl** - AI image upscaler
- **imagemagick** - Image manipulation

#### Desktop Environment
- **umbriel** - Scrollable-tiling Wayland compositor (sole/default session)
- **Noctalia V5** - Native overview-only shell and control center
- **vicinae** - Application launcher
- **Noctalia notifications** - Notification toasts and history
- **Noctalia OSD** - Native output-volume/brightness display with palette integration
- **swaylock** - Screen locker
- **brightnessctl** - Brightness control

#### Theming
- **papirus-icon-theme** - Icon theme
- **Noctalia** - Runtime application theming (Catppuccin Mocha/Latte)

#### Security
- **1password** - Password manager (GUI and CLI)
- **gnome-keyring** - Secure credential storage

### Android Development

Optional Android development environment (`home-manager/nixos/android`):
- Android Studio Canary
- Android SDK (build-tools, platform-tools, emulator)
- Platform SDK for Android 34

## Configuration Structure

### Overview

```
nixos-config/
├── flake.nix              # Entry point - defines inputs and outputs
├── hosts/                 # Machine-specific configurations
│   └── framework/         # Framework laptop config
├── modules/               # System-level NixOS modules
│   ├── desktop/           # Display manager, compositor
│   ├── hardware/          # Hardware-specific configs
│   ├── services/          # System services
│   ├── system/            # Core system settings
│   └── theming/           # System-wide theming
├── home-manager/          # User-level configurations
│   ├── nixos/             # NixOS-specific Home Manager modules
│   ├── darwin/            # Darwin-specific Home Manager modules
│   ├── shared/            # Cross-platform Home Manager modules
│   └── mcp/               # MCP server configuration
├── overlays/              # Package modifications
└── docs/                  # Detailed documentation
```

### System vs Home-Manager

This configuration separates concerns between system-level and user-level settings:

**System Level** (`modules/`):
- Boot configuration and kernel parameters
- Hardware drivers and firmware
- System services (greetd, pipewire, bluetooth, systemd-oomd)
- Network management
- Power management (tuned with PPD compatibility, ZRAM)
- Security (PAM, polkit, TPM)
- System users and groups

**Home-Manager Level** (`home-manager/`):
- User applications and packages
- Shell configuration (nushell, starship, atuin, carapace)
- Application settings (git, ssh, editors)
- Window manager keybindings and rules
- Desktop environment (Noctalia V5, Vicinae)
- User services (Noctalia, profile-sync-daemon)
- Theming specializations (dark/light modes)

## Features

### Theming

- **Noctalia V5** selects runtime light/dark mode manually or by sunrise/sunset
- **Catppuccin** color scheme (Mocha dark, Latte light)
- A temporary one-way adapter applies prebuilt **Stylix** app-theme specializations
- Mode switches require no rebuild and must not restart Noctalia; Darkman is disabled
- Native startup/mode hooks select the matching mountain wallpaper independently of
  the temporary app-theme adapter; rendering and fades remain native Noctalia
- **Ghostty** uses Noctalia's shipped template for a writable runtime theme, with its
  main configuration and keybindings still managed by Nix
- **Native GTK3/GTK4** use shipped Noctalia color templates via declarative CSS imports;
  fonts, Papirus icons and cursors remain Nix-managed (Flatpak theming is separate)
- **Qt5/Qt6** select Noctalia's stock runtime palette through declarative qtct configs
  and Fusion
- **Vicinae** uses a reviewed, pinned Noctalia community template and native theme
  reload, while its launcher settings, extensions and keybindings remain declarative
- **Zed (NixOS)** uses the pinned community theme family with native system-mode
  selection, preserving fonts and existing editor preferences
- **Zen Browser (NixOS)** imports pinned community CSS through declarative profile
  entrypoints; generated colors stay separate from browser preferences and user.js
- **VS Code (NixOS)** uses the official pinned Noctalia theme extension with separate
  writable community-generated colors and declarative editor settings
- **lazygit (NixOS)** overlays pinned community theme colors using native multi-file
  config loading, preserving its declarative base and Nushell integration
- **fzf (NixOS)** reads community-generated colors per picker through a child wrapper,
  compatible with Nushell without altering keybindings or accumulating shell options
- **Umbriel** imports Noctalia's community runtime colors while keeping layout,
  bindings and overview behavior declarative
- **Nushell (NixOS)** reads native Noctalia-rendered NUON at prompt time, preserving
  shell integrations and retaining previous colors if a theme write is incomplete
- **Starship (NixOS)** renders the shipped Noctalia palette alongside its declarative
  base into a separate runtime config, preserving the existing prompt layout
- **btop (NixOS)** selects Noctalia's shipped runtime theme with native reload,
  retaining its declarative settings and one-second refresh rate
- **Plain Emacs (NixOS)** loads Noctalia's shipped theme from generated runtime data
  at startup; personal Doom/Spacemacs theme configurations remain separate
- **Unused theme generators** and the global KDE palette overlay are disabled in
  the Umbriel setup; native fonts, cursor, icons and configured app styling remain separate
- **Xresources/xterm (NixOS)** uses native Noctalia-rendered color data and xrdb,
  retaining Nix-managed fonts/cursor; new X11 app instances pick up the current palette
- **GTKSourceView (NixOS)** preserves legacy style selections and maintained syntax
  definitions while Noctalia renders the colors; apps may need a scheme reload/reopen
- Application theme templates will be migrated individually; arbitrary shell palettes
  do not yet recolor every app during this compatibility phase
- Fonts: JetBrainsMono Nerd Font, Noto Sans/Serif

### Wallpaper Management

- **Native Noctalia wallpaper** placed within the compositor backdrop only
- One-second fade with no overview blur/tint; native output handling for reconnects
- Light mode: `mountain.jpg`, Dark mode: `mountain_dark.jpg`
- The temporary mode bridge selects the pair via Noctalia IPC; palette choice stays independent
- Manual picker choices remain until a later mode/forced-startup refresh restores that pair

**Key configuration:**
- Renderer settings in `home-manager/nixos/noctalia/wallpaper.nix`
- Umbriel keeps its overview workspace wallpaper transparent; the extra Noctalia
  backdrop renderer is disabled so workspace previews stay transparent
- Mode adapter in `tools/themebridge` (Go, binary `theme-bridge` from `runtime-tools`)
- Image paths in `home-manager/nixos/wallpapers/default.nix`

The old awww daemon was retired after verifying native rendering. Corrected
backdrop-only placement and light/dark fades are user-tested; monitor reconnect
and shell-restart checks remain separate. See [handover/testing](docs/noctalia-overview.md#existing-session-handover).
Noctalia restarts may briefly remove its wallpaper; it is no longer independently rendered.

If a new boot supplies updated packages but leaves old home files (for example an
Atuin duplicate-binding warning), check [pre-session Home Manager activation](docs/noctalia-overview.md#pre-session-home-manager-activation-and-stale-nu-bindings).

### Security

- **Secure Boot** with Lanzaboote
- **TPM2 auto-unlock** for LUKS encrypted disk
- **Fingerprint authentication** for sudo, login, and the fallback swaylock screen
- **Native lock-screen migration** passed password-PAM and manual password/fingerprint
  unlock tests; keyboard and lid sleep paths are verified. Native idle scheduling
  (300s lock / 305s monitors off / 310s suspend) is deployed with guarded sleep;
  automatic sleep/key-wake, independent timed Caffeine/audio inhibition and the
  guarded suspend-block check are verified. Reader/output/power-button follow-ups
  are owner-deferred in the [backlog](docs/noctalia-backlog.md), to revisit when needed.
  Swayidle is disabled and swaylock remains rollback ([guide](docs/noctalia-lockscreen-migration.md))
- **1Password** integration with polkit
- **Binary-cache trust checks** keep flake/runtime policy synchronized and exclude
  the compromised Lantian endpoint/key; see [cache incident guidance](docs/security-hardening.md#binary-cache-trust-lantian-incident)

### Power Management

- **Unified power profiles** - One toggle controls platform profile, EPP, and CPU boost together
  - 🔋 **Power Saver** (low-power): Max battery life, no boost
  - ⚡ **Balanced**: Battery + allows compilation boosts
  - 🚀 **Performance**: Full power on AC
- **Automatic power switching** via tuned/upower events (Balanced on AC, Power Saver on battery)
- **ZRAM** compressed swap with zstd for memory pressure without SSD wear; zswap is disabled to avoid a double-compression layer over it
- **systemd-oomd** proactively kills runaway processes before system freezes (works with ZRAM)
- **CachyOS-style sysctl tuning** - Optimized VM settings (swappiness=180 for ZRAM, page-cluster=0), network buffers, THP defer+madvise, RCU Lazy (5-10% idle power savings)
- **ABM (Adaptive Backlight Management)** on battery for display power savings (disabled on AC for accurate colors)
- **Auto-brightness** via ambient light sensor with hysteresis (toggle with `Mod+Shift+B` for photo editing)
- **Bluetooth power savings** - Off on boot (~0.5W savings), automatically turns on when AC is connected, manual control via Noctalia / adw-bluetooth
- **SCX scheduler (scx_lavd)** keeps interactive work responsive under heavy builds; `--autopower` follows the tuned/PPD profile, keeping powersave with core compaction on battery
- **Battery and power controls** in Noctalia for manual profile switching
- **wayland-pipewire-idle-inhibit** - Screen stays on during audio/video playback
- Auto-suspend after 5 minutes idle (when no media playing)

### Browser Performance

- **profile-sync-daemon** syncs Zen Browser profile to tmpfs (RAM)
- Reduces SSD writes and improves browser responsiveness
- Automatic sync every hour with crash recovery backups
- Custom browser definition for Zen Browser support

### Notifications

- **Noctalia V5** for desktop notifications
- Battery warnings at 5%, 20%, and 100%
- Notification history accessible from status bar

## Hardware

- **Laptop:** Framework 13, Ryzen AI 9 HX 370
- **RAM:** 2x32GB DDR5-5600
- **Storage:** 1TB WD_BLACK SN850X NVMe
- **Keyboard:** Nuphy Air75 V3 (configured via [nuphy.io](https://nuphy.io))
- **Mouse:** Keychron M6 8K (configured via Keychron Launcher)
- **Monitor:** Dough Spectrum 4K 144Hz 27"

### Custom Keyboard Layout

US layout with German umlauts via Right Alt:
- `Alt+A` = ä
- `Alt+O` = ö
- `Alt+U` = ü
- `Alt+S` = ß
- `Alt+E` = €

## Documentation

Detailed guides for specific topics:

### Configuration & Setup
- [Repository Structure](./docs/structure.md) - Detailed configuration organization
- [Adding Packages](./docs/adding-packages.md) - How to add system and user packages
- [Adding a New Host](./docs/new-host.md) - Configure additional machines
- [Development Environment](./docs/development-environment.md) - Dev shell and formatting

### Security & Authentication
- [Secure Boot with TPM](./docs/secure-boot.md) - Secure boot setup
- [Fingerprint Setup](./docs/fingerprint-setup.md) - Fingerprint authentication
- [1Password SSH Session](./docs/1password-ssh-session.md) - Unlock once per session, lock the SSH keys on suspend
- [Agent Signing](./docs/agent-signing.md) - Framework and Darwin sign commits with separate machine-local keys instead of 1Password
- [1Password CLI Initial Namespace](./docs/1password-cli-initial-namespace.md) - Why the app must launch outside a restricted user namespace

### Theming & Desktop
- [Noctalia V5 with Umbriel](./docs/noctalia-overview.md) - Shell setup, plugins, overview-only behavior and rollback
- [Screen Lock & Suspend](./docs/screen-lock-and-suspend.md) - Lock screen behavior with wayland-pipewire-idle-inhibit
- [External Monitor Brightness](./docs/external-monitor-brightness.md) - DDC/CI brightness control

### Hardware & System
- [AMD P-State & Power](./docs/amd-pstate-configuration.md) - CPU scaling, SCX scheduler, platform profiles
- [Clamshell Mode Thermals](./docs/clamshell-mode-thermals.md) - Thermal behavior with lid closed
- [MT7925 WiFi Boot Issues](./docs/mt7925-wifi-boot-failure.md) - WiFi driver troubleshooting

### Tools & Utilities
- [Ghostty Startup Delay](./docs/ghostty-startup-delay.md) - Terminal startup issue troubleshooting

## Getting Started with Nix

New to Nix? Here are the key concepts:

### Flakes

This configuration uses Nix flakes for reproducible builds. The `flake.nix` file defines:
- **inputs** - External dependencies (nixpkgs, home-manager, umbriel, noctalia, zen-browser, etc.)
- **outputs** - What this flake produces (NixOS/Darwin configurations and checks)

**Key flake inputs:**
- `nixpkgs` - Package repository (unstable channel)
- `home-manager` - User environment management
- `noctalia` - Native desktop shell, notifications, lockscreen, and runtime theming
- `umbriel` - Window manager
- `noctalia` - Native C++ desktop shell
- `luciole` - Native Wayland file manager
- `vicinae` - Application launcher

### Declarative Configuration

Everything is defined in `.nix` files. To change your system:
1. Edit the relevant `.nix` file
2. Run `nh os switch ~/nixos-config`
3. Changes take effect immediately (some require logout/reboot)

### Common Tasks

```bash
# Rebuild after editing configuration
nh os switch .
# or
nh darwin switch .

# Test configuration without making it default (NixOS)
nh os test .

# Update all packages
nix flake update --accept-flake-config
rebuild switch

# List generations
nh os generations

# Garbage collect old generations
nh clean all --keep 5

# Dry-run and clean reproducible developer caches (macOS)
home-cleanup
home-cleanup clean

# Read-only report of Nix GC roots held by .devenv/.direnv/result links (macOS)
home-cleanup nix-roots

# Check the automatic Gradle/Falcon observer (macOS)
sudo launchctl print system/dev.befrvnk.falcon-observer
falcon-observer scan
sudo bash scripts/falcon-report.sh --continuous
```

### Where to Add Things

- **System package:** `modules/system/packages.nix`
- **User package:** `home-manager/nixos/packages.nix` or `home-manager/darwin/packages.nix`
- **New application config:** Create the module under `home-manager/nixos/`, `home-manager/darwin/`, or `home-manager/shared/` and import it from the relevant `frank.nix`
- **System service:** Create in `modules/services/`
- **Hardware config:** Create in `modules/hardware/`

See [Adding Packages](./docs/adding-packages.md) for detailed instructions.

## Known Issues

- **Clamshell Mode Thermals:** Framework laptops run warmer in clamshell mode (lid closed with external monitor) due to the hinge cover restricting exhaust airflow. The 4K @ 144Hz external display also generates significant heat. Opening the lid slightly (~45°) can improve airflow. See [Clamshell Mode Thermals](./docs/clamshell-mode-thermals.md) for details and workarounds.
