{
  inputs,
  lib,
  pkgs,
  ...
}:
{
  noctalia-greeter = import ../modules/desktop/noctalia-greeter-check.nix {
    configuration = inputs.self.nixosConfigurations.framework;
    inherit pkgs;
  };

  noctalia-lock-auth =
    let
      cfg = inputs.self.nixosConfigurations.framework.config;
      home = cfg.home-manager.users.frank;
      # The guarded-suspend backend is derived from the panel's own settings so
      # the manual shortcut and native power actions must use the same helper.
      manualSuspend = pkgs.lib.removeSuffix " --require-lock" home.programs.noctalia.settings.shell.session.power.suspend;
      lines = builtins.filter (line: line != "") (
        pkgs.lib.splitString "\n" cfg.security.pam.services.noctalia.text
      );
      expected = [
        "auth required ${pkgs.pam}/lib/security/pam_unix.so"
        "account required ${pkgs.pam}/lib/security/pam_unix.so"
      ];
    in
    assert pkgs.lib.assertMsg (lines == expected)
      "Native locker password PAM must require pam_unix without fingerprint, nullok or permissive modules";
    assert pkgs.lib.assertMsg (
      home.programs.noctalia.settings.lockscreen.enabled
      && home.programs.noctalia.settings.lockscreen.lock_before_suspend
      && home.programs.noctalia.settings.lockscreen.grace_period_seconds == 0
      && !home.programs.noctalia.settings.lockscreen.allow_empty_password
      && !home.programs.noctalia.settings.lockscreen.blurred_desktop
      && home.programs.noctalia.settings.lockscreen.transition == [ ]
      && home.programs.noctalia.settings.lockscreen.monitors == [ ]
      && home.programs.swaylock.enable
      && !home.services.swayidle.enable
      && !(builtins.hasAttr "swayidle" home.systemd.user.services)
      && home.programs.noctalia.settings.idle.pre_action_fade_seconds == 0
      &&
        home.programs.noctalia.settings.idle.behavior_order == [
          "lock"
          "screen-off"
          "suspend"
        ]
      &&
        home.programs.noctalia.settings.idle.behavior.lock == {
          action = "lock";
          enabled = true;
          locked_timeout = 0;
          timeout = 300;
        }
      &&
        home.programs.noctalia.settings.idle.behavior.screen-off == {
          action = "screen_off";
          enabled = true;
          locked_timeout = 0;
          timeout = 305;
        }
      &&
        home.programs.noctalia.settings.idle.behavior.suspend == {
          action = "lock_and_suspend";
          enabled = true;
          locked_timeout = 0;
          timeout = 310;
        }
      && builtins.any (patch: pkgs.lib.hasSuffix "suspend-lock-policy.patch" (toString patch)) (
        home.programs.noctalia.package.patches or [ ]
      )
      && pkgs.lib.hasPrefix "/nix/store/" manualSuspend
      && home.programs.noctalia.settings.shell.session.power.suspend == "${manualSuspend} --require-lock"
      && builtins.all (
        action: action.action != "suspend"
      ) home.programs.noctalia.settings.shell.session.actions
      && home.programs.umbriel.settings.keybinds."Mod+Shift+S".action == "spawn ${manualSuspend}"
      &&
        home.programs.umbriel.settings.keybinds."Mod+Shift+X".action
        == "spawn ${home.programs.noctalia.package}/bin/noctalia msg session lock"
      && pkgs.lib.elem "timeout=10" cfg.security.pam.services.login.rules.auth.fprintd.args
      && pkgs.lib.elem "max-tries=3" cfg.security.pam.services.login.rules.auth.fprintd.args
    ) "Native automatic locking must retain secure defaults, timing and one pre-sleep/logind owner";
    pkgs.runCommand "noctalia-lock-auth-check" { } ''
      touch $out
    '';

  noctalia-tray-anchor = import ../home-manager/nixos/noctalia/tray-anchor-check.nix {
    inherit pkgs;
    source = inputs.noctalia.outPath;
    patches =
      inputs.self.nixosConfigurations.framework.config.home-manager.users.frank.programs.noctalia.package.patches;
  };

  noctalia-bar-geometry = import ../home-manager/nixos/noctalia/bar-geometry-check.nix {
    inherit pkgs;
    source = inputs.noctalia.outPath;
    patches =
      inputs.self.nixosConfigurations.framework.config.home-manager.users.frank.programs.noctalia.package.patches;
  };

  noctalia-battery-warning = import ../home-manager/nixos/noctalia/battery-warning-check.nix {
    inherit pkgs;
    source = inputs.noctalia.outPath;
    patches =
      inputs.self.nixosConfigurations.framework.config.home-manager.users.frank.programs.noctalia.package.patches;
  };

  noctalia-overview =
    let
      home = inputs.self.nixosConfigurations.framework.config.home-manager.users.frank;
      qt5 = pkgs.qt5.qtbase;
      qt6 = pkgs.qt6.qtbase;
      vscodeTheme = builtins.head (
        builtins.filter (
          extension: (extension.vscodeExtUniqueId or "") == "noctalia.noctaliatheme"
        ) home.programs.vscode.profiles.default.extensions
      );
      vicinaeProbe =
        pkgs.runCommandCC "noctalia-vicinae-theme-probe"
          {
            nativeBuildInputs = [ pkgs.pkg-config ];
            buildInputs = [
              qt6
              pkgs.tomlplusplus
            ];
          }
          ''
            mkdir -p $out/bin
            source=${inputs.vicinae}/src/server/src
            mkdir -p include
            ln -s ${pkgs.tomlplusplus}/include/toml++ include/tomlplusplus
            $CXX -std=c++23 -include bits/stdc++.h -ffunction-sections -fdata-sections \
              -Wl,--gc-sections -Iinclude -I$source -I$source/utils \
              -I${inputs.vicinae}/src/lib/common/include \
              ${../home-manager/nixos/noctalia/test_vicinae_theme.cpp} \
              $source/theme/theme-parser.cpp $source/theme/theme-file.cpp \
              $(pkg-config --cflags --libs Qt6Gui) -o $out/bin/probe
          '';
      gtksourceProbe = pkgs.runCommandCC "noctalia-gtksourceview-probe" { } ''
        mkdir -p $out/bin
        $CC -std=c11 -Wall -Wextra -Werror ${../home-manager/nixos/noctalia/probe-gtksourceview.c} \
          -ldl -o $out/bin/probe
      '';
      probe =
        major: qtbase:
        pkgs.runCommandCC "noctalia-qt${major}-probe"
          {
            nativeBuildInputs = [ pkgs.pkg-config ];
            buildInputs = [ qtbase ];
          }
          ''
            mkdir -p $out/bin
            $CXX -std=c++17 -fPIC ${../home-manager/nixos/noctalia/test_qt_palette.cpp} \
              $(pkg-config --cflags --libs Qt${major}Widgets) -o $out/bin/probe
          '';
    in
    pkgs.runCommand "noctalia-overview-tests"
      {
        NOCTALIA_BIN = "${home.programs.noctalia.package}/bin/noctalia";
        NOCTALIA_SOURCE = inputs.noctalia.outPath;
        NOCTALIA_COMMUNITY_TEMPLATES = inputs.noctalia-community-templates.outPath;
        NATIVE_BAR_STYLE = pkgs.writeText "noctalia-bar-style.json" (
          builtins.toJSON {
            bar = home.programs.noctalia.settings.bar.main;
            widget = home.programs.noctalia.settings.widget;
            font = home.programs.noctalia.settings.shell.font_family;
            # The bar's bottom corners follow the compositor window corner radius.
            cornerRadius = home.programs.umbriel.settings.appearance.corner_radius or 16;
            patches = map builtins.baseNameOf home.programs.noctalia.package.patches;
          }
        );
        ACTIVATION_COREUTILS = "${pkgs.coreutils}";
        ACTIVATION_SYSTEMCTL = "${pkgs.systemd}/bin/systemctl";
        ACTIVATION_UTIL_LINUX = "${pkgs.util-linux}";
        NOCTALIA_OVERVIEW_ENSURE = pkgs.writeText "noctalia-overview-ensure.sh" home.home.activation.noctaliaOverviewEnsure.data;
        NOCTALIA_WALLPAPER_POLICY = pkgs.writeText "noctalia-wallpaper-policy.json" (
          builtins.toJSON {
            hooks = home.programs.noctalia.settings.hooks;
            script = builtins.head home.programs.noctalia.settings.hooks.theme_mode_changed;
            wallpapers = import ../home-manager/nixos/wallpapers;
            userUnits = builtins.attrNames home.systemd.user.services;
          }
        );
        WALLPAPER_MODE_TEMPLATE = ../home-manager/nixos/noctalia/wallpaper-mode.sh;
        QT5_PROBE = "${probe "5" qt5}/bin/probe";
        QT6_PROBE = "${probe "6" qt6}/bin/probe";
        QT5_PLUGIN_PATH = "${pkgs.libsForQt5.qt5ct}/${qt5.qtPluginPrefix}:${qt5}/${qt5.qtPluginPrefix}";
        QT6_PLUGIN_PATH = "${pkgs.qt6Packages.qt6ct}/${qt6.qtPluginPrefix}:${qt6}/${qt6.qtPluginPrefix}";
        QT5_CONFIG_SOURCE = home.xdg.configFile."qt5ct/qt5ct.conf".source;
        QT6_CONFIG_SOURCE = home.xdg.configFile."qt6ct/qt6ct.conf".source;
        MANAGED_CONFIG_HOME = home.xdg.configHome;
        NATIVE_LOCK_POLICY = pkgs.writeText "native-lock-trial.json" (
          builtins.toJSON {
            configSource = "${home.xdg.configFile."noctalia/config.toml".source}";
            screen = home.programs.noctalia.settings.lockscreen;
            session = home.programs.noctalia.settings.shell.session;
            manualSuspend = [
              (pkgs.lib.removeSuffix " --require-lock" home.programs.noctalia.settings.shell.session.power.suspend)
            ];
            swayidleEnabled = home.services.swayidle.enable;
            userUnits = builtins.attrNames home.systemd.user.services;
            idle = home.programs.noctalia.settings.idle;
            manual = [
              "${home.programs.noctalia.package}/bin/noctalia"
              "msg"
              "session"
              "lock"
            ];
            fallback = home.programs.swaylock.enable;
            passwordPam = inputs.self.nixosConfigurations.framework.config.security.pam.services.noctalia.text;
          }
        );
        GTKSOURCE_TEMPLATE = home.programs.noctalia.settings.theme.templates.user.gtksourceview.input_path;
        GTKSOURCE_PROBE = "${gtksourceProbe}/bin/probe";
        GTKSOURCE4_LIB = "${pkgs.lib.getLib pkgs.gtksourceview4}/lib/libgtksourceview-4.so.0";
        GTKSOURCE5_LIB = "${pkgs.lib.getLib pkgs.gtksourceview5}/lib/libgtksourceview-5.so.0";
        GTKSOURCE_LINKS = pkgs.writeText "gtksourceview-test-links.json" (
          builtins.toJSON (
            map (version: toString home.xdg.dataFile."gtksourceview-${version}/styles/stylix.xml".source) [
              "2.0"
              "3.0"
              "4"
              "5"
            ]
          )
        );
        MANAGED_HOME = home.home.homeDirectory;
        XRDB_CLI = "${pkgs.xrdb}/bin/xrdb";
        XVFB_CLI = "${pkgs.xorg-server}/bin/Xvfb";
        XRESOURCES_MAIN = home.home.file.${home.xresources.path}.source;
        XRESOURCES_TEMPLATE = ../home-manager/nixos/noctalia/xresources.template;
        XRESOURCES_HOOK = home.programs.noctalia.settings.theme.templates.user.xresources.post_hook;
        EMACS_CLI = "${pkgs.emacs-pgtk}/bin/emacs";
        EMACS_MANAGED_INIT = pkgs.writeText "emacs-test-managed-init.el" home.programs.emacs.extraConfig;
        EMACS_ROUTES = pkgs.writeText "emacs-test-routes.json" (
          builtins.toJSON (
            map
              (package: {
                inherit (package) name;
                path = "${package}/bin/${package.name}";
              })
              (
                builtins.filter (
                  package:
                  pkgs.lib.elem package.name [
                    "doom-emacs"
                    "spacemacs"
                  ]
                ) home.home.packages
              )
          )
        );
        BTOP_CLI = "${pkgs.btop}/bin/btop";
        BTOP_CONFIG = home.xdg.configFile."btop/btop.conf".source;
        BRIGHTNESS_CONTROL_BIN = "${pkgs.runtime-tools}/bin/brightness-ctl";
        OSD_INTEGRATION = pkgs.writeText "native-osd-integration.json" (
          builtins.toJSON {
            osd = home.programs.noctalia.settings.osd;
            audio = home.programs.noctalia.settings.audio;
            binds = builtins.intersectAttrs {
              XF86AudioRaiseVolume = null;
              XF86AudioLowerVolume = null;
              XF86AudioMute = null;
              XF86MonBrightnessUp = null;
              XF86MonBrightnessDown = null;
            } home.programs.umbriel.settings.keybinds;
            startup = home.programs.umbriel.settings.general.autostart;
          }
        );
        FZF_WRAPPER = "${
          pkgs.callPackage ../home-manager/nixos/noctalia/fzf-package.nix {
            configHome = home.xdg.configHome;
          }
        }/bin/fzf";
        NUSHELL_CLI = "${pkgs.nushell}/bin/nu";
        NU_MANAGED_CONFIG = home.home.file."${home.xdg.configHome}/nushell/config.nu".source;
        NUSHELL_THEME_TEMPLATE = ../home-manager/nixos/noctalia/nushell.nuon;
        NUSHELL_THEME_READER = ../home-manager/nixos/noctalia/nushell-theme.nu;
        FZF_REGISTRATION = pkgs.writeText "fzf-test-template.json" (
          builtins.toJSON home.programs.noctalia.settings.theme.templates.user.fzf
        );
        LAZYGIT_CLI = "${pkgs.lazygit}/bin/lazygit";
        LAZYGIT_WRAPPER = "${home.programs.lazygit.package}/bin/lazygit";
        LAZYGIT_BASE = home.home.file."${home.xdg.configHome}/lazygit/config.yml".source;
        LAZYGIT_REGISTRATION = pkgs.writeText "lazygit-test-template.json" (
          builtins.toJSON home.programs.noctalia.settings.theme.templates.user.lazygit
        );
        VICINAE_PROBE = "${vicinaeProbe}/bin/probe";
        COMMUNITY_TEMPLATE_SOURCE = inputs.noctalia-community-templates.outPath;
        VICINAE_SETTINGS = pkgs.writeText "vicinae-test-settings.json" (
          builtins.toJSON home.programs.vicinae.settings
        );
        ZED_SETTINGS = pkgs.writeText "zed-test-settings.json" (
          builtins.toJSON home.programs.zed-editor.userSettings
        );
        ZED_SETTINGS_ACTIVATION = pkgs.writeText "zed-test-activation.sh" home.home.activation.zedSettingsActivation.data;
        MANAGED_STATE_HOME = home.xdg.stateHome;
        STARSHIP_CLI = "${pkgs.starship}/bin/starship";
        STARSHIP_TEMPLATE = home.programs.noctalia.settings.theme.templates.user.starship.input_path;
        STARSHIP_BASE = home.home.file.${home.programs.starship.configPath}.source;
        STARSHIP_POINTERS = pkgs.writeText "starship-test-pointers.json" (
          builtins.toJSON {
            session = home.home.sessionVariables.STARSHIP_CONFIG;
            nushell = home.programs.nushell.environmentVariables.STARSHIP_CONFIG;
            entry = home.programs.noctalia.settings.theme.templates.user.starship;
          }
        );
        VSCODE_EXTENSION = "${vscodeTheme}/share/vscode/extensions/noctalia.noctaliatheme";
        VSCODE_CLI = "${pkgs.vscode}/bin/code";
        VSCODE_SETTINGS = home.home.file."${home.xdg.configHome}/Code/User/settings.json".source;
        VSCODE_TEMPLATE = pkgs.writeText "vscode-test-template.json" (
          builtins.toJSON home.programs.noctalia.settings.theme.templates.user.vscode
        );
        ZEN_CHROME_ENTRY = home.home.file.".zen/default/chrome/userChrome.css".source;
        ZEN_CONTENT_ENTRY = home.home.file.".zen/default/chrome/userContent.css".source;
        ZEN_POLICY_PACKAGE = home.programs.zen-browser.package.unwrapped;
        ZEN_PACKAGE_BIN = "${home.programs.zen-browser.package}/bin/zen-beta";
        ZEN_LAUNCHER = "${
          builtins.head (builtins.filter (p: p.name == "zen-launch") home.home.packages)
        }/bin/zen-launch";
        ZEN_INTEGRATION = pkgs.writeText "zen-test-integration.json" (
          builtins.toJSON {
            policies = home.programs.zen-browser.policies;
            chrome = home.programs.noctalia.settings.theme.templates.user.zen_browser_chrome;
            content = home.programs.noctalia.settings.theme.templates.user.zen_browser_content;
            launcher = home.xdg.desktopEntries.zen-browser.exec;
          }
        );
        nativeBuildInputs = [
          pkgs.bash
          pkgs.coreutils
          pkgs.diffutils
          pkgs.git
          pkgs.gnugrep
          pkgs.gnused
          # prepare_fixture.py seeds outputs through the production Go
          # preparer's CLI.
          pkgs.runtime-tools
        ];
      }
      ''
        ${pkgs.runtime-tools}/bin/check-noctalia-overview
        ${pkgs.python3}/bin/python3 -B -m unittest discover \
          -s ${../home-manager/nixos/noctalia} -p 'test_*.py'
        touch $out
      '';
}
// (
  let
    appearance = import ../shared/appearance.nix { inherit pkgs; };
    cfg = inputs.self.nixosConfigurations.framework.config;
    home = cfg.home-manager.users.frank;
    managedConfig =
      h: path:
      builtins.any (
        file: file.target == ".config/${path}" || file.target == "${h.xdg.configHome}/${path}"
      ) (builtins.attrValues h.home.file);
    managedGhosttyTheme = h: name: managedConfig h "ghostty/themes/${name}";
    mkCheck =
      name: message: condition:
      assert pkgs.lib.assertMsg condition message;
      pkgs.runCommand "noctalia-theme-${name}-check" { } ''
        mkdir -p $out
        touch $out/pass
      '';
    checks = {
      no-stylix =
        mkCheck "no-stylix"
          "Stylix, theme specialisations, and the temporary theme-bridge worker must stay removed"
          (
            !(cfg ? stylix)
            && !(home ? stylix)
            && !(home ? specialisation && home.specialisation != { })
            && !(home.systemd.user.services ? noctalia-theme)
            && !(home.systemd.user.paths ? noctalia-theme)
          );
      overview =
        mkCheck "overview"
          "Overview watcher must be ordered after the session and recover after rebuilds without restarting the shell"
          (
            pkgs.lib.elem "graphical-session.target" home.systemd.user.services.noctalia-overview.Install.WantedBy
            # An explicit After= on the wanted-by target stops systemd from
            # adding its implicit target-after-unit edge (ordering cycle).
            && pkgs.lib.elem "graphical-session.target" home.systemd.user.services.noctalia-overview.Unit.After
            && pkgs.lib.elem "noctalia.service" home.systemd.user.services.noctalia-overview.Unit.After
            && pkgs.lib.elem "reloadSystemd" home.home.activation.noctaliaOverviewEnsure.after
            && pkgs.lib.hasInfix "--no-block start noctalia-overview.service" home.home.activation.noctaliaOverviewEnsure.data
          );
      darkman = mkCheck "darkman" "The legacy Darkman controller must be disabled" (
        !(cfg.systemd.user.services ? darkman) && !(home.home.activation ? restartDarkman)
      );
      prepare =
        mkCheck "prepare"
          "Theme outputs must be seeded by one batched activation entry, not a python process per app"
          (
            # One entry keeps the preparer's cost off the boot-critical
            # activation path; per-app entries made it grow per app.
            pkgs.lib.filter (name: pkgs.lib.hasPrefix "prepare" name) (builtins.attrNames home.home.activation)
            == [ "prepareNoctaliaThemeOutputs" ]
            && pkgs.lib.hasInfix "--manifest" home.home.activation.prepareNoctaliaThemeOutputs.data
            # Floor over the currently wired outputs: 13 single-app entries plus
            # gtk x2, qt x2 and zen x2. Raise it when another app is wired in.
            && builtins.length home.noctalia.prepareOutputs >= 19
          );
      dconf =
        mkCheck "dconf" "Home Manager must not overwrite Noctalia's runtime color-scheme preference"
          (!(home.dconf.settings."org/gnome/desktop/interface" ? color-scheme));
      ghostty =
        mkCheck "ghostty" "Ghostty must select the native template and leave its output runtime-writable"
          (
            pkgs.lib.toList home.programs.ghostty.settings.theme == [ "noctalia" ]
            && pkgs.lib.elem "ghostty" home.programs.noctalia.settings.theme.templates.builtin_ids
            && !(managedGhosttyTheme home "noctalia")
            && !(managedGhosttyTheme home "stylix-dark")
            && !(managedGhosttyTheme home "stylix-light")
          );
      gtk =
        mkCheck "gtk" "GTK must preserve assets, use native writable colors and avoid preference conflicts"
          (
            home.gtk.theme == null
            && home.gtk.gtk4.theme == null
            && !(home.dconf.settings."org/gnome/desktop/interface" ? gtk-theme)
            && home.gtk.font.name == appearance.fonts.sansSerif.name
            && home.gtk.font.size == appearance.fonts.sizes.applications
            && home.gtk.iconTheme.name == "Papirus"
            && home.gtk.cursorTheme.name == appearance.cursor.name
            &&
              builtins.all
                (
                  version:
                  home.xdg.configFile."gtk-${version}/gtk.css".text == ''@import url("noctalia.css");''
                  && !(managedConfig home "gtk-${version}/noctalia.css")
                )
                [
                  "3.0"
                  "4.0"
                ]
            && builtins.all (id: pkgs.lib.elem id home.programs.noctalia.settings.theme.templates.builtin_ids) [
              "gtk3"
              "gtk4"
            ]
          );
      qt =
        mkCheck "qt" "Qt must select the native writable palettes without changing platform integration"
          (
            cfg.qt.enable
            && cfg.qt.platformTheme == "qt5ct"
            && pkgs.lib.elem "qt" home.programs.noctalia.settings.theme.templates.builtin_ids
            &&
              builtins.all
                (
                  version:
                  let
                    path = "qt${version}ct";
                    text = home.xdg.configFile."${path}/${path}.conf".text;
                  in
                  pkgs.lib.hasInfix "custom_palette=true" text
                  && pkgs.lib.hasInfix "color_scheme_path=${home.xdg.configHome}/${path}/colors/noctalia.conf" text
                  && pkgs.lib.hasInfix "style=Fusion" text
                  && !(managedConfig home "${path}/colors/noctalia.conf")
                )
                [
                  "5"
                  "6"
                ]
          );
      vicinae =
        mkCheck "vicinae"
          "Vicinae must reload a native runtime theme without mode-specific config or unit changes"
          (
            home.programs.vicinae.settings.theme.dark.name == "noctalia"
            && home.programs.vicinae.settings.theme.light.name == "noctalia"
            && home.programs.vicinae.settings.theme.dark.icon_theme == "Papirus"
            && home.programs.vicinae.settings.theme.light.icon_theme == "Papirus"
            && home.programs.noctalia.settings.theme.templates.user ? vicinae
            && !(home.programs.vicinae.themes ? stylix)
            && !(home.xdg.dataFile ? "vicinae/themes/noctalia.toml")
          );
      zed =
        mkCheck "zed" "Zed must keep constant settings/fonts and select the writable native theme family"
          (
            home.programs.zed-editor.mutableUserSettings
            &&
              home.programs.zed-editor.userSettings.theme == {
                mode = "system";
                dark = "Noctalia Dark";
                light = "Noctalia Light";
              }
            && home.programs.zed-editor.userSettings.buffer_font_family == appearance.fonts.monospace.name
            && home.programs.zed-editor.userSettings.ui_font_family == appearance.fonts.sansSerif.name
            && home.programs.noctalia.settings.theme.templates.user ? zed
            && !(home.programs.zed-editor.themes ? stylix)
            && !(managedConfig home "zed/themes/noctalia.json")
          );
      zen =
        mkCheck "zen"
          "Zen must keep declarative profile imports/policies and never run profile-mutating hooks"
          (
            home.programs.zen-browser.policies.Preferences."toolkit.legacyUserProfileCustomizations.stylesheets"
            == {
              Value = true;
              Status = "locked";
            }
            && home.xdg.desktopEntries.zen-browser.exec == "zen-launch %U"
            &&
              builtins.all
                (
                  part:
                  let
                    entry = home.programs.noctalia.settings.theme.templates.user."zen_browser_${part}";
                  in
                  !(entry ? post_hook) && !(entry ? pre_hook) && !(entry ? post_action)
                )
                [
                  "chrome"
                  "content"
                ]
            &&
              pkgs.lib.hasInfix "${home.xdg.stateHome}/noctalia/zen-browser/zen-userChrome.css"
                home.home.file.".zen/default/chrome/userChrome.css".text
            &&
              pkgs.lib.hasInfix "${home.xdg.stateHome}/noctalia/zen-browser/zen-userContent.css"
                home.home.file.".zen/default/chrome/userContent.css".text
          );
      vscode =
        mkCheck "vscode"
          "VS Code must keep declarative settings/extension metadata and writable native palette data"
          (
            home.programs.vscode.enable
            && home.programs.vscode.profiles.default.userSettings."workbench.colorTheme" == "NoctaliaTheme"
            && !home.programs.vscode.profiles.default.userSettings."window.autoDetectColorScheme"
            && !home.programs.vscode.profiles.default.userSettings."extensions.autoUpdate"
            && home.programs.noctalia.settings.theme.templates.user ? vscode
            && !(home.programs.noctalia.settings.theme.templates.user.vscode ? post_hook)
            && builtins.all (
              ext: (ext.vscodeExtUniqueId or "") != "stylix.stylix"
            ) home.programs.vscode.profiles.default.extensions
          );
      lazygit =
        mkCheck "lazygit"
          "lazygit must overlay native runtime colors without rewriting its managed base or shell integration"
          (
            home.programs.lazygit.enable
            && home.programs.lazygit.enableNushellIntegration
            && !(home.programs.lazygit.settings.gui ? theme)
            && home.programs.noctalia.settings.theme.templates.user ? lazygit
            && !(home.programs.noctalia.settings.theme.templates.user.lazygit ? post_hook)
            && !(managedConfig home "lazygit/themes/noctalia.yml")
          );
      fzf =
        mkCheck "fzf"
          "fzf must consume native community colors per process without shell integration or global env changes"
          (
            !home.programs.fzf.enable
            && home.programs.fzf.colors == { }
            && !(home.home.sessionVariables ? FZF_DEFAULT_OPTS)
            && home.programs.noctalia.settings.theme.templates.user ? fzf
            && !(home.programs.noctalia.settings.theme.templates.user.fzf ? post_hook)
            && !(managedConfig home "fzf/themes/noctalia.sh")
            && pkgs.lib.elem home.programs.fzf.package home.home.packages
          );
      nushell =
        mkCheck "nushell"
          "Nushell must read Noctalia's runtime data without prebuilt color files or prompt integration changes"
          (
            home.programs.noctalia.settings.theme.templates.user ? nushell
            && !(home.programs.noctalia.settings.theme.templates.user.nushell ? post_hook)
            && !(managedConfig home "nushell/theme-dark.nuon")
            && !(managedConfig home "nushell/theme-light.nuon")
            && pkgs.lib.hasInfix "refresh-nushell-theme" home.programs.nushell.extraConfig
          );
      wallpaper =
        mkCheck "wallpaper"
          "Noctalia must render a single backdrop wallpaper and select its pair through native hooks"
          (
            home.programs.noctalia.settings.wallpaper.enabled
            && !home.programs.noctalia.settings.backdrop.enabled
            && home.programs.noctalia.settings.backdrop.blur_intensity == 0.0
            && home.programs.noctalia.settings.backdrop.tint_intensity == 0.0
            && home.programs.noctalia.settings.wallpaper.transition == [ "fade" ]
            && home.programs.noctalia.settings.wallpaper.transition_duration == 1000
            && !home.programs.noctalia.settings.wallpaper.automation.enabled
            && builtins.length home.programs.noctalia.settings.hooks.theme_mode_changed == 1
            && builtins.elem (builtins.head home.programs.noctalia.settings.hooks.theme_mode_changed) home.programs.noctalia.settings.hooks.started
            && !(home.systemd.user.services ? noctalia-wallpaper)
            && builtins.all (
              favorite: builtins.attrNames favorite == [ "path" ]
            ) home.programs.noctalia.settings.wallpaper.favorite
            && !(builtins.any (package: pkgs.lib.hasPrefix "awww-" package.name) home.home.packages)
            && !(home.systemd.user.services ? monitor-hotplug)
          );
      starship =
        mkCheck "starship"
          "Starship must render native palette data without rewriting its declarative base or prompt integrations"
          (
            home.programs.starship.enable
            && home.programs.starship.enableNushellIntegration
            && home.programs.starship.settings.palette == "noctalia"
            && !((home.programs.starship.settings.palettes or { }) ? base16)
            && home.home.sessionVariables.STARSHIP_CONFIG == "${home.xdg.stateHome}/noctalia/starship.toml"
            &&
              home.programs.nushell.environmentVariables.STARSHIP_CONFIG
              == home.home.sessionVariables.STARSHIP_CONFIG
            && !(home.programs.noctalia.settings.theme.templates.user.starship ? post_hook)
          );
      osd =
        mkCheck "osd"
          "Native Noctalia must own output/brightness OSD while preserving Framework audio initialization"
          (
            !home.services.swayosd.enable
            && !(home.systemd.user.services ? swayosd)
            && home.programs.noctalia.settings.osd.enabled
            && home.programs.noctalia.settings.osd.position == "top_center"
            && home.programs.noctalia.settings.osd.position_vertical == "top_center"
            && home.programs.noctalia.settings.osd.offset_y == 50
            && home.programs.noctalia.settings.osd.kinds.volume
            && home.programs.noctalia.settings.osd.kinds.volume_output
            && !home.programs.noctalia.settings.osd.kinds.volume_input
            && home.programs.noctalia.settings.osd.kinds.brightness
            && !home.programs.noctalia.settings.audio.enable_overdrive
          );
      btop =
        mkCheck "btop" "btop must retain declarative settings/key behavior with only native runtime colors"
          (
            home.programs.btop.enable
            && home.programs.btop.settings.color_theme == "noctalia"
            && home.programs.btop.settings.update_ms == 1000
            && !home.programs.btop.settings.vim_keys
            && !(home.programs.btop.themes ? stylix)
            && pkgs.lib.elem "btop" home.programs.noctalia.settings.theme.templates.builtin_ids
            && !(managedConfig home "btop/themes/noctalia.theme")
          );
      emacs =
        mkCheck "emacs"
          "Managed plain Emacs must load native theme data without changing personal profiles or requiring a daemon"
          (
            home.programs.emacs.enable
            && home.programs.noctalia.settings.theme.templates.user ? emacs
            && !(home.programs.noctalia.settings.theme.templates.user.emacs ? post_hook)
            && pkgs.lib.hasInfix "(load-theme 'noctalia t)" home.programs.emacs.extraConfig
            && !(pkgs.lib.hasInfix "base16-stylix" home.programs.emacs.extraConfig)
            && !home.services.emacs.enable
          );
      dormant-targets =
        mkCheck "dormant-targets"
          "Dormant theme generators/KDE overlay must stay absent without dropping xterm, shared editor styles or the lock screen"
          (
            !(builtins.any (
              name:
              pkgs.lib.hasPrefix "blender/" name
              || pkgs.lib.hasPrefix "forge/" name
              || pkgs.lib.hasPrefix "gdu/" name
              || pkgs.lib.hasPrefix "Vencord/" name
              || pkgs.lib.hasPrefix "stylix/" name
            ) (builtins.attrNames home.xdg.configFile))
            && !(home.xdg.dataFile ? "gedit/styles/stylix.xml")
            && !(pkgs.lib.hasInfix "stylix-kde-config" (home.home.sessionVariables.XDG_CONFIG_DIRS or ""))
            && home.programs.noctalia.settings.theme.templates.user ? xresources
            && home.programs.noctalia.settings.theme.templates.user ? gtksourceview
            && home.programs.swaylock.enable
          );
      xresources =
        mkCheck "xresources"
          "Xresources must keep fonts/cursor declarative and load only native runtime color data"
          (
            home.xresources.properties."*.faceName" == appearance.fonts.monospace.name
            && home.xresources.properties."*.faceSize" == toString appearance.fonts.sizes.terminal
            && home.xresources.properties."Xcursor.theme" == appearance.cursor.name
            && home.xresources.properties."Xcursor.size" == appearance.cursor.size
            && !(home.xresources.properties ? "*background")
            && !(home.xresources.properties ? "*foreground")
            && pkgs.lib.hasInfix "${home.xdg.stateHome}/noctalia/Xresources" home.xresources.extraConfig
          );
      gtksourceview =
        mkCheck "gtksourceview"
          "GTKSourceView must preserve legacy scheme lookup with native runtime colors, not app preference rewrites"
          (
            home.programs.noctalia.settings.theme.templates.user ? gtksourceview
            && !(home.programs.noctalia.settings.theme.templates.user.gtksourceview ? post_hook)
            && builtins.all (version: home.xdg.dataFile ? "gtksourceview-${version}/styles/stylix.xml") [
              "2.0"
              "3.0"
              "4"
              "5"
            ]
          );
    };
  in
  lib.mapAttrs' (name: value: lib.nameValuePair "noctalia-theme-${name}" value) checks
  // {
    noctalia-theme-invariants = pkgs.symlinkJoin {
      name = "noctalia-theme-invariants";
      paths = builtins.attrValues checks;
    };
  }
)
