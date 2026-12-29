# Nix Configuration Agent Guidelines

Multi-platform: **NixOS** (Framework laptop) and **macOS/Darwin** (MacBook Pro M4).

## Build & Test Commands

**AI Agents:** Do NOT run `sudo` commands. Ask user to run manually.

| Task | NixOS | Darwin |
|------|-------|--------|
| Rebuild | `rebuild switch` or `nh os switch .` | `nh darwin switch .` |
| Test (no boot) | `nh os test .` | N/A |
| Build only | `nh os build .` | `nh darwin build .` |
| Update + rebuild | `nix flake update && rebuild switch` | `nix flake update --accept-flake-config && nh darwin switch .` |
| Cleanup | `nh clean all --keep 5` | `nh clean all --keep 5` |
| Check flake | `nix flake check --accept-flake-config` | `nix build .#darwinConfigurations.macbook.system --dry-run --accept-flake-config` |
| Format | `nix fmt` | `nix fmt` |
| Lint | `statix check .` | `statix check .` |

**Notes:**
- Always use `--accept-flake-config` flag with nix commands (trusts cachix)
- `nix flake check` evaluates ALL configs - use dry-run build on Darwin
- Devenv scripts (`rebuild`, `check`) include flags automatically
- Avoid legacy: `nixos-rebuild`, `nix-collect-garbage` → use `nh` instead

**Safe for agents:** devenv scripts, nh commands, nix commands with flags, git operations, `systemctl --user`, file operations.

**Requires sudo (DO NOT RUN):** rollback, hardware scans, system services.

## Code Style

- **Formatting:** `nixfmt` (RFC style) via pre-commit hooks
- **Naming:** kebab-case files, camelCase variables
- **Sorting:** Alphabetize imports and lists
- **Scripts:** Externalize >5 lines to `.sh` files, use `pkgs.writeShellScript` with explicit PATH
- **Merging:** Prefer `lib.mkMerge` for readability
- **Comments:** Minimal, prefer self-documenting code

### Nushell
Default shell on NixOS. Key differences from bash:
- Chain with `;` not `&&` (logical AND in Nushell)
- Environment: `$env.VAR` not `$VAR`
- No `&` for background - use `bash -c "cmd &"`

## Development Workflow

1. Read existing code before modifying
2. Make changes
3. Test: `nh os test .` (NixOS) or `nix flake check --accept-flake-config` (Darwin)
4. Lint: `statix check .` for Nix, `shellcheck` for scripts
5. Apply: `rebuild switch` (NixOS) or `nh darwin switch .` (Darwin)
6. Update docs if needed
7. Commit with descriptive message

## Project Structure

```
nixos-config/
├── flake.nix              # Entry point
├── lib/                   # mkHost, mkDarwinHost builders
├── hosts/
│   ├── framework/         # NixOS (hardware-configuration.nix, home.nix)
│   └── macbook-darwin/    # Darwin (all-in-one default.nix)
├── modules/               # NixOS system modules only
│   ├── desktop/hardware/services/system/theming/
├── home-manager/
│   ├── nixos/             # NixOS-specific (umbriel/, noctalia/, appearance.nix)
│   ├── darwin/            # Darwin-specific (ghostty, packages)
│   ├── shared/            # Cross-platform (git, starship, atuin, ssh)
│   └── mcp/               # MCP server configurations
├── overlays/              # Package modifications
├── shared/appearance.nix  # Central font, cursor, and TTY palette definitions
├── scripts/               # Maintenance and update scripts
├── tools/                 # Go runtime helpers, event watchers, and CI/reporting tools
└── docs/                  # Detailed guides
```

### Runtime Tools & Checks (`tools/`)

Go owns both what runs on user machines and the repo's build-time verification
checks. All former runtime Python scripts, active event watchers
(`umbriel-power-mode`, `audio-idle-inhibit`, `bluetooth-auto-on-ac`,
`fprintd-lid-monitor`, `power-profile-auto-switch`, `spotify-suspend-handler`,
`1password-lock-on-suspend`), C++ probe extractors (`extract-bar-geometry`,
`extract-tray-anchor`), desktop session/greeter checks
(`check-noctalia-greeter`, `check-umbriel-session`), and the Noctalia overview
suite (`check-noctalia-overview`) live here as Go (`tools/cmd/<tool>/` per
binary, logic + tests in `tools/<package>/`), packaged as `pkgs.runtime-tools`
(`pkgs/runtime-tools/package.nix`, overlay `overlays/runtime-tools.nix`).
`checks.<system>.runtime-tools` builds the module and runs `go test`,
including the golden files under `tools/*/testdata`. Keep the module
stdlib-only: `vendorHash = null` means no dependency hashes to maintain.
Tests inside the module use seam variables where the old Python suite
used `unittest.mock.patch`.

