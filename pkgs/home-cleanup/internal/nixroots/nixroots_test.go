package nixroots

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

const fakeStoreDir = "/nix/store"

// storePath returns a syntactically valid store path (32 base-32 hash
// characters) that is deterministic for name.
func storePath(name string) string {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(name))
	return fmt.Sprintf("%s/%032d-%s", fakeStoreDir, hash.Sum64(), name)
}

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// addIndirectRoot mimics how devenv and nix-build register roots: a symlink
// in the project that points into the store, referenced from gcroots/auto.
func addIndirectRoot(t *testing.T, state, link, target, entry string) {
	t.Helper()
	symlink(t, target, link)
	symlink(t, link, filepath.Join(state, "gcroots", "auto", entry))
}

type fakeStore struct {
	references map[string][]string
	sizes      map[string]int64
	invalid    map[string]bool
	closureErr error
	calls      int
}

func (store *fakeStore) Closure(paths []string) ([]string, error) {
	store.calls++
	if store.closureErr != nil {
		return nil, store.closureErr
	}
	seen := map[string]bool{}
	var visit func(string)
	visit = func(path string) {
		if seen[path] {
			return
		}
		seen[path] = true
		for _, reference := range store.references[path] {
			visit(reference)
		}
	}
	for _, path := range paths {
		if store.invalid[path] {
			return nil, &InvalidPathError{Path: path}
		}
		visit(path)
	}
	result := make([]string, 0, len(seen))
	for path := range seen {
		result = append(result, path)
	}
	sort.Strings(result)
	return result, nil
}

func (store *fakeStore) Sizes(paths []string) (map[string]int64, error) {
	result := map[string]int64{}
	for _, path := range paths {
		size, exists := store.sizes[path]
		if !exists {
			return nil, fmt.Errorf("unknown path %s", path)
		}
		result[path] = size
	}
	return result, nil
}

