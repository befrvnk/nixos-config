#!/usr/bin/env bash
# Build missing flake targets, stage signed zstd NARs locally, and upload only
# non-upstream runtime closure paths to the Cloudflare R2 Nix binary cache.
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
# Space-separated list of upstream caches whose paths should not be mirrored
# into R2 (e.g. add https://nixos-raspberrypi.cachix.org for hermi).
R2_UPSTREAM_CACHES="${R2_UPSTREAM_CACHES:-https://cache.nixos.org}"
NIX_ACCEPT_FLAKE_CONFIG="${NIX_ACCEPT_FLAKE_CONFIG:-true}"

nix_flake_flags=()
if [ "${NIX_ACCEPT_FLAKE_CONFIG}" = "true" ]; then
  nix_flake_flags+=(--accept-flake-config)
fi

narinfo_exists() {
  local base_url="$1"
  local store_path="$2"
  local hash="${store_path#/nix/store/}"
  hash="${hash%%-*}"
  curl -fsI --max-time 15 --retry 2 --retry-delay 2 "${base_url}/${hash}.narinfo" >/dev/null 2>&1
}

in_any_upstream() {
  local store_path="$1"
  local cache
  for cache in ${R2_UPSTREAM_CACHES}; do
    if narinfo_exists "${cache}" "${store_path}"; then
      return 0
    fi
  done
  return 1
}

run_aws() {
  if command -v aws >/dev/null 2>&1; then
    aws "$@"
  else
    nix shell "${nix_flake_flags[@]}" --inputs-from . nixpkgs#awscli2 --command aws "$@"
  fi
}

missing_refs=()
missing_paths=()
cached_paths=()

for ref in "$@"; do
  out_path="$(nix eval --raw "${nix_flake_flags[@]}" "${ref}.outPath")"
  if narinfo_exists "${R2_PUBLIC_URL}" "${out_path}"; then
    echo "Already cached in R2: ${out_path}"
    cached_paths+=("${out_path}")
  elif in_any_upstream "${out_path}"; then
    echo "Already cached upstream: ${out_path}"
    cached_paths+=("${out_path}")
  else
    echo "Missing from R2: ${out_path} (${ref})"
    missing_refs+=("${ref}")
    missing_paths+=("${out_path}")
  fi
done

if [ "${#missing_refs[@]}" -eq 0 ]; then
  echo "All ${#cached_paths[@]} target(s) are already cached."
  if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
    {
      echo "### R2 binary cache (${R2_PUBLIC_URL})"
      echo "- All ${#cached_paths[@]} target(s) already cached; nothing uploaded."
    } >>"${GITHUB_STEP_SUMMARY}"
  fi
  exit 0
fi

echo "Building ${#missing_refs[@]} uncached target(s)..."
nix build --no-link "${nix_flake_flags[@]}" "${missing_refs[@]}"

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
    upstreams="$2"
    store_path="$3"
    hash="${store_path#/nix/store/}"
    hash="${hash%%-*}"
    if curl -fsI --max-time 15 "${r2_url}/${hash}.narinfo" >/dev/null 2>&1; then
      exit 0
    fi
    for cache in ${upstreams}; do
      if curl -fsI --max-time 15 "${cache}/${hash}.narinfo" >/dev/null 2>&1; then
        exit 0
      fi
    done
    printf "%s\n" "${store_path}"
  ' _ "${R2_PUBLIC_URL}" "${R2_UPSTREAM_CACHES}" {}
)

if [ "${#to_upload[@]}" -eq 0 ]; then
  echo "All runtime closure paths are already available upstream or at ${R2_PUBLIC_URL}."
  exit 0
fi

# Determinate Nix enforces referential integrity on `nix copy --no-recursive`
# into a remote binary cache even when references live in upstream caches.
# Stage the closure into a local file:// binary cache so Nix handles NAR
# compression and signing natively, then upload only the non-upstream paths.
umask 077
work_dir="$(mktemp -d)"
trap 'rm -rf "${work_dir}"' EXIT
key_file="${work_dir}/signing.key"
stage_dir="${work_dir}/cache"
printf '%s\n' "${NIX_CACHE_SIGNING_KEY}" >"${key_file}"

echo "Staging signed binary cache artifacts for ${#missing_paths[@]} target(s)..."
nix copy \
  --to "file://${stage_dir}?compression=zstd&parallel-compression=true&secret-key=${key_file}" \
  "${missing_paths[@]}"
rm -f "${key_file}"

export AWS_ACCESS_KEY_ID="${R2_ACCESS_KEY_ID}"
export AWS_SECRET_ACCESS_KEY="${R2_SECRET_ACCESS_KEY}"
# Cloudflare R2 rejects AWS SDK v2 default flexible checksum trailers on PUT.
export AWS_REQUEST_CHECKSUM_CALCULATION="when_required"
export AWS_RESPONSE_CHECKSUM_VALIDATION="when_required"
endpoint_url="https://${R2_ACCOUNT_ID}.r2.cloudflarestorage.com"

echo "Uploading ${#to_upload[@]} non-upstream store path(s) to s3://${R2_BUCKET}..."
for path in "${to_upload[@]}"; do
  hash="${path#/nix/store/}"
  hash="${hash%%-*}"
  narinfo="${stage_dir}/${hash}.narinfo"
  nar_url="$(awk '/^URL: / { print $2; exit }' "${narinfo}")"
  if [ -z "${nar_url}" ] || [ ! -f "${stage_dir}/${nar_url}" ]; then
    echo "Error: missing staged NAR for ${path}" >&2
    exit 1
  fi

  # Upload NAR before .narinfo so clients never observe a dangling .narinfo.
  run_aws s3 cp \
    --endpoint-url "${endpoint_url}" \
    --region auto \
    --content-type "application/x-nix-nar" \
    --only-show-errors \
    "${stage_dir}/${nar_url}" \
    "s3://${R2_BUCKET}/${nar_url}"

  run_aws s3 cp \
    --endpoint-url "${endpoint_url}" \
    --region auto \
    --content-type "text/x-nix-narinfo" \
    --only-show-errors \
    "${narinfo}" \
    "s3://${R2_BUCKET}/${hash}.narinfo"
done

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