See subdirectory AGENTS.md files for detailed patterns:
- `modules/AGENTS.md` - NixOS system module patterns
- `home-manager/AGENTS.md` - Home-manager organization
- `home-manager/nixos/AGENTS.md` - NixOS-specific gotchas (audio, power, theming)
- `home-manager/darwin/AGENTS.md` - Darwin-specific gotchas
- `hosts/AGENTS.md` - Host configuration patterns

## Module System
- `lib.mkForce` - highest priority override
- `lib.mkDefault` - lowest priority default
- `lib.mkMerge` - combine attribute sets
- `lib.mkIf` - conditional config
- `lib.mkBefore/mkAfter` - order list items

## Path References
- **Nix store:** `${pkgs.tool}/bin/tool`
- **Relative imports:** `./file.nix`
- **Cross-module:** `../../path/to/module`
- **Home directory:** `config.home.homeDirectory` (NixOS: `/home/frank`, Darwin: `/Users/frank`)

## Git Commits

Format: `<type>: <summary>`

Types: Add, Update, Fix, Refactor, Remove, Document

Good: `Add battery monitoring with event-driven alerts`
Bad: `Update config`

Commit after each logical change that builds. Related changes in one commit.

## Pre-commit Hooks

- `nixfmt`, `deadnix` and `statix` run automatically on commit for `.nix` files;
  `shellcheck` runs for shell scripts
- `deadnix` fails the commit when unused code is left behind
- Manual: `nix fmt`, `deadnix .`, `statix check .`
- Skip (emergency only): `git commit --no-verify`
- If hook fails: fix file, stage, commit again

## Documentation

Update docs when making changes:
1. README.md - user-facing features
2. docs/ - detailed technical guides
3. AGENTS.md files - patterns and gotchas

Detailed guides in docs/:
- structure.md, adding-packages.md, new-host.md, r2-binary-cache.md
- secure-boot.md, fingerprint-setup.md (NixOS)
- noctalia-overview.md, screen-lock-and-suspend.md (NixOS)
- macbook-darwin-setup.md (Darwin)

## Common Gotchas (All Platforms)

- **Binary-cache trust:** The Lantian endpoint and key were removed after its server compromise. Do not restore them just to fix cache misses. Mirror cache changes between `shared/caches.nix` and the literal flake lists; `checks.<system>.cache-trust` prevents drift/reintroduction. Until removal is activated, build with `--option substitute false`. Removing trust does not verify old store artifacts or the existing kernel.

- **State versions:** Never change (NixOS: `25.05`, Darwin system: `5`)
- **Home directory:** Use `config.home.homeDirectory` for portability
- **Claude Code plugin marketplace schema:** `extraKnownMarketplaces` requires a nested object, not a plain string path — `{ "local": { "source": { "source": "directory", "path": "/abs/path" } } }`. A plain string crashes Claude Code on startup with no error message.
- **Claude Code marketplace.json schema:** Requires `owner: { name: "..." }` at top level and `author: { name: "..." }` per plugin entry. Missing `owner` causes parse failure. `lspServers` lives inline in marketplace.json (not in a separate plugin.json), matching the official marketplace pattern.
- **Claude Code plugin source directory:** The `source` path in marketplace.json (e.g. `./plugins/nix-lsp`) must physically exist on disk. A README.md file is sufficient to satisfy this check.
- **Claude Code installed_plugins.json:** Write declaratively (full file replacement) rather than jq-merging, so removed plugins are cleaned up automatically on rebuild.
- **Insecure Electron:** When nixpkgs marks an Electron version as EOL/insecure, packages depending on it (e.g. `slack`, `notion-app`) break the NixOS build. Add the version to `nixpkgs.config.permittedInsecurePackages` in `modules/system/packages.nix`. Remove the permit once nixpkgs updates the dependent packages to a supported Electron version.
- **CI forbids import-from-derivation:** `nix flake check --no-build` evaluates read-only with `allow-import-from-derivation` off, so importing a file that lives inside a derivation output (e.g. `pkgs.umbriel.src + "/nix/home-module.nix"`) fails CI with `error: path '…-source.drv' is not valid`. Anything read during evaluation must be a `flake = false` input instead (see the `umbriel` input).
- **`nixConfig` keys must be canonical:** Nix only knows `extra-substituters` / `extra-trusted-public-keys`; the `trusted-extra-*` spellings are unknown settings that are silently ignored by flake `nixConfig`, so declared caches never take effect. `checks.cache-trust` compares the lists but cannot catch the wrong key name.
