# MacBook Darwin Setup Guide

This guide covers setting up nix-darwin with home-manager on a MacBook Pro (M4 Pro).

## Overview

The darwin configuration provides:
- **nix-darwin** for macOS system configuration
- **home-manager** for user-level configuration (shell, tools, apps)
- **Homebrew** for GUI apps not available in nixpkgs or that need native macOS update behavior
- Shared dotfiles and tooling with the Framework laptop (NixOS)

## Prerequisites

- macOS Sonoma or later
- Admin access to install software

## Installation Steps

### 1. Install Nix (Determinate Systems Installer)

The Determinate Systems installer is recommended for macOS:

```bash
curl --proto '=https' --tlsv1.2 -sSf -L https://install.determinate.systems/nix | sh -s -- install
```

After installation, restart your terminal or source the nix profile:

```bash
. '/nix/var/nix/profiles/default/etc/profile.d/nix-daemon.sh'
```

### 2. Install Homebrew

Homebrew is used for GUI apps that aren't available in nixpkgs or that need native macOS update behavior:

```bash
/bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
```

Add Homebrew to your PATH (for Apple Silicon):

```bash
eval "$(/opt/homebrew/bin/brew shellenv)"
```

### 3. Clone the Configuration Repository

```bash
git clone https://github.com/yourusername/nixos-config ~/nixos-config
cd ~/nixos-config
```

### 4. Initial nix-darwin Setup

Bootstrap nix-darwin and apply the configuration:

```bash
# First run: bootstrap nix-darwin
nix run nix-darwin -- switch --flake .#macbook

# Subsequent runs: use darwin-rebuild
darwin-rebuild switch --flake .#macbook
```

### 5. Set Default Shell (Optional)

To use Nushell as your default shell:

```bash
# Add nushell to allowed shells
echo "/run/current-system/sw/bin/nu" | sudo tee -a /etc/shells

# Change default shell
chsh -s /run/current-system/sw/bin/nu
```

## Daily Usage

### Rebuilding Configuration

After making changes to the configuration:

```bash
cd ~/nixos-config
darwin-rebuild switch --flake .#macbook
```

### Updating Flake Inputs

To update all dependencies:

```bash
cd ~/nixos-config
nix flake update
darwin-rebuild switch --flake .#macbook
```

### Managing Homebrew

Homebrew casks are declaratively managed in `hosts/macbook-darwin/default.nix`.

To add a new cask:
1. Add the cask name to the `homebrew.casks` list
2. Run `darwin-rebuild switch --flake .#macbook`

Rebuilds install missing casks but do not upgrade every Homebrew app during
activation, because GUI cask upgrades can hang or fail when apps are running. Zen
Browser is the exception operationally: it is updated by a user launchd agent
because it does not expose an in-app updater. The agent runs at login and daily
at 10:00 when Zen is not running, with logs at
`~/Library/Logs/zen-browser-homebrew-update.log`.

Manual update helpers are also available in the devenv shell:

```bash
zen-update    # brew update && brew upgrade --cask --greedy zen
brew-update   # brew update && brew upgrade --cask --greedy
```

### Cleaning Developer Caches

Home Manager installs `home-cleanup`, a dry-run-first command for the large
reproducible caches created by Android Studio, Gradle, Homebrew, npm, and other
developer tools:

```bash
home-cleanup                         # Dry run; this is the default
home-cleanup dry-run                 # Explicit dry run
home-cleanup clean                   # Dry run, confirm, then clear standard caches
home-cleanup clean --projects        # Also clear Git-ignored build/ directories
home-cleanup clean --all-gradle      # Clear every Gradle cache
home-cleanup clean --all-gradle --projects --yes
home-cleanup nix-roots               # Read-only report of Nix GC roots held by dev environments
home-cleanup nix-roots --verbose     # Also list every root, owner and stale link
home-cleanup nix-roots --stale-days 14
```

