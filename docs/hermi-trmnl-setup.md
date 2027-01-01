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
- **Dashboard Feeds & Compact Previews:** `hermi-dashboard` polls DWD ICON weather, MVG Daglfing departures, and website/Play `stats.json` endpoints directly (configured declaratively under `feeds` in `dashboardConfig` via `-config` in `hosts/hermi/dashboard.nix`) and displays them under categorized sections (**Weather & Transit**, **Plants & Sensors**, **Web & App Analytics** with combined Web + Google Play cards, exposed at `/api/feeds` and `/api/widgets`), falling back to LaraPaper's exported plugin snapshots (`/api/trmnl/plugins`) only when a direct feed is unavailable. `larapaper-export-screens` exports read-only screen images every 60s, which the dashboard shows as a compact uniform-height **TRMNL Displays** preview strip with a click-to-zoom full-resolution lightbox.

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

### 1. Declarative Plugin Management (`hosts/hermi/larapaper-plugins.nix`)

Plugins are bundled declaratively by Nix and synced into LaraPaper on every
`hermi-deploy` / upgrade via `larapaper-sync-plugins.service`
(`POST /api/plugin_settings/{trmnlp_id}/archive`), updating markup and polling
config in place while preserving playlist assignments and filled-in custom fields:

- **LP Weather (`249564`, for TRMNL X):** Stored under
  `hosts/hermi/trmnl-plugins/lp-weather/` (custom full-height, no-bottom-bar
  layout built around `lp-weather-dwd` at
  `http://host.containers.internal:4568/api/v2/forecast`, inspired by
  MIT-licensed `lucaspimentel/trmnl-plugins`).
- **MVG – Munich Public Transport (`37373`, for TRMNL OG):** Stored under
  `hosts/hermi/trmnl-plugins/mvg-munich/`.
- **Cloudflare Website Stats (`cf-stats`):** Stored under
  `hosts/hermi/trmnl-plugins/cf-stats/` (with `sample-data.json` stripped from
  the synced ZIP), adapting automatically between portrait (Kindle Voyage) and
  landscape (TRMNL X, TRMNL OG, Kindle Voyage landscape). It polls
  `https://{{ website }}/stats.json` (published nightly by `sidera`; no
  Cloudflare API token or adapter service is needed on `hermi`). Select the
  **Website** (`lvma.app`, `paperzine.app`, or `bruno-on-tour.de`) in
  LaraPaper's recipe settings and use **▾ → Duplicate Plugin** to create one
  screen per site.
- **Google Play Stats (`google-play-stats`):** Stored under
  `hosts/hermi/trmnl-plugins/google-play-stats/` (with `sample-data.json`
  stripped from the synced ZIP), displaying active Android devices, 7-day
  installs vs. uninstalls (with net delta), store listing conversion funnel, and
  top countries from the `google_play` object of
  `https://{{ website }}/stats.json` (defaults to `lvma.app`). Adapts
  automatically between portrait and landscape screens.
- **Plant Monitor (`plant-monitor`):** Stored under
  `hosts/hermi/trmnl-plugins/plant-monitor/` (with `sample-data.json` stripped
  from the synced ZIP), polling
  `http://host.containers.internal/api/plants/{{ plant | url_encode }}?window={{ window }}&tz={{ trmnl.user.time_zone_iana }}`.
  Displays soil moisture gauge with ideal target band, temperature, daytime
  average light (samples `>= 20 lx`, with current and peak context), 7-day or
  24-hour moisture chart, and daily temperature/daytime-average-light summary. Adapts automatically across Kindle Voyage portrait/landscape, TRMNL X,
  and TRMNL OG (1-bit). Select **Plant** (`monstera` by default) and **Trend
  Window** (`7d` or `24h`) in LaraPaper's recipe settings.

To enable automatic syncing, create a Sanctum API token at
`http://192.168.178.71:4567/settings/api-tokens` and add it to `/var/lib/larapaper/env`
on `hermi` with `sudoedit`, which keeps it out of shell history:

