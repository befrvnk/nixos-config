# NixOS Home-Manager Configuration

NixOS-specific user configuration including Wayland, systemd services, and Stylix theming.

## What Goes Here

- Window manager config (umbriel/, with shared helpers in desktop-tools/)
- Desktop shell (noctalia/, native C++ V5)
- Noctalia runtime theme control (noctalia/theme.nix) + temporary Stylix app specialisations
- User systemd services
- Wayland-specific apps
- Anything using `config.lib.stylix.colors`

## Theming System

### Noctalia + temporary Stylix Architecture
1. **Noctalia** (`noctalia/theme.nix`): Runtime manual/automatic mode and portal preference owner.
2. **Home-Manager Stylix** (`stylix.nix`): Prebuilt app-theme specialisations during migration.
3. **Compatibility adapter** (`noctalia/theme.nix` + Go `tools/themebridge`): One-way, serialized application of those generations.
4. **System Stylix** (`modules/theming/stylix.nix`): Static system defaults; not the runtime controller.

### Writable output preparation
- Apps declare their writable runtime outputs through `noctalia.prepareOutputs`
  (`noctalia/prepare.nix`). One `prepareNoctaliaThemeOutputs` activation entry runs
  the Go preparer (`pkgs.runtime-tools`, `tools/prepare`) with `--manifest` once,
  between `linkGeneration` and `writeBoundary`.
- Never add a per-app `home.activation.prepare*` entry: each spawn cost ~150 ms of
  the boot-critical `home-manager-<user>.service` (17 entries ≈ 3.3 s of the 4.3 s
  unit, which gates `systemd-user-sessions` and greetd).
  `checks.x86_64-linux.noctalia-theme-prepare` enforces the single batched entry.
- `placeholder = null` keeps the preparer's own default seed (Ghostty's). The
  manifest is JSON, so paths and placeholders are never shell-interpolated.
- The preparer's tests live in `tools/prepare` and run in the `runtime-tools`
  build check (`go test`); they cover placeholder defaults, skipping prepared
  outputs, the positional form and the link/mode/backup-preservation branches.

### Stylix Color Injection
```nix
{ config, ... }:
let
  colors = config.lib.stylix.colors;
in {
  xdg.configFile."app/style.css".text = ''
    @define-color base00 #${colors.base00};
    @define-color base01 #${colors.base01};
  '';
}
```
Use this only for remaining static targets during migration. Umbriel consumes the community
Noctalia color include; don't reintroduce fixed declarative colors into the compositor settings.
The compatibility adapter still selects prebuilt generations for remaining consumers.

### Specialization Pattern
Theme switching without full rebuilds:
```nix
{
  stylix = { /* base config */ };

  specialisation = {
    dark.configuration = {
      stylix.polarity = lib.mkForce "dark";
      stylix.base16Scheme = lib.mkForce "catppuccin-mocha";
    };
    light.configuration = {
      stylix.polarity = lib.mkForce "light";
      stylix.base16Scheme = lib.mkForce "catppuccin-latte";
    };
  };
}
```

### Theme Switching (Noctalia)
- On the 5.6.0 + 101 pin (2026-12-01), Noctalia's theme-mode GUI controls were inert:
  the Settings theme segmented control and the control-center dark-mode pill reload
  the config but never write `[theme].mode`, change the resolved mode or fire
  `theme_mode_changed`. Upstream defect that predates the Go bridge migration; the
  whole pipeline is verified working via `noctalia msg theme-mode-set`. See
  [NOC-06](../../docs/noctalia-backlog.md); do not debug the bridge for this
  symptom, and bind a workaround key only if the owner asks.
- `theme_mode_changed` and startup hooks submit atomic requests; `noctalia-theme.path`
  drives a finite `Type=exec` worker. `Type=oneshot` deadlocks HM unit switching:
  sd-switch waits for worker completion while the worker waits for HM. Exec startup
  readiness must precede that wait. Normal activation asynchronously ensures the
  path watcher is started after reload; do not restart a worker mid-activation.
- Worker reads `theme-mode-get`; it never writes a mode or portal preference back.
  It requests native `templates-apply` after HM activation so Noctalia owns preference sync.
- Stylix's GNOME target is disabled: it writes `default` for light mode and would fight
  Noctalia. Static app fonts are preserved explicitly; do not reintroduce an HM-managed
  `org/gnome/desktop/interface.color-scheme` key.
