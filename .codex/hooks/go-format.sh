#!/bin/bash
set -euo pipefail

root=$(realpath "$1")
event=$(cat)
cwd=$(jq -er '.cwd' <<< "$event")
cd -- "$cwd"

paths=$(jq -r '
  .tool_response | strings | split("\n")
  | index("Success. Updated the following files:") as $summary
  | select($summary != null)
  | .[$summary + 1:][] | select(test("^[AM] .*\\.go$")) | .[2:]
' <<< "$event")

while IFS= read -r path; do
  [[ -f "$path" ]] || continue
  path=$(realpath "$path") || continue
  [[ "$path" == "$root/"* ]] || continue
  jq -n --arg path "$path" '{tool_input: {file_path: $path}}' |
    "$root/.claude/hooks/go-format.sh"
done <<< "$paths"
