#!/usr/bin/env bash
# Build missing flake targets and upload their non-upstream runtime closure
# paths to the Cloudflare R2 Nix binary cache (signed with NIX_CACHE_SIGNING_KEY).
set -euo pipefail

if [ "$#" -lt 1 ]; then
  echo "Usage: $0 <flake-installable> [<flake-installable> ...]" >&2
  exit 1
fi

: "${R2_ACCOUNT_ID:?R2_ACCOUNT_ID must be set}"
: "${R2_ACCESS_KEY_ID:?R2_ACCESS_KEY_ID must be set}"
: "${R2_SECRET_ACCESS_KEY:?R2_SECRET_ACCESS_KEY must be set}"
: "${NIX_CACHE_SIGNING_KEY:?NIX_CACHE_SIGNING_KEY must be set}"

R2_BUCKET="${R2_BUCKET:-nix-cache}"
R2_PUBLIC_URL="${R2_PUBLIC_URL:-https://nix-cache.befrvnk.dev}"
R2_PRIORITY="${R2_PRIORITY:-42}"

narinfo_exists() {
  local base_url="$1"
  local store_path="$2"
  local hash="${store_path#/nix/store/}"
  hash="${hash%%-*}"
  curl -fsI --max-time 15 --retry 2 --retry-delay 2 "${base_url}/${hash}.narinfo" >/dev/null 2>&1
}

missing_refs=()
missing_paths=()
cached_paths=()

for ref in "$@"; do
  out_path="$(nix eval --raw --accept-flake-config "${ref}.outPath")"
  if narinfo_exists "${R2_PUBLIC_URL}" "${out_path}"; then
    echo "Already cached in R2: ${out_path}"
    cached_paths+=("${out_path}")
  elif narinfo_exists "https://cache.nixos.org" "${out_path}"; then
    echo "Already cached in cache.nixos.org: ${out_path}"
    cached_paths+=("${out_path}")
  else
    echo "Missing from R2: ${out_path} (${ref})"
    missing_refs+=("${ref}")
    missing_paths+=("${out_path}")
  fi
done

if [ "${#missing_refs[@]}" -eq 0 ]; then
  echo "All ${#cached_paths[@]} target(s) are already cached at ${R2_PUBLIC_URL}."
  if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
    {
      echo "### R2 binary cache (${R2_PUBLIC_URL})"
      echo "- All ${#cached_paths[@]} target(s) already cached; nothing uploaded."
    } >>"${GITHUB_STEP_SUMMARY}"
  fi
  exit 0
fi

echo "Building ${#missing_refs[@]} uncached target(s)..."
nix build --no-link --accept-flake-config "${missing_refs[@]}"

closure_paths=()
while IFS= read -r path; do
  [ -n "${path}" ] && closure_paths+=("${path}")
done < <(nix path-info -r "${missing_paths[@]}")

echo "Checking ${#closure_paths[@]} runtime closure path(s) against upstream and R2 caches..."
to_upload=()
while IFS= read -r path; do
  [ -n "${path}" ] && to_upload+=("${path}")
done < <(
  # shellcheck disable=SC2016
  printf '%s\0' "${closure_paths[@]}" | xargs -0 -P 16 -I{} bash -c '
    r2_url="$1"
    store_path="$2"
    hash="${store_path#/nix/store/}"
    hash="${hash%%-*}"
    if curl -fsI --max-time 15 "${r2_url}/${hash}.narinfo" >/dev/null 2>&1; then
      exit 0
    fi
    if curl -fsI --max-time 15 "https://cache.nixos.org/${hash}.narinfo" >/dev/null 2>&1; then
      exit 0
    fi
    printf "%s\n" "${store_path}"
  ' _ "${R2_PUBLIC_URL}" {}
)

if [ "${#to_upload[@]}" -eq 0 ]; then
  echo "All runtime closure paths are already available in cache.nixos.org or ${R2_PUBLIC_URL}."
  exit 0
fi

echo "Signing and uploading ${#to_upload[@]} store path(s) to s3://${R2_BUCKET}..."
umask 077
key_file="$(mktemp)"
trap 'rm -f "${key_file}"' EXIT
printf '%s\n' "${NIX_CACHE_SIGNING_KEY}" >"${key_file}"

export AWS_ACCESS_KEY_ID="${R2_ACCESS_KEY_ID}"
export AWS_SECRET_ACCESS_KEY="${R2_SECRET_ACCESS_KEY}"
# Cloudflare R2 rejects AWS SDK v2 default flexible checksum trailers on PUT.
export AWS_REQUEST_CHECKSUM_CALCULATION="when_required"
export AWS_RESPONSE_CHECKSUM_VALIDATION="when_required"

store_uri="s3://${R2_BUCKET}?scheme=https&endpoint=${R2_ACCOUNT_ID}.r2.cloudflarestorage.com&region=auto&compression=zstd&parallel-compression=true&priority=${R2_PRIORITY}&secret-key=${key_file}"

nix copy --no-recursive --to "${store_uri}" "${to_upload[@]}"

rm -f "${key_file}"

echo "Verifying public availability at ${R2_PUBLIC_URL}..."
for path in "${to_upload[@]}"; do
  if ! narinfo_exists "${R2_PUBLIC_URL}" "${path}"; then
    echo "Error: uploaded path is not readable at ${R2_PUBLIC_URL}: ${path}" >&2
    exit 1
  fi
done

echo "Published ${#to_upload[@]} path(s) to ${R2_PUBLIC_URL}."
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  {
    echo "### Published to R2 binary cache"
    echo "- Cache: \`${R2_PUBLIC_URL}\`"
    echo "- Uploaded paths (${#to_upload[@]}):"
    for path in "${to_upload[@]}"; do
      echo "  - \`${path}\`"
    done
  } >>"${GITHUB_STEP_SUMMARY}"
fi