- Normal HM activation and the worker share the canonical persistent
  `${config.xdg.stateHome}/noctalia/theme-activation.lock`; the worker gets its path
  explicitly. Both also hold the old runtime lock, when available, to serialize
  with older generations during upgrade/rollback. Always take state before runtime.
- HM's system unit can run before login: never create `/run/user/$UID`. Defer theme
  requests when runtime is missing, and guard overview/user-bus calls until a bus
  exists. Normal activation invalidates only the applied-generation cache; startup
  must reapply the mode even when the previous cache had the same generation/mode.
  Never erase GUI settings to recover activation. Warm activation, fresh Nu/paste
  and pre-session activation after a user reboot passed on 2026-10-23; keep the
  readiness and pre-session regression probes when changing this temporary bridge.
- `NOCTALIA_THEME_BRIDGE_ACTIVE` suppresses recursive hooks/locking in the worker's child activation.
- Noctalia config and shell/bridge units must be identical across dark/light generations
  (`checks.x86_64-linux.noctalia-theme-invariants` enforces this).
- Neither system nor HM Darkman module is imported. Old files remain rollback-only.
- Ghostty, GTK3/GTK4 and Qt use Noctalia's built-in templates; Vicinae consumes a
  reviewed pinned community template, as does Zed. Other apps migrate individually.
- Keep Ghostty's main config declarative with literal `theme = noctalia`, so the shipped
  apply hook skips rewriting its read-only symlink. Never manage `themes/noctalia` as
  `home.file`; it is a separate writable runtime output.
- `noctalia/ghostty.nix` prepares legacy read-only theme output before linkGeneration,
  backing up once without modifying symlink/hardlink targets. The pinned apply hook and
  template rendering are tested with a fake reload script, never real terminal signals.

- `noctalia/gtk.nix` disables Stylix's GTK target, preserves fonts/icons/cursors and
  packages adw-gtk3. Do not reintroduce managed gtk-theme/color-scheme dconf keys.
- Keep both GTK CSS entrypoints declarative with the literal Noctalia import. Only
  `noctalia.css` is writable; the Go preparer seeds valid placeholders for
  both versions before linkGeneration. Never register runtime CSS as home.file.
- Disabling the Stylix GTK target removes its flattened fixed theme/Flatpak pin.
  Native GTK is covered; sandboxed-app integration remains separate.
- Keep built-in template enablement declarative; upstream GTK undo hooks try to edit
  managed gtk.css. Roll back through Nix, not GUI template undo.
- Newer Stylix gates cursor projection with each target. Native GTK/Xresources
  modules disable those color targets, so keep cursor settings explicit there via
  config.stylix.cursor. The theme invariants must continue checking cursor retention.

- `noctalia/qt.nix` owns Qt5ct/Qt6ct main configs; keep them declarative and select
  custom_palette with the separate writable Noctalia color path. Fusion honors
  QPalette; reintroducing Kvantum can bypass these colors.
- System Qt owns plugin installation/environment. Qt6ct accepts the existing qt5ct
  alias, tested using real offscreen Qt5/Qt6 probes. Do not add a competing env owner.
- The stock Qt template has no reload hook. Do not infer live reload from startup
  tests or expect Vicinae's independently managed theme to follow generic Qt colors.

- `noctalia/zed.nix` consumes the pinned community family verbatim and registers
  only Zed, not Gram. Keep opaque Noctalia Light/Dark selectors in native system mode.
  Disable Stylix's Zed target while preserving its font sizes/families explicitly.
- Preserve Zed's mutable HM settings merger; it owns theme/fonts but retains unrelated
  preferences. Only the separate runtime family is writable by Noctalia; no settings
  post-hook or custom reload process. Shared/Darwin Zed configuration is unaffected.

- `noctalia/zen-browser.nix` consumes upstream community CSS but must NOT run its
  apply.sh: it writes through Nix symlinks and scans old/backup profiles/user.js.
  Keep imports declarative in `.zen/default`; render separate persistent state CSS.
  Do not enable a duplicate Zen community catalog entry via GUI; its hook is unsafe.
- Enable toolkit.legacyUserProfileCustomizations.stylesheets via package policies,
  not privileged devtools or user.js. Keep the profile-aware launcher on the module's
  configured package so policies are actually bundled; raw flake packages bypass it.
- Zen may require restart for palette replacement; no browser restart automation.
  The shared/Darwin browser module is separate. Non-color new-tab sizing is retained.

- `noctalia/vscode.nix` installs the official pinned Noctalia VSIX declaratively.
  Only its theme JSON points to writable XDG state; never let templates write through
  the Nix-managed extension directory. Keep manifest/icon unchanged and settings managed.
