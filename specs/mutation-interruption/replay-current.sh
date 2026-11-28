#!/bin/sh
set -eu

spec_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
cd "$spec_dir/../.."
go test ./internal/core     -run '^TestMutationRejects(MissingRewrite|UnverifiedSavedRewrite)$/^(line-shift|commit-after-save)$' -count=1 -v
