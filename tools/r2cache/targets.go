// Package r2cache implements publishing and mark-and-sweep garbage collection
// for the Cloudflare R2 Nix binary cache.
package r2cache

import "fmt"

// Shared flake targets published to and retained by the Cloudflare R2 binary
// cache (https://nix-cache.befrvnk.dev). Keep only open-source compiled
// packages and hermi's system closure here; unfree desktop apps must not be
// published to the public cache.
var (
	LinuxTargets = []string{
		".#nixosConfigurations.framework.config.home-manager.users.frank.programs.noctalia.package",
		".#nixosConfigurations.framework.config.home-manager.users.frank.programs.hunk.package",
		".#nixosConfigurations.framework.config.home-manager.users.frank.programs.luciole.package",
		".#nixosConfigurations.framework.config.programs.umbriel.package",
		".#nixosConfigurations.framework.config.programs.umbriel.portalPackage",
		".#nixosConfigurations.framework.config.services.bootvine.package",
		".#checks.x86_64-linux.runtime-tools",
		".#checks.x86_64-linux.home-cleanup",
		".#checks.x86_64-linux.kleinanzeigen",
	}

	DarwinTargets = []string{
		".#checks.aarch64-darwin.falcon-observer",
		".#checks.aarch64-darwin.runtime-tools",
		".#checks.aarch64-darwin.home-cleanup",
		".#checks.aarch64-darwin.kleinanzeigen",
		".#darwinConfigurations.macbook.config.home-manager.users.frank.programs.hunk.package",
	}

	HermiTargets = []string{
		".#nixosConfigurations.hermi.config.system.build.toplevel",
	}
)

// ResolveTargets combines an optional named target set with explicit flake
// installables.
func ResolveTargets(targetSet string, explicit []string) ([]string, error) {
	var out []string
	switch targetSet {
	case "":
	case "linux":
		out = append(out, LinuxTargets...)
	case "darwin":
		out = append(out, DarwinTargets...)
	case "hermi":
		out = append(out, HermiTargets...)
	case "all":
		out = append(out, LinuxTargets...)
		out = append(out, DarwinTargets...)
		out = append(out, HermiTargets...)
	default:
		return nil, fmt.Errorf("unknown target set %q (expected linux, darwin, hermi, or all)", targetSet)
	}
	out = append(out, explicit...)
	if len(out) == 0 {
		return nil, fmt.Errorf("no targets specified (use --target-set or pass flake installables)")
	}
	return out, nil
}
