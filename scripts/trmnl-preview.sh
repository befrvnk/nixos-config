#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(cd "${script_dir}/.." && pwd)"

usage() {
  cat <<'EOF'
Usage: trmnl-preview [lp-weather|mvg-munich|cf-stats|google-play-stats|plant-monitor|all|<plugin>] [--device x|og|kindle-voyage|kindle-voyage-portrait] [--data file.json] [--out file.png]

Renders TRMNL plugin Liquid templates locally via Ruby Liquid + headless Chromium + ImageMagick
and writes PNG previews into screenshots/trmnl/ (or --out).
EOF
}

plugin="all"
device=""
data_override=""
out_override=""

while [ $# -gt 0 ]; do
  case "$1" in
    -h|--help)
      usage
      exit 0
      ;;
    --device)
      device="${2:?missing value for --device}"
      shift 2
      ;;
    --data)
      data_override="${2:?missing value for --data}"
      shift 2
      ;;
    --out)
      out_override="${2:?missing value for --out}"
      shift 2
      ;;
    -*)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
    *)
      plugin="$1"
      shift
      ;;
  esac
done

chromium_bin="${CHROMIUM_BIN:-$(command -v chromium || command -v google-chrome || true)}"
if [ -z "$chromium_bin" ]; then
  echo "chromium not found in PATH (set CHROMIUM_BIN)." >&2
  exit 1
fi

magick_bin="${MAGICK_BIN:-$(command -v magick || true)}"
ruby_bin="${RUBY_LIQUID_BIN:-}"

tmp_dir="$(mktemp -d)"
weather_pid=""
cleanup() {
  if [ -n "$weather_pid" ]; then
    kill "$weather_pid" 2>/dev/null || true
    wait "$weather_pid" 2>/dev/null || true
  fi
  rm -rf "$tmp_dir"
}
trap cleanup EXIT

nix_system() {
  case "$(uname -s):$(uname -m)" in
    Linux:x86_64) echo "x86_64-linux" ;;
    Linux:aarch64) echo "aarch64-linux" ;;
    Darwin:arm64) echo "aarch64-darwin" ;;
    *)
      echo "Unsupported platform: $(uname -s):$(uname -m)" >&2
      exit 1
      ;;
  esac
}

run_ruby_liquid() {
  if [ -z "$ruby_bin" ]; then
    local sys built
    sys="$(nix_system)"
    built="$(nix build --no-link --print-out-paths --accept-flake-config --impure \
      --expr "(builtins.getFlake \"path:${repo_root}\").inputs.nixpkgs.legacyPackages.${sys}.ruby.withPackages (ps: [ ps.bigdecimal ps.liquid ])")"
    ruby_bin="${built}/bin/ruby"
  fi
  "$ruby_bin" "${script_dir}/trmnl-render-liquid.rb" "$@"
}

fetch_lp_weather_data() {
  local out_json="$1"
  local port="14568"
  local adapter_bin="${LP_WEATHER_DWD_BIN:-}"
  if [ -z "$adapter_bin" ]; then
    local sys built
    sys="$(nix_system)"
    built="$(nix build --no-link --print-out-paths --accept-flake-config "${repo_root}#checks.${sys}.runtime-tools")"
    adapter_bin="${built}/bin/lp-weather-dwd"
  fi

  "$adapter_bin" -listen "127.0.0.1:${port}" >/dev/null 2>&1 &
  weather_pid=$!

  local ready=0
  for _ in $(seq 1 30); do
    if curl -fsS "http://127.0.0.1:${port}/healthz" >/dev/null 2>&1; then
      ready=1
      break
    fi
    sleep 0.1
  done
  if [ "$ready" -ne 1 ]; then
    echo "lp-weather-dwd did not start on port ${port}" >&2
    exit 1
  fi

  curl -fsS "http://127.0.0.1:${port}/api/v2/forecast?place=48.146%2C+11.651&units=metric&hours=49&days=6&time_format=24h&show_place=yes&country=Auto&abbreviate_days=no&tz=Europe%2FBerlin" \
    -o "$out_json"

  kill "$weather_pid" 2>/dev/null || true
  wait "$weather_pid" 2>/dev/null || true
  weather_pid=""
}

fetch_mvg_data() {
  local out_json="$1"
  curl -fsS "https://www.mvg.de/api/bgw-pt/v3/departures?globalId=de:09162:700&limit=8&transportTypes=SBAHN" \
    -o "$out_json"
}

fetch_site_stats_data() {
  local out_json="$1"
  local name="$2"
  local sample_file="${repo_root}/hosts/hermi/trmnl-plugins/${name}/sample-data.json"
  if ! curl -fsS "https://lvma.app/stats.json" -o "$out_json"; then
    echo "Warning: failed to fetch https://lvma.app/stats.json; falling back to sample-data.json" >&2
    cp "$sample_file" "$out_json"
  fi
}

