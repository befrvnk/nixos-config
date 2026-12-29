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
- **Lifecycle rule:** `abort-incomplete-multipart-uploads` aborts stalled
  multipart uploads after 24 hours.

## CI Publishing (`main` only)

Publishing jobs use the `nix-cache-publish` GitHub Environment, whose deployment
branch policy restricts secrets to `main`.

- **Linux:** `.github/workflows/r2-cache-publish.yml` runs after `linux-checks`
  passes on a push to `main`, after a daily update commits to `main`, or on
  manual dispatch.
- **Darwin:** `.github/workflows/darwin-check.yml` takes `workflow_run.head_sha`
  from a successful **Nix Configuration Build Check** push run on `main`.
  Daily updates use `GITHUB_TOKEN`, so their pushes don't trigger Build Check.
  Instead `dispatch-darwin` sends `repository_dispatch` (`flake-update-committed`)
  with the new SHA using `contents: write`. If all three attempts fail, re-run
  just that job to retry the same SHA. Its failure does not block Linux or
  `hermi` publishing or fail the daily update.

Both automatic Darwin triggers run on the default branch. Before running any
project code, the job verifies the requested SHA is in that `main` history
(first-parent history for daily updates) and checks it out. One `macos-15`
runner performs the dry-run and native checks even on a warm cache, then
publishes only if they pass. Concurrency is per commit:
new commits don't displace pending checks or interrupt uploads. To run manually,
dispatch **Darwin Native Build Check** on `main`. Other refs and path-filtered
PRs run the same checks without the publishing environment.

The upload logic lives in `tools/r2cache` (`r2-cache-publish`):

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

`.github/workflows/r2-cache-gc.yml` runs `r2-cache-gc` (`tools/r2cache`) weekly
(Sundays at `03:23 UTC`, and on manual `workflow_dispatch` with optional
`dry-run` and `retention-days` inputs) inside `nix-cache-publish` (without
passing `NIX_CACHE_SIGNING_KEY`):

1. Evaluates the shared active `main` targets defined in `tools/r2cache/targets.go`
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
