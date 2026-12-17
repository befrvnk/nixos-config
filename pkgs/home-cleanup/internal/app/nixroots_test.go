package app

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/befrvnk/nixos-config/pkgs/home-cleanup/internal/nixroots"
)

const gib = int64(1024 * 1024 * 1024)

func sampleReport() nixroots.Report {
	return nixroots.Report{
		StaleAfter:   30 * 24 * time.Hour,
		RootsFound:   9,
		OtherRoots:   3,
		InvalidRoots: 1,
		StaleLinks:   2,
		StaleDirs:    []nixroots.StaleDir{{Dir: "/home/u/projects/gone", Links: 2}},
		Owners: []nixroots.Owner{
			{
				Dir:      "/home/u/projects/active",
				Roots:    []nixroots.DevRoot{{Root: nixroots.Root{Link: "/home/u/projects/active/.devenv/gc/shell", Target: "/nix/store/aaa-env"}, Kind: nixroots.KindDevenv}},
				Checkout: nixroots.Checkout{Kind: nixroots.CheckoutRepository},
				Newest:   time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), Age: 24 * time.Hour,
				ClosureBytes: 5 * gib, ExclusiveBytes: gib, SharedBytes: 4 * gib,
			},
			{
				Dir: "/home/u/projects/old-worktree",
				Roots: []nixroots.DevRoot{
					{Root: nixroots.Root{Link: "/home/u/projects/old-worktree/.devenv/gc/shell", Target: "/nix/store/bbb-env"}, Kind: nixroots.KindDevenv},
					{Root: nixroots.Root{Link: "/home/u/projects/old-worktree/result", Target: "/nix/store/ccc-pkg"}, Kind: nixroots.KindResult},
				},
				Checkout: nixroots.Checkout{Kind: nixroots.CheckoutOrphaned, Detail: "worktree registration /repo/.git/worktrees/old is missing"},
				Newest:   time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), Age: 90 * 24 * time.Hour, Inactive: true,
				ClosureBytes: 3 * gib, ExclusiveBytes: gib / 2, SharedBytes: 5 * gib / 2,
			},
		},
		DevClosureBytes: 7 * gib,
		DevOnlyBytes:    2 * gib,
	}
}

func runNixRootsCommand(t *testing.T, args []string, dependencies Dependencies) (int, string, string) {
	t.Helper()
	var output, errorOutput bytes.Buffer
	exitCode := Run(args, strings.NewReader(""), &output, &errorOutput, dependencies)
	return exitCode, output.String(), errorOutput.String()
}

func TestNixRootsReportIsReadOnlyAndExplainsFigures(t *testing.T) {
	home := t.TempDir()
	cache := createCache(t, home)
	var requestedStaleAfter time.Duration
	removeCalls := 0

	exitCode, output, errorOutput := runNixRootsCommand(t, []string{"nix-roots"}, Dependencies{
		Home:    home,
		Ignores: ignoreNothing{},
		Remove:  func(string) error { removeCalls++; return nil },
		NixRoots: func(_ string, staleAfter time.Duration) (nixroots.Report, error) {
			requestedStaleAfter = staleAfter
			return sampleReport(), nil
		},
	})
	if exitCode != 0 {
		t.Fatalf("exit=%d stderr=%s", exitCode, errorOutput)
	}
	if removeCalls != 0 {
		t.Fatalf("nix-roots invoked removal %d times", removeCalls)
	}
	if _, err := os.Stat(cache); err != nil {
		t.Fatalf("nix-roots changed the cache: %v", err)
	}
	if requestedStaleAfter != 30*24*time.Hour {
		t.Fatalf("default stale threshold = %v", requestedStaleAfter)
	}
	if strings.Contains(output, "Standard total") {
		t.Fatalf("nix-roots must not print the cache cleanup report: %s", output)
	}

	for _, want := range []string{
		"Nothing is deleted",
		"development roots (.devenv, .direnv, result*): 3 in 2 projects/worktrees",
		"stale links to missing paths (retain nothing): 2",
		"Review candidates (orphaned Git worktree, no Git checkout, or no root updated for 30 days):",
		"orphaned Git worktree (worktree registration /repo/.git/worktrees/old is missing); newest root 90 days old",
		"roots:  2 (devenv 1, result 1)",
		"Nix closure 3GiB (incl. shared); held only by this owner 512MiB; shared with other roots 2.5GiB",
		"Other development roots:",
		"/home/u/projects/gone (2 link(s))",
		"Unreachable from other roots if ALL were removed:",
		"2GiB (upper bound)",
		"is NOT reclaimable",
		"not disk usage",
		"home-cleanup never removes roots or runs GC",
		"`nix store gc`",
		"pass --no-gcroots",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("output is missing %q:\n%s", want, output)
		}
	}
	if strings.Index(output, "Review candidates") > strings.Index(output, "Other development roots") {
		t.Fatalf("review candidates must be listed first:\n%s", output)
	}
	if strings.Contains(output, " -> /nix/store/") {
		t.Fatalf("individual roots are only listed with --verbose:\n%s", output)
	}
}

