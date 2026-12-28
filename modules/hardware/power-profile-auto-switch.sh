#!/usr/bin/env bash

set -euo pipefail

POWER_SUPPLY_DIR="${POWER_SUPPLY_DIR:-/sys/class/power_supply}"

acOnlinePath=""
for supply in "$POWER_SUPPLY_DIR"/*; do
  if [[ -r "$supply/type" ]] && read -r supply_type < "$supply/type" && [[ "$supply_type" == "Mains" ]]; then
    acOnlinePath="$supply/online"
    break
  fi
done
if [[ -z "$acOnlinePath" ]]; then
  echo "No AC adapter found in sysfs" >&2
  exit 1
fi

set_profile() {
  local profile="$1"
  local attempt
  for attempt in 1 2 3; do
    if busctl --system set-property net.hadess.PowerProfiles /net/hadess/PowerProfiles \
      net.hadess.PowerProfiles ActiveProfile s "$profile"; then
      return 0
    fi
    if (( attempt < 3 )); then
      sleep 1
    fi
  done
  return 1
}

read -r last_online < "$acOnlinePath"

sync_ac_state() {
  local current_online
  read -r current_online < "$acOnlinePath" || return 0
  if [[ "$current_online" == "$last_online" ]]; then
    return 0
  fi

  if [[ "$current_online" == "1" ]]; then
    set_profile performance
  else
    set_profile balanced
  fi
  last_online="$current_online"
}

# Event-driven watch on kernel/udev power_supply events (bypasses UPower, zero polling at idle).
while IFS= read -r line; do
  case "$line" in
    UDEV*power_supply*)
      sync_ac_state
      ;;
  esac
done < <(udevadm monitor --udev --subsystem-match=power_supply)
