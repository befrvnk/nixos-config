{ pkgs, ... }:

let
  # Don't let Emacs create an empty profile in place of a missing checkout.
  requireProfile = profile: marker: ''
    if [ ! -f "$HOME/.config/emacs-${profile}/${marker}" ]; then
      echo "Missing ${profile} profile. Run: emacs-distro-setup ${profile}" >&2
      exit 1
    fi
  '';
  requireDoom = requireProfile "doom" "bin/doom";

  # Wrapper scripts using --init-directory for profile switching
  doom-emacs = pkgs.writeShellScriptBin "doom-emacs" ''
    ${requireDoom}
    exec ${pkgs.emacs-pgtk}/bin/emacs --init-directory="$HOME/.config/emacs-doom" "$@"
  '';

  spacemacs = pkgs.writeShellScriptBin "spacemacs" ''
    ${requireProfile "spacemacs" "init.el"}
    exec ${pkgs.emacs-pgtk}/bin/emacs --init-directory="$HOME/.config/emacs-spacemacs" "$@"
  '';

  # Doom CLI wrapper for doom sync, doom upgrade, etc.
  doom = pkgs.writeShellScriptBin "doom" ''
    ${requireDoom}
    exec "$HOME/.config/emacs-doom/bin/doom" "$@"
  '';

  emacs-distro-setup = pkgs.writeShellApplication {
    name = "emacs-distro-setup";
    runtimeInputs = [
      pkgs.coreutils
      pkgs.git
    ];
    text = builtins.readFile ./emacs-distro-setup.sh;
  };
in
{
  programs.emacs = {
    enable = true;
    package = pkgs.emacs-pgtk;
  };

  home.packages = [
    # Wrapper scripts
    doom
    doom-emacs
    emacs-distro-setup
    spacemacs

    # Dependencies for all distributions
    pkgs.ripgrep
    pkgs.sqlite
    pkgs.graphviz
    pkgs.pandoc
    pkgs.texliveSmall

    # Doom Emacs specific
    pkgs.cmake
    pkgs.libtool
    pkgs.libvterm
  ];
}
