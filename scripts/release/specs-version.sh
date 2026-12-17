#!/usr/bin/env bash
# Prints the specs release that HEAD contains: the nearest specs-vX.Y.Z tag
# reachable from it, without the prefix, or "dev" when there is none (or no
# git history, as in a source archive). Builds embed it as the version of
# the contract the server implements:
#
#   -ldflags "-X github.com/meadowboard/server.SpecsVersion=$(scripts/release/specs-version.sh)"
set -euo pipefail

tag="$(git -C "$(dirname "$0")" describe --tags --match 'specs-v[0-9]*' --abbrev=0 HEAD 2>/dev/null || true)"
if [[ -n "$tag" ]]; then
  echo "${tag#specs-v}"
else
  echo dev
fi
