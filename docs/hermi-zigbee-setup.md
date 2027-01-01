# Hermi Zigbee & Plant Sensor Setup

`hermi` runs **Mosquitto** (loopback-only MQTT broker) and **Zigbee2MQTT** as
native NixOS services to connect a **SONOFF ZBDongle-PMG24** (Silicon Labs
EFR32MG24, CP2102N USB-UART bridge `10c4:ea60`, ASIN `B0FMJD288B`) and read
Zigbee plant sensors. Live readings and interactive `24h` / `7d` / `30d` trend
charts appear in the **Sensors** section on the `hermi` LAN dashboard
(`http://hermi.fritz.box`).

## Architecture

- **Module:** `hosts/hermi/zigbee.nix`
- **Bootstrap:** `zigbee-bootstrap.service` (`hosts/hermi/scripts/zigbee-bootstrap.sh`)
  idempotently generates random local credentials on first boot so no secrets
  live in Git or the Nix store:
  - `/var/lib/zigbee-secrets/mosquitto-z2m-password` (`0640 root:mosquitto`)
  - `/var/lib/zigbee-secrets/mosquitto-dashboard-password` (`0640 root:mosquitto`)
  - `/var/lib/zigbee2mqtt/secret.yaml` (`0600 zigbee2mqtt:zigbee2mqtt`, holds
    `mqtt_password` and a random 16-byte Zigbee `network_key`; never overwritten
    once created)
- **Broker:** `mosquitto.service` bound exclusively to `127.0.0.1:1883`
  (not opened in the firewall) with persistence enabled
  (`/var/lib/mosquitto/`), `allow_anonymous = false`, and two scoped users:
  - `zigbee2mqtt`: `readwrite zigbee2mqtt/#`
  - `dashboard`: `read zigbee2mqtt/#` (read-only)
- **Coordinator:** `zigbee2mqtt.service` configured for `/dev/zigbee` with the
  `ember` adapter (`115200` baud, `rtscts = false`), channel `25`,
  `permit_join = false`, `device_options.retain = true`, and
  `last_seen = ISO_8601`. Its web UI is exposed on LAN port `8080`.
- **Dashboard:** `hermi-dashboard.service` receives the read-only MQTT password
  via systemd `LoadCredential`, subscribes to `zigbee2mqtt/#` with a stdlib-only
  MQTT 3.1.1 client, persists up to 30 days of throttled history in
  `/var/lib/hermi-dashboard/history.jsonl`, and loads declarative plant names,
  optional embedded artwork (`image`), and ideal sensor ranges from
  `plants` inside `dashboardConfig` (`-config` in `hosts/hermi/dashboard.nix`).

## Plant Mapping & Ideal Ranges

Map Zigbee IEEE addresses (or friendly names) to plant metadata and target
ranges in `hosts/hermi/dashboard.nix`:

```nix
plants = {
  "0xa4c13813c7c1e284" = {
    name = "Monstera";
    species = "Monstera deliciosa";
    location = "Living Room";
    image = "monstera";
    moisture = {
      min = 30;
      max = 60;
    };
    temperature = {
      min = 18;
      max = 27;
    };
    illuminance = {
      min = 500;
      max = 5000;
    };
  };
};
```

The dashboard shows the plant card with optional embedded image (`assets/<image>.jpg`),
location, species, ideal range labels, a shaded target band on the soil moisture bar,
and `24h` / `7d` / `30d` trend charts (Moisture, Temperature, and Light — using
a continuous curve on `24h` and daily daytime averages `>= 20 lx` on `7d`/`30d`)
with Y-axis scales and ideal range shading.
Moisture and temperature values are colored relative to those ranges; below-range
illuminance stays neutral so nighttime darkness does not appear as a fault.

## Hardware Setup (Important on Raspberry Pi 4)

1. Plug the **SONOFF ZBDongle-PMG24** into a **USB 2.0 (black) port**, *not* a
   USB 3.0 (blue) port.
2. Use the **included USB extension cable** to move the dongle away from the
   Raspberry Pi 4 chassis. USB 3.0 ports and the Pi 4 board emit 2.4 GHz RF
   noise that significantly degrades Zigbee range and pairing reliability.
3. The udev rule creates `/dev/zigbee` and automatically starts
   `zigbee2mqtt.service` on hotplug. When the dongle is not plugged in yet,
   `ConditionPathExists=/dev/zigbee` lets the unit skip cleanly without error.

