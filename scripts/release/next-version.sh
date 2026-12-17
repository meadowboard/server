#!/usr/bin/env bash
# Works out the next release from the Conventional Commits since the last one.
#
#   scripts/release/next-version.sh [--prefix v] [--path DIR]
#
# The last release is the highest stable tag PREFIX<major>.<minor>.<patch>
# reachable from HEAD. Every commit after it (only those touching DIR when
# --path is given) decides the bump:
#
#   a breaking change ("type!:" or a "BREAKING CHANGE:" footer)  major
#   feat                                                          minor
#   anything else                                                 patch
#
# Before 1.0.0 a breaking change bumps the minor version instead. With no
# earlier release the base is 0.0.0, so the first release is 0.1.0 or 0.0.1.
#
# Prints key=value lines, ready for $GITHUB_OUTPUT:
#
#   previous=v0.2.0   the last release tag (empty when there is none)
#   version=0.3.0     the next version, without the prefix
#   tag=v0.3.0        the next tag
#   bump=minor        major, minor, patch, or none when there is nothing new
#   prs=12 15         pull request numbers of the commits, from "(#N)"
set -euo pipefail

prefix=v
path=
while [[ $# -gt 0 ]]; do
  case "$1" in
    --prefix) prefix="$2"; shift 2 ;;
    --path) path="$2"; shift 2 ;;
    *) echo "next-version.sh: unknown argument $1" >&2; exit 2 ;;
  esac
done

previous="$(git tag --list "${prefix}*" --merged HEAD |
  grep -E "^${prefix//./\\.}[0-9]+\.[0-9]+\.[0-9]+$" | sort -V | tail -n 1 || true)"

range=HEAD
[[ -n "$previous" ]] && range="$previous..HEAD"
pathspec=()
[[ -n "$path" ]] && pathspec=(-- "$path")

bump=none
prs=()
while IFS= read -r -d $'\x1e' entry; do
  entry="${entry#$'\n'}"
  [[ -z "$entry" ]] && continue
  subject="${entry%%$'\x1f'*}"
  body="${entry#*$'\x1f'}"
  if [[ "$subject" =~ \(#([0-9]+)\)$ ]]; then
    prs+=("${BASH_REMATCH[1]}")
  fi
  if [[ "$subject" =~ ^[a-zA-Z]+(\([^\)]*\))?!: ]] ||
    grep -Eq '^BREAKING[ -]CHANGE:' <<<"$body"; then
    bump=major
  elif [[ "$subject" =~ ^feat(\([^\)]*\))?: ]]; then
    [[ "$bump" == major ]] || bump=minor
  else
    [[ "$bump" != none ]] || bump="patch"
  fi
done < <(git log --format='%s%x1f%b%x1e' "$range" "${pathspec[@]}")

base="${previous#"$prefix"}"
[[ -n "$base" ]] || base=0.0.0
IFS=. read -r major minor patch <<<"$base"
if [[ "$bump" == major && "$major" == 0 ]]; then
  bump=minor
fi
case "$bump" in
  major) version="$((major + 1)).0.0" ;;
  minor) version="$major.$((minor + 1)).0" ;;
  patch) version="$major.$minor.$((patch + 1))" ;;
  none) version="$base" ;;
esac

echo "previous=$previous"
echo "version=$version"
echo "tag=$prefix$version"
echo "bump=$bump"
echo "prs=${prs[*]}"
