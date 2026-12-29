# Development Environment

This repo uses **devenv** with **direnv** for a reproducible project shell.

## What It Provides

- automatic shell activation via `direnv`
- git hooks on commit
- Claude Code slash commands and hooks
- repo-local helper commands like `rebuild`, `clean`, and `flake-update`
- linting and packaging tools such as `nixfmt`, `statix`, `shellcheck`, `deadnix`, and `nurl`

## First-Time Setup

```bash
cd ~/nixos-config
direnv allow
```

If you have not installed the system config yet, apply it first with:

### NixOS
```bash
rebuild switch
# or
nh os switch .
```

### Darwin
```bash
nh darwin switch .
```

## Daily Usage

Just enter the repository:

```bash
cd ~/nixos-config
```

The shell activates automatically.

### Git worktrees

Worktrunk does not approve `.envrc` files. direnv checks both the file path and
its contents. After `wt switch --create my-branch`, review the new worktree's
`.envrc` and any scripts it loads. If you trust them, run in that worktree:

```bash
direnv allow
```

Review changes before approving a blocked `.envrc` again. Removing the hook
does not revoke previous approvals; use `direnv deny` in a worktree to revoke one.

## Available Commands

### General
```bash
clean [N]                 # Keep the last N generations (default: 5)
flake-update              # Update flake inputs and package metadata
nix fmt                   # Format Nix files
deadnix .                 # Find unused code in Nix files
statix check .            # Lint Nix files
shellcheck scripts/*.sh   # Lint top-level helper scripts
```

`flake-update` invokes `scripts/flake-update.sh` and uses the token from
`GITHUB_TOKEN`, or the token stored by `gh auth login`, to avoid GitHub's low
unauthenticated API rate limit. The same script runs automatically in GitHub
Actions (`.github/workflows/flake-update.yml`) every day at 21:37 UTC (and via
manual dispatch); it runs the Linux checks, the `hermi` build, and Linux-side
evaluation of `darwinConfigurations.macbook` and all `aarch64-darwin` checks via
`.github/workflows/build-check.yml` against the updated tree and pushes a
`chore: flake-update` commit to `main` only after the checks pass and the
`hermi` closure is published. Each new commit triggers
`.github/workflows/darwin-check.yml` separately for native macOS checks and
Darwin cache publishing, without blocking the daily update.

### NixOS-only helpers
```bash
rebuild                   # Build for next boot
rebuild switch            # Build and switch now
sysinfo                   # Show system information
generations               # List NixOS generations
wifi-debug                # Capture WiFi debug logs
tpm-rekey                 # Re-enroll TPM unlock material
```

## Git Hooks

Configured in `devenv.nix`.

Current commit-time hooks:
- `deadnix` - blocks commits that leave unused code
- `nixfmt`
- `shellcheck` - shell scripts only
- `statix`

Formatting does **not** run automatically after every Claude edit. It runs on commit, or when you explicitly run `nix fmt`.

## Claude Code Integration

`devenv.nix` defines Claude Code commands and hooks.

### Slash commands
- `/rebuild`
- `/boot`
- `/test`
- `/update`
- `/check`
- `/format`
- `/lint`
- `/clean`
- `/commit`
- `/firewall` (NixOS only)

### Hooks
- `protect-secrets`
- `nix-file-edited`

## Generated / Related Files

- `devenv.nix` - main devenv config
- `devenv.yaml` - devenv input config
- `.envrc` - direnv trigger
- `devenv.lock` - devenv lock file
- `.devenv/` - generated local environment artifacts
- `.mcp.json` - generated MCP configuration

## Notes

- the git hook config is generated from `devenv.nix`
- if devenv settings change, re-enter the repo or run `direnv allow` again
- helper scripts are designed to run from inside this repo's devenv shell