The standard cleanup removes Android Studio's generated `caches/` and `index/`
directories, Gradle's local build cache, Homebrew downloads, the contents of
`~/.cache`, and npm caches. It preserves Android Studio local history, Gradle wrappers and managed
JDKs, project sources, emulator data, and application support data. Android
Studio and Gradle caches are skipped while their processes are running. The
`--projects` option only removes `build/` directories that Git confirms are
ignored.

#### Finding Nix roots that keep development environments alive

Most of the space used by old devenv/direnv shells is not in the project
directory but in `/nix/store`, kept alive by GC roots such as
`<project>/.devenv/gc/*`, `.direnv/flake-profile-*` and `result*` symlinks.
`home-cleanup nix-roots` is a strictly read-only report: it never removes roots,
never runs garbage collection and never changes caches, and `clean` does not
act on it.

It reads the persistent roots below `/nix/var/nix/gcroots` and
`/nix/var/nix/profiles` (`NIX_STATE_DIR` is honoured), groups the ones that
live in `.devenv`, `.direnv` or `result*` links below `$HOME` by project or
worktree directory, and asks `nix-store --query` for each group's closure and
NAR sizes. For every owner it shows:

- **Nix closure**: everything the roots reference, including dependencies shared
  with other roots. This is *not* reclaimable.
- **Held only by this owner**: closure paths that no other persistent root
  reaches, i.e. what could become unreachable if the owner's roots went away.
  Data shared between several development owners only frees up once every owner
  is removed, so these figures do not add up to the union; the totals show both.
- **Status**: `orphaned Git worktree` (the registration directory named by
  `.git` is gone), `not inside a Git checkout` (a leftover directory), and the
  age of the newest root link. Owners with such evidence, or whose newest root
  is at least `--stale-days` old (default 30, `0` disables), are listed first as
  review candidates. This is a hint, not proof of abandonment; check
  `git worktree list` before deleting anything.

The "held only by" figures are NAR sizes and upper bounds: they ignore running
processes, temporary roots, roots that could not be read (for example root's
`~/.cache/nix/flake-registry.json`, which is reported as a warning), and the
`keep-derivations`/`keep-outputs` settings, and they are not disk usage. Stale
links in `gcroots/auto` whose project directory is gone retain nothing and are
listed separately.

The report deliberately avoids `nix-store --gc --print-roots`: Nix's root
scanner unlinks stale `gcroots/auto` links while listing them, which would
modify the roots being observed. To actually release space, remove the roots
yourself (for example delete a leftover worktree directory or its `.devenv`
folder), then run plain Nix garbage collection (`nix store gc`) and run the
report again to measure the result. Avoid `nh clean all` for this: unless
invoked with `--no-gcroots` it also deletes the `.direnv` and `result*` roots of
projects you still use (try `--dry` first).

### Monitoring Falcon During Local Builds

The system configuration installs `falcon-observer`, a root LaunchDaemon that
automatically detects Gradle/Android, Rust, Go, Node, native, Xcode, and Nix
builds below `~/projects`. It attributes sessions to project/worktree basenames
without persisting command lines.

Standard sessions collect low-overhead native counters, `powermetrics`, start/end
Falcon statistics, and at most one Falcon stack sample for sustained high CPU.
A privacy-preserving summary records baseline/build percentiles, physical I/O,
system pressure, collector overhead, and Falcon statistics deltas.

The observer also records lightweight, non-overlapping minute summaries of
`com.crowdstrike.falcon.Agent`, `FXPredictService`, and `FileAnalysisService`
even when no build is running. Each summary includes the observed PIDs, CPU
average and peak, time above one full core, physical I/O, and counter coverage.

Expensive `fs_usage` collection is disabled by default. A manually requested
deep trace is bounded to 60 seconds and 64 MiB; optional daily mode rate-limits
it per project/build-system pair. Paths are reduced to aggregate categories and
extensions. Raw observations and collector output are deleted after
summarization by default.

Sensitive output is root-only under `/var/log/falcon-observer`:

