#!/usr/bin/env bash
# Prevent idle/suspend while audio is actually playing.
# Watches PipeWire node/link events via pw-mon (zero polling at idle) and checks
# `[active]` / `[paused]` stream state via `wpctl status`.

set -euo pipefail

inhibitor_pid=""
mon_pid=""

release_inhibitor() {
  if [[ -n "$inhibitor_pid" ]]; then
    kill "$inhibitor_pid" 2>/dev/null || true
    wait "$inhibitor_pid" 2>/dev/null || true
    inhibitor_pid=""
  fi
}

cleanup() {
  release_inhibitor
  if [[ -n "$mon_pid" ]]; then
    kill "$mon_pid" 2>/dev/null || true
    wait "$mon_pid" 2>/dev/null || true
    mon_pid=""
  fi
}

trap cleanup EXIT INT TERM

# Check if audio is actually playing via wpctl.
is_audio_playing() {
  local status
  status="$(wpctl status 2>/dev/null)" || return 1
  # If [paused] exists, media is paused.
  if [[ "$status" == *"[paused]"* ]]; then
    return 1
  fi
  # Any [active] stream channel means actual audio is playing.
  [[ "$status" == *"[active]"* ]]
}

sync_inhibitor() {
  if is_audio_playing; then
    if [[ -z "$inhibitor_pid" ]] || ! kill -0 "$inhibitor_pid" 2>/dev/null; then
      # Inhibit both idle and sleep while audio is playing.
      systemd-inhibit \
        --what=idle:sleep \
        --who="Audio Playback" \
        --why="Audio is playing" \
        --mode=block \
        sleep infinity &
      inhibitor_pid=$!
    fi
  else
    release_inhibitor
  fi
}

declare -A tracked_ids=()
event=""
obj_id=""
obj_type=""
dirty=0

flush_stanza() {
  case "$event" in
    added|changed)
      if [[ "$obj_type" == PipeWire:Interface:Node* || "$obj_type" == PipeWire:Interface:Link* ]]; then
        if [[ -n "$obj_id" ]]; then
          tracked_ids["$obj_id"]=1
        fi
        dirty=1
      elif [[ "$event" == "changed" && -n "$obj_id" && -n "${tracked_ids[$obj_id]:-}" ]]; then
        dirty=1
      fi
      ;;
    removed)
      if [[ -n "$obj_id" && -n "${tracked_ids[$obj_id]:-}" ]]; then
        unset "tracked_ids[$obj_id]"
        dirty=1
      fi
      ;;
  esac
  event=""
  obj_id=""
  obj_type=""
}

# Sync once on startup in case audio is already active.
sync_inhibitor

# Line-buffer pw-mon so single state transitions over a pipe flush immediately.
exec {mon_fd}< <(stdbuf -oL pw-mon --no-colors --hide-props --hide-params --print-separator)
mon_pid=$!

while IFS= read -r -u "$mon_fd" line; do
  case "$line" in
    "")
      flush_stanza
      if (( dirty )) && ! read -r -t 0 -u "$mon_fd"; then
        dirty=0
        sync_inhibitor
      fi
      ;;
    added:|changed:|removed:)
      flush_stanza
      event="${line%:}"
      ;;
    $'\tid: '*|*$'\tid: '*)
      obj_id="${line#*id: }"
      obj_id="${obj_id%% *}"
      ;;
    $'\ttype: '*|*$'\ttype: '*)
      obj_type="${line#*type: }"
      ;;
  esac
done

exec {mon_fd}<&-
