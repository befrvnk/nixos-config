#!/usr/bin/env bash
# Mark-and-sweep garbage collector for the Cloudflare R2 Nix binary cache.
# Keeps nix-cache-info, all active targets from scripts/r2-cache-targets.sh
# (plus their transitive References inside R2), and any object within the
# retention grace window. Deletes unreferenced .narinfo files before nar/*
# objects so clients never observe dangling metadata.
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/r2-cache-targets.sh
source "${script_dir}/r2-cache-targets.sh"

R2_GC_RETENTION_DAYS="${R2_GC_RETENTION_DAYS:-30}"
R2_GC_DRY_RUN="${R2_GC_DRY_RUN:-false}"
R2_BUCKET="${R2_BUCKET:-nix-cache}"
R2_PUBLIC_URL="${R2_PUBLIC_URL:-https://nix-cache.befrvnk.dev}"

while [ "$#" -gt 0 ]; do
  case "$1" in
    --dry-run)
      R2_GC_DRY_RUN="true"
      shift
      ;;
    --retention-days)
      R2_GC_RETENTION_DAYS="$2"
      shift 2
      ;;
    *)
      echo "Usage: $0 [--dry-run] [--retention-days DAYS]" >&2
      exit 1
      ;;
  esac
done

if ! [[ "${R2_GC_RETENTION_DAYS}" =~ ^[0-9]+$ ]]; then
  echo "Error: R2_GC_RETENTION_DAYS must be a non-negative integer (got '${R2_GC_RETENTION_DAYS}')" >&2
  exit 1
fi

: "${R2_ACCOUNT_ID:?R2_ACCOUNT_ID must be set}"
: "${R2_ACCESS_KEY_ID:?R2_ACCESS_KEY_ID must be set}"
: "${R2_SECRET_ACCESS_KEY:?R2_SECRET_ACCESS_KEY must be set}"

export AWS_ACCESS_KEY_ID="${R2_ACCESS_KEY_ID}"
export AWS_SECRET_ACCESS_KEY="${R2_SECRET_ACCESS_KEY}"
export AWS_REQUEST_CHECKSUM_CALCULATION="when_required"
export AWS_RESPONSE_CHECKSUM_VALIDATION="when_required"
endpoint_url="https://${R2_ACCOUNT_ID}.r2.cloudflarestorage.com"

run_aws() {
  if command -v aws >/dev/null 2>&1; then
    aws "$@"
  else
    nix shell --accept-flake-config --inputs-from . nixpkgs#awscli2 --command aws "$@"
  fi
}

run_jq() {
  if command -v jq >/dev/null 2>&1; then
    jq "$@"
  else
    nix shell --accept-flake-config --inputs-from . nixpkgs#jq --command jq "$@"
  fi
}

work_dir="$(mktemp -d)"
trap 'rm -rf "${work_dir}"' EXIT
objects_json="${work_dir}/objects.json"

echo "Listing objects in s3://${R2_BUCKET}..."
run_aws s3api list-objects-v2 \
  --bucket "${R2_BUCKET}" \
  --endpoint-url "${endpoint_url}" \
  --region auto \
  --output json >"${objects_json}"

now_epoch="$(date -u +%s)"
retention_cutoff="$((now_epoch - R2_GC_RETENTION_DAYS * 86400))"
# Protect in-flight uploads whose NAR landed before its .narinfo.
orphan_nar_cutoff="$((now_epoch - 86400))"

declare -A obj_size=()
declare -A obj_mtime=()
declare -A all_narinfos=()
declare -A all_nars=()
total_objects=0