- The upstream VS Code theme is single vs-dark even with light palette data. Document
  that limitation; don't fork the community template/manifest to hide it. Auto theme
  selection/updates are disabled; other extensions can still be installed manually.
- The VS Code module, not packages.nix, installs the app. Do not enable a duplicate
  community catalog entry using upstream's versioned mutable extension paths.

- `noctalia/lazygit.nix` uses the pinned community YAML with native LG_CONFIG_FILE
  layering (base first, theme second), not its config-rewriting apply.sh. Keep an
  empty gui map if needed so the managed base exists; runtime YAML stays separate.
- The package wrapper sets only a default file list, works with the unchanged Nu `lg`
  function and honors explicit native overrides. Don't add a global shell env owner,
  merge script or restart daemon. Never enable the duplicate community hook via GUI.
- PTY tests launch only isolated fixture repos, checking real RGB colors and config
  layering; they don't operate on the user's repository or prove live hot reload.

- `noctalia/fzf.nix` registers the upstream Bash snippet, not a custom Nu theme.
  `fzf-package.nix` sources it inside each child invocation, leaving parent options
  and keybindings alone. Keep programs.fzf.enable false; enabling it adds integrations.
- Shared packages reference programs.fzf.package; Darwin's default package remains
  unchanged. The NixOS wrapper preserves man pages and reads current XDG config.
- Existing FZF_DEFAULT_OPTS/options files and explicit CLI flags retain native
  precedence. New pickers read new colors; already-running pickers are not mutated.
  No Fish universal variables, shell eval hooks or custom color generators.

- `umbriel/default.nix` registers the upstream community Umbriel TOML template as a
  native user template rendering a writable `noctalia.toml` include. Never replace
  the whole managed compositor config with a color template; run its apply.sh only
  against isolated fixtures, never the managed output.
- Keep only layout/flags/bindings/rules in the managed Umbriel config, with colors in
  the runtime include. Never restart Umbriel or change border width, gaps,
  transparency or overview behavior as a theming side effect.

- Nushell has no entry in the pinned catalogs: `noctalia/nushell.nuon` is a small
  data-only input to Noctalia's native renderer, not a custom generator/service.
  It alone owns runtime nushell/theme.nuon; never restore bridge file copying.
- `noctalia/nushell-theme.nu` retains the mtime/pre-prompt reader, honors XDG state,
  preserves colors through partial/missing reads and advances cache only on success.
  Keep unrelated hooks/keybindings/shared/Darwin config unchanged; no source/eval of
  generated data. Old static light/dark NUON and env-stage copying are removed.

- `noctalia/starship.nix` composes the managed base with the verbatim built-in palette
  as a native input. STARSHIP_CONFIG points to a separate writable full runtime config
  because Starship has no include. No upstream config-writing hook/process scan.
- Preserve prompt format/modules and integration. Session and Nu env pointers must
  agree; open a fresh Nu session after migration. Keep runtime palette names out of
  the declarative base's palettes table to avoid duplicate TOML definitions.
- SwayOSD replacement is functional, not cosmetic: `noctalia/osd.nix` now selects
  native volume/brightness OSD and caps output at 100%. Don't alter Framework audio
  init/brightness DDC as incidental cleanup.

- `noctalia/btop.nix` uses the shipped btop template and fixed `noctalia` selector.
  Only the separate theme is writable; preserve the 1000ms update rate/default keys.
  Native SIGUSR2 reload is used by upstream. Unit hook tests mock pgrep/pkill; real
  reload tests may signal only their own sandbox child, never live user btop processes.

- `noctalia/emacs.nix` affects only Home Manager's plain-Emacs final package.
  Doom/Spacemacs wrappers bypass it and keep personal init/themes. Don't rewrite
  those profiles or assume an emacsclient daemon exists. Use the shipped theme
  at XDG state with startup loading, no global client hook.
- Preserve Emacs font/opacity source expressions. Batch tests prove Lisp/colors,
  not GUI font resolution. The upstream theme includes Org preferences; don't
  claim a color-only change or silently fork its settings.
- Lock/authentication policy remains independent of cosmetic theme work. Swaylock's
  fingerprint/lid-aware PAM is rollback-only; active routes are native. No real
  lock/suspend/authentication probes as the agent.

- Dormant Blender/Forge/gdu/gedit/Vencord/KDE generators are disabled in stylix.nix
  after package/config audit. Don't re-enable a global KDE palette/env overlay in
  this Umbriel/qtct setup by default. Keep native fonts/cursor/icons/Qt settings.
