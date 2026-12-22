# Cloudflare R2 Nix Binary Cache

This repository publishes compiled open-source packages (such as patched
Noctalia, `umbriel`, `xdg-desktop-portal-umbriel`, `luciole`, `runtime-tools`,
`bootvine`, `home-cleanup`, `kleinanzeigen`, and `falcon-observer`) plus
`hermi`'s Raspberry Pi system closure delta to a self-hosted Nix binary cache
backed by Cloudflare R2 at `https://nix-cache.befrvnk.dev`.

Both GitHub Actions runners and local hosts (`framework`, `macbook`, and
`hermi`) pull signed NARs over public HTTPS with zero egress fees and zero
client secrets. Unfree/proprietary desktop packages are deliberately excluded
so no proprietary binaries are redistributed publicly.

## Architecture

- **Bucket:** `nix-cache` (Cloudflare R2, `WEUR`, Standard storage, 10 GB/month free tier)
- **Public URL:** `https://nix-cache.befrvnk.dev` (R2 Custom Domain, TLS >= 1.2)
- **Edge caching:** Cloudflare Cache Rule on `befrvnk.dev` caches immutable
  `https://nix-cache.befrvnk.dev/nar/*` archives at the edge (`max-age=31536000`),
  leaving `*.narinfo` and `nix-cache-info` uncached so publishes and GC take
  effect immediately.
- **Priority:** `42` in `nix-cache-info` (behind `nixos.snix.store` at `39` and
  `cache.nixos.org` at `40`, so official caches always take precedence); `hermi`
  overrides to `priority=50` so `nixos-raspberrypi.cachix.org` (`41`) stays ahead.
- **Public signing key:** `nix-cache.befrvnk.dev-1:GV3GIMduyAOH+SEGNr6kCS8xxQnjAYfhFg0IMJM2XBo=`
- **Trust configuration:** Declared in `shared/caches.nix` and mirrored in
  `flake.nix` (`checks.<system>.cache-trust` keeps both synchronized); `hermi`
  declares it explicitly in `hosts/hermi/default.nix` (`accept-flake-config = false`).
- **CI runner store cache:** `.github/workflows/build-check.yml` layers
  `nix-community/cache-nix-action` (4 GB cap per OS, auto-purging stale keys on
  `main`) on top of R2 to keep flake inputs and linter/test toolchains warm.
- **Lifecycle rule:** `abort-incomplete-multipart-uploads` aborts stalled
  multipart uploads after 24 hours.

## CI Publishing (`main` only)

`.github/workflows/r2-cache-publish.yml` runs inside the `nix-cache-publish`
GitHub Environment, whose deployment branch policy restricts secrets strictly
to `main`:

- Triggered automatically by `.github/workflows/build-check.yml` after
  `linux-checks` (`publish-r2-linux`) and `darwin-checks` (`publish-r2-darwin`)
  pass on a push to `main`.
- Triggered automatically by `.github/workflows/flake-update.yml` after a daily
  update commits to `main`.
- Can be triggered manually via `workflow_dispatch`.

The upload logic lives in `scripts/publish-r2-cache.sh`:

1. Evaluates each target's `.outPath` without building and checks whether its
   `.narinfo` already exists in `https://nix-cache.befrvnk.dev` or
   `https://cache.nixos.org`. When everything is already cached, the job exits
   in seconds.
2. Builds only uncached targets, walks their runtime closure, and filters out
   any store path already served by `cache.nixos.org` or `nix-cache.befrvnk.dev`.
3. Stages signed `zstd`-compressed NARs into a local `file://` binary cache via
   `nix copy` (avoiding `nix copy --no-recursive` reference-integrity errors
   against upstream `cache.nixos.org` dependencies), then uploads only the
   filtered `.nar.zst` and `.narinfo` pairs to R2 with `aws s3 cp` (NAR before
   `.narinfo` for atomic visibility, with `AWS_REQUEST_CHECKSUM_CALCULATION=when_required`
   and `AWS_RESPONSE_CHECKSUM_VALIDATION=when_required`).

## Garbage Collection

`.github/workflows/r2-cache-gc.yml` runs `scripts/gc-r2-cache.sh` weekly
(Sundays at `03:23 UTC`, and on manual `workflow_dispatch` with optional
`dry-run` and `retention-days` inputs) inside `nix-cache-publish` (without
passing `NIX_CACHE_SIGNING_KEY`):

1. Evaluates the shared active `main` targets from `scripts/r2-cache-targets.sh`
   (Linux, Darwin, and `hermi`) and marks their `.narinfo` entries in R2 as roots.
2. Marks every `.narinfo` newer than `retention-days` (default `30` days) as a
   root so recent rollbacks and in-flight PRs stay cached.
3. Walks transitive `References:` inside R2 to mark all reachable `.narinfo`
   and `nar/*.nar.zst` objects, always preserving `nix-cache-info` and any
   unreferenced `nar/*` younger than 24 hours (protects in-flight uploads).
4. Sweeps unreferenced `.narinfo` files first, then unreferenced `nar/*`
   objects, so clients never observe a `.narinfo` pointing to a missing NAR.

## GitHub Environment Secrets & Variables

The `nix-cache-publish` environment (`Settings -> Environments`) requires:

- Variable `R2_ACCOUNT_ID`: Cloudflare account ID
- Secret `R2_ACCESS_KEY_ID`: Bucket-scoped R2 S3 API token (`Object Read & Write` on `nix-cache`)
- Secret `R2_SECRET_ACCESS_KEY`: Matching R2 S3 API secret key
- Secret `NIX_CACHE_SIGNING_KEY`: Nix binary cache private signing key (`nix-cache.befrvnk.dev-1:...`)

Recreate the `main`-only branch policy if needed:

```bash
gh api -X PUT repos/befrvnk/nixos-config/environments/nix-cache-publish \
  --input - <<<'{"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}'
gh api -X POST repos/befrvnk/nixos-config/environments/nix-cache-publish/deployment-branch-policies \
  -f name=main -f type=branch
```
