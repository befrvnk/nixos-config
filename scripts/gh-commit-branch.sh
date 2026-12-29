#!/usr/bin/env bash
# Commits staged changes directly to a GitHub branch via the GraphQL
# createCommitOnBranch mutation so GitHub signs the commit server-side.
#
# Usage: scripts/gh-commit-branch.sh [--dry-run] <owner/repo> <branch> <expected-head-oid> <message-file>
set -euo pipefail

dry_run=false
if [[ "${1:-}" == "--dry-run" ]]; then
  dry_run=true
  shift
fi

if (($# != 4)); then
  printf 'Usage: %s [--dry-run] <owner/repo> <branch> <expected-head-oid> <message-file>\n' "$0" >&2
  exit 1
fi

repo="$1"
branch="$2"
expected_head_oid="$3"
message_file="$4"

if [[ ! -f "$message_file" ]]; then
  printf 'Error: message file not found: %s\n' "$message_file" >&2
  exit 1
fi

if git diff --cached --quiet; then
  printf 'Error: no staged changes to commit.\n' >&2
  exit 1
fi

headline=$(head -n 1 "$message_file")
if [[ -z "$headline" ]]; then
  printf 'Error: commit message headline is empty.\n' >&2
  exit 1
fi

tmp_dir=$(mktemp -d)
trap 'rm -rf "$tmp_dir"' EXIT

additions_file="$tmp_dir/additions.jsonl"
deletions_file="$tmp_dir/deletions.jsonl"
b64_file="$tmp_dir/content.b64"
body_file="$tmp_dir/body.txt"
payload_file="$tmp_dir/payload.json"

: > "$additions_file"
: > "$deletions_file"

while IFS= read -r -d '' meta && IFS= read -r -d '' path; do
  meta="${meta#:}"
  read -r old_mode new_mode _ _ status <<< "$meta"

  if [[ "$old_mode" == "120000" || "$new_mode" == "120000" ]]; then
    printf 'Error: symlinks are not supported by createCommitOnBranch: %s\n' "$path" >&2
    exit 1
  fi

  case "$status" in
    A)
      if [[ "$new_mode" == "100755" ]]; then
        printf 'Error: newly added executable files are not supported by createCommitOnBranch: %s\n' "$path" >&2
        exit 1
      fi
      git cat-file blob ":0:$path" | base64 | tr -d '\n' > "$b64_file"
      jq -nc --arg path "$path" --rawfile contents "$b64_file" \
        '{ path: $path, contents: $contents }' >> "$additions_file"
      ;;
    M)
      if [[ "$old_mode" != "$new_mode" ]]; then
        printf 'Error: file mode changes (%s -> %s) are not supported by createCommitOnBranch: %s\n' \
          "$old_mode" "$new_mode" "$path" >&2
        exit 1
      fi
      git cat-file blob ":0:$path" | base64 | tr -d '\n' > "$b64_file"
      jq -nc --arg path "$path" --rawfile contents "$b64_file" \
        '{ path: $path, contents: $contents }' >> "$additions_file"
      ;;
    D)
      jq -nc --arg path "$path" '{ path: $path }' >> "$deletions_file"
      ;;
    *)
      printf 'Error: unsupported git status "%s" for %s\n' "$status" "$path" >&2
      exit 1
      ;;
  esac
done < <(git diff --cached --raw --no-renames -z HEAD)

tail -n +2 "$message_file" | awk 'NF || started { started = 1; print }' > "$body_file"

# shellcheck disable=SC2016
query='mutation($input: CreateCommitOnBranchInput!) { createCommitOnBranch(input: $input) { commit { oid url } } }'

jq -n \
  --arg query "$query" \
  --arg repo "$repo" \
  --arg branch "$branch" \
  --arg expected_head_oid "$expected_head_oid" \
  --arg headline "$headline" \
  --rawfile body "$body_file" \
  --slurpfile additions "$additions_file" \
  --slurpfile deletions "$deletions_file" \
  '
  ($body | sub("\n$"; "")) as $trimmed_body
  | {
      query: $query,
      variables: {
        input: {
          branch: {
            repositoryNameWithOwner: $repo,
            branchName: $branch
          },
          expectedHeadOid: $expected_head_oid,
          message: (
            { headline: $headline }
            + (if $trimmed_body != "" then { body: $trimmed_body } else {} end)
          ),
          fileChanges: (
            {}
            + (if ($additions | length) > 0 then { additions: $additions } else {} end)
            + (if ($deletions | length) > 0 then { deletions: $deletions } else {} end)
          )
        }
      }
    }
  ' > "$payload_file"

if [[ "$dry_run" == "true" ]]; then
  cat "$payload_file"
  exit 0
fi

response=$(gh api graphql --input "$payload_file")
oid=$(printf '%s' "$response" | jq -r '.data.createCommitOnBranch.commit.oid // empty')
if [[ -z "$oid" ]]; then
  printf 'Error: createCommitOnBranch did not return a commit OID:\n%s\n' "$response" >&2
  exit 1
fi

printf '%s\n' "$oid"
