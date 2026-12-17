# shellcheck shell=bash
set -o pipefail
action="${1:-}"
runtime_dir="${XDG_RUNTIME_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}}/brightness-ctl"
mkdir -p "$runtime_dir" || exit 1
target_file="$runtime_dir/target"
lock_file="$runtime_dir/ddc.lock"

case "$action" in
  raise) step=5%+ ;;
  lower) step=5%- ;;
  *) echo "Usage: brightness-ctl <raise|lower>"; exit 1 ;;
esac

# Publish in the same order as internal changes. Neither OSD nor DDC should
# hold up the next keypress, so release this lock before calling either.
{
  flock 8 || exit 1
  brightnessctl -q set "$step" || exit $?
  target=$(brightnessctl -m | awk -F, '{gsub(/%/,""); print $4}') || exit $?
  printf '%s\n' "$target" > "$target_file.$$" || exit 1
  mv -f "$target_file.$$" "$target_file"
} 8>>"$runtime_dir/internal.lock" || exit 1

# Display only; hardware changes remain with brightnessctl/DDC. A missing shell
# must not prevent the external monitor from receiving its brightness update.
noctalia msg brightness-osd "${target}%" || true

(
  while flock -n 9; do
    # Another worker may have changed the monitor since our last acquisition.
    read -r current < "$target_file" || exit 1
    [[ -n "$current" ]] || break
    ddcutil setvcp 10 "$current" 2>/dev/null

    # Check after unlocking: a press that lost the lock already published its
    # target, and a later press can now take the lock itself.
    flock -u 9 || exit 1
    read -r latest < "$target_file" || exit 1
    [[ "$latest" == "$current" ]] && break
  done
) 9>>"$lock_file" &
