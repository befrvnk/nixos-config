#!/usr/bin/env bash
set -euo pipefail

if [ -z "${LARAPAPER_API_TOKEN:-}" ]; then
  echo "LARAPAPER_API_TOKEN is not set in /var/lib/larapaper/env; skipping plugin sync." >&2
  exit 0
fi

base_url="${LARAPAPER_BASE_URL:-http://127.0.0.1:4567}"

ready=0
for _ in $(seq 1 30); do
  code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 3 "${base_url}/" || true)
  if [ "$code" = "200" ] || [ "$code" = "302" ]; then
    ready=1
    break
  fi
  sleep 2
done

if [ "$ready" -ne 1 ]; then
  echo "LaraPaper did not become ready at ${base_url} within 60s." >&2
  exit 1
fi

for spec in "$@"; do
  trmnlp_id="${spec%%=*}"
  zip_path="${spec#*=}"
  echo "Syncing LaraPaper plugin ${trmnlp_id} from ${zip_path}..."
  # Feed the token header on stdin from a here-string (a bash builtin) so it
  # never appears in any process's argv, i.e. /proc/<pid>/cmdline.
  curl -fsS -o /dev/null -X POST \
    -H @- \
    -H "Accept: application/json" \
    -F "file=@${zip_path};type=application/zip" \
    "${base_url}/api/plugin_settings/${trmnlp_id}/archive" \
    <<<"Authorization: Bearer ${LARAPAPER_API_TOKEN}"
done

echo "Synced $# LaraPaper plugin(s)."
