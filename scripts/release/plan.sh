#!/usr/bin/env bash
# Plans a release for .github/workflows/release.yml and stops it early when
# it can't go ahead.
#
#   scripts/release/plan.sh [--prefix v] [--path DIR] [--version X.Y.Z]
#
# The version comes from next-version.sh unless --version sets it (for 1.0.0
# or a pre-release such as 0.4.0-rc.1); it must be newer than the last
# release. The release is refused when the tag exists, when HEAD is not the
# tip of main, or when the CI runs of HEAD on main have not all passed.
#
# Prints key=value lines for $GITHUB_OUTPUT (version, tag, previous,
# prerelease, prs) and writes the version and the release notes to
# $GITHUB_STEP_SUMMARY. Needs GH_TOKEN and GITHUB_REPOSITORY.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
prefix=v
path=
override=
while [[ $# -gt 0 ]]; do
  case "$1" in
    --prefix) prefix="$2"; shift 2 ;;
    --path) path="$2"; shift 2 ;;
    --version) override="$2"; shift 2 ;;
    *) echo "plan.sh: unknown argument $1" >&2; exit 2 ;;
  esac
done

fail() {
  echo "::error::$1" >&2
  exit 1
}

args=(--prefix "$prefix")
[[ -n "$path" ]] && args+=(--path "$path")
declare -A next
while IFS='=' read -r key value; do
  next[$key]="$value"
done < <("$here/next-version.sh" "${args[@]}")
previous="${next[previous]}"
version="${next[version]}"
bump="${next[bump]}"

if [[ -n "$override" ]]; then
  override="${override#"$prefix"}"
  [[ "$override" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$ ]] ||
    fail "$override is not a version like 1.2.3 or 1.2.3-rc.1."
  if [[ -n "$previous" ]]; then
    last="${previous#"$prefix"}"
    # With "-" written as "~", sort -V puts a pre-release before its release:
    # 1.0.0~rc.1 < 1.0.0.
    candidate="${override/-/\~}"
    newest="$(printf '%s\n%s\n' "$last" "$candidate" | sort -V | tail -n 1)"
    [[ "$candidate" != "$last" && "$newest" == "$candidate" ]] ||
      fail "$override is not newer than the last release, $previous."
  fi
  version="$override"
  bump="set"
elif [[ "$bump" == none ]]; then
  fail "Nothing to release: no commits since $previous."
fi
tag="$prefix$version"
prerelease=false
[[ "$version" == *-* ]] && prerelease=true

head="$(git rev-parse HEAD)"
main="$(git rev-parse origin/main 2>/dev/null || true)"
[[ "${GITHUB_REF:-refs/heads/main}" == refs/heads/main ]] || fail "Run the release from main."
[[ -z "$main" || "$head" == "$main" ]] || fail "HEAD is not the tip of main."
if gh api "repos/$GITHUB_REPOSITORY/git/ref/tags/$tag" >/dev/null 2>&1; then
  fail "$tag is already tagged."
fi

# Every workflow that ran for this commit on main must have passed.
runs="$(gh api "repos/$GITHUB_REPOSITORY/actions/runs?head_sha=$head&event=push&per_page=100" \
  --jq '.workflow_runs[] | [.name, .status, (.conclusion // "")] | @tsv')"
[[ -n "$runs" ]] || fail "No CI has run for $head yet."
while IFS=$'\t' read -r name status conclusion; do
  [[ "$status" == completed ]] || fail "$name is still running for $head; release once it passes."
  [[ "$conclusion" == success || "$conclusion" == skipped ]] ||
    fail "$name did not pass for $head ($conclusion)."
done <<<"$runs"

only=()
[[ -n "$path" ]] && only=(--only "${next[prs]}")
notes="$("$here/release-notes.sh" "$tag" "$head" ${previous:+"$previous"} "${only[@]}")"

if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
  {
    echo "# $tag"
    echo
    echo "Last release: ${previous:-none}. Bump: $bump. Pre-release: $prerelease."
    echo
    printf '%s\n' "$notes"
  } >>"$GITHUB_STEP_SUMMARY"
fi

echo "version=$version"
echo "tag=$tag"
echo "previous=$previous"
echo "prerelease=$prerelease"
echo "prs=${next[prs]}"
