# shellcheck shell=bash
# Sync internal panel refresh rate and VRR with the active PPD power profile.
# On power-saver: drop eDP-1 to 60 Hz and disable VRR so PSR/Panel Replay stay
# eligible even for fullscreen apps. Otherwise restore declarative defaults.

set -euo pipefail

OUTPUT="eDP-1"
POWERSAVE_MODE='"2880x1920@60.001"'
POWERSAVE_VRR='"disabled"'

get_profile() {
  busctl --system get-property \
    net.hadess.PowerProfiles \
    /net/hadess/PowerProfiles \
    net.hadess.PowerProfiles \
    ActiveProfile 2>/dev/null \
    | sed -n 's/^s "\(.*\)"$/\1/p'
}

last_state=""

apply_for_profile() {
  local profile="$1"
  local target="default"
  if [[ "$profile" == "power-saver" ]]; then
    target="power-saver"
  fi

  if [[ "$target" == "$last_state" ]]; then
    return 0
  fi

  if [[ "$target" == "power-saver" ]]; then
    umbriel config set "output.${OUTPUT}.mode" "$POWERSAVE_MODE"
    umbriel config set "output.${OUTPUT}.vrr" "$POWERSAVE_VRR"
  else
    umbriel config unset "output.${OUTPUT}.mode" 2>/dev/null || true
    umbriel config unset "output.${OUTPUT}.vrr" 2>/dev/null || true
  fi

  last_state="$target"
}

sync_profile() {
  local profile
  profile="$(get_profile || true)"
  if [[ -z "$profile" ]]; then
    return 1
  fi
  apply_for_profile "$profile"
}

# Apply initial state once Umbriel IPC and tuned-ppd are ready
for _ in 1 2 3 4 5; do
  if sync_profile; then
    break
  fi
  sleep 1
done

# Event-driven watch on PPD PropertiesChanged / owner changes (zero polling)
while IFS= read -r line; do
  case "$line" in
    *ActiveProfile*|*"is owned by"*)
      sync_profile || true
      ;;
  esac
done < <(gdbus monitor --system --dest net.hadess.PowerProfiles --object-path /net/hadess/PowerProfiles)
