package nixroots

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type RootKind string

const (
	KindDevenv RootKind = "devenv"
	KindDirenv RootKind = "direnv"
	KindResult RootKind = "result"
)

// DevRoot is a root whose link lives in a development-environment or
// build-output location below the home directory.
type DevRoot struct {
	Root
	Kind RootKind
}

// Owner groups the development roots of one project or worktree directory.
type Owner struct {
	Dir      string
	Roots    []DevRoot
	Checkout Checkout
	// Newest is the most recent modification time of the owner's root links;
	// zero when unknown. It shows when the environment was last rebuilt, not
	// when it was last used.
	Newest   time.Time
	Age      time.Duration
	Inactive bool

	// ClosureBytes is the NAR size of everything the owner's roots reference,
	// including dependencies shared with other roots. It is not reclaimable.
	ClosureBytes int64
	// ExclusiveBytes is the NAR size of closure paths that no other
	// persistent root reaches. SharedBytes is the remainder. Both are upper
	// bounds: unreadable, runtime and temporary roots may retain more.
	ExclusiveBytes int64
	SharedBytes    int64
}

// NeedsReview reports whether Git or timestamp evidence suggests the owner's
// environment may no longer be in use. It is a hint, not a verdict.
func (owner Owner) NeedsReview() bool {
	return owner.Checkout.Kind == CheckoutOrphaned || owner.Checkout.Kind == CheckoutNotGit || owner.Inactive
}

// StaleDir is a project directory that only appears in stale auto-root
// links, i.e. the roots it once had are already gone.
type StaleDir struct {
	Dir   string
	Links int
}

type Report struct {
	StaleAfter   time.Duration
	RootsFound   int
	OtherRoots   int
	InvalidRoots int
	StaleLinks   int
	StaleDirs    []StaleDir
	Owners       []Owner
	Unreadable   []string

	// DevClosureBytes is the NAR size of the union of all owner closures.
	DevClosureBytes int64
	// DevOnlyBytes is the NAR size of paths in that union which no
	// non-development persistent root reaches (an upper bound).
	DevOnlyBytes int64
}

type Config struct {
	Home       string
	StateDir   string
	StoreDir   string
	StaleAfter time.Duration
	Now        func() time.Time
	Store      Store
	Inspect    func(dir, home string) Checkout
	LinkTime   func(path string) (time.Time, error)
}

// DefaultConfig wires the real Nix store and filesystem. Nothing in it can
// modify roots or the store.
func DefaultConfig(home string, staleAfter time.Duration) (Config, error) {
	command, err := FindNixStore()
	if err != nil {
		return Config{}, err
	}
	return Config{
		Home:       home,
		StateDir:   envOr("NIX_STATE_DIR", "/nix/var/nix"),
		StoreDir:   envOr("NIX_STORE_DIR", "/nix/store"),
		StaleAfter: staleAfter,
		Now:        time.Now,
		Store:      NixStore{Command: command, Run: ExecRunner},
		Inspect:    InspectCheckout,
		LinkTime:   linkModTime,
	}, nil
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func linkModTime(path string) (time.Time, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime(), nil
}

// classify decides whether link is a development root below home and which
// directory owns it.
func classify(home, link string) (RootKind, string, bool) {
	relative, err := filepath.Rel(home, link)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", "", false
	}
	parts := strings.Split(relative, string(filepath.Separator))
	for index, part := range parts[:len(parts)-1] {
		switch part {
		case ".devenv":
			return KindDevenv, filepath.Join(append([]string{home}, parts[:index]...)...), true
		case ".direnv":
			return KindDirenv, filepath.Join(append([]string{home}, parts[:index]...)...), true
		}
	}
	base := parts[len(parts)-1]
	if base == "result" || strings.HasPrefix(base, "result-") {
		return KindResult, filepath.Dir(link), true
	}
	return "", "", false
}

// closureOf returns the closure of targets, dropping targets Nix reports as
// invalid store paths (roots Nix itself ignores) instead of failing.
func closureOf(store Store, targets []string) (map[string]struct{}, map[string]bool, error) {
	remaining := append([]string(nil), targets...)
	invalid := make(map[string]bool)
	for {
		if len(remaining) == 0 {
			return map[string]struct{}{}, invalid, nil
		}
		paths, err := store.Closure(remaining)
		if err == nil {
			set := make(map[string]struct{}, len(paths))
			for _, path := range paths {
				set[path] = struct{}{}
			}
			return set, invalid, nil
		}
		var bad *InvalidPathError
		if !errors.As(err, &bad) {
			return nil, nil, err
		}
		index := -1
		for position, target := range remaining {
			if target == bad.Path {
				index = position
				break
			}
		}
		if index < 0 {
			return nil, nil, err
		}
		invalid[bad.Path] = true
		remaining = append(remaining[:index], remaining[index+1:]...)
	}
}

