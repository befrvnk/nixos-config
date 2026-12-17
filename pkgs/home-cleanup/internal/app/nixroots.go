package app

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/befrvnk/nixos-config/pkgs/home-cleanup/internal/cleanup"
	"github.com/befrvnk/nixos-config/pkgs/home-cleanup/internal/nixroots"
)

const (
	defaultStaleDays   = 30
	maxOwnersListed    = 20
	maxStaleDirsListed = 10
)

// NixRootsFunc produces the read-only Nix GC root report for home.
type NixRootsFunc func(home string, staleAfter time.Duration) (nixroots.Report, error)

func parseNixRootsArgs(parsed parsedArgs, args []string) (parsedArgs, error) {
	parsed.staleDays = defaultStaleDays
	for index := 0; index < len(args); index++ {
		argument := args[index]
		value, hasValue := "", false
		if name, inline, found := strings.Cut(argument, "="); found && name == "--stale-days" {
			argument, value, hasValue = name, inline, true
		}
		switch argument {
		case "--verbose", "-v":
			parsed.verbose = true
		case "--help", "-h":
			parsed.help = true
		case "--stale-days":
			if !hasValue {
				index++
				if index >= len(args) {
					return parsedArgs{}, fmt.Errorf("--stale-days requires a number of days")
				}
				value = args[index]
			}
			days, err := strconv.Atoi(value)
			if err != nil || days < 0 {
				return parsedArgs{}, fmt.Errorf("--stale-days must be a non-negative whole number, got %q", value)
			}
			parsed.staleDays = days
		default:
			return parsedArgs{}, fmt.Errorf("unknown option for nix-roots: %s", argument)
		}
	}
	return parsed, nil
}

func runNixRoots(parsed parsedArgs, output, errorOutput io.Writer, dependencies Dependencies) int {
	if dependencies.NixRoots == nil {
		fmt.Fprintln(errorOutput, "error: Nix root analysis is not available")
		return 1
	}
	home, err := cleanup.CanonicalHome(dependencies.Home)
	if err != nil {
		fmt.Fprintf(errorOutput, "error: resolve home directory: %v\n", err)
		return 1
	}
	fmt.Fprintln(output, "Reading Nix GC roots and closures; this may take a while...")
	report, err := dependencies.NixRoots(home, time.Duration(parsed.staleDays)*24*time.Hour)
	if err != nil {
		fmt.Fprintf(errorOutput, "error: analyze Nix GC roots: %v\n", err)
		return 1
	}
	fmt.Fprintln(output)
	printNixRoots(output, report, parsed.verbose)
	return 0
}

func printNixRoots(output io.Writer, report nixroots.Report, verbose bool) {
	fmt.Fprintln(output, "Nix GC roots retained by development environments (read-only report)")
	fmt.Fprintln(output)
	fmt.Fprintln(output, "Nothing is deleted: roots are not removed and Nix garbage collection is not run.")
	fmt.Fprintln(output)

	developmentRoots := 0
	for _, owner := range report.Owners {
		developmentRoots += len(owner.Roots)
	}
	fmt.Fprintf(output, "Persistent GC roots examined: %d\n", report.RootsFound)
	fmt.Fprintf(output, "  development roots (.devenv, .direnv, result*): %d in %d projects/worktrees\n", developmentRoots, len(report.Owners))
	fmt.Fprintf(output, "  other roots (profiles, system, tools; not listed): %d\n", report.OtherRoots)
	if report.InvalidRoots > 0 {
		fmt.Fprintf(output, "  roots pointing at invalid store paths (retain nothing): %d\n", report.InvalidRoots)
	}
	if report.StaleLinks > 0 {
		fmt.Fprintf(output, "  stale links to missing paths (retain nothing): %d\n", report.StaleLinks)
	}
	if len(report.Unreadable) > 0 {
		fmt.Fprintf(output, "\nWarning: %d root location(s) could not be read (first: %s).\n", len(report.Unreadable), report.Unreadable[0])
		fmt.Fprintln(output, "They may keep some of the data below alive, so \"held only by\" figures are upper bounds.")
	}

	review, active := splitOwners(report.Owners)
	if len(report.Owners) == 0 {
		fmt.Fprintln(output, "\nNo development roots found below the home directory.")
	}
	if len(review) > 0 {
		fmt.Fprintf(output, "\nReview candidates (orphaned Git worktree, no Git checkout, or no root updated for %s):\n", staleDaysLabel(report.StaleAfter))
		printOwners(output, review, report.StaleAfter, verbose)
	}
	if len(active) > 0 {
		fmt.Fprintln(output, "\nOther development roots:")
		printOwners(output, active, report.StaleAfter, verbose)
	}
	printStaleDirs(output, report.StaleDirs, verbose)

	var held int64
	for _, owner := range report.Owners {
		held += owner.ExclusiveBytes
	}
	fmt.Fprintln(output)
	fmt.Fprintln(output, "Totals for development roots:")
	fmt.Fprintf(output, "  Closure of all development roots (union):             %10s\n", FormatBytes(report.DevClosureBytes))
	fmt.Fprintf(output, "  Sum of per-owner \"held only by\" figures:              %10s\n", FormatBytes(held))
	fmt.Fprintf(output, "  Unreachable from other roots if ALL were removed:     %10s (upper bound)\n", FormatBytes(report.DevOnlyBytes))

	fmt.Fprintln(output)
	fmt.Fprintln(output, "How to read these figures:")
	fmt.Fprintln(output, "  - Sizes are NAR sizes of Nix store paths, not disk usage. Files in the project's own")
	fmt.Fprintln(output, "    .devenv/.direnv directories are not store data and are not counted.")
	fmt.Fprintln(output, "  - \"Closure\" includes dependencies shared with other roots and is NOT reclaimable.")
	fmt.Fprintln(output, "  - \"Held only by this owner\" counts closure paths that no other persistent GC root")
	fmt.Fprintln(output, "    reaches. It is an upper bound, not a promise: running processes, temporary roots,")
	fmt.Fprintln(output, "    unreadable roots and the keep-derivations/keep-outputs settings are not modelled,")
	fmt.Fprintln(output, "    and data shared between several development owners is only freed once every one")
	fmt.Fprintln(output, "    of them is removed.")
	fmt.Fprintln(output, "  - Worktree status is a hint from Git metadata and root timestamps; verify with")
	fmt.Fprintln(output, "    `git worktree list` before removing anything.")
	fmt.Fprintln(output, "  - To release space, remove the roots you no longer need yourself, then run plain Nix")
	fmt.Fprintln(output, "    garbage collection (`nix store gc`). Do not use `nh clean all` for this unless you")
	fmt.Fprintln(output, "    pass --no-gcroots (and try --dry first): it also deletes the .direnv and result*")
	fmt.Fprintln(output, "    roots of projects you still use. home-cleanup never removes roots or runs GC.")
}

