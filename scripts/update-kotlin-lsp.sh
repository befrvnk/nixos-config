#!/usr/bin/env bash
# shellcheck source=./update-common.sh
# Updates the kotlin-lsp package to the latest Kotlin/kotlin-lsp release.
# Uses the SHA-256 files JetBrains publishes next to each standalone archive.
set -euo pipefail

# shellcheck disable=SC1091
source "$(dirname "$0")/update-common.sh"

package_file="pkgs/kotlin-lsp/package.nix"
download_base="https://download.jetbrains.com/language-server/kotlin-server"

echo "Fetching latest kotlin-lsp release from GitHub..."
tag=$(github_latest_release_json Kotlin kotlin-lsp | jq -r '.tag_name // empty')
version=${tag#kotlin-lsp/v}

if [[ ! "$version" =~ ^[0-9]+(\.[0-9]+)+$ ]]; then
  echo "Error: unexpected release tag '$tag'" >&2
  exit 1
fi

current=$(current_attr_value version "$package_file")
echo "Latest version: $version"
echo "Current version: $current"

if [[ "$version" == "$current" ]]; then
  echo "Already up to date!"
  exit 0
fi

# Resolve every checksum before editing so a missing archive leaves the file untouched.
suffixes=(".tar.gz" "-aarch64.tar.gz" ".sit" "-aarch64.sit")
hashes=()
for suffix in "${suffixes[@]}"; do
  url="$download_base/$version/kotlin-server-$version$suffix"
  hash=$(curl -fsSL "$url.sha256" | awk '{print $1}')
  if [[ ! "$hash" =~ ^[0-9a-f]{64}$ ]]; then
    echo "Error: no valid SHA-256 published for $url" >&2
    exit 1
  fi
  echo "kotlin-server-$version$suffix: $hash"
  hashes+=("$hash")
done

for i in "${!suffixes[@]}"; do
  escaped_suffix=${suffixes[$i]//./\\.}
  sed_in_place "/suffix = \"$escaped_suffix\";/{n;s|sha256 = \"[0-9a-f]*\"|sha256 = \"${hashes[$i]}\"|;}" "$package_file"
done
sed_in_place "s|version = \"$current\"|version = \"$version\"|" "$package_file"

echo "Updated $package_file"
