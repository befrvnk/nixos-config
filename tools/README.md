# Go runtime tools

Runtime helpers, event-driven watchers, and CLI/CI tools (`umbriel-power-mode`,
`audio-idle-inhibit`, `bluetooth-auto-on-ac`, `fprintd-lid-monitor`,
`power-profile-auto-switch`, `spotify-suspend-handler`,
`1password-lock-on-suspend`, `brightness-ctl`, `safe-suspend`,
`r2-cache-publish`, `r2-cache-gc`, `gh-commit-branch`, `falcon-report`),
plus build-time Noctalia C++ probe extractors (`extract-bar-geometry`,
`extract-tray-anchor`), desktop session/greeter checks
(`check-noctalia-greeter`, `check-umbriel-session`), and the Noctalia overview
verification suite (`check-noctalia-overview`). All repository runtime tools and
build-time verification checks now run in Go (with small C probes for
`libxkbcommon` / `libgtksourceview` / Qt / Vicinae).

## Layout

- `cmd/<tool>/` — one main per binary
- `<tool>/` — package, tests and `testdata/` (fixtures + golden files)

## Golden and conformance gates

Two mechanisms pin a Go port to its former Python behavior, chosen by
shape:

- **Golden files** (statusline): captured from the Python script with
  `GIT_PATH=/nonexistent` inside a directory whose basename is
  `golden-cwd`. The script was removed after the port was confirmed live,
  so the goldens are now the sole reference; new fixtures assert against
  them directly.
- **Live conformance checks** (theme-output preparer): while both
  implementations existed, a Nix check replayed identical scenario trees
  through the Python script and the Go binary and diffed stdout, exit
  codes and the resulting file trees; the harness was retired together
  with the `.py` after live confirmation, its branches folded into the
  Go tests.

`checks.<system>.runtime-tools` builds the module and runs `go test`.
The overview tests bind real Unix sockets using relative paths inside their
temporary directories so long Nix build paths do not count toward the socket
address length limit.

## Deliberate deviations

The Python script crashed with a traceback on payloads with `null` for
`model`, `context_window`, or non-numeric token values. The Go port renders
defaults instead; such payloads never occur from Claude Code.
