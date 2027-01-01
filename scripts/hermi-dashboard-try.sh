#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(cd "${script_dir}/.." && pwd)"

usage() {
  cat <<'EOF'
Usage: hermi-dashboard-try [user@host] [--port PORT]

Cross-compiles hermi-dashboard natively for linux/arm64, uploads it to
/tmp/hermi-dashboard-try on hermi, runs it on an alternate port (default: 8088)
without touching systemd or port 80, and removes the temporary binary on exit.
EOF
}

target="frank@hermi"
port="8088"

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
    -*)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
    *)
      target="$1"
      shift
      ;;
  esac
done

go_bin="${GO_BIN:-go}"
remote_bin="/tmp/hermi-dashboard-try"
host_only="${target#*@}"

tmp_dir="$(mktemp -d)"
tmp_bin="${tmp_dir}/hermi-dashboard"
cleanup() {
  rm -rf "$tmp_dir"
  # shellcheck disable=SC2029
  ssh -o BatchMode=yes -o ConnectTimeout=3 "$target" "rm -f ${remote_bin}" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "Cross-compiling hermi-dashboard for linux/arm64..."
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 "$go_bin" build \
  -C "${repo_root}/tools" \
  -o "$tmp_bin" \
  ./cmd/hermi-dashboard

echo "Uploading to ${target}:${remote_bin}..."
scp -q "$tmp_bin" "${target}:${remote_bin}"

echo "Starting temporary dashboard at http://${host_only}:${port} (Ctrl-C to stop and clean up)"
# shellcheck disable=SC2029
ssh -t "$target" "chmod +x ${remote_bin} && exec ${remote_bin} -listen :${port} -trmnl-dir /run/hermi-trmnl-screens"
