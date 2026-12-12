#!/usr/bin/env bash
set -euo pipefail

base=${PR_BASE:-${PUSH_BEFORE:-}}
if [[ $base =~ ^0+$ ]]; then
  base=$(git merge-base HEAD origin/main)
fi
: "${base:?expected the pull request base or push before commit}"
base=$(git rev-parse --verify --end-of-options "$base^{commit}")
printf 'MDHOP_COMMENT_BUDGET_BASE=%s\n' "$base" >> "$GITHUB_ENV"