```bash
sudo launchctl print system/dev.befrvnk.falcon-observer
sudo tail -f /var/log/falcon-observer/daemon.log
sudo find /var/log/falcon-observer -maxdepth 2 -type f -print
sudo bash scripts/falcon-report.sh
sudo bash scripts/falcon-report.sh --continuous --minutes 60
```

If the report finds no sessions, check the job state first. `job state = spawn
failed` with `last exit code = 78: EX_CONFIG` means launchd never executed the
program, usually because the job still references a store path from before a
rebuild; the observer log stays untouched. Re-register the job:

```bash
sudo launchctl bootout system/dev.befrvnk.falcon-observer
sudo launchctl bootstrap system /Library/LaunchDaemons/dev.befrvnk.falcon-observer.plist
sudo launchctl print system/dev.befrvnk.falcon-observer | grep -E 'state|runs|pid'
```

A successful run shows `state = running` and a `pid` (a `spawn scheduled` state
with no PID is not running). Because summaries expire after 14 days, a watcher
that stays down silently ages out its history and the report returns nothing.

Sessions stop after 90 seconds without build activity or after 45 minutes.
Summaries are retained for 14 days, standard collector files are capped at 128
MiB, and session plus continuous-summary storage is capped at 2 GiB. The daemon
never disables or reconfigures Falcon and does not create Falcon diagnostic
archives automatically.

For detector troubleshooting without waiting for a build:

```bash
falcon-observer scan --project-root "$HOME/projects"
```

Request a one-off bounded deep trace for the next matching build with:

```bash
sudo falcon-observer request-deep-trace \
  --project galaxy-android-app \
  --build-system gradle
```

Implementation and output details are documented in
[`pkgs/falcon-observer/README.md`](../pkgs/falcon-observer/README.md).

## What's Included

### From nixpkgs (via home-manager)

CLI tools that work cross-platform:
- **Shell**: Nushell, Starship prompt, Atuin history
- **Development**: Helix, Zed, Claude Code, git, gh, lazygit, jujutsu
- **Utilities**: bat, eza, fd, fzf, htop, yazi, navi
- **Security**: 1Password CLI (`op`)

GUI apps that stay in nixpkgs are the exceptions, used only when there isn't a suitable Homebrew cask.

### From Homebrew