```bash
sudoedit /var/lib/larapaper/env   # add: LARAPAPER_API_TOKEN=<token>
sudo systemctl restart larapaper-sync-plugins
```

The token can import plugin templates that LaraPaper compiles to PHP, so keep
it in the root-only env file (LaraPaper itself also receives it via
`--env-file`). The sync script hands the `Authorization` header to `curl` on
stdin (`-H @-`) instead of its command line, which every local user could read
from `/proc/<pid>/cmdline`; `checks.<system>.hermi-larapaper` enforces this.

*(If `LARAPAPER_API_TOKEN` is unset, `larapaper-sync-plugins.service` logs a notice
and exits cleanly so deploys never fail during initial bootstrap.)*

To iterate on plugin layouts locally before deploying to `hermi`, render exact
device-sized screenshots (Ruby Liquid + headless Chromium + ImageMagick) into
`screenshots/trmnl/`:

```bash
trmnl-preview                    # renders lp-weather, mvg-munich, cf-stats, google-play-stats, and plant-monitor
trmnl-preview plant-monitor      # renders portrait + landscape from live hermi Plant API (sample-data.json fallback)
trmnl-preview cf-stats           # renders portrait + landscape from live lvma.app/stats.json (sample-data.json fallback)
trmnl-preview google-play-stats  # renders portrait + landscape from live lvma.app/stats.json (sample-data.json fallback)
trmnl-preview lp-weather         # single plugin (~3s)
trmnl-preview lp-weather --device kindle-voyage-portrait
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

### 4. Kindle Voyage + KOReader (1072×1448 Portrait, 4-bit Grayscale)

1. In LaraPaper (`/device-models`), create a custom portrait model
   (`kindle_voyage_portrait`, **Width:** `1072`, **Height:** `1448`,
   **Rotation:** `0`, `image/png`, `8`-bit / `256` colors, scale factor `1.4`).
2. Add the Kindle device under `/devices` using its Wi-Fi MAC address
   (**Menu → Network → Info** in KOReader), assign the portrait model, and pick a
   local device API token.
3. Copy `trmnl.koplugin` from [`usetrmnl/trmnl-koreader`](https://github.com/usetrmnl/trmnl-koreader)
   to `/koreader/plugins/` over USB, put the token into `trmnl.koplugin/apikey.txt`,
   and restart KOReader.
4. Open **Tools → TRMNL Display → Configure TRMNL** and set:
   - **Base URL:** `http://192.168.178.71:4567` (no trailing slash or `/api`)
   - **API Key:** the device token from LaraPaper
   - **MAC address header name:** `ID`
5. Open **Cloudflare Website Stats**, choose the **Website** (`lvma.app`,
   `paperzine.app`, or `bruno-on-tour.de`), duplicate it via **▾ → Duplicate
   Plugin** for each additional site, and assign the screens to the Kindle's
   playlist (recommended refresh interval: **60 min**, with Sleep Mode
   overnight). *(Duplicated plugins drop `trmnlp_id`, so future Nix syncs only
   update the original `cf-stats` plugin.)*
6. To prevent sleeping and extend battery life (~1–3 weeks):
   - Enable **Tools → More tools → Keep alive** (if Amazon's screensaver still
     triggers, enter `~ds` in the Kindle home search bar before opening KOReader).
   - Disable **Settings → Device → Auto suspend timeout**.
   - Set **Frontlight** to `0`.
   - In **Settings → Network**, uncheck **Wi-Fi connection**, set
     **Action when Wi-Fi is off** → `turn on`, and
     **Action when done with Wi-Fi** → `turn off`.
   - Start with **Tools → TRMNL Display → Start dashboard**.

## Routine Operations

```bash
systemctl status podman-larapaper lp-weather-dwd larapaper-sync-plugins larapaper-backup.timer
journalctl -u podman-larapaper -u lp-weather-dwd -u larapaper-sync-plugins -n 100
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
