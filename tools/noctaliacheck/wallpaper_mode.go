package noctaliacheck

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

type wallpaperPolicy struct {
	Hooks struct {
		Started          []string `json:"started"`
		ThemeModeChanged []string `json:"theme_mode_changed"`
	} `json:"hooks"`
	Script     string            `json:"script"`
	Wallpapers map[string]string `json:"wallpapers"`
	UserUnits  []string          `json:"userUnits"`
}

type wallpaperFixture struct {
	root         string
	runtimeDir   string
	callsPath    string
	modePath     string
	journalPath  string
	scriptPath   string
	fakeNoctalia string
	fakeLogger   string
	actualLogger string
	source       string
	bashPath     string
	policy       wallpaperPolicy
	baseEnv      map[string]string
}

func newWallpaperFixture() (*wallpaperFixture, error) {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp("", "wp-mode-*")
	if err != nil {
		return nil, err
	}
	runtime := filepath.Join(root, "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	raw, err := os.ReadFile(os.Getenv("NOCTALIA_WALLPAPER_POLICY"))
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	var policy wallpaperPolicy
	if err := json.Unmarshal(raw, &policy); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	modePath := filepath.Join(root, "mode")
	if err := os.WriteFile(modePath, []byte("light"), 0o644); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	fakeNoctalia := filepath.Join(root, "noctalia")
	fakeNoctaliaBody := fmt.Sprintf(`#!%s
set -euo pipefail
(IFS=$'\x1f'; printf '%%s\n' "$*") >> "$FAKE_CALLS"
if [ "$#" -eq 2 ] && [ "$1" = "msg" ] && [ "$2" = "theme-mode-get" ]; then
  if [ -n "${FAKE_QUERY_DELAY:-}" ]; then sleep "$FAKE_QUERY_DELAY"; fi
  cat "$FAKE_MODE"
  printf '\n'
  exit "${FAKE_QUERY_STATUS:-0}"
fi
if [ "$#" -eq 3 ] && [ "$1" = "msg" ] && [ "$2" = "wallpaper-set" ]; then
  if [ -n "${FAKE_ENTERED:-}" ]; then
    touch "$FAKE_ENTERED"
    while [ ! -e "$FAKE_RELEASE" ]; do sleep 0.01; done
  fi
  if [ -n "${FAKE_SET_DELAY:-}" ]; then sleep "$FAKE_SET_DELAY"; fi
  printf '%%s\n' "${FAKE_REPLY-ok}"
  exit "${FAKE_SET_STATUS:-0}"
fi
printf 'Unexpected IPC: %%s\n' "$*" >&2
exit 1
`, bashPath)
	if err := os.WriteFile(fakeNoctalia, []byte(fakeNoctaliaBody), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	fakeLogger := filepath.Join(root, "logger")
	if err := os.WriteFile(fakeLogger, []byte(fmt.Sprintf("#!%s\nprintf '%%s\\n' \"$*\" >> \"$FAKE_LOG\"\n", bashPath)), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	srcBytes, err := os.ReadFile(policy.Script)
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	source := string(srcBytes)
	actualNoctalia := os.Getenv("NOCTALIA_BIN")
	if !strings.Contains(source, actualNoctalia) {
		os.RemoveAll(root)
		return nil, fmt.Errorf("wallpaper script missing %q", actualNoctalia)
	}
	source = strings.ReplaceAll(source, actualNoctalia, fakeNoctalia)
	actualLogger := filepath.Join(os.Getenv("ACTIVATION_UTIL_LINUX"), "bin/logger")
	if !strings.Contains(source, actualLogger) {
		os.RemoveAll(root)
		return nil, fmt.Errorf("wallpaper script missing %q", actualLogger)
	}
	source = strings.ReplaceAll(source, actualLogger, fakeLogger)
	scriptPath := filepath.Join(root, "hook.sh")
	if err := os.WriteFile(scriptPath, []byte(source), 0o644); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	calls := filepath.Join(root, "calls.log")
	journal := filepath.Join(root, "journal")
	return &wallpaperFixture{
		root:         root,
		runtimeDir:   runtime,
		callsPath:    calls,
		modePath:     modePath,
		journalPath:  journal,
		scriptPath:   scriptPath,
		fakeNoctalia: fakeNoctalia,
		fakeLogger:   fakeLogger,
		actualLogger: actualLogger,
		source:       source,
		bashPath:     bashPath,
		policy:       policy,
		baseEnv: map[string]string{
			"XDG_RUNTIME_DIR": runtime,
			"FAKE_CALLS":      calls,
			"FAKE_MODE":       modePath,
			"FAKE_LOG":        journal,
		},
	}, nil
}

func (f *wallpaperFixture) close() { os.RemoveAll(f.root) }

func (f *wallpaperFixture) env(extra map[string]string) []string {
	merged := make(map[string]string, len(f.baseEnv)+len(extra))
	for k, v := range f.baseEnv {
		merged[k] = v
	}
	for k, v := range extra {
		merged[k] = v
	}
	return cloneEnv([]string{"BASH_ENV", "ENV"}, nil, merged)
}

func (f *wallpaperFixture) run(extra map[string]string) (string, string, int, error) {
	return runCmd(10*time.Second, f.bashPath, []string{f.scriptPath}, f.env(extra), "", "")
}

func (f *wallpaperFixture) commands() [][]string {
	b, err := os.ReadFile(f.callsPath)
	if err != nil {
		return nil
	}
	lines := splitLines(string(b))
	out := make([][]string, len(lines))
	for i, line := range lines {
		out[i] = strings.Split(line, "\x1f")
	}
	return out
}

func (f *wallpaperFixture) journal() string {
	b, _ := os.ReadFile(f.journalPath)
	return string(b)
}

func runWallpaperMode() error {
	// 1. Light and dark select exact existing images.
	{
		f, err := newWallpaperFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, mode := range []string{"light", "dark"} {
			if err := os.WriteFile(f.modePath, []byte(mode), 0o644); err != nil {
				return err
			}
			_, stderr, code, err := f.run(nil)
			if err != nil || code != 0 {
				return fmt.Errorf("mode %s failed (%d, %v): %s", mode, code, err, stderr)
			}
			cmds := f.commands()
			if len(cmds) < 2 || !slices.Equal(cmds[len(cmds)-2], []string{"msg", "theme-mode-get"}) ||
				!slices.Equal(cmds[len(cmds)-1], []string{"msg", "wallpaper-set", f.policy.Wallpapers[mode]}) {
				return fmt.Errorf("mode %s commands mismatch: %v", mode, cmds)
			}
			if !isRegularFile(f.policy.Wallpapers[mode]) {
				return fmt.Errorf("wallpaper missing: %s", f.policy.Wallpapers[mode])
			}
			if !strings.Contains(f.journal(), fmt.Sprintf("Selected %s wallpaper via native hook", mode)) {
				return fmt.Errorf("journal missing selection message for %s: %s", mode, f.journal())
			}
		}
	}

	// 2. Stale event mode ignored in favor of resolved mode.
	{
		f, err := newWallpaperFixture()
		if err != nil {
			return err
		}
		defer f.close()
		_, stderr, code, err := f.run(map[string]string{"NOCTALIA_THEME_MODE": "dark", "NOCTALIA_THEME_MODE_CONFIGURED": "auto"})
		if err != nil || code != 0 {
			return fmt.Errorf("stale event test failed (%d, %v): %s", code, err, stderr)
		}
		cmds := f.commands()
		if len(cmds) == 0 || !slices.Equal(cmds[len(cmds)-1], []string{"msg", "wallpaper-set", f.policy.Wallpapers["light"]}) {
			return fmt.Errorf("stale mode leaked: %v", cmds)
		}
	}

	// 3. Invalid unresolved or empty mode never sets wallpaper.
	{
		f, err := newWallpaperFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, mode := range []string{"auto", "invalid", "", "error: not ready"} {
			if err := os.WriteFile(f.modePath, []byte(mode), 0o644); err != nil {
				return err
			}
			_, stderr, code, err := f.run(nil)
			if err != nil || code == 0 || !strings.Contains(stderr, "Invalid resolved") {
				return fmt.Errorf("invalid mode %q not rejected: code=%d err=%v stderr=%q", mode, code, err, stderr)
			}
		}
		for _, c := range f.commands() {
			if !slices.Equal(c, []string{"msg", "theme-mode-get"}) {
				return fmt.Errorf("invalid mode invoked setter: %v", c)
			}
		}
	}

	// 4. Query failure does not select default image.
	{
		f, err := newWallpaperFixture()
		if err != nil {
			return err
		}
		defer f.close()
		_, _, code, err := f.run(map[string]string{"FAKE_QUERY_STATUS": "1"})
		if err != nil || code == 0 || len(f.commands()) != 1 {
			return fmt.Errorf("query failure mismatch: code=%d err=%v cmds=%v", code, err, f.commands())
		}
	}

	// 5. Error/empty/unexpected set reply fails even with zero status.
	{
		f, err := newWallpaperFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, reply := range []string{"error: unavailable", "", "unexpected"} {
			_, stderr, code, err := f.run(map[string]string{"FAKE_REPLY": reply})
			if err != nil || code == 0 || !strings.Contains(stderr, "Native wallpaper selection failed") ||
				!strings.Contains(f.journal(), "Native wallpaper selection failed") {
				return fmt.Errorf("bad reply %q not rejected: code=%d err=%v stderr=%q", reply, code, err, stderr)
			}
		}
	}

	// 6. Set command failure is not hidden.
	{
		f, err := newWallpaperFixture()
		if err != nil {
			return err
		}
		defer f.close()
		_, _, code, err := f.run(map[string]string{"FAKE_SET_STATUS": "1"})
		if err != nil || code == 0 {
			return fmt.Errorf("set failure was hidden: code=%d err=%v", code, err)
		}
	}

	// 7. Missing/empty runtime never creates dir or calls IPC.
	{
		f, err := newWallpaperFixture()
		if err != nil {
			return err
		}
		defer f.close()
		missing := filepath.Join(f.root, "missing-runtime")
		for _, rt := range []string{"", missing} {
			_, _, code, err := f.run(map[string]string{"XDG_RUNTIME_DIR": rt})
			if err != nil || code == 0 {
				return fmt.Errorf("missing runtime %q unexpectedly succeeded", rt)
			}
		}
		if _, err := os.Stat(missing); err == nil {
			return fmt.Errorf("missing runtime dir was created")
		}
		if len(f.commands()) != 0 {
			return fmt.Errorf("missing runtime invoked IPC: %v", f.commands())
		}
	}

	// 8. Same-mode startup reasserts pair; both hooks share script.
	{
		f, err := newWallpaperFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for range 2 {
			_, stderr, code, err := f.run(nil)
			if err != nil || code != 0 {
				return fmt.Errorf("repeat run failed (%d, %v): %s", code, err, stderr)
			}
		}
		if len(f.commands()) != 4 {
			return fmt.Errorf("expected 4 IPC calls on repeat run, got %d", len(f.commands()))
		}
		entries, err := os.ReadDir(f.runtimeDir)
		if err != nil || len(entries) != 1 || entries[0].Name() != "noctalia-wallpaper-mode.lock" {
			return fmt.Errorf("unexpected runtime entries: %v (%v)", entries, err)
		}
		if !slices.Contains(f.policy.Hooks.Started, f.policy.Script) ||
			!slices.Equal(f.policy.Hooks.ThemeModeChanged, []string{f.policy.Script}) {
			return fmt.Errorf("hook wiring mismatch: %+v", f.policy.Hooks)
		}
		for _, u := range f.policy.UserUnits {
			if strings.Contains(u, "noctalia-wallpaper") || strings.Contains(u, "noctalia-theme") {
				return fmt.Errorf("legacy user unit present: %s", u)
			}
		}
	}

	// 9. Query timeout is bounded.
	{
		f, err := newWallpaperFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := os.WriteFile(f.scriptPath, []byte(strings.ReplaceAll(f.source, "timeout 10s", "timeout 0.05s")), 0o644); err != nil {
			return err
		}
		_, stderr, code, err := f.run(map[string]string{"FAKE_QUERY_DELAY": "2"})
		if err != nil || code != 124 {
			return fmt.Errorf("query timeout exit=%d err=%v want 124: %s", code, err, stderr)
		}
		if !strings.Contains(f.journal(), "Wallpaper hook failed (exit 124)") {
			return fmt.Errorf("journal missing exit 124: %s", f.journal())
		}
		for _, c := range f.commands() {
			if len(c) >= 2 && c[0] == "msg" && c[1] == "wallpaper-set" {
				return fmt.Errorf("query timeout invoked setter: %v", c)
			}
		}
	}

	// 10. Set timeout is bounded.
	{
		f, err := newWallpaperFixture()
		if err != nil {
			return err
		}
		defer f.close()
		if err := os.WriteFile(f.scriptPath, []byte(strings.ReplaceAll(f.source, "timeout 30s", "timeout 0.05s")), 0o644); err != nil {
			return err
		}
		_, stderr, code, err := f.run(map[string]string{"FAKE_SET_DELAY": "2"})
		if err != nil || code != 124 {
			return fmt.Errorf("set timeout exit=%d err=%v want 124: %s", code, err, stderr)
		}
	}

	// 11. Overlapping hooks query under lock and finish with current mode.
	{
		f, err := newWallpaperFixture()
		if err != nil {
			return err
		}
		defer f.close()
		entered := filepath.Join(f.root, "entered")
		release := filepath.Join(f.root, "release")
		first := exec.Command(f.bashPath, f.scriptPath)
		first.Env = f.env(map[string]string{"FAKE_ENTERED": entered, "FAKE_RELEASE": release})
		if err := first.Start(); err != nil {
			return err
		}
		defer func() {
			_ = os.WriteFile(release, nil, 0o644)
			if first.ProcessState == nil {
				_ = first.Process.Kill()
				_ = first.Wait()
			}
		}()

		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(entered); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if _, err := os.Stat(entered); err != nil {
			return fmt.Errorf("first wallpaper hook did not enter setter")
		}
		lockFile, err := os.OpenFile(filepath.Join(f.runtimeDir, "noctalia-wallpaper-mode.lock"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		flockErr := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		lockFile.Close()
		if flockErr == nil {
			return fmt.Errorf("expected wallpaper lock to be held while first hook runs")
		}

		if err := os.WriteFile(f.modePath, []byte("dark"), 0o644); err != nil {
			return err
		}
		second := exec.Command(f.bashPath, f.scriptPath)
		second.Env = f.env(map[string]string{"NOCTALIA_THEME_MODE": "light"})
		if err := second.Start(); err != nil {
			return err
		}
		if err := os.WriteFile(release, nil, 0o644); err != nil {
			return err
		}
		if err := first.Wait(); err != nil {
			return fmt.Errorf("first overlap hook failed: %w", err)
		}
		if err := second.Wait(); err != nil {
			return fmt.Errorf("second overlap hook failed: %w", err)
		}
		want := [][]string{
			{"msg", "theme-mode-get"}, {"msg", "wallpaper-set", f.policy.Wallpapers["light"]},
			{"msg", "theme-mode-get"}, {"msg", "wallpaper-set", f.policy.Wallpapers["dark"]},
		}
		got := f.commands()
		if len(got) != len(want) {
			return fmt.Errorf("overlap commands mismatch: got %v want %v", got, want)
		}
		for i := range want {
			if !slices.Equal(got[i], want[i]) {
				return fmt.Errorf("overlap command[%d] mismatch: got %v want %v", i, got[i], want[i])
			}
		}
	}

	// 12. Template quotes paths with spaces and apostrophes.
	{
		f, err := newWallpaperFixture()
		if err != nil {
			return err
		}
		defer f.close()
		tplBytes, err := os.ReadFile(os.Getenv("WALLPAPER_MODE_TEMPLATE"))
		if err != nil {
			return err
		}
		light := filepath.Join(f.root, "light mountain's image.jpg")
		tpl := string(tplBytes)
		repl := map[string]string{
			"@coreutils@":  os.Getenv("ACTIVATION_COREUTILS"),
			"@util_linux@": os.Getenv("ACTIVATION_UTIL_LINUX"),
			"@noctalia@":   shellQuote(f.fakeNoctalia),
			"@light@":      shellQuote(light),
			"@dark@":       shellQuote("dark.jpg"),
			f.actualLogger: f.fakeLogger,
		}
		for k, v := range repl {
			tpl = strings.ReplaceAll(tpl, k, v)
		}
		if err := os.WriteFile(f.scriptPath, []byte(tpl), 0o644); err != nil {
			return err
		}
		_, stderr, code, err := f.run(nil)
		if err != nil || code != 0 {
			return fmt.Errorf("quoted template failed (%d, %v): %s", code, err, stderr)
		}
		cmds := f.commands()
		if len(cmds) == 0 || !slices.Equal(cmds[len(cmds)-1], []string{"msg", "wallpaper-set", light}) {
			return fmt.Errorf("quoted path mismatch: %v", cmds)
		}
	}

	return nil
}
