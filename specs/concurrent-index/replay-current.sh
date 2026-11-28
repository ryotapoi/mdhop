#!/bin/sh
set -eu

spec_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
root=$(CDPATH='' cd -- "$spec_dir/../.." && pwd)
temp_root=${TMPDIR:-/tmp}
work=$(mktemp -d "${temp_root%/}/mdhop-replay.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

python3 - "$root" "$spec_dir" "$work" <<'PY'
import json
from pathlib import Path
import sys

root, spec, work = map(Path, sys.argv[1:])
core = root / "internal/core"
replacements = {str(core / "concurrent_index_replay_test.go"): str(spec / "testdata/replay_test.go")}

hook = '''
// concurrentIndexReplayBarrier is present only in the replay overlay.
func concurrentIndexReplayBarrier(point string) {
    if os.Getenv("MDHOP_CONCURRENT_INDEX_POINT") != point {
        return
    }
    marker := os.Getenv("MDHOP_CONCURRENT_INDEX_BARRIER")
    if err := os.WriteFile(marker+".ready", nil, 0600); err != nil {
        panic(err)
    }
    for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
        if _, err := os.Stat(marker+".go"); err == nil {
            return
        } else if !os.IsNotExist(err) {
            panic(err)
        }
        time.Sleep(5 * time.Millisecond)
    }
    panic("replay barrier timed out: " + point)
}
'''

def insert(source, anchor, addition):
    if source.count(anchor) != 1:
        raise ValueError(f"expected one replay anchor: {anchor!r}")
    return source.replace(anchor, addition + anchor)

for name in ("build_incremental.go", "build.go", "db.go", "mentions.go", "status.go", "update.go", "move_dir.go"):
    original = core / name
    source = original.read_text()
    if name == "build_incremental.go":
        source = insert(source, "\tdb, err := openDBAt(tmpPath)", '\tconcurrentIndexReplayBarrier("after-copy")\n')
        source += hook
    if name in ("build_incremental.go", "build.go"):
        source = insert(source, "\tif err := os.Rename(tmpPath, dbp);", '\tconcurrentIndexReplayBarrier("before-rename")\n')
    if name == "db.go":
        source = insert(source, '\tif err := db.QueryRow("PRAGMA user_version")', '\tconcurrentIndexReplayBarrier("index-version")\n')
    if name == "update.go":
        source = insert(source, "\t// Phase A: update disk-present files.", '\tconcurrentIndexReplayBarrier("update-first-write")\n')
        source = insert(source, "\t// Orphan cleanup:", '\tconcurrentIndexReplayBarrier("update-after-write")\n')
        source = insert(source, "\tif err := tx.Commit();", '\tconcurrentIndexReplayBarrier("update-commit")\n')
    if name == "move_dir.go":
        source = insert(source, "\ttoMtimes := make(map[int64]int64, len(moves))", '\tconcurrentIndexReplayBarrier("move-after-disk")\n')
    if name == "status.go":
        source = insert(source, "\tnoteFiles, err := collectMarkdownFiles", '\tconcurrentIndexReplayBarrier("status-before-scan")\n')
    if name == "mentions.go":
        source = insert(source, "\tdiskPaths := newReadVaultDiskPathResolver", '\tconcurrentIndexReplayBarrier("mentions-before-scan")\n')
        source = insert(source, "\tcandidates, err := mentionCandidates", '''
    if os.Getenv("MDHOP_CONCURRENT_INDEX_POINT") == "mentions-linked" {
        var mode string
        var timeout int
        if err := tx.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
            return nil, err
        }
        if err := tx.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil {
            return nil, err
        }
        fmt.Fprintf(os.Stderr, "journal_mode=%s busy_timeout=%d\\n", mode, timeout)
    }
    concurrentIndexReplayBarrier("mentions-linked")
''')
    replacement = work / name
    replacement.write_text(source)
    replacements[str(original)] = str(replacement)

(work / "overlay.json").write_text(json.dumps({"Replace": replacements}))
PY

cd "$root"
go build -buildvcs=false -overlay "$work/overlay.json" -o "$work/mdhop" ./cmd/mdhop
MDHOP_CONCURRENT_INDEX_BINARY="$work/mdhop" go test -overlay "$work/overlay.json" \
    ./internal/core -run '^TestReplay(ConcurrentIndex|PendingWriter)$' -count=1 -v
