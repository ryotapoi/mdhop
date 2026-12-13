#!/usr/bin/env bash
set -euo pipefail

base=$(git rev-parse --verify --end-of-options "${MDHOP_COMMENT_BUDGET_BASE:?missing comparison base}^{commit}")
paths=$(mktemp)
trap 'rm -f "$paths"' EXIT
git diff --no-renames --name-only -z "$base" HEAD -- > "$paths"

mutation=false
incremental=false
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
done < "$paths"

printf 'mutation=%s\nincremental=%s\n' "$mutation" "$incremental"
