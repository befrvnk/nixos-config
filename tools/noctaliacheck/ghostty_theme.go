package noctaliacheck

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"nixos-config/tools/prepare"
)

var ghosttyTokenRe = regexp.MustCompile(`colors\.([a-z_]+)\.default\.hex`)

func newGhosttyPrepDirs() (root, theme, backup string, err error) {
	root, err = os.MkdirTemp("", "ghostty-prep-*")
	if err != nil {
		return "", "", "", err
	}
	theme = filepath.Join(root, "themes/noctalia")
	backup = filepath.Join(root, "state/ghostty-theme.pre-template")
	if err := os.MkdirAll(filepath.Dir(theme), 0o755); err != nil {
		os.RemoveAll(root)
		return "", "", "", err
	}
	return root, theme, backup, nil
}

func runGhosttyTheme() error {
	// 1. New output is valid writable placeholder.
	{
		root, theme, backup, err := newGhosttyPrepDirs()
		if err != nil {
			return err
		}
		defer os.RemoveAll(root)
		seeded, err := prepare.Prepare(theme, backup, prepare.DefaultPlaceholder)
		if err != nil || !seeded {
			return fmt.Errorf("expected new ghostty output seeded (seeded=%v err=%v)", seeded, err)
		}
		data, err := os.ReadFile(theme)
		if err != nil || string(data) != prepare.DefaultPlaceholder {
			return fmt.Errorf("ghostty placeholder mismatch: %q", string(data))
		}
		perm, err := fileModePerm(theme)
		if err != nil || perm&0o200 == 0 {
			return fmt.Errorf("ghostty placeholder not writable: %o", perm)
		}
		if _, err := os.Stat(backup); err == nil {
			return fmt.Errorf("backup must not exist for new ghostty placeholder")
		}
	}

	// 2. Readonly file is backed up (0600) and made private writable.
	{
		root, theme, backup, err := newGhosttyPrepDirs()
		if err != nil {
			return err
		}
		defer os.RemoveAll(root)
		if err := os.WriteFile(theme, []byte("original colors\n"), 0o444); err != nil {
			return err
		}
		seeded, err := prepare.Prepare(theme, backup, prepare.DefaultPlaceholder)
		if err != nil || !seeded {
			return fmt.Errorf("expected readonly ghostty seeded (seeded=%v err=%v)", seeded, err)
		}
		tData, _ := os.ReadFile(theme)
		bData, _ := os.ReadFile(backup)
		if string(tData) != "original colors\n" || string(bData) != "original colors\n" {
			return fmt.Errorf("readonly ghostty contents/backup mismatch")
		}
		tPerm, _ := fileModePerm(theme)
		bPerm, _ := fileModePerm(backup)
		if tPerm&0o200 == 0 || bPerm != 0o600 {
			return fmt.Errorf("readonly ghostty perms mismatch: theme=%o backup=%o", tPerm, bPerm)
		}
	}

	// 3. Writable output is not replaced.
	{
		root, theme, backup, err := newGhosttyPrepDirs()
		if err != nil {
			return err
		}
		defer os.RemoveAll(root)
		if err := os.WriteFile(theme, []byte("runtime colors\n"), 0o644); err != nil {
			return err
		}
		ino, err := fileInode(theme)
		if err != nil {
			return err
		}
		seeded, err := prepare.Prepare(theme, backup, prepare.DefaultPlaceholder)
		if err != nil || seeded {
			return fmt.Errorf("expected writable ghostty preserved (seeded=%v err=%v)", seeded, err)
		}
		afterIno, _ := fileInode(theme)
		if afterIno != ino {
			return fmt.Errorf("ghostty inode changed")
		}
		if _, err := os.Stat(backup); err == nil {
			return fmt.Errorf("backup must not exist when writable ghostty preserved")
		}
	}

	// 4. Symlink target is not chmodded or modified.
	{
		root, theme, backup, err := newGhosttyPrepDirs()
		if err != nil {
			return err
		}
		defer os.RemoveAll(root)
		target := filepath.Join(root, "readonly-source")
		if err := os.WriteFile(target, []byte("source colors\n"), 0o444); err != nil {
			return err
		}
		if err := os.Symlink(target, theme); err != nil {
			return err
		}
		seeded, err := prepare.Prepare(theme, backup, prepare.DefaultPlaceholder)
		if err != nil || !seeded || isSymlink(theme) {
			return fmt.Errorf("ghostty symlink not detached (seeded=%v err=%v)", seeded, err)
		}
		if err := os.WriteFile(theme, []byte("new runtime colors\n"), 0o644); err != nil {
			return err
		}
		tgtData, _ := os.ReadFile(target)
		tgtPerm, _ := fileModePerm(target)
		bakData, _ := os.ReadFile(backup)
		if string(tgtData) != "source colors\n" || tgtPerm&0o200 != 0 || string(bakData) != "source colors\n" {
			return fmt.Errorf("ghostty symlink target was modified")
		}
	}

	// 5. Hardlink is detached before runtime writes.
	{
		root, theme, backup, err := newGhosttyPrepDirs()
		if err != nil {
			return err
		}
		defer os.RemoveAll(root)
		target := filepath.Join(root, "hardlink-source")
		if err := os.WriteFile(target, []byte("source colors\n"), 0o644); err != nil {
			return err
		}
		if err := os.Link(target, theme); err != nil {
			return err
		}
		if _, err := prepare.Prepare(theme, backup, prepare.DefaultPlaceholder); err != nil {
			return err
		}
		if err := os.WriteFile(theme, []byte("new colors\n"), 0o644); err != nil {
			return err
		}
		tgtData, _ := os.ReadFile(target)
		tgtIno, _ := fileInode(target)
		thmIno, _ := fileInode(theme)
		if string(tgtData) != "source colors\n" || tgtIno == thmIno {
			return fmt.Errorf("ghostty hardlink was not detached")
		}
	}

	// 6. Repeated activation keeps original backup.
	{
		root, theme, backup, err := newGhosttyPrepDirs()
		if err != nil {
			return err
		}
		defer os.RemoveAll(root)
		if err := os.WriteFile(theme, []byte("original\n"), 0o444); err != nil {
			return err
		}
		if _, err := prepare.Prepare(theme, backup, prepare.DefaultPlaceholder); err != nil {
			return err
		}
		if err := os.WriteFile(theme, []byte("later colors\n"), 0o444); err != nil {
			return err
		}
		if _, err := prepare.Prepare(theme, backup, prepare.DefaultPlaceholder); err != nil {
			return err
		}
		bakData, _ := os.ReadFile(backup)
		thmData, _ := os.ReadFile(theme)
		if string(bakData) != "original\n" || string(thmData) != "later colors\n" {
			return fmt.Errorf("ghostty repeated activation overwrote original backup")
		}
	}

	// 7. Store parent is rejected without writing.
	{
		root, _, backup, err := newGhosttyPrepDirs()
		if err != nil {
			return err
		}
		defer os.RemoveAll(root)
		if _, err := prepare.Prepare("/nix/store/test-immutable/themes/noctalia", backup, prepare.DefaultPlaceholder); err == nil {
			return fmt.Errorf("expected error for /nix/store parent")
		}
		if _, err := os.Stat(backup); err == nil {
			return fmt.Errorf("backup must not exist after /nix/store rejection")
		}
	}

	// 8. Directory and dangling link are not replaced.
	{
		root, theme, backup, err := newGhosttyPrepDirs()
		if err != nil {
			return err
		}
		defer os.RemoveAll(root)
		if err := os.Mkdir(theme, 0o755); err != nil {
			return err
		}
		if _, err := prepare.Prepare(theme, backup, prepare.DefaultPlaceholder); err == nil {
			return fmt.Errorf("expected error for directory target")
		}
		if err := os.Remove(theme); err != nil {
			return err
		}
		if err := os.Symlink(filepath.Join(root, "missing"), theme); err != nil {
			return err
		}
		if _, err := prepare.Prepare(theme, backup, prepare.DefaultPlaceholder); err == nil {
			return fmt.Errorf("expected error for dangling symlink")
		}
		if !isSymlink(theme) {
			return fmt.Errorf("dangling symlink was removed")
		}
	}

	// 9. Pinned built-in Ghostty template renders both modes.
	{
		root, err := os.MkdirTemp("", "ghostty-tpl-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(root)
		assets := filepath.Join(os.Getenv("NOCTALIA_SOURCE"), "assets/templates/ghostty")
		tplPath := filepath.Join(assets, "ghostty")
		tplBytes, err := os.ReadFile(tplPath)
		if err != nil {
			return err
		}
		tokens := make(map[string]bool)
		for _, m := range ghosttyTokenRe.FindAllStringSubmatch(string(tplBytes), -1) {
			tokens[m[1]] = true
		}
		if len(tokens) < 22 {
			return fmt.Errorf("expected >=22 ghostty tokens, got %d", len(tokens))
		}
		env := cloneEnv([]string{"NOCTALIA_CONFIG_HOME", "NOCTALIA_STATE_HOME", "DBUS_SESSION_BUS_ADDRESS"}, nil, map[string]string{
			"HOME":            root,
			"XDG_CONFIG_HOME": filepath.Join(root, "config"),
			"XDG_STATE_HOME":  filepath.Join(root, "state"),
			"XDG_CACHE_HOME":  filepath.Join(root, "cache"),
		})
		palette := map[string]string{"dark": "#102030", "light": "#d0e0f0"}
		for mode, expected := range palette {
			rendered, err := renderNoctaliaTheme(os.Getenv("NOCTALIA_BIN"), tplPath, filepath.Join(root, "theme-"+mode), mode, palette, ghosttyTokenRe, env, root)
			if err != nil {
				return err
			}
			if !strings.Contains(rendered, "background = "+expected) || !strings.Contains(rendered, "foreground = "+expected) {
				return fmt.Errorf("ghostty (%s) missing background/foreground %s", mode, expected)
			}
			palCount := 0
			for _, line := range splitLines(rendered) {
				if strings.HasPrefix(line, "palette = ") {
					palCount++
				}
			}
			if palCount != 16 {
				return fmt.Errorf("ghostty (%s) expected 16 palette lines, got %d", mode, palCount)
			}
		}

		// 10. Pinned apply hook preserves readonly main config symlink.
		bashPath, err := exec.LookPath("bash")
		if err != nil {
			return err
		}
		cfg := filepath.Join(root, "config/ghostty/config")
		if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
			return err
		}
		target := filepath.Join(root, "managed-config")
		contents := "theme = noctalia\nkeybind = shift+enter=text:\\x1b\\r\n"
		if err := os.WriteFile(target, []byte(contents), 0o444); err != nil {
			return err
		}
		if err := os.Symlink(target, cfg); err != nil {
			return err
		}
		hooks := filepath.Join(root, "hooks")
		if err := os.MkdirAll(hooks, 0o755); err != nil {
			return err
		}
		applySrc, err := os.ReadFile(filepath.Join(assets, "apply.sh"))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(hooks, "apply.sh"), applySrc, 0o644); err != nil {
			return err
		}
		marker := filepath.Join(root, "reload-marker")
		if err := os.WriteFile(filepath.Join(hooks, "reload.sh"), []byte(`printf reloaded > "$TEST_RELOAD_MARKER"`+"\n"), 0o644); err != nil {
			return err
		}
		hookEnv := cloneEnv([]string{"NOCTALIA_CONFIG_HOME", "NOCTALIA_STATE_HOME", "DBUS_SESSION_BUS_ADDRESS"}, nil, map[string]string{
			"HOME":               root,
			"XDG_CONFIG_HOME":    filepath.Join(root, "config"),
			"XDG_STATE_HOME":     filepath.Join(root, "state"),
			"XDG_CACHE_HOME":     filepath.Join(root, "cache"),
			"TEST_RELOAD_MARKER": marker,
		})
		_, stderr, code, err := runCmd(10*time.Second, bashPath, []string{filepath.Join(hooks, "apply.sh")}, hookEnv, "", "")
		if err != nil || code != 0 {
			return fmt.Errorf("ghostty apply.sh failed (%d, %v): %s", code, err, stderr)
		}
		resolved, _ := filepath.EvalSymlinks(cfg)
		tgtData, _ := os.ReadFile(target)
		tgtPerm, _ := fileModePerm(target)
		mData, _ := os.ReadFile(marker)
		if !isSymlink(cfg) || resolved != target || string(tgtData) != contents || tgtPerm&0o200 != 0 || string(mData) != "reloaded" {
			return fmt.Errorf("ghostty apply hook broke symlink/config or skipped reload")
		}
	}

	return nil
}
