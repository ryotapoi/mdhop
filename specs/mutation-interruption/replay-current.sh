#!/bin/sh
set -eu

spec_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
root=$(CDPATH='' cd -- "$spec_dir/../.." && pwd)
temp_root=${TMPDIR:-/tmp}
work=$(mktemp -d "${temp_root%/}/mdhop-replay.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

python3 - "$root" "$spec_dir" "$work/overlay.json" <<'PY'
import json
from pathlib import Path
import sys

root, spec, overlay = map(Path, sys.argv[1:])
virtual = root / "internal/core/mutation_interruption_replay_test.go"
replay = spec / "testdata/replay_test.go"
overlay.write_text(json.dumps({"Replace": {str(virtual): str(replay)}}))
PY

cd "$root"
go test -overlay "$work/overlay.json" ./internal/core \
    -run '^TestReplayMutationInterruption$' -count=1 -v
