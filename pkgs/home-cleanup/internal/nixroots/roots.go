// Package nixroots reports which Nix garbage-collector roots keep
// development-environment and build data alive. It is strictly read-only: it
// only reads symlinks below the Nix state directory and asks Nix for closure
// and size information. It never removes roots or collects garbage.
//
// Root discovery deliberately does not use `nix-store --gc --print-roots`:
// Nix's root scanner unlinks stale links in gcroots/auto while listing them,
// which would modify the roots this report is meant to observe.
package nixroots

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
)

// Root is a persistent GC root: Link is the location that keeps Target
// (a top-level store path) alive.
type Root struct {
	Link   string
	Target string
}

// StaleLink is an indirect root in gcroots/auto whose referent no longer
// exists. Nix does not treat it as a root.
type StaleLink struct {
	Entry  string
	Target string
}

type Enumeration struct {
	Roots []Root
	Stale []StaleLink
	// Unreadable lists locations that could not be read. Roots below them
	// are unknown, so reachability claims are not provable.
	Unreadable []string
}

// Nix's base-32 hash alphabet omits e, o, t and u; names allow a small
// punctuation set. Anything else is not a store path (Nix's BadStorePath).
var storeBaseName = regexp.MustCompile(`^[0-9a-df-np-sv-z]{32}-[A-Za-z0-9+._?=-]+$`)

// StorePathOf returns the top-level store path containing path, or "" when
// path is outside the store or its first component is not a valid store path
// name.
func StorePathOf(storeDir, path string) string {
	prefix := strings.TrimSuffix(storeDir, "/") + "/"
	if !strings.HasPrefix(path, prefix) {
		return ""
	}
	first, _, _ := strings.Cut(path[len(prefix):], "/")
	if !storeBaseName.MatchString(first) {
		return ""
	}
	return prefix + first
}

type enumerator struct {
	storeDir string
	autoDir  string
	result   Enumeration
}

// Enumerate mirrors the persistent-root scan of Nix's LocalStore::findRoots
// over <stateDir>/gcroots and <stateDir>/profiles, without its stale-link
// removal. Runtime and temporary roots are not included.
func Enumerate(stateDir, storeDir string) (Enumeration, error) {
	gcRoots := filepath.Join(stateDir, "gcroots")
	if _, err := os.Lstat(gcRoots); err != nil {
		return Enumeration{}, err
	}
	walker := &enumerator{storeDir: storeDir, autoDir: filepath.Join(gcRoots, "auto")}
	walker.visit(gcRoots)
	walker.visit(filepath.Join(stateDir, "profiles"))

	roots := walker.result.Roots
	sort.Slice(roots, func(i, j int) bool {
		if roots[i].Link != roots[j].Link {
			return roots[i].Link < roots[j].Link
		}
		return roots[i].Target < roots[j].Target
	})
	walker.result.Roots = dedupeRoots(roots)
	sort.Slice(walker.result.Stale, func(i, j int) bool {
		return walker.result.Stale[i].Entry < walker.result.Stale[j].Entry
	})
	sort.Strings(walker.result.Unreadable)
	return walker.result, nil
}

func dedupeRoots(roots []Root) []Root {
	unique := roots[:0]
	for _, root := range roots {
		if len(unique) > 0 && unique[len(unique)-1] == root {
			continue
		}
		unique = append(unique, root)
	}
	return unique
}

func vanished(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func (walker *enumerator) fail(path string, err error) {
	if vanished(err) {
		return
	}
	walker.result.Unreadable = append(walker.result.Unreadable, path)
}

func (walker *enumerator) visit(path string) {
	info, err := os.Lstat(path)
	if err != nil {
		walker.fail(path, err)
		return
	}
	switch {
	case info.IsDir():
		entries, err := os.ReadDir(path)
		if err != nil {
			walker.fail(path, err)
			return
		}
		for _, entry := range entries {
			walker.visit(filepath.Join(path, entry.Name()))
		}
	case info.Mode()&fs.ModeSymlink != 0:
		walker.visitLink(path)
	case info.Mode().IsRegular():
		if storeBaseName.MatchString(filepath.Base(path)) {
			walker.result.Roots = append(walker.result.Roots, Root{
				Link:   path,
				Target: strings.TrimSuffix(walker.storeDir, "/") + "/" + filepath.Base(path),
			})
		}
	}
}

func (walker *enumerator) visitLink(path string) {
	target, err := os.Readlink(path)
	if err != nil {
		walker.fail(path, err)
		return
	}
	if inStore(walker.storeDir, target) {
		// Like Nix, a store-internal target that is not a valid store path
		// (BadStorePath) is ignored rather than treated as an indirect root.
		if storePath := StorePathOf(walker.storeDir, target); storePath != "" {
			walker.result.Roots = append(walker.result.Roots, Root{Link: path, Target: storePath})
		}
		return
	}

	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	target = filepath.Clean(target)
	referent, err := os.Lstat(target)
	if err != nil {
		if vanished(err) {
			if filepath.Dir(path) == walker.autoDir {
				walker.result.Stale = append(walker.result.Stale, StaleLink{Entry: path, Target: target})
			}
			return
		}
		walker.fail(target, err)
		return
	}
	if referent.Mode()&fs.ModeSymlink == 0 {
		return
	}
	storeTarget, err := os.Readlink(target)
	if err != nil {
		walker.fail(target, err)
		return
	}
	if storePath := StorePathOf(walker.storeDir, storeTarget); storePath != "" {
		walker.result.Roots = append(walker.result.Roots, Root{Link: target, Target: storePath})
	}
}

// inStore mirrors Nix's isInStore: path lies strictly below storeDir.
func inStore(storeDir, path string) bool {
	prefix := strings.TrimSuffix(storeDir, "/") + "/"
	return len(path) > len(prefix) && strings.HasPrefix(path, prefix)
}
