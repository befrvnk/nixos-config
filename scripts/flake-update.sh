#!/usr/bin/env bash
# Updates flake.lock and custom package metadata under pkgs/.
set -euo pipefail

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd -- "$script_dir/.." && pwd)
cd "$repo_root"

retries="${FLAKE_UPDATE_RETRIES:-3}"
retry_delay="${FLAKE_UPDATE_RETRY_DELAY:-15}"

github_token="${GITHUB_TOKEN:-}"
if [[ -z "$github_token" ]] && command -v gh >/dev/null 2>&1; then
  github_token=$(gh auth token 2>/dev/null || true)
fi

if [[ -n "$github_token" ]]; then
  export GITHUB_TOKEN="$github_token"
  if [[ -n "${NIX_CONFIG:-}" ]]; then
    NIX_CONFIG="${NIX_CONFIG}"$'\n'"access-tokens = github.com=${github_token}"
  else
    NIX_CONFIG="access-tokens = github.com=${github_token}"
  fi
  export NIX_CONFIG
else
  echo "GitHub CLI is not authenticated; GitHub API rate limits may apply."
  echo "Run 'gh auth login' to enable authenticated updates."
fi

echo "Updating flake inputs..."
flake_updated=0
for ((attempt = 1; attempt <= retries; attempt++)); do
  if nix flake update --accept-flake-config; then
    flake_updated=1
    break
  fi
  echo "flake update failed (attempt $attempt of $retries)" >&2
  if ((attempt < retries)); then
    sleep "$retry_delay"
  fi
done

if ((flake_updated == 0)); then
  echo "Error: nix flake update failed after $retries attempts" >&2
  exit 1
fi

package_updaters=(
  "IntelliJ IDEA Community:./scripts/update-idea-community.sh"
  "Android Studio Canary:./scripts/update-android-studio-canary.sh"
  "OpenChamber:./scripts/update-openchamber.sh"
  "Supacode:./scripts/update-supacode.sh"
  "Google Antigravity:./scripts/update-google-antigravity.sh"
  "pi coding agent:./scripts/update-pi-coding-agent.sh"
  "Kotlin LSP:./scripts/update-kotlin-lsp.sh"
)

failed_updaters=()
for entry in "${package_updaters[@]}"; do
  name="${entry%%:*}"
  script="${entry#*:}"

  echo ""
  echo "Updating $name package..."
  if ! "$script"; then
    msg="$name update failed (upstream may be unavailable or format changed)"
    echo "⚠️  $msg" >&2
    if [[ "${GITHUB_ACTIONS:-}" == "true" ]]; then
      echo "::warning title=Package updater failed::$msg"
    fi
    failed_updaters+=("$name")
  fi
done

if ((${#failed_updaters[@]} > 0)) && [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
  {
    echo "### Package updater warnings"
    for name in "${failed_updaters[@]}"; do
      echo "- $name update script failed; skipped"
    done
    echo ""
  } >> "$GITHUB_STEP_SUMMARY"
fi
