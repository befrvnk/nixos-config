package prepare

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Ports of test_prepare_manifest.py: the batched --manifest entry point,
// placeholder defaults, skipping already-prepared outputs, idempotence and
// the still-supported positional form.

type entry struct {
	Theme       string  `json:"theme"`
	Backup      string  `json:"backup"`
	Placeholder *string `json:"placeholder"`
}

func (e entry) seed() (bool, error) {
	ph := DefaultPlaceholder
	if e.Placeholder != nil {
		ph = *e.Placeholder
	}
	return Prepare(filepath.Clean(e.Theme), filepath.Clean(e.Backup), ph)
}

func testEntries(root string) []entry {
	return []entry{
		{
			Theme:       root + "/config/app/theme.toml",
			Backup:      root + "/state/app.pre-template",
			Placeholder: strPtr("# seeded app"),
		},
		// A null placeholder mirrors the option default: use the preparer's own.
		{
			Theme:       root + "/config/ghostty/theme",
			Backup:      root + "/state/ghostty.pre-template",
		},
	}
}

func strPtr(s string) *string { return &s }

func runManifest(t *testing.T, entries any, args ...string) (int, string) {
	t.Helper()
	root := t.TempDir()
	manifest := filepath.Join(root, "prepare-outputs.json")
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, data, 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	code := Run(append([]string{"--manifest", manifest}, args...), &out)
	return code, out.String()
}

func TestManifestSeedsEveryEntryInOneInvocation(t *testing.T) {
	root := t.TempDir()
	code, out := runManifest(t, testEntries(root))
	if code != 0 {
		t.Fatalf("exit code %d, output %q", code, out)
	}
	if got := readFile(t, root+"/config/app/theme.toml"); got != "# seeded app" {
		t.Errorf("app theme = %q, want %q", got, "# seeded app")
	}
	if got := readFile(t, root+"/config/ghostty/theme"); got != DefaultPlaceholder {
		t.Errorf("ghostty theme = %q, want default placeholder", got)
	}
	want := "Prepared writable Noctalia theme output: " + root + "/config/app/theme.toml\n" +
		"Prepared writable Noctalia theme output: " + root + "/config/ghostty/theme\n"
	if out != want {
		t.Errorf("stdout:\n got: %q\nwant: %q", out, want)
	}
}

func TestManifestSkipsPreparedOutputsAndIsIdempotent(t *testing.T) {
	root := t.TempDir()
	for _, e := range testEntries(root) {
		if _, err := e.seed(); err != nil {
			t.Fatal(err)
		}
	}
	theme := root + "/config/app/theme.toml"
	if err := os.WriteFile(theme, []byte("runtime colors\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for run := 1; run <= 2; run++ {
		code, out := runManifest(t, testEntries(root))
		if code != 0 {
			t.Fatalf("run %d: exit code %d", run, code)
		}
		if out != "" {
			t.Errorf("run %d: stdout %q, want empty", run, out)
		}
		if got := readFile(t, theme); got != "runtime colors\n" {
			t.Errorf("run %d: theme rewritten to %q", run, got)
		}
		if _, err := os.Lstat(root + "/state/app.pre-template"); !os.IsNotExist(err) {
			t.Errorf("run %d: backup created for a prepared output", run)
		}
	}
}

func TestMissingPlaceholderKeyFallsBackToDefault(t *testing.T) {
	root := t.TempDir()
	code, out := runManifest(t, []entry{{
		Theme:  root + "/config/default/theme",
		Backup: root + "/state/default.pre-template",
	}})
	if code != 0 {
		t.Fatalf("exit code %d, output %q", code, out)
	}
	if got := readFile(t, root+"/config/default/theme"); got != DefaultPlaceholder {
		t.Errorf("theme = %q, want default placeholder", got)
	}
}

func TestPositionalFormStillPreparesSingleOutput(t *testing.T) {
	root := t.TempDir()
	var out strings.Builder
	code := Run([]string{
		root + "/config/one/theme",
		root + "/state/one.pre-template",
		"--placeholder", "# one",
	}, &out)
	if code != 0 {
		t.Fatalf("exit code %d, output %q", code, out.String())
	}
	if got := readFile(t, root+"/config/one/theme"); got != "# one" {
		t.Errorf("theme = %q, want %q", got, "# one")
	}
}

func TestManifestAndPositionalArgumentsAreBothRequired(t *testing.T) {
	var out strings.Builder
	if code := Run(nil, &out); code != 2 {
		t.Errorf("no arguments: exit code %d, want 2", code)
	}
	out.Reset()
	if code := Run([]string{"/tmp/only-theme"}, &out); code != 2 {
		t.Errorf("theme without backup: exit code %d, want 2", code)
	}
}

// Branches the Python suite left to review: link detachment, the store
// guard and backup preservation.

func TestExistingSymlinkIsReplacedAndOriginalBackedUp(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.WriteFile(target, []byte("original-contents"), 0o644); err != nil {
		t.Fatal(err)
	}
	theme := filepath.Join(root, "config", "linked-theme")
	if err := os.MkdirAll(filepath.Dir(theme), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, theme); err != nil {
		t.Fatal(err)
	}

	seeded, err := Prepare(theme, filepath.Join(root, "state", "linked.pre"), DefaultPlaceholder)
	if err != nil || !seeded {
		t.Fatalf("prepare: seeded=%v err=%v", seeded, err)
	}
	if got := readFile(t, filepath.Join(root, "state", "linked.pre")); got != "original-contents" {
		t.Errorf("backup = %q, want original contents", got)
	}
	info, err := os.Lstat(theme)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Error("theme is still a symlink; replacement must detach it")
	}
	if got := readFile(t, target); got != "original-contents" {
		t.Errorf("link target modified: %q", got)
	}
}

