#!/bin/sh
set -eu

spec_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
cd "$spec_dir/../.."

line_shift=TestMutationRejectsMissingRewrite/line-shift
commit_after_save=TestMutationRejectsUnverifiedSavedRewrite/commit-after-save
test_filter="^${line_shift%/*}$/^${line_shift#*/}$|^${commit_after_save%/*}$/^${commit_after_save#*/}$"

test_output=$(mktemp "${TMPDIR:-/tmp}/mdhop-replay.XXXXXXXX")
trap 'rm -f -- "$test_output"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

go_status=0
go test ./internal/core -run "$test_filter" -count=1 -json >"$test_output" || go_status=$?
if [ "$go_status" -ne 0 ]; then
    cat "$test_output" || :
    printf 'replay-current: go test exited with status %s\n' "$go_status" >&2
    exit "$go_status"
fi
cat "$test_output"

status=0
for test_name in "$line_shift" "$commit_after_save"; do
    if ! awk -v test_name="$test_name" '
        /"Action":"pass"/ && index($0, "\"Test\":\"" test_name "\"") { passed = 1 }
        END { exit !passed }
    ' "$test_output"; then
        printf 'replay-current: no passing result for %s\n' "$test_name" >&2
        status=1
    fi
done
exit "$status"
