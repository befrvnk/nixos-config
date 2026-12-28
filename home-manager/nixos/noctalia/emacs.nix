{
  config,
  inputs,
  pkgs,
  ...
}:
let
  appearance = import ../../../shared/appearance.nix { inherit pkgs; };
  inherit (appearance) fonts;
  directory = "${config.xdg.stateHome}/noctalia/emacs";
  opacity = builtins.ceil (appearance.opacity.applications * 100);
in
{
  # Only the Home Manager plain-Emacs route. Personal Doom/Spacemacs wrappers
  # deliberately use the raw package and retain their own init/theme settings.
  programs.emacs.extraConfig = ''
    (add-to-list 'default-frame-alist '(alpha-background . ${toString opacity}))
    (set-face-attribute 'default nil :font
      (font-spec :family ${builtins.toJSON fonts.monospace.name} :size ${
        toString (fonts.sizes.terminal * 1.0)
      }))
    (let ((directory ${builtins.toJSON directory}))
      (when (file-readable-p (expand-file-name "noctalia-theme.el" directory))
        (add-to-list 'custom-theme-load-path directory)
        (load-theme 'noctalia t)))
  '';

  # Reuse the shipped theme verbatim but not its profile-discovery/emacsclient
  # hooks: they select Doom first and assume a default daemon we don't configure.
  programs.noctalia.settings.theme.templates.user.emacs = {
    input_path = "${inputs.noctalia}/assets/templates/emacs/emacs.el";
    output_path = "$XDG_STATE_HOME/noctalia/emacs/noctalia-theme.el";
  };

  noctalia.prepareOutputs = [
    {
      theme = "${directory}/noctalia-theme.el";
      backup = "${config.xdg.stateHome}/noctalia/emacs.pre-template.el";
      placeholder = ''(deftheme noctalia "Awaiting native colors.") (provide-theme (quote noctalia))'';
    }
  ];
}
