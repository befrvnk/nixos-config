# Go runtime tools

Runtime helpers that execute on user machines, ported from Python. The
config verification suite (`test_*.py`) stays in Python: Go owns what runs,
Python owns what verifies.

## Layout

- `cmd/<tool>/` — one main per binary
- `<tool>/` — package, tests and `testdata/` (fixtures + golden files)

## Golden files

`testdata/golden/*.out` pin each Go port byte-for-byte to its former Python
implementation. They were captured with `GIT_PATH=/nonexistent` inside a
directory whose basename is `golden-cwd`:

```bash
tmp=$(mktemp -d) && mkdir "$tmp/golden-cwd" && cd "$tmp/golden-cwd"
for f in /path/to/repo/tools/statusline/testdata/input/*.json; do
  GIT_PATH=/nonexistent python3 \
    /path/to/repo/home-manager/shared/claude-code/statusline.py \
    < "$f" > "/path/to/repo/tools/statusline/testdata/golden/$(basename "$f").out"
done
```

Two checks enforce them in CI:

- `runtime-tools` — building the package runs `go test`, asserting
  Go output == golden.
- `runtime-tools-statusline-conformance` — runs the Python script on the
  same fixtures, asserting Python output == golden. Both passing means
  Go == Python transitively. It is removed together with the `.py` file
  once the Go binary is confirmed live on the hosts.

## Deliberate deviations

The Python script crashed with a traceback on payloads with `null` for
`model`, `context_window`, or non-numeric token values. The Go port renders
defaults instead; such payloads never occur from Claude Code.