func TestNixRootsVerboseListsEveryRoot(t *testing.T) {
	exitCode, output, errorOutput := runNixRootsCommand(t, []string{"nix-roots", "--verbose", "--stale-days=7"}, Dependencies{
		Home: t.TempDir(),
		NixRoots: func(_ string, staleAfter time.Duration) (nixroots.Report, error) {
			if staleAfter != 7*24*time.Hour {
				t.Errorf("stale threshold = %v", staleAfter)
			}
			return sampleReport(), nil
		},
	})
	if exitCode != 0 {
		t.Fatalf("exit=%d stderr=%s", exitCode, errorOutput)
	}
	if !strings.Contains(output, "/home/u/projects/old-worktree/result -> /nix/store/ccc-pkg") {
		t.Fatalf("missing root listing:\n%s", output)
	}
}

func TestNixRootsWarnsWhenSomeRootsAreUnreadable(t *testing.T) {
	report := sampleReport()
	report.Unreadable = []string{"/nix/var/nix/gcroots/per-user/other"}

	exitCode, output, _ := runNixRootsCommand(t, []string{"nix-roots"}, Dependencies{
		Home: t.TempDir(),
		NixRoots: func(string, time.Duration) (nixroots.Report, error) {
			return report, nil
		},
	})
	if exitCode != 0 {
		t.Fatalf("exit=%d", exitCode)
	}
	for _, want := range []string{
		"root location(s) could not be read (first: /nix/var/nix/gcroots/per-user/other)",
		"figures are upper bounds",
		"held only by this owner 512MiB",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("output is missing %q:\n%s", want, output)
		}
	}
}

func TestNixRootsLimitsListingsUnlessVerbose(t *testing.T) {
	report := nixroots.Report{}
	for index := 0; index < maxOwnersListed+5; index++ {
		report.Owners = append(report.Owners, nixroots.Owner{
			Dir:            "/home/u/projects/p" + strings.Repeat("x", index),
			Roots:          []nixroots.DevRoot{{Kind: nixroots.KindDirenv}},
			Checkout:       nixroots.Checkout{Kind: nixroots.CheckoutNotGit},
			ExclusiveBytes: int64(index) * 1024,
		})
	}
	run := func(args ...string) string {
		_, output, _ := runNixRootsCommand(t, append([]string{"nix-roots"}, args...), Dependencies{
			Home:     t.TempDir(),
			NixRoots: func(string, time.Duration) (nixroots.Report, error) { return report, nil },
		})
		return output
	}

	limited := run()
	if !strings.Contains(limited, "... and 5 more") || strings.Contains(limited, "/home/u/projects/p\n") {
		t.Fatalf("expected the smallest owners to be summarised:\n%s", limited)
	}
	if !strings.Contains(limited, "Review candidates") {
		t.Fatalf("owners without a Git checkout must be review candidates:\n%s", limited)
	}
	if full := run("--verbose"); strings.Contains(full, "... and") || !strings.Contains(full, "/home/u/projects/p\n") {
		t.Fatalf("--verbose must list every owner:\n%s", full)
	}
}

func TestNixRootsFailureModes(t *testing.T) {
	exitCode, _, errorOutput := runNixRootsCommand(t, []string{"nix-roots"}, Dependencies{Home: t.TempDir()})
	if exitCode != 1 || !strings.Contains(errorOutput, "not available") {
		t.Fatalf("missing dependency: exit=%d stderr=%s", exitCode, errorOutput)
	}

	exitCode, output, errorOutput := runNixRootsCommand(t, []string{"nix-roots"}, Dependencies{
		Home: t.TempDir(),
		NixRoots: func(string, time.Duration) (nixroots.Report, error) {
			return nixroots.Report{}, errors.New("cannot connect to daemon")
		},
	})
	if exitCode != 1 || !strings.Contains(errorOutput, "cannot connect to daemon") {
		t.Fatalf("analysis failure: exit=%d stderr=%s", exitCode, errorOutput)
	}
	if strings.Contains(output, "Nix GC roots retained") {
		t.Fatalf("no report may be printed after a failure:\n%s", output)
	}
}

func TestNixRootsArgumentErrors(t *testing.T) {
	for _, args := range [][]string{
		{"nix-roots", "--stale-days"},
		{"nix-roots", "--stale-days", "soon"},
		{"nix-roots", "--stale-days=-1"},
		{"nix-roots", "--yes"},
		{"nix-roots", "--projects"},
	} {
		exitCode, _, errorOutput := runNixRootsCommand(t, args, Dependencies{Home: t.TempDir()})
		if exitCode != 2 || !strings.Contains(errorOutput, "error:") {
			t.Errorf("%v: exit=%d stderr=%s", args, exitCode, errorOutput)
		}
	}

	exitCode, output, _ := runNixRootsCommand(t, []string{"nix-roots", "--help"}, Dependencies{})
	if exitCode != 0 || !strings.Contains(output, "nix-roots [--stale-days N]") {
		t.Fatalf("help: exit=%d output=%s", exitCode, output)
	}
}
