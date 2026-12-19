#!/usr/bin/env bash
set -uo pipefail

base=${MDHOP_CI_BASE:-HEAD}
failed=0
for file in CHANGELOG.md CHANGELOG.ja.md; do
  git diff --no-ext-diff --no-color --unified=0 "$base" -- "$file" |
    awk -v file="$file" '
      /^[+-]- / {
        line = $0
        gsub(/`[^`]*`/, "CODE", line)
        if (line !~ /。[[:space:]]*[^[:space:]]|[.?!][[:space:]]+[^[:space:]]/) next
        if (substr(line, 1, 1) == "+") added[++n] = substr($0, 2)
        else removed++
      }
      END {
        if (n <= removed) exit 0
        print file ": keep each changelog entry to one sentence (" removed+0 " removed, " n " added):"
        for (i = 1; i <= n; i++) print added[i]
        exit 1
      }
    ' >&2 || failed=1
done
exit "$failed"