while IFS=$'\t' read -r key size mtime; do
  [ -n "${key}" ] || continue
  obj_size["${key}"]="${size}"
  obj_mtime["${key}"]="${mtime}"
  total_objects=$((total_objects + 1))
  case "${key}" in
    *.narinfo)
      all_narinfos["${key}"]=1
      ;;
    nar/*)
      all_nars["${key}"]=1
      ;;
  esac
done < <(
  run_jq -r '
    .Contents[]? |
    [
      .Key,
      (.Size | tostring),
      ((.LastModified | sub("\\.[0-9]+"; "") | sub("\\+00:00$"; "Z") | fromdateiso8601) | tostring)
    ] | @tsv
  ' "${objects_json}"
)

echo "Found ${total_objects} object(s) (${#all_narinfos[@]} .narinfo, ${#all_nars[@]} nar/*)."

if [ "${#all_narinfos[@]}" -eq 0 ] && [ "${#all_nars[@]}" -eq 0 ]; then
  echo "Bucket has no cache entries to collect."
  exit 0
fi

declare -A keep_keys=()
keep_keys["nix-cache-info"]=1

declare -a queue=()
declare -A queued=()

enqueue_narinfo() {
  local key="$1"
  if [ -n "${all_narinfos[${key}]+x}" ] && [ -z "${queued[${key}]+x}" ]; then
    queued["${key}"]=1
    queue+=("${key}")
  fi
}

echo "Evaluating active main targets (Linux + Darwin + hermi)..."
active_matched=0
for ref in "${R2_LINUX_TARGETS[@]}" "${R2_DARWIN_TARGETS[@]}" "${R2_HERMI_TARGETS[@]}"; do
  out_path="$(nix eval --raw --accept-flake-config "${ref}.outPath")"
  hash="${out_path#/nix/store/}"
  hash="${hash%%-*}"
  key="${hash}.narinfo"
  if [ -n "${all_narinfos[${key}]+x}" ]; then
    echo "  Active in R2: ${out_path}"
    enqueue_narinfo "${key}"
    active_matched=$((active_matched + 1))
  else
    echo "  Not in R2 (expected if served by cache.nixos.org): ${out_path}"
  fi
done

if [ "${#all_narinfos[@]}" -gt 0 ] && [ "${active_matched}" -eq 0 ]; then
  echo "Error: 0 active main targets matched existing R2 .narinfo entries; aborting GC as a safety precaution." >&2
  exit 1
fi

recent_narinfos=0
for key in "${!all_narinfos[@]}"; do
  if [ "${obj_mtime[${key}]}" -ge "${retention_cutoff}" ]; then
    enqueue_narinfo "${key}"
    recent_narinfos=$((recent_narinfos + 1))
  fi
done
echo "Marked ${active_matched} active target root(s) and ${recent_narinfos} recent .narinfo(s) (< ${R2_GC_RETENTION_DAYS}d)."

echo "Walking transitive References inside R2..."
idx=0
while [ "${idx}" -lt "${#queue[@]}" ]; do
  key="${queue[${idx}]}"
  idx=$((idx + 1))
  keep_keys["${key}"]=1

  narinfo_file="${work_dir}/${key}"
  run_aws s3 cp \
    --endpoint-url "${endpoint_url}" \
    --region auto \
    --only-show-errors \
    "s3://${R2_BUCKET}/${key}" \
    "${narinfo_file}"

  nar_url="$(awk '/^URL: / { print $2; exit }' "${narinfo_file}")"
  if [ -n "${nar_url}" ]; then
    keep_keys["${nar_url}"]=1
  fi

  refs_line="$(awk '/^References: / { sub(/^References: /, ""); print; exit }' "${narinfo_file}")"
  for ref_entry in ${refs_line}; do
    ref_hash="${ref_entry%%-*}"
    enqueue_narinfo "${ref_hash}.narinfo"
  done
done

delete_narinfos=()
delete_nars=()
kept_count=0
kept_bytes=0
deleted_bytes=0

for key in "${!obj_size[@]}"; do
  size="${obj_size[${key}]}"
  if [ -n "${keep_keys[${key}]+x}" ]; then
    kept_count=$((kept_count + 1))
    kept_bytes=$((kept_bytes + size))
    continue
  fi

  case "${key}" in
    *.narinfo)
      delete_narinfos+=("${key}")
      deleted_bytes=$((deleted_bytes + size))
      ;;
    nar/*)
      if [ "${obj_mtime[${key}]}" -ge "${orphan_nar_cutoff}" ]; then
        echo "Preserving recent unreferenced NAR (< 24h): ${key}"
        kept_count=$((kept_count + 1))
        kept_bytes=$((kept_bytes + size))
      else
        delete_nars+=("${key}")
        deleted_bytes=$((deleted_bytes + size))
      fi
      ;;
    *)
      # Never delete unexpected metadata objects automatically.
      kept_count=$((kept_count + 1))
      kept_bytes=$((kept_bytes + size))
      ;;
  esac
done

total_deletes=$((${#delete_narinfos[@]} + ${#delete_nars[@]}))
kept_mib="$(awk -v b="${kept_bytes}" 'BEGIN { printf "%.2f", b / 1048576 }')"
deleted_mib="$(awk -v b="${deleted_bytes}" 'BEGIN { printf "%.2f", b / 1048576 }')"

echo "GC plan: keep ${kept_count} object(s) (${kept_mib} MiB), delete ${total_deletes} object(s) (${deleted_mib} MiB)."

if [ "${total_deletes}" -gt 0 ]; then
  if [ "${R2_GC_DRY_RUN}" = "true" ]; then
    echo "Dry run enabled; would delete:"
    for key in "${delete_narinfos[@]}" "${delete_nars[@]}"; do
      echo "  [dry-run] ${key} (${obj_size[${key}]} B)"
    done
  else
    # Delete .narinfo files first, then NAR files, so clients never see dangling .narinfos.
    for key in "${delete_narinfos[@]}"; do
      echo "Deleting ${key}..."
      run_aws s3 rm \
        --endpoint-url "${endpoint_url}" \
        --region auto \
        --only-show-errors \
        "s3://${R2_BUCKET}/${key}"
    done
    for key in "${delete_nars[@]}"; do
      echo "Deleting ${key}..."
      run_aws s3 rm \
        --endpoint-url "${endpoint_url}" \
        --region auto \
        --only-show-errors \
        "s3://${R2_BUCKET}/${key}"
    done
  fi
fi

if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  {
    echo "### R2 binary cache GC (${R2_PUBLIC_URL})"
    echo "- Mode: \`$([ "${R2_GC_DRY_RUN}" = "true" ] && echo "dry-run" || echo "live")\`"
    echo "- Retention grace window: \`${R2_GC_RETENTION_DAYS} days\`"
    echo "- Active \`main\` targets matched: \`${active_matched}\`"
    echo "- Kept: \`${kept_count}\` object(s) (\`${kept_mib} MiB\`)"
    echo "- $([ "${R2_GC_DRY_RUN}" = "true" ] && echo "Would delete" || echo "Deleted"): \`${total_deletes}\` object(s) (\`${deleted_mib} MiB\`)"
  } >>"${GITHUB_STEP_SUMMARY}"
fi
