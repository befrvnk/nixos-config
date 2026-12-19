#!/usr/bin/env bash
# shellcheck source=./update-common.sh
# Updates the standalone Google Antigravity App (Antigravity Hub) package.
set -euo pipefail

# shellcheck disable=SC1091
source "$(dirname "$0")/update-common.sh"

package_file="pkgs/google-antigravity/package.nix"
manifest_base="https://antigravity-hub-auto-updater-974169037036.us-central1.run.app/manifest"

read_manifest() {
  local name="$1" manifest url
  manifest=$(curl -fsSL "$manifest_base/$name.yml")
  version=$(sed -n 's/^version: //p' <<<"$manifest" | head -1)
  url=$(sed -n 's/^  - url: //p' <<<"$manifest" | head -1)

  if [[ -z "$version" || -z "$url" ]]; then
    echo "Error: Could not parse $name manifest" >&2
    exit 1
  fi

  release_id=$(cut -d/ -f6 <<<"$url" | cut -d- -f2)
  if [[ -z "$release_id" ]]; then
    echo "Error: Could not extract release ID from $url" >&2
    exit 1
  fi
}

read_manifest latest-x64-linux
latest_version="$version"
latest_release_id="$release_id"

for manifest_name in latest-arm64-mac latest-x64-mac; do
  read_manifest "$manifest_name"
  if [[ "$version-$release_id" != "$latest_version-$latest_release_id" ]]; then
    echo "Error: $manifest_name ($version-$release_id) disagrees with latest-x64-linux ($latest_version-$latest_release_id)" >&2
    exit 1
  fi
done

current_version=$(current_attr_value version "$package_file")
current_release_id=$(current_attr_value releaseId "$package_file")

echo "Current: $current_version-$current_release_id, Latest: $latest_version-$latest_release_id"

if [[ "$latest_version" == "$current_version" && "$latest_release_id" == "$current_release_id" ]]; then
  echo "Already up to date!"
  exit 0
fi

platform_for_system() {
  case "$1" in
    x86_64-linux) echo "linux-x64" ;;
    aarch64-linux) echo "linux-arm" ;;
    aarch64-darwin) echo "darwin-arm" ;;
    x86_64-darwin) echo "darwin-x64" ;;
    *)
      echo "Error: Unsupported system $1" >&2
      return 1
      ;;
  esac
}

extension_for_system() {
  case "$1" in
    *-linux) echo "tar.gz" ;;
    *-darwin) echo "zip" ;;
    *)
      echo "Error: Unsupported system $1" >&2
      return 1
      ;;
  esac
}

tmp_file=$(mktemp)
trap 'rm -f "$tmp_file"' EXIT
cp "$package_file" "$tmp_file"

sed_in_place "s|version = \".*\"|version = \"$latest_version\"|" "$tmp_file"
sed_in_place "s|releaseId = \".*\"|releaseId = \"$latest_release_id\"|" "$tmp_file"

for system in aarch64-darwin x86_64-darwin aarch64-linux x86_64-linux; do
  platform=$(platform_for_system "$system")
  extension=$(extension_for_system "$system")
  url="https://storage.googleapis.com/antigravity-public/antigravity-hub/${latest_version}-${latest_release_id}/${platform}/Antigravity.${extension}"
  hash=$(prefetch_sri_hash "$url")

  echo "New $system hash: $hash"
  sed_in_place "/    $system = {/,/};/ s|hash = \"sha256-[^\"]*\"|hash = \"$hash\"|" "$tmp_file"
done

mv "$tmp_file" "$package_file"
trap - EXIT

echo "Updated $package_file to $latest_version-$latest_release_id"
