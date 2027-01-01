# Hermi Raspberry Pi OpenChamber Setup

`hermi` is a headless Raspberry Pi 4 (8 GB) that runs OpenChamber and
OpenCode for persistent AI-agent work. OpenChamber is available on the home
LAN and to paired Android devices through its end-to-end encrypted Private
Relay; no router port-forward is required.

## Design

- **Host:** `hermi`
- **Hardware:** Raspberry Pi 4
- **Primary user:** `frank`
- **Agent workspace:** OpenChamber with OpenCode
- **Service user and state:** `openchamber`, `/var/lib/openchamber`
- **Dashboard:** `http://hermi.fritz.box` (`http://hermi`) on port `80` — links to OpenChamber, T3 Code, LaraPaper & Zigbee2MQTT with device stats, Zigbee sensor cards + `24h`/`7d`/`30d` trend charts, TRMNL previews, and `nixos-upgrade.timer` schedule
- **Web UI:** `http://hermi:3000` on the home LAN
- **T3 Code UI:** `http://hermi:3773` on the home LAN
- **Zigbee2MQTT UI:** `http://hermi:8080` on the home LAN
- **Mobile access:** Android app paired with a single-use QR code
- **Remote access:** OpenChamber Private Relay, enabled only for paired devices
- **LAN identity:** fixed lease `192.168.178.71`, hostname `hermi` (Wi-Fi MAC
  `dc:a6:32:cf:0e:46`)

The firewall permits SSH (`22`), the LAN dashboard (`80`), OpenChamber (`3000`),
T3 Code (`3773`), LaraPaper (`4567`), and Zigbee2MQTT (`8080`) on the LAN. Mosquitto (`1883`)
stays strictly loopback-only. Do not configure a FRITZ!Box port-forward. Paired
Android devices use the Private Relay while away from home, and use the direct
LAN connection while home. See [docs/hermi-trmnl-setup.md](./hermi-trmnl-setup.md)
for the self-hosted TRMNL server setup and
[docs/hermi-zigbee-setup.md](./hermi-zigbee-setup.md) for the Zigbee dongle and
plant sensor setup.

The LAN dashboard is defined in `hosts/hermi/dashboard.nix` and served by the
stdlib-only Go binary `tools/cmd/hermi-dashboard` (packaged via
`pkgs/runtime-tools/package.nix`). It reads a single unified `-config` JSON file
(`dashboardConfig` in `hosts/hermi/dashboard.nix`) containing widget layout
order/disabling, service probes, plant metadata, direct feeds, and optional
per-widget config blocks. It runs as a hardened `DynamicUser` with only
`CAP_NET_BIND_SERVICE` to bind port `80`, keeps `/run/dbus` accessible so it can
read `nixos-upgrade.timer` via `systemctl show`, and probes local services on
`127.0.0.1`. It also subscribes read-only to Zigbee2MQTT on `127.0.0.1:1883`
(credential loaded via systemd `LoadCredential`), storing up to 30 days of
throttled sensor history under `/var/lib/hermi-dashboard/history.jsonl`. It also
shows live previews of all registered LaraPaper TRMNL
screens exported every 60s to `/run/hermi-trmnl-screens/` by
`larapaper-export-screens.timer` (read-only SQLite query; `/var/lib/larapaper/env`,
device API keys, and MAC addresses are never exposed to the dashboard).

### Local Dashboard Development & Adding Widgets

Iterate locally without waiting for an emulated ARM64 NixOS deploy:

```bash
hermi-dashboard-dev              # live proxy to hermi (or offline fixture fallback) at http://127.0.0.1:8090
hermi-dashboard-dev --fixture    # force tools/hermidashboard/testdata/dev-snapshot.json
hermi-dashboard-try              # cross-compile linux/arm64 and smoke-test on http://hermi:8088
```

In dev mode (`-dev-assets`), editing `tools/hermidashboard/web/{tokens.css,components.css,dashboard.css,index.html,app.js}` or `web/widgets/*.html` takes effect on browser refresh, and **`http://127.0.0.1:8090/design-system`** displays the shared tokens, components, and weather icons in light and dark mode.

To add a new widget:
1. Add a template partial `tools/hermidashboard/web/widgets/<id>.html` defining `{{define "widget-<id>"}}` using the Design System classes in `components.css`.
2. Implement the `Widget` interface in `tools/hermidashboard/widgets_builtin.go` and register it in `builtinWidgets()`.
3. Optionally add `<id>` to `layout.order` and a `widgets.<id>` config block in `dashboardConfig` (`hosts/hermi/dashboard.nix`).

## Configuration and Updates

