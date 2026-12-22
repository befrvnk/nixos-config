#!/usr/bin/env bash
# Shared flake targets published to and retained by the Cloudflare R2 binary
# cache (https://nix-cache.befrvnk.dev). Keep only open-source compiled
# packages and hermi's system closure here; unfree desktop apps must not be
# published to the public cache.

# shellcheck disable=SC2034
R2_LINUX_TARGETS=(
  .#nixosConfigurations.framework.config.home-manager.users.frank.programs.noctalia.package
  .#nixosConfigurations.framework.config.home-manager.users.frank.programs.hunk.package
  .#nixosConfigurations.framework.config.home-manager.users.frank.programs.luciole.package
  .#nixosConfigurations.framework.config.programs.umbriel.package
  .#nixosConfigurations.framework.config.programs.umbriel.portalPackage
  .#nixosConfigurations.framework.config.services.bootvine.package
  .#checks.x86_64-linux.runtime-tools
  .#checks.x86_64-linux.home-cleanup
  .#checks.x86_64-linux.kleinanzeigen
)

# shellcheck disable=SC2034
R2_DARWIN_TARGETS=(
  .#checks.aarch64-darwin.falcon-observer
  .#checks.aarch64-darwin.runtime-tools
  .#checks.aarch64-darwin.home-cleanup
  .#checks.aarch64-darwin.kleinanzeigen
  .#darwinConfigurations.macbook.config.home-manager.users.frank.programs.hunk.package
)

# shellcheck disable=SC2034
R2_HERMI_TARGETS=(
  .#nixosConfigurations.hermi.config.system.build.toplevel
)
