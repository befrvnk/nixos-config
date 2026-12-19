# Noctalia deferred backlog

**Owner decision: 2026-10-23.** These follow-ups are low priority and deferred until
encountered in normal use or explicitly requested. They are not the immediate next
steps and do not block ordinary consolidation/cleanup that preserves existing
security and recovery behavior. Do not repeatedly ask the user to run these tests
just to advance the migration.

Deferred means **not tested/resolved**, not passed. No runtime policy changes are
implied. Keep the native PAM, TTY/password recovery and installed fallback files;
fallback/auth retirement still needs its own explicit review. If an actual unlock
failure or uncovered desktop is observed, reassess priority rather than treating an
active security problem as routine backlog.

## NOC-01: Password recovery with the fingerprint reader unavailable

- **Status:** Deferred; normal password and fingerprint unlock passed, but genuine
  reader-unavailable password recovery has not been user-tested.
- **Revisit when:** The reader is actually unavailable/unresponsive, password fallback
  has a problem, or the user requests this recovery test.
- **Scope:** Confirm password input/unlock and preserve the established TTY/password
  route. Do not manufacture a reader outage merely to clear this item. Agents must
  not authenticate, stop/claim/scan the reader, or restart a locked Noctalia.

## NOC-02: External-output, reconnect and resume coverage

- **Status:** Deferred; current internal-display observations do not certify every
  output, reconnect/hotplug, resume rendering or no-desktop-flash behavior.
- **Revisit when:** Using an external monitor/dock, encountering a reconnect/rendering
  issue, or explicitly requesting multi-output validation.
- **Scope:** User-observe lock coverage and recovery on each relevant output. Include
  native wallpaper/backdrop placement and the independent wallpaper-pair policy
  when relevant; shell startup/mode switching passed, but fresh-OS-boot/external
  visual coverage must not be inferred from that. Preserve the single native layer
  and transparent overview previews; do not restart a locked shell for diagnosis.

## NOC-03: Combined power-button/fingerprint-sensor wake interaction

- **Status:** Deferred, unresolved. Earlier combined-button/sensor attempts resumed
  quickly; keyboard-initiated sleep and later lid tests worked. Generic ACPI IRQ 9
  did not identify the wake source or establish fingerprint causality.
- **Revisit when:** The behavior recurs or the user needs this power-button path.
- **Scope:** User-operated, one-variable-at-a-time observation with saved work and
  timestamps; compare kernel/logind/native logs. Do not disable devices, fingerprint
  authentication, change wake/firmware/kernel policy, or bypass inhibitors on the
  strength of the old wake IRQ alone.

## NOC-04: Umbriel rendering and thermal comparison (user-led)

- **Status:** Resolved only as the trial's decision: Niri was removed on 2026-11-07
  and Umbriel is the sole/default session. The old Niri-side comparison advice no
  longer applies, but Umbriel-only rendering/thermal follow-ups remain open if the
  user reopens the topic.
- **Evidence limit:** Foreground Pi/tool UI drove its Ghostty client to about 6.25%
  gfx-engine busy time; a quiet background sample reduced that client to 0.59% and
  total GPU busy to 2%. A website animation added Zen load, but Gmail was effectively
  idle. This does not establish normal rendering efficiency or exonerate compositor
  frame pacing. See [recorded observations](umbriel-trial.md#fangpu-observation--diagnosis-not-a-tuning-change).
- **Revisit when:** The owner reports differences or requests diagnosis/optimization.
  A useful sample keeps workload, window sizes, refresh/scale and power state
  comparable, without the agent's foreground UI contaminating the quiet sample.
- **Scope:** Read-only telemetry first. No agent implicit clock,
  fan, refresh, acceleration, power or application/playback change. This is not a
  blocker for ordinary use or separately requested shared topbar UI work.

## NOC-05: Alt+Tab switcher does not focus the selected window (Umbriel)

- **Status:** Closed 2026-11-16. The pinned Noctalia commit `c1a7283` fixes it: Noctalia
  5.3.0 sent a legacy `msg` IPC request that Umbriel rejects, and upstream's typed action
  IPC (`48137bd`) replaces it. Live test passed. Not reported upstream, since the pin
  already contains the fix.
- **Reopen if:** Enter or releasing Alt stops focusing a window after a Noctalia or
  Umbriel bump.
- **Evidence:** See [Alt+Tab switcher notes](umbriel-alt-tab-switcher.md).
- **Workarounds** (`window-focus-last`, `window-focus-next`) are documented there but
  not applied.

## NOC-06: Noctalia theme-mode GUI controls have no effect (upstream)

- **Status:** Deferred, owner decision 2026-12-01. Observed on the 5.6.0 pin
  (`cachix` @ `65ad12f`, 5.6.0 + 101): the Settings theme-mode segmented
  control and the control-center dark-mode pill were inert. Clicks produce config reloads but never write
  `[theme].mode` to `~/.local/state/noctalia/settings.toml`, never change the
  resolved mode and never fire `theme_mode_changed`. Not reported upstream yet.
- **Evidence:** Upstream defect, not the bridge or the Go migration. Ten days of
  journal (2026-11-21 to 12-01, including the pre-migration Python bridge) show zero
  toggle-driven template applications — the break predates the migration. Every GUI
  write path was traced in the pinned source (control-center `cycleMode` wiring,
  Settings segmented `setSettingOverride` chain) and is sound. The full pipeline is
  verified working: `noctalia msg theme-mode-set light` (2026-12-01) wrote the
  override, applied native templates, fired both `theme_mode_changed` commands and
  drove the Go bridge through a clean light specialisation activation; restored to
  `auto` afterwards.
- **Workaround:** `noctalia msg theme-mode-toggle` or `theme-mode-set
  light|dark|auto`. The owner is not actively using the switch; no keybind is bound.
  Do not bind one unless requested.
- **Revisit when:** A Noctalia bump includes a fix (bump with
  `scripts/update-noctalia.sh`), or the owner starts using the GUI switch. On a
  bump: click the control once, confirm `[theme].mode` lands in settings.toml and
  apps follow, then remove this entry. If a transient error message ever appears in
  the Settings window on click (the write path surfaces rejections), record its
  text — it localizes the upstream defect for a precise report.

## Already verified — not backlog work

Independent full-duration Caffeine and Audio Playback idle suppression, the guarded
manual suspend veto with audio held, and both inhibitor releases passed on the
updated stack. See [inhibition evidence and recovery boundaries](noctalia-lockscreen-migration.md#updated-stack-extended-inhibition-validation-2026-10-23).

The independent native wallpaper startup/mode policy is accepted in
[the wallpaper guide](noctalia-overview.md#independent-native-wallpaper-pair-policy-startupmode-accepted).

Implementation history and ordinary cleanup planning remain in the
[consolidation plan](noctalia-consolidation-plan.md). This backlog does not downgrade
unrelated cache-provenance/security follow-ups or authorize automatic fallback,
bridge, specialisation or policy removal.
