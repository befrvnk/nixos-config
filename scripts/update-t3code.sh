#!/usr/bin/env bash
# shellcheck source=./update-common.sh
set -euo pipefail

# shellcheck disable=SC1091
source "$(dirname "$0")/update-common.sh"

package_file="pkgs/t3code/package.nix"
owner="pingdotgg"
repo="t3code"

echo "Fetching latest $repo release from GitHub..."

release_json=$(github_latest_release_json "$owner" "$repo")
latest=$(jq -r '.tag_name // empty' <<< "$release_json")

if [[ -z "$latest" ]]; then
  echo "Error: Could not fetch latest version from GitHub API"
  exit 1
fi

version="${latest#v}"
current=$(current_attr_value version "$package_file")

echo "Current: $current, Latest: $version"

if [[ "$version" == "$current" ]]; then
  echo "Already up to date!"
  exit 0
fi

linux_x86_appimage_asset="T3-Code-x86_64.AppImage"
linux_x86_cli_asset="t3-${version}-linux-x64.tar.gz"
linux_arm64_cli_asset="t3-${version}-linux-arm64.tar.gz"

linux_x86_appimage_url=$(jq -r --arg name "$linux_x86_appimage_asset" '.assets[] | select(.name == $name) | .browser_download_url // empty' <<< "$release_json")
linux_x86_cli_url=$(jq -r --arg name "$linux_x86_cli_asset" '.assets[] | select(.name == $name) | .browser_download_url // empty' <<< "$release_json")
linux_arm64_cli_url=$(jq -r --arg name "$linux_arm64_cli_asset" '.assets[] | select(.name == $name) | .browser_download_url // empty' <<< "$release_json")

if [[ -z "$linux_x86_appimage_url" || -z "$linux_x86_cli_url" || -z "$linux_arm64_cli_url" ]]; then
  echo "Error: Could not find release assets for x86_64 AppImage, x86_64 CLI and arm64 CLI"
  exit 1
fi

linux_x86_appimage_hash=$(prefetch_sri_hash "$linux_x86_appimage_url")
linux_x86_cli_hash=$(prefetch_sri_hash "$linux_x86_cli_url")
linux_arm64_cli_hash=$(prefetch_sri_hash "$linux_arm64_cli_url")

echo "New x86_64 AppImage hash: $linux_x86_appimage_hash"
echo "New x86_64 CLI hash: $linux_x86_cli_hash"
echo "New arm64 CLI hash: $linux_arm64_cli_hash"

sed_in_place "s|version = \".*\"|version = \"$version\"|" "$package_file"
sed_in_place "s|linuxX86AppImageHash = \"sha256-.*\"|linuxX86AppImageHash = \"$linux_x86_appimage_hash\"|" "$package_file"
sed_in_place "s|linuxX86CliHash = \"sha256-.*\"|linuxX86CliHash = \"$linux_x86_cli_hash\"|" "$package_file"
sed_in_place "s|linuxArm64CliHash = \"sha256-.*\"|linuxArm64CliHash = \"$linux_arm64_cli_hash\"|" "$package_file"

echo "Updated $package_file to $version"
