#!/usr/bin/env bash

set -euo pipefail

# Flag file to indicate lid is closed - fprintd.service has a ConditionPathExists
# that prevents it from starting when this file exists
LID_CLOSED_FLAG="${LID_CLOSED_FLAG:-/run/fprintd-lid-closed}"
LID_PROC_DIR="${LID_PROC_DIR:-/proc/acpi/button/lid}"

# Read authoritative lid state from ACPI procfs, falling back to UPower D-Bus.
check_lid_state() {
  local lid _ state
  for lid in "$LID_PROC_DIR"/*/state; do
    if [[ -r "$lid" ]]; then
      if read -r _ state _ < "$lid" && [[ "$state" == "open" || "$state" == "closed" ]]; then
        printf '%s\n' "$state"
        return 0
      fi
    fi
  done

  local prop
  if prop="$(busctl --system get-property \
    org.freedesktop.UPower \
    /org/freedesktop/UPower \
    org.freedesktop.UPower \
    LidIsClosed 2>/dev/null)"; then
    if [[ "$prop" == "b true" ]]; then
      printf 'closed\n'
      return 0
    elif [[ "$prop" == "b false" ]]; then
      printf 'open\n'
      return 0
    fi
  fi

  printf 'open\n'
}

previous_state=""

sync_lid_state() {
  local current_state
  current_state="$(check_lid_state)"

  if [[ "$current_state" == "$previous_state" ]]; then
    return 0
  fi

  echo "Lid state changed: $current_state"

  if [[ "$current_state" == "closed" ]]; then
    echo "Lid closed - creating flag file and stopping fprintd"
    touch "$LID_CLOSED_FLAG"
    systemctl stop fprintd.service 2>/dev/null || true
  elif [[ "$current_state" == "open" ]]; then
    echo "Lid opened - removing flag file"
    rm -f "$LID_CLOSED_FLAG"
    # fprintd will start on-demand via D-Bus when needed
  fi

  previous_state="$current_state"
}

# Sync initial state on startup before blocking on D-Bus events.
sync_lid_state

# Event-driven watch on UPower LidIsClosed property changes (zero polling at idle).
while IFS= read -r line; do
  case "$line" in
    *LidIsClosed*|*"is owned by"*)
      sync_lid_state
      ;;
  esac
done < <(gdbus monitor --system --dest org.freedesktop.UPower --object-path /org/freedesktop/UPower)
