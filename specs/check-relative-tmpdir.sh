#!/bin/sh
set -eu

spec_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
work=$(mktemp -d './mdhop-tlc-relative.XXXXXXXX')
trap 'rm -rf -- "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

status=0
for model in concurrent-index mutation-interruption; do
    TMPDIR="$work" sh "$spec_dir/$model/check.sh" current || status=1
done
if [ -n "$(ls -A "$work")" ]; then
    printf 'TLC launchers left temporary files in %s\n' "$work" >&2
    status=1
fi
exit "$status"