func staleDaysLabel(staleAfter time.Duration) string {
	if staleAfter <= 0 {
		return "age checks disabled"
	}
	return fmt.Sprintf("%d days", int(staleAfter.Hours()/24))
}

func splitOwners(owners []nixroots.Owner) (review, active []nixroots.Owner) {
	for _, owner := range owners {
		if owner.NeedsReview() {
			review = append(review, owner)
		} else {
			active = append(active, owner)
		}
	}
	for _, group := range [][]nixroots.Owner{review, active} {
		sort.SliceStable(group, func(i, j int) bool {
			if group[i].ExclusiveBytes != group[j].ExclusiveBytes {
				return group[i].ExclusiveBytes > group[j].ExclusiveBytes
			}
			return group[i].Dir < group[j].Dir
		})
	}
	return review, active
}

func printOwners(output io.Writer, owners []nixroots.Owner, staleAfter time.Duration, verbose bool) {
	listed := owners
	if !verbose && len(listed) > maxOwnersListed {
		listed = listed[:maxOwnersListed]
	}
	for _, owner := range listed {
		printOwner(output, owner, staleAfter, verbose)
	}
	if len(listed) < len(owners) {
		fmt.Fprintf(output, "  ... and %d more, smaller by held-only size (use --verbose to list all)\n", len(owners)-len(listed))
	}
}

func printOwner(output io.Writer, owner nixroots.Owner, staleAfter time.Duration, verbose bool) {
	fmt.Fprintf(output, "  %s\n", owner.Dir)

	status := string(owner.Checkout.Kind)
	if owner.Checkout.Detail != "" {
		status += " (" + owner.Checkout.Detail + ")"
	}
	if owner.Checkout.Locked {
		status += ", locked"
	}
	if !owner.Newest.IsZero() {
		status += fmt.Sprintf("; newest root %d days old", int(owner.Age.Hours()/24))
		if owner.Inactive {
			status += fmt.Sprintf(" (>= %s)", staleDaysLabel(staleAfter))
		}
	}
	fmt.Fprintf(output, "      status: %s\n", status)
	fmt.Fprintf(output, "      roots:  %s\n", describeRoots(owner.Roots))
	fmt.Fprintf(output, "      Nix closure %s (incl. shared); held only by this owner %s; shared with other roots %s\n",
		FormatBytes(owner.ClosureBytes), FormatBytes(owner.ExclusiveBytes), FormatBytes(owner.SharedBytes))
	if verbose {
		for _, root := range owner.Roots {
			fmt.Fprintf(output, "        %s -> %s\n", root.Link, root.Target)
		}
	}
}

func describeRoots(roots []nixroots.DevRoot) string {
	counts := map[nixroots.RootKind]int{}
	for _, root := range roots {
		counts[root.Kind]++
	}
	var parts []string
	for _, kind := range []nixroots.RootKind{nixroots.KindDevenv, nixroots.KindDirenv, nixroots.KindResult} {
		if counts[kind] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", kind, counts[kind]))
		}
	}
	return fmt.Sprintf("%d (%s)", len(roots), strings.Join(parts, ", "))
}

func printStaleDirs(output io.Writer, dirs []nixroots.StaleDir, verbose bool) {
	if len(dirs) == 0 {
		return
	}
	fmt.Fprintln(output, "\nProject directories with stale root links (the linked path is gone; these retain nothing):")
	listed := dirs
	if !verbose && len(listed) > maxStaleDirsListed {
		listed = listed[:maxStaleDirsListed]
	}
	for _, dir := range listed {
		fmt.Fprintf(output, "  %s (%d link(s))\n", dir.Dir, dir.Links)
	}
	if len(listed) < len(dirs) {
		fmt.Fprintf(output, "  ... and %d more (use --verbose to list all)\n", len(dirs)-len(listed))
	}
}