func TestStoreParentIsRejected(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, "store-link")
	if err := os.Symlink("/nix/store/nonexistent-check", link); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	code := Run([]string{"--placeholder", "# x",
		filepath.Join(link, "theme"), filepath.Join(root, "state", "pre")}, &out)
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
}

func TestExistingReadOnlyFileIsBackedUpAndMadeWritable(t *testing.T) {
	root := t.TempDir()
	theme := filepath.Join(root, "config", "theme")
	if err := os.MkdirAll(filepath.Dir(theme), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(theme, []byte("read-only contents"), 0o444); err != nil {
		t.Fatal(err)
	}

	seeded, err := Prepare(theme, filepath.Join(root, "state", "pre"), DefaultPlaceholder)
	if err != nil || !seeded {
		t.Fatalf("prepare: seeded=%v err=%v", seeded, err)
	}
	if got := readFile(t, filepath.Join(root, "state", "pre")); got != "read-only contents" {
		t.Errorf("backup = %q, want original contents", got)
	}
	info, err := os.Stat(theme)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o200 == 0 {
		t.Error("replacement is not writable")
	}
	if got := readFile(t, theme); got != "read-only contents" {
		t.Errorf("contents lost: %q", got)
	}
}

func TestHardlinkedFileIsBackedUpAndDetached(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	if err := os.WriteFile(source, []byte("shared contents"), 0o644); err != nil {
		t.Fatal(err)
	}
	theme := filepath.Join(root, "config", "theme")
	if err := os.MkdirAll(filepath.Dir(theme), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(source, theme); err != nil {
		t.Fatal(err)
	}

	seeded, err := Prepare(theme, filepath.Join(root, "state", "pre"), DefaultPlaceholder)
	if err != nil || !seeded {
		t.Fatalf("prepare: seeded=%v err=%v", seeded, err)
	}
	if got := readFile(t, filepath.Join(root, "state", "pre")); got != "shared contents" {
		t.Errorf("backup = %q, want shared contents", got)
	}
	sourceInfo, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	if sourceInfo.Sys() == nil || nlink(sourceInfo) != 1 {
		t.Error("hardlink source still shares an inode with the output")
	}
}

func TestExistingBackupIsPreserved(t *testing.T) {
	root := t.TempDir()
	backupDir := filepath.Join(root, "state")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(backupDir, "pre")
	if err := os.WriteFile(backup, []byte("first-backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	theme := filepath.Join(root, "config", "theme")
	if err := os.MkdirAll(filepath.Dir(theme), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(theme, []byte("later contents"), 0o444); err != nil {
		t.Fatal(err)
	}

	if _, err := Prepare(theme, backup, DefaultPlaceholder); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, backup); got != "first-backup" {
		t.Errorf("backup = %q, want the preserved first backup", got)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func nlink(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 0
}