## Pairing the Plant Sensor

1. Open Zigbee2MQTT at `http://hermi.fritz.box:8080`.
2. Click **Permit join (All)** (pairing turns back off automatically after a
   few minutes).
3. Put the plant sensor into pairing mode (typically hold the reset/pair button
   for ~5 seconds until the LED blinks).
4. Once the sensor finishes interviewing, optionally rename it in Zigbee2MQTT
   (e.g. `Monstera`). Because `hermi-dashboard` keys 30-day history by
   `ieee_address`, renaming a device preserves its trend history.
5. Open `http://hermi.fritz.box` and verify the sensor card appears under
   **Sensors** with its moisture/humidity bar, secondary metrics (temperature,
   illuminance, conductivity, battery, LQI), and trend charts.

## Plant API (TRMNL / LAN)

`hermi-dashboard` exposes read-only, Liquid-friendly JSON endpoints for TRMNL
plugins and other LAN tools (no extra daemon or port required):

- **All plants:** `GET http://hermi.fritz.box/api/plants`
  (from LaraPaper inside Podman: `http://host.containers.internal/api/plants`)
- **Single plant (by slug, IEEE address, or friendly name):**
  `GET http://hermi.fritz.box/api/plants/monstera?window=7d&tz=Europe/Berlin`
  (LaraPaper polling URL example:
  `http://host.containers.internal/api/plants/monstera?window=7d&tz={{ trmnl.user.time_zone_iana }}`)

Query parameters:

- `window` *(optional)*: `24h`, `7d`, or `30d` (defaults to each plant's
  `default_window`; returns HTTP `400` for other values).
- `tz` *(optional)*: IANA timezone name (e.g. `Europe/Berlin`) used for
  `updated_at`, `last_seen_local`, and hourly/daily bucket boundaries.

Single-plant responses flatten fields at the top level (`name`, `species`,
`location`, `image_url`, `status`, `last_seen_local`, `battery`,
`moisture.{value,state,tone,in_range,ideal}`, `temperature`,
`illuminance.{value,hint,daytime_avg_today,daytime_avg_tone,peak_today,peak_tone,in_range,ideal}`,
`trends`, 24 `hourly` buckets, and 7 or 30 `daily` buckets including
`illuminance_daytime_avg` (mean of readings `>= 20 lx`) and `illuminance_max`
ending with `Today`), making them easy to consume directly in TRMNL Liquid
templates. The dashboard links directly to `/api/plants` from the **Sensors**
header (`API`) and to `/api/plants/<slug>` from each plant card footer (`JSON`).
A declarative **Plant Monitor** (`plant-monitor`) TRMNL plugin consuming this
API lives under `hosts/hermi/trmnl-plugins/plant-monitor/` (see
[docs/hermi-trmnl-setup.md](./hermi-trmnl-setup.md)).

## Routine Operations

```bash
ls -l /dev/zigbee
systemctl status mosquitto zigbee2mqtt hermi-dashboard
journalctl -u zigbee2mqtt -n 100
journalctl -u hermi-dashboard -n 50
```

## Troubleshooting

- **`/dev/zigbee` does not appear after plugging in:**
  Check `lsusb` and `ls -l /dev/serial/by-id/`. If your dongle revision reports
  a different `idVendor:idProduct` than `10c4:ea60`, update the udev rule in
  `hosts/hermi/zigbee.nix` (and the assertion in `checks/hermi.nix`).
- **Sensor pairs as "Unsupported" (common with white-label Tuya sensors):**
  Check `journalctl -u zigbee2mqtt -n 100` for the exact Zigbee `modelID` and
  `manufacturerName` (e.g. `TS0601` / `_TZE200_...`). You can check Zigbee2MQTT's
  supported device database or load an external converter under
  `/var/lib/zigbee2mqtt/external_converters/`.
- **Sensor readings stay empty after pairing:**
  Battery-powered plant sensors sleep most of the time and only report on
  interval or significant change. Briefly press the sensor button once to wake
  it and trigger a report, then verify `zigbee2mqtt/<name>` appears in Z2M logs.
- **Keep `/var/lib/zigbee2mqtt/secret.yaml` safe:**
  Changing `network_key` invalidates all paired devices and requires re-pairing.