- Xresources is retained for installed xterm; `noctalia/xresources.nix` renders
  native color data, with static fonts/cursor and an include in the managed main.
  The xrdb merge hook is display-guarded; tests use only their own headless X server.
  Existing X11 windows may retain startup colors. Don't merge into a user display
  during preparation or call this existing-window hot reload.
- GTKSourceView retains the legacy stylix scheme ID (saved Gedit selection exists),
  but native Noctalia renders colors using the pinned upstream XML definitions.
  Keep syntax style definitions/lookup compatibility; don't rewrite app preferences.
  Out-of-store links expose one mutable XML; native v4/v5 manager tests are headless,
  not proof of GUI or v2/v3 behavior. Other selected schemes remain unchanged.
- Don't delete swaylock as an unused-file cleanup without review.
  Removing a declared env value doesn't rewrite old processes' inherited environment.

- Native password PAM and manual password/fingerprint passed; keyboard suspend and
  lid sleep/wake passed. Native-idle deployment and automatic sleep/key-wake are
  accepted. Live Caffeine/audio acquisition, native recognition and release passed;
  Caffeine-only six-minute idle suppression and release passed on the updated stack
  on 2026-10-23 (all three native actions suppressed, user confirms screen stayed on/
  unlocked). Independent full-duration audio suppression also passed that day,
  with no Caffeine and all three callbacks suppressed. The user's Mod+Shift+S
  guarded-suspend attempt produced Suspend Blocked while audio held sleep:block,
  without observed lock/sleep; user pause/release then passed at 14:56:45. This is
  the helper veto, not raw logind/all-panel enforcement. Reader-unavailable recovery,
  external outputs and separate power-button interaction are owner-deferred to
  [the backlog](../../docs/noctalia-backlog.md) (2026-10-23). Revisit on a relevant
  issue/request; do not repeatedly schedule them as mandatory next steps for ordinary
  cleanup. Deferred is not passed or full security acceptance; fallback/auth/policy
  retirement still needs separate explicit review.
  Native idle owns 300s lock, 305s screen_off/restore and 310s lock_and_suspend, with
  fade=0 and locked_timeout=0 to preserve elapsed timings. Keep swayidle disabled;
  do not introduce dummy hooks, a second scheduler or its old package patch.
- Native ScreenSaverService tracks logind BlockInhibited for the audio watcher;
  IdleManager also respects screensaver/Wayland inhibition and Caffeine. Preserve
  audio watcher, root fingerprint/lid management, tuned and lid holdoff. Source
  review does not replace live audio/Caffeine tests.
- Share desktop-tools/safe-suspend-package.nix across keyboard/native power callers and use
  its absolute store executable, not a bare profile command: restricted service
  PATH caused a real 310s command-not-found failure. Native lock-and-suspend uses
  the absolute --require-lock backend, which fails closed without a positive lock
  hint. Manual calls retain blocker/logind behavior. Never bypass inhibitors or
  mutate lock/power/fingerprint state as an agent.
- A strict-context native policy patch prevents plain-suspend's stale skip-lock flag
  from bypassing configured protection. Panel/native power uses lock-and-suspend/
  guarded helper. Keep swaylock/PAM installed only as rollback until acceptance.
- The upstream comment claiming fprint PAM filtering is stale; don't rely on it.
  Patch exact context (--fuzz=0); fingerprints are separately native D-Bus. Preserve
  TTY/login/sudo/polkit stacks and review account/fingerprint semantics before cutover.
  Never run real authentication, lock, fingerprint or suspend tests as the agent.

### Umbriel session
- Owner request (2026-11-07) superseded the 2026-10-23 keep-both decision: Niri was
  removed and Umbriel is the sole/default Greeter session. Bindings live directly in
  `umbriel/bindings.nix` (converted in `binds.nix`); do not re-add Niri or an
  alternative source of truth without an explicit request. See docs/umbriel-trial.md.
- Session/basic smoke and native Alt+Tab were user-confirmed during the trial, not
  full lock/input/portal/power coverage. Passive checks found valid config reload
  with original service start times.
- Shared topbar UI can be discussed next; existing behavior stays unless the owner
  requests a change. No UI redesign follows implicitly.
- Keybinding-referencing checks read `programs.umbriel.settings.keybinds` (Umbriel
  actions are plain strings, e.g. `"spawn /nix/store/…/bin/safe-suspend"`). Session
  helper binaries (safe-suspend, brightness-ctl, toggle-abm) live in
  `desktop-tools/`.

