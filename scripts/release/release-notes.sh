#!/usr/bin/env bash
# Prints the release notes GitHub generates for a new release: "What's
# Changed" with every pull request, its author and number, "New
# Contributors", and the "Full Changelog" link.
#
#   scripts/release/release-notes.sh TAG TARGET [PREVIOUS] [--only "12 15"]
#
# TAG is the new tag (it need not exist yet), TARGET the commit it will point
# to, PREVIOUS the last release tag. --only keeps just the listed pull
# requests, for a release that covers part of the repository. Needs GH_TOKEN
# and GITHUB_REPOSITORY.
set -euo pipefail

tag="$1" target="$2"
shift 2
previous=
if [[ $# -gt 0 && "$1" != --only ]]; then
  previous="$1"
  shift
fi
only=
filter=false
if [[ $# -gt 0 && "$1" == --only ]]; then
  filter=true
  only="${2:-}"
fi

args=(-f tag_name="$tag" -f target_commitish="$target")
[[ -n "$previous" ]] && args+=(-f previous_tag_name="$previous")
notes="$(gh api "repos/$GITHUB_REPOSITORY/releases/generate-notes" "${args[@]}" --jq .body)"

if [[ "$filter" != true ]]; then
  printf '%s\n' "$notes"
  exit 0
fi

# Keep the lines of the listed pull requests and the lines without one, then
# drop the section headings left with no entries.
printf '%s\n' "$notes" | awk -v only=" $only " -v repo="$GITHUB_REPOSITORY" '
  {
    pr = ""
    prefix = "https://github.com/" repo "/pull/"
    i = index($0, prefix)
    if (i > 0) {
      pr = substr($0, i + length(prefix))
      sub(/[^0-9].*$/, "", pr)
    }
    if (pr != "" && index(only, " " pr " ") == 0) next
    lines[++n] = $0
  }
  END {
    for (k = 1; k <= n; k++) {
      if (lines[k] ~ /^## /) {
        j = k + 1
        while (j <= n && lines[j] == "") j++
        if (j > n || lines[j] !~ /^\* /) continue
      }
      print lines[k]
    }
  }'
