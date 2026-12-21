#!/usr/bin/env bash
set -euo pipefail

paths=$(mktemp)
trap 'rm -f "$paths"' EXIT
if [[ ${1:-} == --worktree ]]; then
  git diff --no-renames --name-only -z "${MDHOP_VERIFY_BASE:-HEAD}" -- > "$paths"
  git ls-files --others --exclude-standard -z >> "$paths"
else
  base=$(git rev-parse --verify --end-of-options "${MDHOP_CI_BASE:?missing comparison base}^{commit}")
  git diff --no-renames --name-only -z "$base" HEAD -- > "$paths"
fi

mutation=false
incremental=false
body_fuzz=false
while IFS= read -r -d '' path; do
  if [[ $path =~ ^(\.github/workflows/test\.yml|scripts/ci-[^/]*\.sh|go\.(mod|sum))$ ||
        $path =~ ^internal/(disk|indexdb|indexfs|linkmodel|linkparse|resolution|vaultpath)/ ||
        $path =~ ^internal/mutation/(interruption|lock)\.go$ ||
        $path =~ ^internal/core/meta(_test)?\.go$ ||
        $path =~ ^internal/core/(build|config|db|index|link_ambiguity|link_resolver|links|locations|markdown_destination|nearest_basename|parse|pathfilter|resolve|util|wikilink_mode)[^/]*\.go$ ]]; then
    mutation=true
    incremental=true
  elif [[ $path =~ ^internal/mutation/ ||
          $path =~ ^internal/core/(add|delete|disambiguate|frontmatter_path_guard|markdown_path_mutation|move|mutation|nearest_mutation|rewrite|scan_rewrite|set|shared_rewrite|update)[^/]*\.go$ ]]; then
    mutation=true
  fi
  if [[ $path =~ ^(scripts/ci-[^/]*\.sh|go\.(mod|sum))$ ||
        ( $path =~ ^internal/linkparse/(parse[^/]*|markdown_destination)\.go$ && $path != internal/linkparse/parse_frontmatter.go ) ||
        $path =~ ^internal/core/(rewrite|move_rewrite|move_body_fuzz_test|body_parse_consistency_fuzz_test)\.go$ ]]; then
    body_fuzz=true
  fi
done < "$paths"

printf 'mutation=%s\nincremental=%s\nbody_fuzz=%s\n' "$mutation" "$incremental" "$body_fuzz"
