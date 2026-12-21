#!/usr/bin/env bash
# CI runs this same script.
# Each gate runs even if an earlier one fails, so one run reports all failures.
set -uo pipefail
cd "$(dirname "$0")/.."

failed=()
gate() {
	local name=$1
	shift
	printf '==> %s\n' "$name"
	if ! "$@"; then
		failed+=("$name")
	fi
}

tests_in_empty_tmpdir() {
	local tmp status leftovers
	tmp=$(mktemp -d)
	MDHOP_TEST_TMPDIR="$tmp" go test -count=1 \
		-exec "sh -c 'exec env TMPDIR=\"\$MDHOP_TEST_TMPDIR\" \"\$@\"' sh" ./...
	status=$?
	leftovers=$(ls -A "$tmp")
	rm -rf "$tmp"
	if [[ -n "$leftovers" ]]; then
		printf 'tests left files in TMPDIR; clean them up with t.TempDir or t.Cleanup:\n%s\n' "$leftovers" >&2
		return 1
	fi
	return "$status"
}

seed_suite() {
	local skill=$1
	shift
	if ! env "$@"; then
		printf 'see .agents/skills/%s/SKILL.md to reproduce and triage the failure\n' "$skill" >&2
		return 1
	fi
}

permission_tests() (
	umask 077
	go test -count=1 -run '^Test(MovePreservesPermission|ApplyFileRewritesPreservesPermission|SetRestoresContentPermissionAndMtimeWhenUpdateFails|MigrateFinalIndex|RunInitMeta_WritePreservesPermissions)$' ./internal/core ./cmd/mdhop
)

gate tidy go mod tidy -diff
gate build go build ./...
gate vet go vet ./...
gate lint go tool -modfile=tools/go.mod golangci-lint run
gate changelog bash scripts/check-changelog.sh
gate human-review scripts/test-human-review.sh
gate permissions permission_tests
gate test tests_in_empty_tmpdir
gate test-without-cgo env CGO_ENABLED=0 go test ./...

if specs_status=$(git diff --name-only "${MDHOP_VERIFY_BASE:-HEAD}" -- specs/ && git ls-files --others --exclude-standard -- specs/) && [[ -z "$specs_status" ]]; then
	printf '==> Skipping TLC checks: no changes under specs/\n'
else
	gate tlc-concurrent-index sh specs/concurrent-index/check.sh
	gate tlc-mutation-interruption sh specs/mutation-interruption/check.sh
fi

seed_suites=$(bash scripts/ci-seed-paths.sh --worktree) || seed_suites='mutation=true incremental=true body_fuzz=true'
run_if_changed() {
	local suite=$1 name=$2
	shift 2
	if [[ $seed_suites == *"$suite=true"* ]]; then
		gate "$name" "$@"
	else
		printf '==> Skipping %s: no changes to its inputs\n' "$name"
	fi
}
run_if_changed incremental incremental-build-seeds seed_suite verify-formal-incremental-build \
	MDHOP_INCREMENTAL_BUILD_SEEDS=400 go test -count=1 -timeout=40m ./internal/core -run '^TestRandomIncrementalBuild(Nearest)?$'
run_if_changed mutation mutation-links-seeds seed_suite verify-formal-mutation-links \
	MDHOP_MUTATION_SEEDS=400 go test -count=1 -timeout=40m ./internal/core -run '^TestRandomMutationLinks(Nearest)?$'
run_if_changed body_fuzz move-body-fuzz seed_suite verify-formal-move-body \
	go test ./internal/core -run '^$' -fuzz '^FuzzMoveBodyRewrite$' -fuzztime=30s -parallel=2
run_if_changed body_fuzz body-parse-fuzz seed_suite verify-formal-move-body \
	go test ./internal/core -run '^$' -fuzz '^FuzzBodyParseConsistency$' -fuzztime=30s -parallel=2

if ((${#failed[@]} > 0)); then
	printf 'verify failed: %s\n' "${failed[*]}" >&2
	exit 1
fi
printf 'verify passed\n'
