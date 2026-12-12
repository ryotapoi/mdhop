#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
script="$(cd "$(dirname "$0")" && pwd)/human-review.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

git init -q "$tmp/repo"
cd "$tmp/repo"
mkdir -p scripts tools pkg/testdata/more testdata retired internal/conventions/testdata
cp "$script" scripts/
git config core.quotePath true
git config user.email human-review@example.invalid
git config user.name 'Human Review Test'

write_go() {
	local path=$1
	shift
	printf '%s\n' 'package example' "$@" > "$path"
}

quoted_path=$'pkg/quote"and\ttab\nnewline.go'
printf 'module old\n' > go.mod
cp go.mod tools/
cp go.mod testdata/
printf 'old\n' > testdata/contract.golden
printf 'old\n' > scripts/check.sh
printf 'old\n' > internal/conventions/testdata/case.txt
write_go 'pkg/has space.go' '//nolint:old' 'var marker int' 'func old() { t.Skip("old") }'
write_go "$quoted_path" '//nolint:old'
write_go retired/old_linux.go '//nolint:deleted'
write_go testdata/root_linux.go '//nolint:fixture'
write_go pkg/testdata/more/nested_linux.go '//nolint:fixture'
git add -- go.mod tools/go.mod testdata pkg retired scripts internal/conventions
git -c commit.gpgsign=false commit -qm baseline
git -c tag.gpgsign=false tag base

bash scripts/human-review.sh base > "$tmp/actual"
test ! -s "$tmp/actual"

printf 'module new\n' > go.mod
cp go.mod tools/
cp go.mod testdata/
printf 'new\n' > testdata/contract.golden
printf 'new\n' > scripts/check.sh
printf 'new\n' > internal/conventions/testdata/case.txt
write_go 'pkg/has space.go' '//nolint:new' 'var marker int' 'func current() { t.Skipf("new") }'
write_go "$quoted_path" '//nolint:new'
mkdir -p added
write_go added/new_windows.go '//nolint:added' 'func added() { t.SkipNow() }'
write_go testdata/root_windows.go '//nolint:fixture'
write_go pkg/testdata/more/nested_windows.go '//nolint:fixture'
git add added testdata/root_windows.go pkg/testdata/more/nested_windows.go
rm retired/old_linux.go testdata/root_linux.go pkg/testdata/more/nested_linux.go

cat > "$tmp/expected" <<'EOF'
Surfaces
M	go.mod
M	testdata/contract.golden
M	tools/go.mod
- package retired
+ package added
- OS file retired/old_linux.go
+ OS file added/new_windows.go
Checks
M	internal/conventions/testdata/case.txt
M	scripts/check.sh
Exceptions
added/new_windows.go
+//nolint:added
+func added() { t.SkipNow() }
pkg/has space.go
-//nolint:old
+//nolint:new
-func old() { t.Skip("old") }
+func current() { t.Skipf("new") }
"pkg/quote\"and\ttab\nnewline.go"
-//nolint:old
+//nolint:new
retired/old_linux.go
-//nolint:deleted
EOF
bash scripts/human-review.sh base > "$tmp/actual"
diff -u "$tmp/expected" "$tmp/actual"

git restore --source=base --staged --worktree -- .
git config diff.noprefix true
write_go "$quoted_path" '//nolint:new'
cat > "$tmp/expected" <<'EOF'
Exceptions
"pkg/quote\"and\ttab\nnewline.go"
-//nolint:old
+//nolint:new
EOF
bash scripts/human-review.sh base > "$tmp/actual"
diff -u "$tmp/expected" "$tmp/actual"