`hosts/hermi/default.nix` declares the service user, OpenCode runtime,
firewall, and OpenChamber service. The service runs the packaged
`openchamber-web` binary from `pkgs/openchamber/package.nix`; the same
derivation provides the desktop AppImage and the headless server, so a NixOS
rebuild installs the pinned version without npm or network access. Mutable
state remains under `/var/lib/openchamber`. The systemd sandbox makes kernel
tunables and the cgroup hierarchy read-only and blocks explicit kernel module
loading. It leaves namespace creation available because the headless AppImage
wrapper uses bubblewrap. Agent sessions cannot read other users' process
command lines, such as root's LaraPaper plugin sync:
`ProtectProc=invisible` mounts the service's `/proc` with `hidepid=invisible`,
and `InaccessiblePaths=/run/dbus` blocks the system bus, whose unprivileged
systemd `GetUnitProcesses` call would otherwise return every unit's command
lines. bubblewrap shares the host PID namespace and recursively bind-mounts
`/proc` and `/run` into its sandbox, so both restrictions also apply inside it.
PIDs remain listed under `/sys/fs/cgroup`. Treat this as defense in depth and
never pass secrets on a command line.

`hermi` uses the Raspberry Pi flake's Nixpkgs input, separately from the top-level
unstable pin. `flake.nix` follows upstream `nixos-raspberrypi/develop`, which
targets `nixos-26.11` (upstream `main` is still on 26.05), and keeps its Nixpkgs
lock unchanged. Upstream CI builds and caches the Pi kernels against exactly that
pin, so do not override `nixos-raspberrypi`'s `nixpkgs` input: a different pin
changes the kernel hash and forces a kernel compile in CI and on the Pi.

Run `flake-update` from this repository to update flake inputs and the shared
OpenChamber desktop/server version and hashes, or let the automated overnight
pipeline handle updates end-to-end. OpenChamber does not self-update outside a
NixOS rebuild.

### Automated Overnight Updates (CI Build + Pull via Cloudflare R2)

`hermi` stays outbound-only — GitHub Actions never connects into the home LAN.
Instead, native ARM64 runners build and sign the closure and `hermi` pulls it
overnight:

1. **Daily flake update (`21:37 UTC` / `22:37 CET` / `23:37 CEST`)**:
   `.github/workflows/flake-update.yml` updates `flake.lock` and
   `pkgs/openchamber/package.nix`, then calls `.github/workflows/build-check.yml`,
   whose `hermi-check` job builds `nixosConfigurations.hermi.config.system.build.toplevel`
   natively on `ubuntu-24.04-arm` without secrets. GitHub has started runs
   3h22m to 6h18m late, so the schedule alone cannot guarantee a publish
   before the Pi pulls.
2. **Signed cache publish (`main` only, after CI passes)**:
   `flake-update.yml` calls `.github/workflows/hermi-publish.yml` with the
   same base SHA and `update.patch` that passed verification. It builds the
   `hermi` toplevel on `ubuntu-24.04-arm` inside the `main`-only GitHub Environment
   `nix-cache-publish`, signs the runtime closure with `NIX_CACHE_SIGNING_KEY`,
   and pushes only paths missing from `cache.nixos.org` and
   `nixos-raspberrypi.cachix.org` to `https://nix-cache.befrvnk.dev` (see
   `docs/r2-binary-cache.md`). Only then does `flake-update.yml` commit to
   `main`. `system.configurationRevision` stays `null` so the commit SHA
   does not change the published system path. If CI runs late or publishing
   fails, the Pi still sees the previous `main`.

   Manual pushes to `main` still publish **after** `linux-checks` and
   `hermi-check` pass. A pull between the push and publication can miss the
   cache and abort; the Pi retries the next night.
3. **Nightly pull on `hermi` (`05:00` `Europe/Berlin`, + up to 15 min jitter)**:
   `system.autoUpgrade` evaluates `github:befrvnk/nixos-config#hermi` with
   `--refresh --option max-jobs 0` and `accept-flake-config = false`, fetching
   substitutes from `cache.nixos.org` (priority 40), `nixos-raspberrypi.cachix.org`
   (priority 41), and `nix-cache.befrvnk.dev` (priority 50). If any path is
   uncached, `max-jobs = 0` aborts cleanly instead of compiling on the Pi.
   `always-allow-substitutes = true` is required for this: NixOS marks the
   system toplevel `allowSubstitutes = false`, so without it Nix fails with
   `Cannot build '…-nixos-system-hermi-….drv'` even when the cache has it.
   `allowReboot = true` reboots automatically inside `04:30`–`06:00` only when
   the kernel, initrd, or kernel modules changed; userland-only updates switch
   without rebooting.

The `nix-cache-publish` environment (repository Settings → Environments) holds
`R2_ACCOUNT_ID`, `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY`, and
`NIX_CACHE_SIGNING_KEY` and restricts deployment strictly to `main` (see
`docs/r2-binary-cache.md`).

