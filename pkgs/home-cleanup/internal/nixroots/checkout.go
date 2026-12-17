package nixroots

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type CheckoutKind string

const (
	CheckoutRepository CheckoutKind = "Git checkout"
	CheckoutWorktree   CheckoutKind = "linked Git worktree"
	CheckoutOrphaned   CheckoutKind = "orphaned Git worktree"
	CheckoutNotGit     CheckoutKind = "not inside a Git checkout"
)

type Checkout struct {
	Kind CheckoutKind
	// Detail is the evidence behind Kind, for example the missing
	// registration directory of an orphaned worktree.
	Detail string
	Locked bool
}

// InspectCheckout classifies dir by reading Git metadata files directly. It
// starts at dir and looks at ancestors up to and including home. A linked
// worktree is orphaned only when the registration directory named by its
// .git file no longer exists.
func InspectCheckout(dir, home string) Checkout {
	for current := dir; ; current = filepath.Dir(current) {
		if checkout, found := inspectGitEntry(current); found {
			return checkout
		}
		if current == home || current == filepath.Dir(current) {
			return Checkout{Kind: CheckoutNotGit, Detail: "no .git in the directory or its parents"}
		}
	}
}

func inspectGitEntry(dir string) (Checkout, bool) {
	gitPath := filepath.Join(dir, ".git")
	info, err := os.Lstat(gitPath)
	if err != nil {
		return Checkout{}, false
	}
	if info.IsDir() {
		return Checkout{Kind: CheckoutRepository}, true
	}

	content, err := os.ReadFile(gitPath)
	if err != nil {
		return Checkout{Kind: CheckoutRepository, Detail: "cannot read " + gitPath}, true
	}
	value, found := strings.CutPrefix(strings.TrimSpace(string(content)), "gitdir:")
	if !found {
		return Checkout{Kind: CheckoutRepository}, true
	}
	gitDir := strings.TrimSpace(value)
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(dir, gitDir)
	}
	gitDir = filepath.Clean(gitDir)

	// Submodules use .git files too, but their gitdir is not a worktree
	// registration below <repository>/.git/worktrees.
	if filepath.Base(filepath.Dir(gitDir)) != "worktrees" {
		return Checkout{Kind: CheckoutRepository}, true
	}
	if _, err := os.Stat(gitDir); errors.Is(err, fs.ErrNotExist) {
		return Checkout{
			Kind:   CheckoutOrphaned,
			Detail: "worktree registration " + gitDir + " is missing",
		}, true
	}
	_, lockErr := os.Lstat(filepath.Join(gitDir, "locked"))
	return Checkout{Kind: CheckoutWorktree, Locked: lockErr == nil}, true
}