fetch_plant_monitor_data() {
  local out_json="$1"
  local sample_file="${repo_root}/hosts/hermi/trmnl-plugins/plant-monitor/sample-data.json"
  if ! curl -fsS "http://hermi.fritz.box/api/plants/monstera?window=7d&tz=Europe/Berlin" -o "$out_json"; then
    echo "Warning: failed to fetch http://hermi.fritz.box/api/plants/monstera; falling back to sample-data.json" >&2
    cp "$sample_file" "$out_json"
  fi
}

render_one() {
  local name="$1"
  local target_device="$2"
  local data_file="$3"
  local out_file="$4"

  local plugin_dir="${repo_root}/hosts/hermi/trmnl-plugins/${name}"
  if [ ! -d "$plugin_dir" ]; then
    echo "Plugin directory not found: ${plugin_dir}" >&2
    exit 1
  fi

  local width height variant color_depth
  case "$target_device" in
    x|trmnl-x)
      width=1872
      height=1404
      variant="v2"
      color_depth="4bit"
      ;;
    og|trmnl-og)
      width=800
      height=480
      variant="og_png"
      color_depth="1bit"
      ;;
    kindle-voyage|kindle)
      width=1448
      height=1072
      variant="amazon_kindle_paperwhite_7th_gen"
      color_depth="4bit"
      ;;
    kindle-voyage-portrait|kindle-portrait)
      width=1072
      height=1448
      variant="amazon_kindle_voyage"
      color_depth="4bit"
      ;;
    *)
      echo "Unsupported device '${target_device}' (use x, og, kindle-voyage, or kindle-voyage-portrait)" >&2
      exit 1
      ;;
  esac

  local html_file="${tmp_dir}/${name}.html"
  local raw_png="${tmp_dir}/${name}-raw.png"

  run_ruby_liquid "$plugin_dir" "$data_file" "$variant" "$color_depth" "$html_file"

  "$chromium_bin" \
    --headless=new \
    --no-sandbox \
    --disable-gpu \
    --hide-scrollbars \
    --force-device-scale-factor=1 \
    --window-size="${width},${height}" \
    --virtual-time-budget=6000 \
    --screenshot="$raw_png" \
    "file://${html_file}" >/dev/null 2>&1

  mkdir -p "$(dirname "$out_file")"
  if [ -n "$magick_bin" ]; then
    if [ "$color_depth" = "1bit" ]; then
      "$magick_bin" "$raw_png" -colorspace Gray -dither FloydSteinberg -monochrome "$out_file"
    else
      "$magick_bin" "$raw_png" -colorspace Gray -colors 16 "$out_file"
    fi
  else
    cp "$raw_png" "$out_file"
  fi

  echo "Rendered ${name} (${width}x${height}, ${color_depth}) -> ${out_file}"
}

render_plugin_by_name() {
  local name="$1"
  local target_device="$device"
  if [ -z "$target_device" ]; then
    case "$name" in
      lp-weather) target_device="x" ;;
      mvg-munich) target_device="og" ;;
      cf-stats|google-play-stats|plant-monitor) target_device="kindle-voyage-portrait" ;;
      *) target_device="x" ;;
    esac
  fi

  local data_file="$data_override"
  if [ -z "$data_file" ]; then
    data_file="${tmp_dir}/${name}-data.json"
    case "$name" in
      lp-weather) fetch_lp_weather_data "$data_file" ;;
      mvg-munich) fetch_mvg_data "$data_file" ;;
      cf-stats|google-play-stats) fetch_site_stats_data "$data_file" "$name" ;;
      plant-monitor) fetch_plant_monitor_data "$data_file" ;;
      *)
        local sample_file="${repo_root}/hosts/hermi/trmnl-plugins/${name}/sample-data.json"
        if [ -f "$sample_file" ]; then
          cp "$sample_file" "$data_file"
        else
          echo "No automatic data fetcher or sample-data.json for '${name}'; pass --data <file.json>" >&2
          exit 1
        fi
        ;;
    esac
  fi

  local out_file="${out_override:-${repo_root}/screenshots/trmnl/${name}.png}"
  render_one "$name" "$target_device" "$data_file" "$out_file"

  if { [ "$name" = "cf-stats" ] || [ "$name" = "google-play-stats" ] || [ "$name" = "plant-monitor" ]; } && [ -z "$device" ] && [ -z "$out_override" ]; then
    render_one "$name" "kindle-voyage" "$data_file" "${repo_root}/screenshots/trmnl/${name}-landscape.png"
  fi
}

if [ "$plugin" = "all" ]; then
  render_plugin_by_name "lp-weather"
  render_plugin_by_name "mvg-munich"
  render_plugin_by_name "cf-stats"
  render_plugin_by_name "google-play-stats"
  render_plugin_by_name "plant-monitor"
else
  render_plugin_by_name "$plugin"
fi