### Overview bar (revealed behind the workspace)
- Owner request (2026-11-14) superseded the 2026-10-23 floating-bar look. The bar only
  shows in the Umbriel overview and is styled as revealed behind the workspace: opaque
  black `background_fill`, `margin_edge`/`margin_ends` 0 (flush with the top and side
  screen edges), `radius` 0 with bottom-only per-corner radii taken from Umbriel's
  `appearance.corner_radius` and `concave_edge_corners` true: the native inner-edge
  concavity mode makes those bottom corners concave with the same radius — inverse
  fillets mirroring the screen's rounded top corners, no plain rounding and no
  S-curve notch mode confusion (flush bar + full length selects it automatically), no outline border
  (`border_width` 0) and fixed light text `#cdd6f4` for widgets, highlights and battery
  warnings so both theme modes stay readable on black. Designer polish: the sysmon
  trio uses a muted `#a6adc8` base that brightens to `#cdd6f4` via `highlight_color`
  under load, battery warnings use Catppuccin red `#f38ba8` so the state breaks the
  scheme, and network/Bluetooth are icons-only. Thickness 34, 16px inner
  padding (matching the corner radius) and 12px widget spacing stay.
- bar-background-color.patch adds an optional declarative `background_fill` ColorSpec:
  upstream hardcodes the bar background to the theme Surface role. Keep the paint
  helper over both fill sites and strict `--fuzz=0` application on input bumps.
- bar-ipc-edge-slide.patch folds positive edge gaps into the native layer surface
  for IPC slides too. Keep reservation/panel math and visual/input geometry coherent;
  do not enable pointer/smart auto-hide to obtain this geometry or add a hot strip.
- Sysmon label_min_width is 48 for CPU/RAM and 56 for temperature: minima only, no
  clipping/hidden units/polling change. Preserve widgets/fonts/clock, widget_spacing 12,
  blur/shadow off and no additional effects.
- Motion-first follow-up changes only explicit manual IPC exit to 100ms ease-out;
  entrance stays 200ms. User accepted the bar/motion on 2026-10-23; tray context-menu
  anchoring remains a distinct reported issue. Native call/easing expressions are
  probed, but no asynchronous tweak is a strict compositor synchronization guarantee.
  Visual polish was kept out of motion and requested separately afterward.
- Placement follow-up moves notifications after clock in center, retaining clock
  anchor/order of other widgets/toast policy. tray-menu-click-anchor.patch passes
  parent-surface-local click coordinates through the native DBusmenu callback;
  don't add output offsets, floating margins or DPI scaling again. Late pointer
  leave can otherwise force a zero anchor. Legacy app-owned ContextMenu/grab/parent
  behavior stays unchanged. User confirmed bell/menu placement in Umbriel on
  2026-10-23, corroborated by config/healthy services; don't infer every app, drawer,
  submenu, output or compositor case from that. Native repro/probes alone aren't live proof.
- Both overview adapters and no-reserved-space policy stay. Strict patch application,
  432-case actual native before/after geometry and style probes cover configuration,
  not visual acceptance. Native package rebuild may restart Noctalia during user
  activation: never apply/restart while locked. See docs/noctalia-topbar.md.

### Native wallpaper/backdrop
- `noctalia/wallpaper.nix` enables native wallpaper with crop/1s fade, but disables
  Noctalia's separate backdrop. Umbriel keeps overview workspace wallpaper transparent:
  exactly one surface behind overview, never inside workspace previews. Enabling
  ordinary wallpaper plus a separate backdrop duplicates the image in workspaces.
- Native `started` and `theme_mode_changed` hooks call wallpaper-mode.sh, not the
  HM bridge. V5 directory modes do not immediately apply a fixed pair on mode change.
  The helper locks only its own runtime file, queries current resolved app mode
  under that lock (never trust stale event env), and uses bounded wallpaper-set IPC.
  It never waits for HM, builds/activates, writes mode/palette or restarts a service.
  Keep favorites path-only to avoid reverse palette/mode control. No rotation/poller.
- Native async hooks discard stdio: log selection/errors explicitly with bounded
  logger calls (tag noctalia-wallpaper-mode). Fail without guessing a mode/image;
  a later native startup/mode event reasserts the pair. No persistent retry service.
  Keep its registration/serialization/fake-IPC tests and the bridge non-ownership
  regression. Mode/image and shell-startup hooks passed during the user's unlocked
  rebuild on 2026-10-23; no shell restart on later mode changes. A fresh OS boot of
  this policy and external-output/reconnect appearance were not tested.
