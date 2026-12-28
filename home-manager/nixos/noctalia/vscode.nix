{
  config,
  inputs,
  lib,
  pkgs,
  ...
}:
let
  appearance = import ../../../shared/appearance.nix { inherit pkgs; };
  inherit (appearance) fonts;
  themeFile = "${config.xdg.stateHome}/noctalia/vscode/NoctaliaTheme-color-theme.json";
  vsix = pkgs.fetchurl {
    name = "noctaliatheme-0.0.5.vsix";
    url = "https://noctalia.gallery.vsassets.io/_apis/public/gallery/publisher/noctalia/extension/noctaliatheme/0.0.5/assetbyname/Microsoft.VisualStudio.Services.VSIXPackage";
    hash = "sha256-aTSk3yYkBw5GrD0CbRL2wo3SlBffzBTDe1pZoZa1URQ=";
  };
  extension =
    (pkgs.vscode-utils.buildVscodeMarketplaceExtension {
      inherit vsix;
      mktplcRef = {
        publisher = "noctalia";
        name = "noctaliatheme";
        version = "0.0.5";
      };
    }).overrideAttrs
      (old: {
        # Keep the official manifest/icon immutable; only palette data is external.
        postInstall = (old.postInstall or "") + ''
          theme="$out/share/vscode/extensions/noctalia.noctaliatheme/themes/NoctaliaTheme-color-theme.json"
          rm "$theme"
          ln -s ${lib.escapeShellArg themeFile} "$theme"
        '';
      });
  # 4/3 converts pt to px; proportional factors match VS Code defaults relative to 14px.
  terminalPx = fonts.sizes.terminal * 4.0 / 3.0;
  fontSettings = {
    "editor.fontFamily" = fonts.monospace.name;
    "editor.inlayHints.fontFamily" = fonts.monospace.name;
    "editor.inlineSuggest.fontFamily" = fonts.monospace.name;
    "scm.inputFontFamily" = fonts.monospace.name;
    "debug.console.fontFamily" = fonts.monospace.name;
    "markdown.preview.fontFamily" = fonts.sansSerif.name;
    "chat.editor.fontFamily" = fonts.monospace.name;
    "chat.fontFamily" = fonts.sansSerif.name;
    "notebook.markup.fontFamily" = fonts.sansSerif.name;
    "editor.fontSize" = terminalPx;
    "debug.console.fontSize" = terminalPx;
    "markdown.preview.fontSize" = terminalPx;
    "terminal.integrated.fontSize" = terminalPx;
    "chat.editor.fontSize" = terminalPx;
    "editor.minimap.sectionHeaderFontSize" = terminalPx * 9.0 / 14.0;
    "scm.inputFontSize" = terminalPx * 13.0 / 14.0;
    "screencastMode.fontSize" = terminalPx * 56.0 / 14.0;
  };
  placeholder = builtins.toJSON {
    name = "NoctaliaTheme";
    type = "dark";
    colors = { };
    tokenColors = [ ];
  };
in
{
  programs.vscode = {
    enable = true;
    # Keep other extensions manually installable; the theme remains Nix-owned.
    mutableExtensionsDir = true;
    profiles.default = {
      extensions = [ extension ];
      enableExtensionUpdateCheck = false;
      enableUpdateCheck = false;
      userSettings = fontSettings // {
        "workbench.colorTheme" = "NoctaliaTheme";
        "extensions.autoUpdate" = false;
        # The upstream extension has one vs-dark contribution. Noctalia writes
        # the active palette; don't let VS Code select a competing light theme.
        "window.autoDetectColorScheme" = false;
      };
    };
  };

  programs.noctalia.settings.theme.templates.user.vscode = {
    input_path = "${inputs.noctalia-community-templates}/vscode/vscode.json";
    output_path = "$XDG_STATE_HOME/noctalia/vscode/NoctaliaTheme-color-theme.json";
  };

  noctalia.prepareOutputs = [
    {
      theme = themeFile;
      backup = "${config.xdg.stateHome}/noctalia/vscode.pre-template.json";
      inherit placeholder;
    }
  ];
}
