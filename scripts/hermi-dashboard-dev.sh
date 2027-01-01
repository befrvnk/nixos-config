#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(cd "${script_dir}/.." && pwd)"
default_fixture="${repo_root}/tools/hermidashboard/testdata/dev-snapshot.json"
default_proxy="http://hermi.fritz.box"

usage() {
  cat <<'EOF'
Usage: hermi-dashboard-dev [--port PORT] [--proxy URL | --fixture [PATH]] [--record-fixture [PATH]]

Runs hermi-dashboard locally with live hot-reloading templates, CSS, and JS from
tools/hermidashboard/web/ (-dev-assets).

By default it probes http://hermi.fritz.box/healthz and uses live proxy mode
when reachable, otherwise falling back to tools/hermidashboard/testdata/dev-snapshot.json.
EOF
}

port="8090"
proxy_url=""
fixture_path=""
record_path=""
mode=""

while [ $# -gt 0 ]; do
  case "$1" in
    -h|--help)
      usage
      exit 0
      ;;
    --port)
      port="${2:?missing value for --port}"
      shift 2
      ;;
    --proxy)
      mode="proxy"
      proxy_url="${2:?missing value for --proxy}"
      shift 2
      ;;
    --fixture)
      mode="fixture"
      if [ $# -ge 2 ] && [[ "$2" != -* ]]; then
        fixture_path="$2"
        shift 2
      else
        fixture_path="$default_fixture"
        shift
      fi
      ;;
    --record-fixture)
      if [ $# -ge 2 ] && [[ "$2" != -* ]]; then
        record_path="$2"
        shift 2
      else
        record_path="$default_fixture"
        shift
      fi
      ;;
    *)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

if [ -n "$record_path" ]; then
  src="${proxy_url:-$default_proxy}"
  mkdir -p "$(dirname "$record_path")"
  tmp_file="$(mktemp)"
  trap 'rm -f "$tmp_file"' EXIT
  echo "Recording snapshot from ${src}/api/stats -> ${record_path}"
  curl -fsS --max-time 5 "${src%/}/api/stats" -o "$tmp_file"
  if command -v jq >/dev/null 2>&1; then
    jq '.' "$tmp_file" > "$record_path"
  else
    cp "$tmp_file" "$record_path"
  fi
  echo "Saved fixture to ${record_path}"
  exit 0
fi

go_bin="${GO_BIN:-go}"
source_args=()
case "$mode" in
  proxy)
    source_args=(-proxy-hermi "$proxy_url")
    echo "Mode: live proxy (${proxy_url})"
    ;;
  fixture)
    source_args=(-fixture "$fixture_path")
    echo "Mode: fixture (${fixture_path})"
    ;;
  *)
    if curl -fsS --max-time 1 "${default_proxy}/healthz" >/dev/null 2>&1; then
      source_args=(-proxy-hermi "$default_proxy")
      echo "Mode: live proxy (${default_proxy})"
    else
      source_args=(-fixture "$default_fixture")
      echo "hermi not reachable at ${default_proxy}; falling back to fixture (${default_fixture})"
    fi
    ;;
esac

echo "Serving dev dashboard at http://127.0.0.1:${port} (editing tools/hermidashboard/web/* reloads on refresh)"
exec env CGO_ENABLED=0 "$go_bin" run -C "${repo_root}/tools" ./cmd/hermi-dashboard \
  -listen "127.0.0.1:${port}" \
  -dev-assets "${repo_root}/tools/hermidashboard/web" \
  "${source_args[@]}"