- Native Noctalia owns reconnects and wallpaper; the awww package/input and the
  legacy monitor-hotplug service were removed. Do not reintroduce either.
- No automatic process-kill hook. A Noctalia restart may briefly remove its wallpaper.

## Audio Gotchas

### Shell Volume Module
- Noctalia V5 uses its native audio service for the widget/control center.
- OSD sits at top_center (horizontal and vertical) with offset_y 50 (topbar 34 + 16),
  so it clears the topbar. Notifications use top_center with the same offset_y.
  Plain F1–F12 must reach apps; Framework Fn+Esc hardware Fn Lock selects media
  actions behind Fn. Don't emulate Fn in Umbriel or apply hid_apple fnmode to
  this AT keyboard. Existing external NuPhy mappings remain separate.
- Volume keys call native Noctalia IPC with 5% steps/mute. SwayOSD and the old
  volume cache producer/startup are removed; keep Framework pw-loopback init intact.
- Brightness still uses brightnessctl + async DDC. Only display calls native
  brightness-osd <actual%>; no second hardware adjustment. OSD failure must not
  block DDC, and internal control failure must not propagate stale values.
- Per-user brightness runtime state replaces shared /tmp paths. Tests mock all
  hardware; never test actual volume/brightness changes as the agent.
- The compatibility bridge must not restart retired SwayOSD/other native clients;
  remaining prebuilt consumers still need audit before bridge removal.

### Framework pw-loopback
- **Must start at session startup** for volume controls to work
- Without it, `wpctl set-volume` appears to work but doesn't change volume
- Configured in `umbriel/default.nix` autostart as the sole general.autostart entry

### Audio Keep-Alive (removed)
- Removed after fixing `tuned`'s `[audio] reset_controller = false` override (previously `tuned` reset `snd_hda_intel/parameters/power_save_controller` back to `Y` after boot).
- Routing silence through the default sink also kept `wireplumber`'s 48 kHz Framework speaker convolver DSP running 24/7 (~3.3% continuous CPU across PipeWire/WirePlumber).
- `audio-idle-inhibit.sh` now checks `[active]` count `> 0` instead of `> 2`.

### PipeWire Socket Activation
- `services.pipewire.socketActivation` (default on) enables `pipewire.socket` in the system generation. Don't enable it by hand with `systemctl --user enable pipewire.socket`.
- A unit or enablement link in `~/.config/systemd/user/` shadows the system unit. If it points into `/nix/store` and that path is later garbage-collected (e.g. after a PipeWire update), the unit dangles and PipeWire never starts.
- Symptoms: `wpctl status` reports "Could not connect to PipeWire", and `systemctl --user status pipewire.socket` shows `bad`.
- Check for dangling user units: `find ~/.config/systemd/user -xtype l`

### QEMU Audio (Android Emulator)
- QEMU requests ~2.7ms latency causing buffer underruns
- Affects **all audio** when emulator runs
- Fix: `pulse.rules` forces higher latency for QEMU
- `monitor.alsa.rules` only matches hardware, NOT app streams
- See: https://github.com/wwmm/easyeffects/issues/2406

## Android Emulator Gotchas

### AMD GPU (Radeon 890M)
Environment variables required (set via `systemd.user.sessionVariables`):
- `VK_ICD_FILENAMES` - Must point to system Vulkan ICD
- `RADV_DEBUG=zerovram` - Fixes gray screen on RDNA 3.5 (gfx1150)

**Important:** `home.sessionVariables` does NOT work for GUI apps launched via greetd.

