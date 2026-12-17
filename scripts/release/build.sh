#!/usr/bin/env bash
# Builds the release binaries into OUT: one archive per platform with the
# meadowboard binary (the pinned web client embedded), LICENSE, NOTICE and
# README.md, plus SHA256SUMS.
#
#   scripts/release/build.sh VERSION OUT
#
# VERSION is the release without the "v", such as 0.2.0.
set -euo pipefail

version="$1"
out="$2"
name=meadowboard
root="$(cd "$(dirname "$0")/../.." && pwd)"
# The server runs on Linux and macOS; it doesn't build for Windows.
platforms=(linux/amd64 linux/arm64 darwin/amd64 darwin/arm64)

mkdir -p "$out"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cd "$root"
scripts/fetch-web-client.sh
specs="$(scripts/release/specs-version.sh)"
for platform in "${platforms[@]}"; do
  os="${platform%/*}"
  arch="${platform#*/}"
  dir="$work/${name}_${version}_${os}_${arch}"
  mkdir -p "$dir"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w -X main.version=v$version -X github.com/meadowboard/server.SpecsVersion=$specs" \
    -o "$dir/$name" "./cmd/$name"
  cp LICENSE NOTICE README.md "$dir/"
  tar -C "$work" -czf "$out/$(basename "$dir").tar.gz" "$(basename "$dir")"
done
(cd "$out" && sha256sum -- *.tar.gz > SHA256SUMS)
