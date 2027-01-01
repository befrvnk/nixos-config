#!/usr/bin/env bash
# Print hermi's running generation, kernel, uptime, hardware stats, and service status.
set -euo pipefail

target="${1:-hermi}"

ssh "$target" 'bash -s' <<'EOF'
set -euo pipefail

strip_hash() {
  sed -E 's/^[0-9a-z]{32}-//'
}

gen=$(basename "$(readlink /nix/var/nix/profiles/system)" | sed -E 's/^system-([0-9]+)-link$/\1/')
cur=$(basename "$(readlink /run/current-system)" | strip_hash)
boot=$(basename "$(readlink /run/booted-system)" | strip_hash)

k_boot=$(basename "$(dirname "$(readlink /run/booted-system/kernel)")" | strip_hash)
k_cur=$(basename "$(dirname "$(readlink /run/current-system/kernel)")" | strip_hash)

up=$(awk '{
  s = int($1)
  d = int(s / 86400); s %= 86400
  h = int(s / 3600);  s %= 3600
  m = int(s / 60)
  if (d > 0) printf "%dd %dh %dm", d, h, m
  else if (h > 0) printf "%dh %dm", h, m
  else printf "%dm", m
}' /proc/uptime)
load=$(cut -d' ' -f1-3 /proc/loadavg)

temp="n/a"
if [ -r /sys/class/thermal/thermal_zone0/temp ]; then
  temp=$(awk '{printf "%.1f°C", $1/1000}' /sys/class/thermal/thermal_zone0/temp)
fi

mem=$(free -h | awk '/^Mem:/ {printf "%s / %s (avail %s)", $3, $2, $7}')
disk=$(df -h / | awk 'NR==2 {printf "%s / %s (%s)", $3, $2, $5}')
openchamber=$(systemctl is-active openchamber.service 2>/dev/null || true)
t3code=$(systemctl is-active t3code.service 2>/dev/null || true)
next_upgrade=$(systemctl show nixos-upgrade.timer -p NextElapseUSecRealtime --value 2>/dev/null || true)

printf '%-13s %s\n' "Host:" "$(hostname)"
printf '%-13s #%s (%s)\n' "Generation:" "$gen" "$cur"
if [ "$cur" != "$boot" ]; then
  printf '%-13s %s\n' "Booted:" "$boot"
fi
if [ "$k_boot" != "$k_cur" ]; then
  printf '%-13s %s (reboot pending -> %s)\n' "Kernel:" "$(uname -r)" "$k_cur"
else
  printf '%-13s %s\n' "Kernel:" "$(uname -r)"
fi
printf '%-13s %s (load: %s)\n' "Uptime:" "$up" "$load"
printf '%-13s %s\n' "CPU Temp:" "$temp"
printf '%-13s %s\n' "Memory:" "$mem"
printf '%-13s %s\n' "Disk (/):" "$disk"
printf '%-13s %s\n' "OpenChamber:" "${openchamber:-unknown}"
printf '%-13s %s\n' "T3 Code:" "${t3code:-unknown}"
printf '%-13s %s\n' "Next Upgrade:" "${next_upgrade:-disabled}"
EOF
