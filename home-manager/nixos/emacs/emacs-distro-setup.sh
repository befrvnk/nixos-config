# shellcheck shell=bash

usage() {
  cat <<'EOF'
Usage: emacs-distro-setup [doom|spacemacs|all]

Clones Doom Emacs into ~/.config/emacs-doom and Spacemacs into
~/.config/emacs-spacemacs (default: all). Existing checkouts are left untouched.
EOF
}

staging=""
cleanup() {
  if [ -n "$staging" ]; then
    rm -rf "$staging"
  fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# install_distro NAME TARGET MARKER NEXT_STEP URL [GIT_CLONE_ARGS...]
install_distro() {
  local name="$1" target="$2" marker="$3" next_step="$4" url="$5"
  shift 5

  if [ -f "$target/$marker" ]; then
    echo "$name is already installed in $target."
    return 0
  fi
  if [ -e "$target" ] || [ -L "$target" ]; then
    echo "error: $target exists but is not a $name checkout; move it aside and re-run." >&2
    exit 1
  fi

  # Clone beside the target and rename it into place, so an interrupted or
  # failed clone never leaves a partial checkout that looks installed.
  mkdir -p "$HOME/.config"
  staging=$(mktemp -d "$target.XXXXXX")
  echo "Cloning $name into $target..."
  git clone "$@" "$url" "$staging"
  if [ ! -f "$staging/$marker" ]; then
    echo "error: missing $marker in the $name checkout." >&2
    exit 1
  fi
  mv -T --update=none-fail "$staging" "$target"
  staging=""
  echo "$name installed in $target. $next_step"
}

install_doom() {
  install_distro "Doom Emacs" "$HOME/.config/emacs-doom" "bin/doom" \
    "Run 'doom install' to finish setup, then launch 'doom-emacs'." \
    https://github.com/doomemacs/doomemacs --depth 1
}

install_spacemacs() {
  install_distro "Spacemacs" "$HOME/.config/emacs-spacemacs" "init.el" \
    "Launch 'spacemacs'; its first run bootstraps the packages." \
    https://github.com/syl20bnr/spacemacs
}

if [ "$#" -gt 1 ]; then
  usage >&2
  exit 2
fi

case "${1:-all}" in
  doom) install_doom ;;
  spacemacs) install_spacemacs ;;
  all)
    install_doom
    install_spacemacs
    ;;
  -h | --help) usage ;;
  *)
    usage >&2
    exit 2
    ;;
esac