func snapshot(t *testing.T, root string) []string {
	t.Helper()
	var entries []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		line := path
		if entry.Type()&fs.ModeSymlink != 0 {
			target, readErr := os.Readlink(path)
			if readErr != nil {
				return readErr
			}
			line += " -> " + target
		}
		entries = append(entries, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestEnumerateFindsRootsWithoutRemovingStaleLinks(t *testing.T) {
	base := canonicalTempDir(t)
	state := filepath.Join(base, "state")
	home := filepath.Join(base, "home")

	addIndirectRoot(t, state, filepath.Join(home, "projects", "app", ".devenv", "gc", "shell"), storePath("app-env"), "aaa")
	symlink(t, storePath("system"), filepath.Join(state, "gcroots", "current-system"))
	symlink(t, storePath("default-profile"), filepath.Join(state, "profiles", "default-1-link"))
	// Indirect roots whose project path is gone: Nix would unlink the one in
	// gcroots/auto, so the report must leave it alone and only list it.
	symlink(t, filepath.Join(home, "projects", "gone", ".devenv", "gc", "shell"), filepath.Join(state, "gcroots", "auto", "bbb"))
	symlink(t, filepath.Join(home, "elsewhere"), filepath.Join(state, "gcroots", "per-user", "someone", "ccc"))
	// A referent that is not a symlink is not a root.
	if err := os.WriteFile(filepath.Join(home, "plain-file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	symlink(t, filepath.Join(home, "plain-file"), filepath.Join(state, "gcroots", "auto", "ddd"))

	before := snapshot(t, base)
	enumeration, err := Enumerate(state, fakeStoreDir)
	if err != nil {
		t.Fatal(err)
	}
	if after := snapshot(t, base); !reflect.DeepEqual(before, after) {
		t.Fatalf("Enumerate changed the filesystem:\nbefore=%v\nafter=%v", before, after)
	}

	want := []Root{
		{Link: filepath.Join(home, "projects", "app", ".devenv", "gc", "shell"), Target: storePath("app-env")},
		{Link: filepath.Join(state, "gcroots", "current-system"), Target: storePath("system")},
		{Link: filepath.Join(state, "profiles", "default-1-link"), Target: storePath("default-profile")},
	}
	if !reflect.DeepEqual(enumeration.Roots, want) {
		t.Fatalf("roots = %#v, want %#v", enumeration.Roots, want)
	}
	if len(enumeration.Stale) != 1 || enumeration.Stale[0].Entry != filepath.Join(state, "gcroots", "auto", "bbb") {
		t.Fatalf("stale links = %#v", enumeration.Stale)
	}
	if len(enumeration.Unreadable) != 0 {
		t.Fatalf("unexpected unreadable locations: %v", enumeration.Unreadable)
	}
}

func TestEnumerateFailsWithoutNixState(t *testing.T) {
	if _, err := Enumerate(filepath.Join(canonicalTempDir(t), "missing"), fakeStoreDir); err == nil {
		t.Fatal("expected an error when gcroots does not exist")
	}
}

func TestEnumerateReportsUnreadableDirectories(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
	state := filepath.Join(canonicalTempDir(t), "state")
	locked := filepath.Join(state, "gcroots", "per-user", "other")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	enumeration, err := Enumerate(state, fakeStoreDir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(enumeration.Unreadable, []string{locked}) {
		t.Fatalf("unreadable = %v", enumeration.Unreadable)
	}
}

type analysisFixture struct {
	config Config
	store  *fakeStore
	home   string
	now    time.Time
}

func newAnalysisFixture(t *testing.T) analysisFixture {
	t.Helper()
	base := canonicalTempDir(t)
	state := filepath.Join(base, "state")
	home := filepath.Join(base, "home")
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	aEnv, bEnv := storePath("a-env"), storePath("b-env")
	profile := storePath("profile")
	store := &fakeStore{
		references: map[string][]string{
			aEnv:    {storePath("a-lib"), storePath("shared-dev"), storePath("shared-system")},
			bEnv:    {storePath("b-lib"), storePath("shared-dev"), storePath("shared-system")},
			profile: {storePath("shared-system")},
		},
		sizes: map[string]int64{
			aEnv: 1, bEnv: 2, profile: 4,
			storePath("a-lib"): 100, storePath("b-lib"): 200,
			storePath("shared-dev"): 1000, storePath("shared-system"): 10000,
		},
		invalid: map[string]bool{storePath("collected"): true},
	}

	addIndirectRoot(t, state, filepath.Join(home, "projects", "a", ".devenv", "gc", "shell"), aEnv, "a1")
	addIndirectRoot(t, state, filepath.Join(home, "projects", "a", ".direnv", "flake-profile"), aEnv, "a2")
	addIndirectRoot(t, state, filepath.Join(home, "projects", "b", "result"), bEnv, "b1")
	addIndirectRoot(t, state, filepath.Join(home, "projects", "c", ".devenv", "gc", "shell"), storePath("collected"), "c1")
	addIndirectRoot(t, state, filepath.Join(base, "outside", ".devenv", "gc", "shell"), storePath("shared-system"), "o1")
	symlink(t, profile, filepath.Join(state, "profiles", "default-1-link"))

	times := map[string]time.Time{
		filepath.Join(home, "projects", "a", ".devenv", "gc", "shell"):   now.Add(-60 * 24 * time.Hour),
		filepath.Join(home, "projects", "a", ".direnv", "flake-profile"): now.Add(-45 * 24 * time.Hour),
		filepath.Join(home, "projects", "b", "result"):                   now.Add(-24 * time.Hour),
		filepath.Join(home, "projects", "c", ".devenv", "gc", "shell"):   now,
		filepath.Join(base, "outside", ".devenv", "gc", "shell"):         now,
		filepath.Join(state, "profiles", "default-1-link"):               now,
	}
	config := Config{
		Home:       home,
		StateDir:   state,
		StoreDir:   fakeStoreDir,
		StaleAfter: 30 * 24 * time.Hour,
		Now:        func() time.Time { return now },
		Store:      store,
		Inspect: func(dir, _ string) Checkout {
			if filepath.Base(dir) == "b" {
				return Checkout{Kind: CheckoutOrphaned, Detail: "worktree registration is missing"}
			}
			return Checkout{Kind: CheckoutRepository}
		},
		LinkTime: func(path string) (time.Time, error) {
			if modified, exists := times[path]; exists {
				return modified, nil
			}
			return time.Time{}, errors.New("unknown link")
		},
	}
	return analysisFixture{config: config, store: store, home: home, now: now}
}

func TestAnalyzeSeparatesExclusiveFromSharedData(t *testing.T) {
	fixture := newAnalysisFixture(t)

	report, err := Analyze(fixture.config)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Unreadable) != 0 {
		t.Fatalf("unexpected unreadable locations: %v", report.Unreadable)
	}
	if report.RootsFound != 6 || report.OtherRoots != 2 || report.InvalidRoots != 1 {
		t.Fatalf("counts: found=%d other=%d invalid=%d", report.RootsFound, report.OtherRoots, report.InvalidRoots)
	}
	if len(report.Owners) != 2 {
		t.Fatalf("owners = %#v", report.Owners)
	}

	a, b := report.Owners[0], report.Owners[1]
	if filepath.Base(a.Dir) != "a" || filepath.Base(b.Dir) != "b" {
		t.Fatalf("owner order: %s, %s", a.Dir, b.Dir)
	}
	// a-env + a-lib are only reachable from A; shared-dev is also held by B
	// and shared-system by the profile and the out-of-home root.
	if a.ClosureBytes != 11101 || a.ExclusiveBytes != 101 || a.SharedBytes != 11000 {
		t.Fatalf("owner a bytes: closure=%d exclusive=%d shared=%d", a.ClosureBytes, a.ExclusiveBytes, a.SharedBytes)
	}
	if b.ClosureBytes != 11202 || b.ExclusiveBytes != 202 || b.SharedBytes != 11000 {
		t.Fatalf("owner b bytes: closure=%d exclusive=%d shared=%d", b.ClosureBytes, b.ExclusiveBytes, b.SharedBytes)
	}
	if len(a.Roots) != 2 || a.Roots[0].Kind != KindDevenv || a.Roots[1].Kind != KindDirenv {
		t.Fatalf("owner a roots = %#v", a.Roots)
	}
	if report.DevClosureBytes != 11303 {
		t.Fatalf("dev closure = %d", report.DevClosureBytes)
	}
	// shared-dev is freed only when both owners go; shared-system never is.
	if report.DevOnlyBytes != 1303 {
		t.Fatalf("dev-only bytes = %d", report.DevOnlyBytes)
	}
}

func TestAnalyzeFlagsOrphanedAndInactiveOwners(t *testing.T) {
	fixture := newAnalysisFixture(t)

	report, err := Analyze(fixture.config)
	if err != nil {
		t.Fatal(err)
	}
	a, b := report.Owners[0], report.Owners[1]
	if !a.Inactive || a.Age != 45*24*time.Hour || a.Checkout.Kind != CheckoutRepository || !a.NeedsReview() {
		t.Fatalf("owner a should be inactive (newest root 45 days old): %#v", a)
	}
	if b.Inactive || b.Checkout.Kind != CheckoutOrphaned || !b.NeedsReview() {
		t.Fatalf("owner b should be reviewed only because it is orphaned: %#v", b)
	}

	fixture.config.StaleAfter = 0
	report, err = Analyze(fixture.config)
	if err != nil {
		t.Fatal(err)
	}
	if report.Owners[0].Inactive || report.Owners[0].NeedsReview() {
		t.Fatal("a zero stale threshold must disable the age check")
	}
}

func TestAnalyzeReportsUnreadableRootsAsCaveatNotAsZero(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
	fixture := newAnalysisFixture(t)
	locked := filepath.Join(fixture.config.StateDir, "gcroots", "per-user", "other")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	report, err := Analyze(fixture.config)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Unreadable) != 1 {
		t.Fatalf("unreadable = %v", report.Unreadable)
	}
	if report.Owners[0].ClosureBytes != 11101 || report.Owners[0].ExclusiveBytes != 101 {
		t.Fatalf("figures are still computed from readable roots: %#v", report.Owners[0])
	}
}

func TestAnalyzeFailsClosedOnStoreErrors(t *testing.T) {
	fixture := newAnalysisFixture(t)
	fixture.store.closureErr = errors.New("cannot connect to daemon")

	if _, err := Analyze(fixture.config); err == nil || !strings.Contains(err.Error(), "cannot connect to daemon") {
		t.Fatalf("err = %v", err)
	}
}

func TestOwnerNeedsReview(t *testing.T) {
	for name, test := range map[string]struct {
		owner Owner
		want  bool
	}{
		"active repository":   {Owner{Checkout: Checkout{Kind: CheckoutRepository}}, false},
		"active worktree":     {Owner{Checkout: Checkout{Kind: CheckoutWorktree, Locked: true}}, false},
		"orphaned worktree":   {Owner{Checkout: Checkout{Kind: CheckoutOrphaned}}, true},
		"leftover directory":  {Owner{Checkout: Checkout{Kind: CheckoutNotGit}}, true},
		"inactive repository": {Owner{Checkout: Checkout{Kind: CheckoutRepository}, Inactive: true}, true},
	} {
		if got := test.owner.NeedsReview(); got != test.want {
			t.Errorf("%s: NeedsReview = %v, want %v", name, got, test.want)
		}
	}
}

func TestClassify(t *testing.T) {
	home := "/Users/frank"
	for _, test := range []struct {
		link     string
		kind     RootKind
		dir      string
		wantRoot bool
	}{
		{"/Users/frank/projects/app/.devenv/gc/shell", KindDevenv, "/Users/frank/projects/app", true},
		{"/Users/frank/projects/app/sub/.direnv/flake-profile-1", KindDirenv, "/Users/frank/projects/app/sub", true},
		{"/Users/frank/projects/app/result", KindResult, "/Users/frank/projects/app", true},
		{"/Users/frank/projects/app/result-bin", KindResult, "/Users/frank/projects/app", true},
		{"/Users/frank/.devenv/profile", KindDevenv, "/Users/frank", true},
		{"/Users/frank/.local/state/nix/profiles/home-manager-1-link", "", "", false},
		{"/Users/frank/projects/app/results", "", "", false},
		{"/tmp/app/.devenv/gc/shell", "", "", false},
		{"/Users/frankly/app/.devenv/gc/shell", "", "", false},
		{"/Users/frank", "", "", false},
	} {
		kind, dir, ok := classify(home, test.link)
		if ok != test.wantRoot || kind != test.kind || dir != test.dir {
			t.Errorf("classify(%q) = (%q, %q, %v), want (%q, %q, %v)", test.link, kind, dir, ok, test.kind, test.dir, test.wantRoot)
		}
	}
}

func TestInspectCheckout(t *testing.T) {
	home := canonicalTempDir(t)
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mkdir := func(path string) {
		t.Helper()
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	mkdir(filepath.Join(home, "repo", ".git", "worktrees", "feature"))
	mkdir(filepath.Join(home, "repo", "app"))
	write(filepath.Join(home, "wt", "feature", ".git"), "gitdir: "+filepath.Join(home, "repo", ".git", "worktrees", "feature")+"\n")
	write(filepath.Join(home, "wt", "locked", ".git"), "gitdir: "+filepath.Join(home, "repo", ".git", "worktrees", "locked")+"\n")
	write(filepath.Join(home, "repo", ".git", "worktrees", "locked", "locked"), "reason\n")
	write(filepath.Join(home, "wt", "orphan", ".git"), "gitdir: "+filepath.Join(home, "repo", ".git", "worktrees", "deleted")+"\n")
	write(filepath.Join(home, "wt", "relative", ".git"), "gitdir: ../../repo/.git/worktrees/feature\n")
	write(filepath.Join(home, "sub", "module", ".git"), "gitdir: ../.git/modules/module\n")
	mkdir(filepath.Join(home, "plain", "dir"))

	for _, test := range []struct {
		name   string
		dir    string
		kind   CheckoutKind
		locked bool
		detail string
	}{
		{"main checkout", filepath.Join(home, "repo"), CheckoutRepository, false, ""},
		{"subdirectory of a checkout", filepath.Join(home, "repo", "app"), CheckoutRepository, false, ""},
		{"linked worktree", filepath.Join(home, "wt", "feature"), CheckoutWorktree, false, ""},
		{"locked worktree", filepath.Join(home, "wt", "locked"), CheckoutWorktree, true, ""},
		{"relative gitdir", filepath.Join(home, "wt", "relative"), CheckoutWorktree, false, ""},
		{"orphaned worktree", filepath.Join(home, "wt", "orphan"), CheckoutOrphaned, false, "deleted"},
		{"submodule is not a worktree", filepath.Join(home, "sub", "module"), CheckoutRepository, false, ""},
		{"no repository", filepath.Join(home, "plain", "dir"), CheckoutNotGit, false, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			checkout := InspectCheckout(test.dir, home)
			if checkout.Kind != test.kind || checkout.Locked != test.locked || !strings.Contains(checkout.Detail, test.detail) {
				t.Fatalf("InspectCheckout = %#v", checkout)
			}
		})
	}
}

func TestNixStoreIssuesOnlyReadOnlyQueries(t *testing.T) {
	var calls [][]string
	store := NixStore{
		Command: "nix-store",
		Run: func(name string, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{name}, args...))
			switch args[1] {
			case "--requisites":
				return []byte(strings.Join(args[2:], "\n") + "\n" + storePath("dependency") + "\n"), nil
			case "--size":
				lines := make([]string, len(args)-2)
				for index := range lines {
					lines[index] = "7"
				}
				return []byte(strings.Join(lines, "\n") + "\n"), nil
			}
			return nil, errors.New("unexpected query " + args[1])
		},
	}

	var targets []string
	for index := 0; index < 450; index++ {
		targets = append(targets, fmt.Sprintf("%s/%032d-target", fakeStoreDir, index))
	}
	closure, err := store.Closure(targets)
	if err != nil {
		t.Fatal(err)
	}
	if len(closure) != 451 {
		t.Fatalf("closure has %d paths, want 450 targets plus one shared dependency", len(closure))
	}
	sizes, err := store.Sizes(closure)
	if err != nil {
		t.Fatal(err)
	}
	if len(sizes) != 451 || sizes[closure[0]] != 7 {
		t.Fatalf("sizes = %d entries", len(sizes))
	}

	if len(calls) != 3+1 {
		t.Fatalf("expected 3 closure chunks and 1 size chunk, got %d calls", len(calls))
	}
	for _, call := range calls {
		if call[0] != "nix-store" || call[1] != "--query" || (call[2] != "--requisites" && call[2] != "--size") {
			t.Fatalf("non read-only nix-store invocation: %v", call)
		}
	}
}

func TestNixStoreReportsInvalidPathsAndBadOutput(t *testing.T) {
	invalid := storePath("collected")
	store := NixStore{
		Command: "nix-store",
		Run: func(string, ...string) ([]byte, error) {
			return nil, fmt.Errorf("nix-store: exit status 1: error: path '%s' is not valid", invalid)
		},
	}
	var bad *InvalidPathError
	if _, err := store.Closure([]string{invalid}); !errors.As(err, &bad) || bad.Path != invalid {
		t.Fatalf("err = %v", err)
	}

	short := NixStore{Command: "nix-store", Run: func(string, ...string) ([]byte, error) { return []byte("1\n"), nil }}
	if _, err := short.Sizes([]string{"a", "b"}); err == nil {
		t.Fatal("expected an error for a size count mismatch")
	}
	garbled := NixStore{Command: "nix-store", Run: func(string, ...string) ([]byte, error) { return []byte("many\n"), nil }}
	if _, err := garbled.Sizes([]string{"a"}); err == nil {
		t.Fatal("expected an error for a non-numeric size")
	}
}

func TestStorePathOf(t *testing.T) {
	const withI = "001sqxlb4s2ji3msa8z28yw15v8kl37i-name"
	for path, want := range map[string]string{
		"/nix/store/" + withI:                                       "/nix/store/" + withI,
		"/nix/store/" + withI + "/bin/foo":                          "/nix/store/" + withI,
		"/nix/store/0000000000000000000000000000000a-a+b_c.d?e=f-g": "/nix/store/0000000000000000000000000000000a-a+b_c.d?e=f-g",
		"/nix/store/abc-name":                                       "",
		"/nix/store/0000000000000000000000000000000e-name":          "",
		"/nix/store/0000000000000000000000000000000a-":              "",
		"/nix/store/0000000000000000000000000000000a-bad name":      "",
		"/nix/store":           "",
		"/nix/store/":          "",
		"/nix/storex/" + withI: "",
		"relative/" + withI:    "",
	} {
		if got := StorePathOf("/nix/store", path); got != want {
			t.Errorf("StorePathOf(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestEnumerateMirrorsNixForRegularFileAndMalformedRoots(t *testing.T) {
	base := canonicalTempDir(t)
	state := filepath.Join(base, "state")
	home := filepath.Join(base, "home")
	// Regular files named like store paths are roots; the base-32 alphabet
	// includes "i", which a 32-character hash contains most of the time.
	const withI = "001sqxlb4s2ji3msa8z28yw15v8kl37i-has-i"
	const withoutI = "0000000000000000000000000000000a-no-i"
	for _, name := range []string{withI, withoutI, "not-a-store-path"} {
		path := filepath.Join(state, "gcroots", "tmp", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A store-internal target that is not a valid store path is ignored by
	// Nix (BadStorePath); it must neither become a root nor a stale link.
	symlink(t, fakeStoreDir+"/too-short", filepath.Join(state, "gcroots", "auto", "bad"))
	symlink(t, filepath.Join(home, "link"), filepath.Join(state, "gcroots", "auto", "indirect-bad"))
	symlink(t, fakeStoreDir+"/also-bad", filepath.Join(home, "link"))

	enumeration, err := Enumerate(state, fakeStoreDir)
	if err != nil {
		t.Fatal(err)
	}
	want := []Root{
		{Link: filepath.Join(state, "gcroots", "tmp", withoutI), Target: fakeStoreDir + "/" + withoutI},
		{Link: filepath.Join(state, "gcroots", "tmp", withI), Target: fakeStoreDir + "/" + withI},
	}
	sort.Slice(want, func(i, j int) bool { return want[i].Link < want[j].Link })
	if !reflect.DeepEqual(enumeration.Roots, want) {
		t.Fatalf("roots = %#v, want %#v", enumeration.Roots, want)
	}
	if len(enumeration.Stale) != 0 || len(enumeration.Unreadable) != 0 {
		t.Fatalf("stale=%v unreadable=%v", enumeration.Stale, enumeration.Unreadable)
	}
}