func distinctTargets(roots []Root) []string {
	seen := make(map[string]struct{}, len(roots))
	targets := make([]string, 0, len(roots))
	for _, root := range roots {
		if _, exists := seen[root.Target]; !exists {
			seen[root.Target] = struct{}{}
			targets = append(targets, root.Target)
		}
	}
	sort.Strings(targets)
	return targets
}

// Analyze reads persistent GC roots and Nix closures and attributes store
// data to development owners. It only issues read-only queries.
func Analyze(cfg Config) (Report, error) {
	enumeration, err := Enumerate(cfg.StateDir, cfg.StoreDir)
	if err != nil {
		return Report{}, fmt.Errorf("read Nix GC roots in %s: %w", cfg.StateDir, err)
	}
	report := Report{
		StaleAfter: cfg.StaleAfter,
		RootsFound: len(enumeration.Roots),
		StaleLinks: len(enumeration.Stale),
		Unreadable: enumeration.Unreadable,
	}
	report.StaleDirs = staleDirs(cfg.Home, enumeration.Stale)

	byDir := make(map[string]*Owner)
	var otherRoots []Root
	for _, root := range enumeration.Roots {
		kind, dir, ok := classify(cfg.Home, root.Link)
		if !ok {
			otherRoots = append(otherRoots, root)
			continue
		}
		owner := byDir[dir]
		if owner == nil {
			owner = &Owner{Dir: dir}
			byDir[dir] = owner
		}
		owner.Roots = append(owner.Roots, DevRoot{Root: root, Kind: kind})
	}

	otherClosure, otherInvalid, err := closureOf(cfg.Store, distinctTargets(otherRoots))
	if err != nil {
		return Report{}, fmt.Errorf("query closure of non-development roots: %w", err)
	}
	for _, root := range otherRoots {
		if otherInvalid[root.Target] {
			report.InvalidRoots++
		} else {
			report.OtherRoots++
		}
	}

	dirs := make([]string, 0, len(byDir))
	for dir := range byDir {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)

	closures := make(map[string]map[string]struct{}, len(dirs))
	holders := make(map[string]int)
	union := make(map[string]struct{})
	for _, dir := range dirs {
		owner := byDir[dir]
		closure, invalid, err := closureOf(cfg.Store, distinctTargets(rootsOf(owner.Roots)))
		if err != nil {
			return Report{}, fmt.Errorf("query closure of roots in %s: %w", dir, err)
		}
		valid := owner.Roots[:0]
		for _, root := range owner.Roots {
			if invalid[root.Target] {
				report.InvalidRoots++
			} else {
				valid = append(valid, root)
			}
		}
		owner.Roots = valid
		if len(owner.Roots) == 0 {
			continue
		}
		closures[dir] = closure
		for path := range closure {
			holders[path]++
			union[path] = struct{}{}
		}
	}

	sizes := map[string]int64{}
	if len(union) > 0 {
		paths := make([]string, 0, len(union))
		for path := range union {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		sizes, err = cfg.Store.Sizes(paths)
		if err != nil {
			return Report{}, fmt.Errorf("query store path sizes: %w", err)
		}
		for _, path := range paths {
			if _, exists := sizes[path]; !exists {
				return Report{}, fmt.Errorf("nix-store returned no size for %s", path)
			}
		}
	}

	now := cfg.Now()
	for _, dir := range dirs {
		owner := byDir[dir]
		closure, exists := closures[dir]
		if !exists {
			continue
		}
		for path := range closure {
			size := sizes[path]
			owner.ClosureBytes += size
			_, heldElsewhere := otherClosure[path]
			if holders[path] == 1 && !heldElsewhere {
				owner.ExclusiveBytes += size
			}
		}
		owner.SharedBytes = owner.ClosureBytes - owner.ExclusiveBytes

		owner.Checkout = cfg.Inspect(dir, cfg.Home)
		for _, root := range owner.Roots {
			modified, err := cfg.LinkTime(root.Link)
			if err == nil && modified.After(owner.Newest) {
				owner.Newest = modified
			}
		}
		if !owner.Newest.IsZero() {
			owner.Age = now.Sub(owner.Newest)
			owner.Inactive = cfg.StaleAfter > 0 && owner.Age >= cfg.StaleAfter
		}
		report.Owners = append(report.Owners, *owner)
	}

	for path := range union {
		report.DevClosureBytes += sizes[path]
		if _, heldElsewhere := otherClosure[path]; !heldElsewhere {
			report.DevOnlyBytes += sizes[path]
		}
	}
	return report, nil
}

func rootsOf(devRoots []DevRoot) []Root {
	roots := make([]Root, len(devRoots))
	for index, root := range devRoots {
		roots[index] = root.Root
	}
	return roots
}

func staleDirs(home string, stale []StaleLink) []StaleDir {
	counts := make(map[string]int)
	for _, link := range stale {
		if _, dir, ok := classify(home, link.Target); ok {
			counts[dir]++
		}
	}
	result := make([]StaleDir, 0, len(counts))
	for dir, links := range counts {
		result = append(result, StaleDir{Dir: dir, Links: links})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Dir < result[j].Dir })
	return result
}