### AVD Configuration
- Android Studio creates AVDs with `hw.gpu.mode=auto` (doesn't work)
- Run `configure-avd` after creating AVDs to fix:
  - Sets `hw.gpu.mode=host`
  - Disables quickboot (required for hardware GPU)

Configuration in `android/`

## Power Management

### Power Profile Access
```bash
cat /sys/firmware/acpi/platform_profile  # low-power, balanced, performance
tuned-adm active  # Check active profile
```
Existing tuned Framework profiles are retained; do not enable power-profiles-daemon alongside tuned.

### ABM Toggle
- `Mod+Shift+B` runs `toggle-abm`
- Level 0: Accurate colors (photo editing)
- Level 3: Power savings (battery)
- Custom ABM/Stay On popup controls are not ported to Noctalia; the keybind/service remains.

## Desktop Gotchas

### Noctalia V5
- Native C++ Noctalia via `inputs.noctalia`, pinned to the `v5.8.0` release tag
  (`102ad37`). Do not use V4 QML settings/plugins. Bump with
  `scripts/update-noctalia.sh`, which reruns the patch checks and restores the pin on failure.
- The lock-screen PAM service comes from upstream's `pam_service` meson option, set in
  `noctalia/default.nix` via `mesonFlags`. Do not reintroduce a PAM source patch.
- `checks.noctalia-bar-geometry` extracts whole definitions by matching braces from their
  signatures, so it survives moves within `bar.cpp`. Do not go back to text markers. It
  compares 432 before/after geometry cases with the IPC timing expressions.
- `programs.noctalia.checkConfig` validates TOML during builds. That does not guarantee
  custom palette JSON is runtime-valid: V5.3.0 also requires terminal color data.
  Prefer the shipped Catppuccin palette instead of an incomplete UI-only mapping.
- `noctalia-overview.service` bridges active Umbriel overview events to
  `bar-show`/`bar-hide`. Select by XDG_CURRENT_DESKTOP and its socket; never use a
  stale other-compositor socket. Umbriel subscribe keeps its write side open. Unit
  conditions use the OR socket check plus Wayland. Keep strict overview-only
  behavior, not smart-hide.
- The Noctalia `started` hook restarts that watcher after IPC is ready. It is also
  wanted by graphical-session.target and idempotently started after reloadSystemd:
  reconciliation can stop PartOf dependents while the shell's restart is cancelled,
  so the started hook alone cannot recover it. Never restart the shell to fix this.
- Noctalia owns notifications and system-battery warnings (20%, native 5%/2% escalation).
  Dunst and `battery-notifications` are not imported; keep those inactive while native
  warnings are enabled. The old full-charge toast is not retained. Other managers remain.
- `noctalia/battery-warning-no-spam.patch` (checked by `checks.<system>.noctalia-battery-warning`)
  stops the two upstream repeat sources: startup no longer repeats the configured low level
  (critical 5%/2% still notify), and charging/unknown charge states suppress without re-arming
  `firedLevel` because the Framework EC reports `discharging`/`unknown` while AC is online.
  The system battery additionally requires UPower's aggregate `OnBattery`. Never restore a
  re-arm-on-charging step or `.value_or(false)` on the charge state; re-arming belongs only to
  the charge rising past every alert point. The check mirrors the sdbus UPower header in
  `noctalia/battery-warning-stubs/`; keep it in sync with upstream on input bumps.
- GUI overrides in `~/.local/state/noctalia/settings.toml` take precedence over Nix config.
- V5 plugins use Luau; review compatibility before enabling community plugins.
- `noctalia/plugins.nix` exports only pinned Udiskie Manager and Lid Guard plugins.
  Storage settings remain in `storage.nix`; keep the udiskie automounter and disable
  plugin notifications to avoid duplicates. Mutable community source is disabled
  while the curated `nix-reviewed` path source owns these plugins.
- Caffeine blocks idle; Lid Guard blocks only lid events and must be toggled on manually.
  Its transient `noctalia-lid-guard.service` can survive a shell/plugin restart; stop it
  explicitly to restore normal lid handling. Never assume Caffeine alone covers lids.
- `desktop-tools/safe-suspend.sh` queries structured logind inhibitors, blocks on high-level
  sleep/block locks, and fails closed on query/parse errors. It never uses a bypass flag.
  `checks.x86_64-linux.safe-suspend` tests this with fake commands, not real suspend.
- Stale `wifi-off` topbar glyphs come from Noctalia's once-per-shell-start backend
  selection: a shell racing NetworkManager onto the system bus locks onto the fragile
  standalone wpa_supplicant fallback (see docs/noctalia-overview.md, "Network
  widget backend fallback"). Compare `noctalia msg wifi-status` with NM's
  `WirelessEnabled`; fix at runtime with `systemctl --user restart noctalia` while
  unlocked. Upstream commit `a893668` (>v5.4.1) makes the backend wait for NM; do not
  add a declarative ExecStartPre bus-wait — bump past that commit instead.
- See `docs/noctalia-overview.md` for troubleshooting and rollback.

### Luciole (file manager)
- `luciole.nix` imports the pinned upstream Home Manager module (`inputs.luciole`,
  `cachix` ref for noctalia.cachix.org). Never add `inputs.nixpkgs.follows`:
  the cached paths are built against the flake's own nixpkgs pin.
- `programs.luciole.enable` installs the app; settings are left unmanaged so GUI
  preferences stay writable in `settings.toml`. `services.gvfs.enable` lives in
  `hosts/framework/default.nix` for Trash and remote folders (the package
  wrapper only supplies the GIO modules).
- **Patched `gvfsd-metadata` memory/CPU issue (observed on `gvfs 1.62.0`,
  2026-12-23):** After launching Luciole and running bulk GIO file operations,
  `gvfs-metadata.service` burned ~81 min of user CPU and stayed pinned at
  ~489 MB anonymous RSS (`RssAnon`) for days while idle. Root cause in upstream
  `metadata/meta-daemon.c`: `emit_attribute_change()` linearly scans a `GList`
  (`dbus_notification_list`) per D-Bus request (`O(N^2)` under bulk
  `Set`/`Remove`/`Move` bursts, backing up the `gdbus` thread's glibc arenas),
  and the daemon never trims glibc arenas after bursts. Patched locally via
  `services.gvfs.package` in `hosts/framework/default.nix` using
  `hosts/framework/gvfs-metadata-hash-and-trim.patch` (replaces the list with a
  `GHashTable` and calls `malloc_trim(0)` after notifications drain and tree
  flushes; scoped to `services.gvfs.package` so nothing downstream rebuilds).
  Checked `GNOME/gvfs` `master` after `1.62.0` (no `metadata/` commits since
  `200df3fd` in Jul 2026); drop the patch once upstream ships a fix. Recovery if
  a journal ever corrupts: `systemctl --user restart gvfs-metadata.service` (and
  clear `~/.local/share/gvfs-metadata/*` if it loops).
- Luciole is not selected as the FileChooser portal backend: `umbriel/default.nix`
  owns `xdg.portal.config.umbriel` and keeps its routing invariant. Enabling it
  needs an explicit request and an `xdg.portal.extraPortals` entry in
  `modules/desktop/umbriel.nix`.

### Profile-sync-daemon (`profile-sync-daemon.nix`)
- Syncs browser profiles to tmpfs (faster I/O, less SSD writes)
- **Zen Browser support via overlay** (`overlays/profile-sync-daemon.nix`)
- Resync every hour, keeps 3 backup snapshots
- **Close browser before first activation**
- Check: `systemctl --user status psd`, `psd preview`

### Vicinae Configuration
- App and build helpers pinned by the `vicinae` flake input (v0.29.2).
- Framework imports `inputs.vicinae.homeManagerModules.default`; use `programs.vicinae`
  and its systemd integration. `Mod+Space` runs `vicinae toggle`.
- Use `theme.light`/`theme.dark` and `launcher_window`; layer_shell stays disabled.
- `noctalia/vicinae.nix` consumes the pinned community TOML/apply.sh, not a fork.
- Both mode selectors must remain "noctalia" so native theme-set rescans/reloads
  without taking the settings-write branch. Keep Papirus and the HM override wrapper.
- Only `~/.local/share/vicinae/themes/noctalia.toml` is runtime-writable; don't declare
  it as home.file/xdg.dataFile or regenerate static Stylix colors.
- Native community apply.sh owns reload. The compatibility bridge must not restart
  Vicinae; settings and service units remain identical across specialisations.
- The real theme parser probe for Vicinae 0.29 needs src/lib/common/include as well
  as the server include paths. Keep the upstream parser test when source layout moves.
- Zed, Zen Browser, VS Code, lazygit and fzf also have community templates in the pin;
  audit and reuse those individually rather than writing custom replacements.
- GTK/Papirus stays in `stylix.nix`; generic Qt palettes/main configs live in `noctalia/qt.nix`.
- Stylix's Vicinae target is disabled; Bluetooth remains disabled due to its prior
  Node.js/usocket build issue.

## Module Locations

| Module | Purpose |
|--------|---------|
| `umbriel/` | Compositor session (bindings, settings, session module) |
| `desktop-tools/` | brightness/DDC, ABM and guarded-suspend helpers |
| `noctalia/` | Native V5 shell, palettes and overview IPC bridge |
| `noctalia/theme.nix` | Runtime mode hooks and temporary app-theme adapter |
| `stylix.nix` | Theming with specializations |
| `android/` | Emulator environment variables |
| `1password-session/` | Lock 1Password's SSH keys on suspend (auto-lock stays off) |
| `1password-app.nix` | Launch the 1Password app in the initial user namespace (CLI integration requirement) |
| `battery-notifications/` | Legacy warning monitor (inactive; Noctalia owns alerts) |
| `profile-sync-daemon.nix` | Browser profile sync |
| `vicinae.nix` | Application launcher |
| `packages.nix` | User packages (GUI apps, dev tools) |