To check `hermi`'s status or trigger a cached upgrade manually from your
Framework or MacBook (available both globally and in the devenv shell):

```bash
hermi-status
hermi-update
```

Or inspect/trigger it directly on `hermi`:

```bash
systemctl status nixos-upgrade.timer nixos-upgrade.service
journalctl -u nixos-upgrade -n 100
sudo systemctl start nixos-upgrade.service
```

The previous npm tree at `/var/lib/openchamber/app` is no longer used. Remove it
after the packaged server has started successfully.

Build the SD image from the Framework:

```bash
nix build .#nixosConfigurations.hermi.config.system.build.sdImage \
  --accept-flake-config
```

For an installed Pi, build and deploy uncommitted changes directly from the Framework:

```bash
hermi-deploy
```

Or rebuild from a checkout on hermi:

```bash
nh os switch --hostname hermi . --accept-flake-config
```

See the repository's existing remote deploy signing configuration if a remote
closure copy is rejected.

## Initial Setup

After the first deployment, create the UI password file. It is intentionally
outside Git and the Nix store:

```bash
sudo install -o openchamber -g openchamber -m 600 /dev/null /var/lib/openchamber/env
sudoedit /var/lib/openchamber/env
```

Set a strong password:

```text
OPENCHAMBER_UI_PASSWORD=replace-with-a-long-random-password
```

Restart the service and verify it:

```bash
sudo systemctl restart openchamber
systemctl status openchamber
journalctl -u openchamber -f
```

Open `http://hermi:3000` from a trusted LAN device and sign in with that
password. Complete the usual OpenCode provider authentication in OpenChamber.
OpenCode's configuration and credentials are stored in the OpenChamber service
user's home directory, not in this repository.

## Android Pairing

Install the APK from the [latest OpenChamber release](https://github.com/openchamber/openchamber/releases/latest).

On hermi, generate a one-time QR code that works both on the LAN and remotely:

```bash
sudo -u openchamber \
  HOME=/var/lib/openchamber \
  openchamber-web connect-url --relay --port 3000 --qr
```

In the Android app, select **Scan QR code** and scan it. The QR code expires
and can be used once. The app receives its own revocable device token, not the
UI password. Manage or revoke paired devices in **Settings -> Remote Instances
-> Connect to this server**.

The `--relay` connection falls back to OpenChamber's Private Relay away from
home. It requires only outbound traffic from hermi and is end-to-end encrypted.
Do not replace it with a public tunnel or router port-forward.

## Nanobot Migration

This configuration removes the `nanobot` and `nanobot-serve` units and closes
ports `9119` and `8900`. The former `/var/lib/nanobot` directory is not
deleted automatically. After confirming OpenChamber works and any required
credentials or notes have been migrated, remove it manually:

```bash
sudo rm -rf /var/lib/nanobot
```

Nanobot's OpenAI-compatible API is no longer provided. Use OpenChamber and
OpenCode directly for agent work.

## T3 Code

`hosts/hermi/t3code.nix` runs the standalone headless `t3 serve` binary from
`pkgs/t3code/package.nix` (updated daily alongside OpenChamber by
`scripts/update-t3code.sh` in `scripts/flake-update.sh`) without pulling
Electron onto the Pi.

- **Service user and state:** `t3code`, `/var/lib/t3code` (`T3CODE_HOME=/var/lib/t3code/.t3`)
- **Port:** `3773` (LAN only, linked from the dashboard)
- **Agent CLIs on `PATH`:** `opencode`, `gh`, `antigravity-cli`
- **Hardening:** read-only system view outside `/var/lib/t3code`, hidden `/proc` (`ProtectProc=invisible`), and `/run/dbus` blocked

To pair a desktop, web, or mobile client with `hermi`:

```bash
sudo -u t3code HOME=/var/lib/t3code T3CODE_HOME=/var/lib/t3code/.t3 t3 pair
```

Check status and logs:

```bash
systemctl status t3code
journalctl -u t3code -f
```

## Routine Operations

```bash
systemctl status hermi-dashboard larapaper-export-screens.timer openchamber
journalctl -u hermi-dashboard -u larapaper-export-screens -n 50
journalctl -u openchamber -f
sudo systemctl restart openchamber
```

To confirm the process restrictions, run commands as the service sees them.
`ps` should list only `openchamber`'s own processes, not PID 1 or root's
services, and `systemctl` should fail to connect to the system bus:

```bash
sudo nsenter -t "$(systemctl show -p MainPID --value openchamber)" -m \
  -S "$(id -u openchamber)" -G "$(id -g openchamber)" -- \
  sh -c 'ps -eo user,pid,args; systemctl status larapaper-sync-plugins'
```

If a paired device cannot connect remotely, check **Settings -> Remote
Instances -> OpenChamber Relay** in the server UI. Revoke and re-pair the
device if its token was removed or the one-time QR code expired.
