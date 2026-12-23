# Hermi TRMNL Server (LaraPaper) Setup

`hermi` runs [LaraPaper](https://github.com/usetrmnl/larapaper) (`ghcr.io/usetrmnl/larapaper`)
as a self-hosted TRMNL BYOS (Bring Your Own Server) for the **TRMNL OG**,
**TRMNL X**, and **Kindle Voyage (KOReader)**.

## Design

- **Host:** `hermi` (`192.168.178.71` on the home LAN)
- **Module:** `hosts/hermi/larapaper.nix`
- **Runtime:** Podman OCI container (`virtualisation.oci-containers`, pinned release tag)
- **Web UI & Device API:** `http://192.168.178.71:4567` (maps host `4567` → container `8080`, avoiding OpenChamber on `3000`)
- **State:** `/var/lib/larapaper/database` (SQLite) and `/var/lib/larapaper/storage` (generated screens)
- **Secrets:** `/var/lib/larapaper/env` (`0600`, outside Git and the Nix store)
- **Backups:** Daily SQLite online `.backup` at `03:30` to `/var/lib/larapaper/backups` (14-day retention)
- **Guardrails:** `--shm-size=256m`, `--memory=2g`, weekly `podman` image pruning (do not pass `--init`: the ServerSideUp base image runs `s6-overlay` as PID 1)
- **DWD Weather Adapter:** `lp-weather-dwd.service` (`tools/cmd/lp-weather-dwd`) listens on port `4568`, reachable only from loopback and `podman0` (`http://host.containers.internal:4568`), and translates Open-Meteo's DWD ICON API (`https://api.open-meteo.com/v1/dwd-icon`) into LP Weather's `/api/v2/forecast` JSON schema with a 10-minute in-memory cache and stale-on-error fallback.

The server stays LAN-only with no FRITZ!Box port-forwards. Use `http://192.168.178.71:4567`
(fixed IP, no trailing slash) rather than mDNS hostnames so ESP32 devices waking from
deep sleep connect reliably without DNS timeouts.

## Initial Setup on `hermi`

After deploying the NixOS configuration (`hermi-deploy` or `hermi-update`), generate
and store `APP_KEY` on `hermi`:

```bash
sudo install -o root -g root -m 600 /dev/null /var/lib/larapaper/env
printf 'APP_KEY=base64:%s\n' "$(head -c 32 /dev/urandom | base64)" | sudo tee /var/lib/larapaper/env
sudo systemctl restart podman-larapaper
```

Verify the container started cleanly and can render screens on ARM64:

```bash
systemctl status podman-larapaper
journalctl -u podman-larapaper -f
sudo podman stats --no-stream
```

Open `http://192.168.178.71:4567` on the LAN, create the admin account, and confirm
device model definitions (TRMNL OG, TRMNL X, and Kindle Paperwhite 7th Gen) are synced.

## Plugins & Device Rollout

### 1. Plugins

- **MVG – Munich Public Transport (for TRMNL OG):** Import recipe `37373` from the
  TRMNL catalog, configure **Daglfing** S-Bahn departures, and tune refresh intervals
  (for example, shorter intervals during morning commute hours).
- **LP Weather with DWD ICON (for TRMNL X):** Import recipe `46862`
  (`lucaspimentel`) and replace the polling host `https://trmnl-plugins-prod.lucasp.net`
  with the local `lp-weather-dwd` adapter (keeping the exact same query parameters and
  leaving LP Weather's Liquid markup untouched):
  ```text
  http://host.containers.internal:4568/api/v2/forecast?place=48.146%2C+11.651&latitude=&longitude=&units=metric&hours=25&days=6&time_format=24h&show_place=yes&country=Auto&abbreviate_days=no&tz=UTC
  ```

### 2. TRMNL OG (800×480)

1. Hold the back button for 5–7 seconds to reset Wi-Fi provisioning.
2. Join the `TRMNL-xxxx` Wi-Fi AP and open **Advanced Settings**.
3. Set the custom server URL to `http://192.168.178.71:4567` (no trailing slash),
   enter home 2.4 GHz Wi-Fi credentials, and save.
4. Assign the **MVG (Daglfing)** playlist in LaraPaper and verify refresh cycles.

### 3. TRMNL X (1872×1404, 4-bit Grayscale)

1. Reset Wi-Fi via the touchbar (`Settings → Reset Wi-Fi` on firmware 1.8.18+, or
   hold the far-left and far-right corners on older firmware).
2. Join `TRMNL-xxxx`, open **Advanced Settings**, set the server URL to
   `http://192.168.178.71:4567` (no trailing slash), enter Wi-Fi credentials, and save.
3. Assign the **LP Weather (DWD ICON)** playlist and confirm the device uses the
   TRMNL X 1872×1404 4-bit (16-shade) grayscale profile.

### 4. Kindle Voyage + KOReader (1072×1448, 4-bit Grayscale)

1. Create a device in LaraPaper using the **Kindle Paperwhite 7th Gen** profile
   (exact `1072×1448`, 300 PPI match for the Kindle Voyage) and copy its Device API Key.
2. Copy `trmnl.koplugin` from [`usetrmnl/trmnl-koreader`](https://github.com/usetrmnl/trmnl-koreader)
   to `/koreader/plugins/` over USB and restart KOReader.
3. Open **Tools → TRMNL Display → Configure TRMNL** and set:
   - **Base URL:** `http://192.168.178.71:4567` (no trailing slash or `/api`)
   - **API Key:** the device token from LaraPaper
   *(If logs report missing auth headers, verify the plugin's `ID` / `Access-Token` headers in `main.lua`.)*
4. For dashboard battery life: enable **Tools → More tools → Keep alive**, disable
   **Auto suspend timeout**, set **Frontlight** to `0`, and configure KOReader to turn
   Wi-Fi on only during refreshes.

## Routine Operations

```bash
systemctl status podman-larapaper lp-weather-dwd larapaper-backup.timer
journalctl -u podman-larapaper -u lp-weather-dwd -n 100
curl -sS http://127.0.0.1:4568/healthz
sudo systemctl start larapaper-backup.service
ls -lh /var/lib/larapaper/backups
```

- **Upgrading LaraPaper:** Bump the pinned tag in `hosts/hermi/larapaper.nix` after
  checking upstream release notes, commit, and deploy. Weekly `podman` auto-prune
  cleans up superseded images.
- **Firmware updates:** Self-hosted devices do not receive automatic official cloud OTA
  updates. Flash official updates via USB-C at `https://usetrmnl.com/flash`.
- **Rollback to official server:** Trigger a Wi-Fi reset on the TRMNL OG or X and leave
  the custom server URL blank.

## Future Remote Access (Work Desk Device)

When adding a TRMNL device outside the home LAN, keep `hermi` outbound-only (no router
port-forwards):

1. Add a Cloudflare Tunnel (`services.cloudflared`) forwarding e.g.
   `https://trmnl.befrvnk.dev` → `http://127.0.0.1:4567`.
2. Update `APP_URL` to `https://trmnl.befrvnk.dev` and set `FORCE_HTTPS = "true"` in
   `hosts/hermi/larapaper.nix`.
3. Optionally protect non-API web UI routes with Cloudflare Access while leaving
   `/api/*` reachable for TRMNL hardware polling.
