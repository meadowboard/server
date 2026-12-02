#!/usr/bin/env bash
# Fails when public text mentions internal planning or tooling (AGENTS.md section 7).
# Usage: check-public-text.sh FILE...   (or text on stdin with "-")
set -uo pipefail

# Extended regexes. Keep this list short and specific to avoid false positives.
patterns=(
  '\bM[0-9]{1,2}\b'                          # milestone codes
  '\bMVP\b'
  '(scope|concept|planning|pricing) (doc|document)'
  'claude\.ai/(artifact|code/session|project|chat)'   # internal links (the generic claude.ai/code product link is fine)
  'Claude-Session:'
  '\bcmsg_[A-Za-z0-9]+'
  '\bsession_[A-Za-z0-9]{10,}'
  '/mnt/project-files'
  '\b(internal|private) (thread|chat|channel|roadmap)\b'
)

status=0
for f in "$@"; do
  for p in "${patterns[@]}"; do
    if [ "$f" = "-" ]; then src=/dev/stdin; else src="$f"; fi
    while IFS= read -r hit; do
      echo "::error file=${f}::internal reference matching /${p}/: ${hit}"
      status=1
    done < <(grep -nE -- "$p" "$src" 2>/dev/null || true)
  done
done
exit $status
