#!/usr/bin/env bash
set -euo pipefail

hosts_file="${1:-/etc/hosts}"
begin_marker="# BEGIN nixos-config hermi"
end_marker="# END nixos-config hermi"

tmp_file="$(mktemp)"
trap 'rm -f "$tmp_file"' EXIT

if [ -f "$hosts_file" ]; then
  awk -v begin="$begin_marker" -v end="$end_marker" '
    $0 == begin { skip = 1; next }
    $0 == end { skip = 0; next }
    !skip { lines[++n] = $0 }
    END {
      while (n > 0 && lines[n] == "") { n-- }
      for (i = 1; i <= n; i++) {
        print lines[i]
      }
    }
  ' "$hosts_file" >"$tmp_file"
fi

if [ -s "$tmp_file" ]; then
  printf '\n' >>"$tmp_file"
fi

printf '%s\n192.168.178.71 hermi hermi.fritz.box\n%s\n' \
  "$begin_marker" "$end_marker" >>"$tmp_file"

if [ -f "$hosts_file" ] && cmp -s "$tmp_file" "$hosts_file"; then
  exit 0
fi

install -o root -g wheel -m 0644 "$tmp_file" "$hosts_file"

if [ -x /usr/bin/dscacheutil ]; then
  /usr/bin/dscacheutil -flushcache || true
fi
