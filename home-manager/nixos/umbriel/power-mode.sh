# shellcheck shell=bash
# Sync internal panel VRR with the active PPD power profile.
# On power-saver: disable VRR so PSR/Panel Replay stay eligible even for
# fullscreen apps, without changing the display mode (avoiding black-screen
# modeset flashes on balanced <-> power-saver switches).
#
# Umbriel's runtime config reload for output.*.vrr invalidates and force-closes
# the overview (which hosts Noctalia's bar/tray). Watch `umbriel subscribe
# overview` and defer VRR updates until overview closes so toggling power
# profiles from Noctalia keeps the overview and tray open.

set -euo pipefail

OUTPUT="eDP-1"
POWERSAVE_VRR='"disabled"'

get_profile() {
  busctl --system get-property \
    net.hadess.PowerProfiles \
    /net/hadess/PowerProfiles \
    net.hadess.PowerProfiles \
    ActiveProfile 2>/dev/null \
    | sed -n 's/^s "\(.*\)"$/\1/p'
}

# Start conservatively assuming overview may be open until the initial snapshot
# from `umbriel subscribe overview` arrives.
overview_open=1
desired_state=""
applied_state=""
legacy_cleared=0

apply_pending() {
  if (( overview_open )); then
    return 0
  fi

  if (( ! legacy_cleared )); then
    # Clear any legacy runtime mode override left by an older generation.
    umbriel config unset "output.${OUTPUT}.mode" 2>/dev/null || true
    legacy_cleared=1
  fi

  if [[ -z "$desired_state" || "$desired_state" == "$applied_state" ]]; then
    return 0
  fi

  if [[ "$desired_state" == "power-saver" ]]; then
    umbriel config set "output.${OUTPUT}.vrr" "$POWERSAVE_VRR" || return 1
  else
    umbriel config unset "output.${OUTPUT}.vrr" 2>/dev/null || true
  fi

  applied_state="$desired_state"
}

sync_profile() {
  local profile
  profile="$(get_profile || true)"
  if [[ -z "$profile" ]]; then
    return 1
  fi

  if [[ "$profile" == "power-saver" ]]; then
    desired_state="power-saver"
  else
    desired_state="default"
  fi

  apply_pending || true
}

tmpdir="$(mktemp -d)"
fifo="${tmpdir}/events"
mkfifo "$fifo"
exec 3<>"$fifo"

child_pids=()
cleanup() {
  local pid
  for pid in "${child_pids[@]}"; do
    kill "$pid" 2>/dev/null || true
  done
  for pid in "${child_pids[@]}"; do
    wait "$pid" 2>/dev/null || true
  done
  exec 3<&- 3>&- 2>/dev/null || true
  rm -rf "$tmpdir"
}
trap cleanup EXIT INT TERM

run_stream() {
  local tag="$1"
  shift
  "$@" >&3 &
  stream_cmd_pid=$!
  trap 'kill "$stream_cmd_pid" 2>/dev/null || true; wait "$stream_cmd_pid" 2>/dev/null || true; exit 0' TERM INT
  wait "$stream_cmd_pid" 2>/dev/null || true
  printf '__CLOSED__:%s\n' "$tag" >&3
}

run_stream overview umbriel subscribe overview &
child_pids+=($!)

run_stream ppd gdbus monitor --system --dest net.hadess.PowerProfiles --object-path /net/hadess/PowerProfiles &
child_pids+=($!)

# Read initial PPD state once tuned-ppd is ready; application waits for the
# initial overview snapshot (and defers if overview is currently open).
for _ in 1 2 3 4 5; do
  if sync_profile; then
    break
  fi
  sleep 1
done

# Event-driven loop over merged Umbriel overview + PPD D-Bus events (zero polling)
while IFS= read -r line <&3; do
  case "$line" in
    *'"event":"overview"'*|*'"event": "overview"'*)
      case "$line" in
        *'"open":true'*|*'"open": true'*)
          overview_open=1
          ;;
        *'"open":false'*|*'"open": false'*)
          overview_open=0
          apply_pending || true
          ;;
      esac
      ;;
    *ActiveProfile*|*"is owned by"*)
      sync_profile || true
      ;;
    __CLOSED__:*)
      break
      ;;
  esac
done