Selected GUI apps configured via nix-darwin:
- [Draftmux](https://draftmux.raine.dev/) for editing agent-written drafts. The self-updating Homebrew cask also installs the `draftmux` CLI.
- Notion, Slack, and Spotify (Homebrew casks so native app behavior keeps working)
- OpenScreen for screen recording and demo video editing
- Ghostty, JetBrains Toolbox, 1Password app, Orca, Signal, WhatsApp, Zed, Zen, and others

### Application Launcher (Vicinae)

Vicinae is installed from the official signed Homebrew cask (`vicinae`). Home
Manager builds and installs Agenda, Gemini Text Tools, Brightness, and Window
Management extensions, but does not install a second Nix-built app or launchd
server. The Vicinae flake is pinned to v0.29.2, matching the Homebrew cask at the
time of restoration; Homebrew app versions are resolved at activation time.

Before switching from Asyar, follow the [migration checklist](vicinae-migration.md).
Homebrew uses `cleanup = "zap"`, so back up settings before activation.

1. Launch Vicinae, complete onboarding, and grant **Accessibility** permission.
2. Set the desired global shortcut (for example `Cmd+Space`) and launch-at-login
   in the app. Spotlight's conflicting shortcuts are already disabled.
3. Open **Manage Calendars** and add your private iCal subscription URLs, then
   use **Upcoming Events** to view meetings and open video-call links. Do not
   publish calendars or commit private feed URLs. If your provider or company
   policy prevents private subscriptions, use Apple Calendar instead.
4. Configure the Gemini API key privately in extension preferences. Select text
   (or configure clipboard input), run **Improve Text**, and review the preview
   before choosing **Paste Result** or **Copy Result**.
5. Grant **Accessibility** to Rectangle for the custom window layout commands.
   The restored implementation uses Rectangle URL actions; native Vicinae
   resizing is not assumed to work.
6. Keep [BetterDisplay](https://github.com/waydabber/BetterDisplay) running and
   test **Increase**, **Decrease**, **Set**, **Maximize**, and **Show Brightness**.
   The extension calls `/opt/homebrew/bin/betterdisplaycli`; set the target
   display and step size in its preferences.

The restored Agenda uses iCal feeds, not local Apple Calendar/EventKit. Asyar's
`ical-guy` adapter and custom theme-toggle extension are not ported. Use macOS
appearance controls for now. Historical troubleshooting is recorded in
[the macOS evaluation](vicinae-macos-evaluation.md).

### 1Password CLI app integration

The 1Password app is installed via Homebrew, while the `op` CLI is installed via nixpkgs.
To use vault items from the CLI, enable the desktop app integration in 1Password:

1. Open and unlock 1Password.
2. Go to **Settings > Security** and enable Touch ID/system authentication.
3. Go to **Settings > Developer** and enable **Integrate with 1Password CLI**.
4. Run a command like `op vault list`; the app should prompt for Touch ID.

If `op signin` says "No accounts configured", the app integration is not enabled or the account has not been added to the 1Password app. Do not add an account manually unless you intentionally want the older terminal-password/session-token flow.

To avoid unlocking 1Password for every signed commit or push, turn off the idle auto-lock and enable **Lock when device locks or sleeps**; see [1Password SSH session](1password-ssh-session.md) for the full model.

### macOS System Defaults

Configured via nix-darwin:
- Dock: autohide, no recent apps, smaller icons
- Finder: show extensions, path bar, status bar
- Keyboard: fast key repeat, no auto-capitalization
- Trackpad: tap to click, right-click enabled
- Security: Touch ID for sudo

## Configuration Structure

```
nixos-config/
├── flake.nix                          # Entry point
├── lib/darwin.nix                     # Darwin host builder
├── hosts/macbook-darwin/
│   └── default.nix                    # macOS system config
└── home-manager/
    ├── darwin/                        # Darwin-specific configs
    │   ├── frank.nix                  # Entry point (imports shared + darwin)
    │   ├── ghostty.nix                # macOS Ghostty (no Stylix)
    │   ├── nushell.nix                # macOS Nushell (static theme)
    │   └── packages.nix               # Darwin packages
    ├── nixos/                         # NixOS-specific configs
    │   ├── frank.nix                  # Entry point (imports shared + nixos)
    │   ├── umbriel/                   # Wayland compositor
    │   ├── noctalia/                  # Native V5 shell (NixOS only)
    │   └── ...                        # Linux-only modules
    └── shared/                        # Cross-platform modules
        ├── git.nix
        ├── ssh.nix
        ├── starship.nix
        ├── claude-code/
        └── ...
```

## Differences from NixOS (Framework)

| Feature | NixOS (Framework) | Darwin (MacBook) |
|---------|-------------------|------------------|
| Theme switching | Noctalia V5 (dark/light) | System appearance |
| Window manager | Umbriel (Wayland) | Native macOS |
| Status bar | Noctalia V5 | Native macOS |
| Notifications | Noctalia V5 | Native macOS |
| Package manager | Nix only | Nix + Homebrew |

## Troubleshooting

### "error: file 'darwin' was not found"

Run the bootstrap command instead of darwin-rebuild:

```bash
nix run nix-darwin -- switch --flake .#macbook
```

### Homebrew permissions

If Homebrew operations fail:

```bash
sudo chown -R $(whoami) /opt/homebrew
```

### Nix daemon not running

```bash
sudo launchctl load /Library/LaunchDaemons/org.nixos.nix-daemon.plist
```

### Reset to defaults

To completely reset and start fresh:

```bash
# Remove nix-darwin
sudo rm -rf /run/current-system
sudo rm -rf /nix/var/nix/profiles/system*

# Re-bootstrap
nix run nix-darwin -- switch --flake .#macbook
```
