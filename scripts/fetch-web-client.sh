#!/bin/sh
# Fetches the web client release pinned in WEB_CLIENT_VERSION into
# internal/webclient/dist, so `go build` embeds it in the binary.
#
# WEB_CLIENT_VERSION holds one line: the meadowboard/web version (without
# the leading v) and the SHA-256 of its meadowboard-web-v<version>.tar.gz.
# An archive with another checksum is refused.
#
# Usage: scripts/fetch-web-client.sh   (from the repository root; needs curl,
# tar and sha256sum)
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
read -r version sum < "$root/WEB_CLIENT_VERSION"
case "$version" in
  *[!0-9A-Za-z.-]* | "") echo "WEB_CLIENT_VERSION: bad version '$version'" >&2; exit 1 ;;
esac
case "$sum" in
  *[!0-9a-f]* | "") echo "WEB_CLIENT_VERSION: bad checksum '$sum'" >&2; exit 1 ;;
esac

name="meadowboard-web-v$version.tar.gz"
url="https://github.com/meadowboard/web/releases/download/v$version/$name"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

curl -fsSL --retry 3 -o "$tmp/$name" "$url"
echo "$sum  $tmp/$name" | sha256sum -c - >/dev/null || {
  echo "$name does not match the checksum in WEB_CLIENT_VERSION" >&2
  exit 1
}

dist="$root/internal/webclient/dist"
find "$dist" -mindepth 1 ! -name .gitkeep -exec rm -rf {} +
tar -xzf "$tmp/$name" -C "$dist" --no-same-owner --no-same-permissions
test -f "$dist/index.html" || { echo "$name has no index.html" >&2; exit 1; }
echo "web client v$version in internal/webclient/dist"
