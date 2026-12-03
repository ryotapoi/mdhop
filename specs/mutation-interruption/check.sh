#!/bin/sh
set -eu

spec_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
jar=${TLC_JAR:-"$HOME/.local/share/tlaplus/1.7.4/tla2tools.jar"}
case "$jar" in
    /*) ;;
    *) jar="$PWD/$jar" ;;
esac
expected_sha=936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88
if [ ! -f "$jar" ]; then
    printf 'Set TLC_JAR to the TLA+ 1.7.4 tla2tools.jar.\n' >&2
    exit 1
fi
if [ "$(shasum -a 256 < "$jar" | cut -d ' ' -f 1)" != "$expected_sha" ]; then
    printf 'TLC_JAR does not match the TLA+ 1.7.4 release.\n' >&2
    exit 1
fi

mode=${1:-all}
case "$mode" in
    all|current|mutations|coverage) ;;
    *) printf 'Usage: %s [all|current|mutations|coverage]\n' "$0" >&2; exit 2 ;;
esac
if [ "$#" -gt 1 ]; then
    printf 'Expected at most one mode.\n' >&2
    exit 2
fi

temp_root=${TMPDIR:-/tmp}
case "$temp_root" in
    /*) ;;
    *) temp_root="$PWD/$temp_root" ;;
esac
work=$(mktemp -d "${temp_root%/}/mdhop-tlc.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
cp "$spec_dir/MutationInterruption.tla" "$work/"
cd "$work"
start=$(date +%s)
show_trace=${TRACE:-0}

check() {
    variant=$1
    expected=$2
    shift 2
    {
        printf 'SPECIFICATION Spec\nCONSTANT Variant = "%s"\n' "$variant"
        # Terminal states deliberately have only implicit stuttering.
        printf 'CHECK_DEADLOCK FALSE\n'
        if [ "$expected" = pass ] && [ "$variant" = current ]; then
            printf 'PROPERTY NextMutationNoEffect\n'
        fi
        if [ "$expected" = action ]; then
            printf 'PROPERTY %s\n' "$1"
        else
            for invariant in "$@"; do
                printf 'INVARIANT %s\n' "$invariant"
            done
        fi
    } > "$work/check.cfg"

    state_dir=$(mktemp -d "$work/states.XXXXXXXX")
    status=0
    java -Xmx512m -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers 1 \
        -metadir "$state_dir" -config check.cfg MutationInterruption.tla > "$work/output" 2>&1 || status=$?

    if [ "$expected" = pass ] &&
        [ "$status" -eq 0 ] &&
        grep -q 'Model checking completed. No error has been found.' "$work/output"; then
        printf '%s: PASS\n' "$variant"
    elif [ "$expected" = counterexample ] &&
        [ "$status" -eq 12 ] &&
        grep -Fqx "Error: Invariant $1 is violated." "$work/output"; then
        printf '%s: expected counterexample for %s\n' "$variant" "$1"
        if [ "$show_trace" = 1 ]; then
            cat "$work/output"
        fi
    elif [ "$expected" = action ] &&
        [ "$status" -eq 13 ] &&
        grep -Fqx "Error: Action property $1 is violated." "$work/output"; then
        printf '%s: expected counterexample for %s\n' "$variant" "$1"
        if [ "$show_trace" = 1 ]; then
            cat "$work/output"
        fi
    else
        cat "$work/output" >&2
        printf '%s: unexpected result (TLC exit %s)\n' "$variant" "$status" >&2
        exit 1
    fi
    awk '/states generated, .*distinct states found/ || /^Finished in /' "$work/output"
}

if [ "$mode" = all ] || [ "$mode" = current ]; then
    check current pass InterruptedBuildReported InterruptedMutationReported BuildMatchesFull \
        ForwardPreservesEdit RollbackPreservesEdit ConflictIsError \
        PreparationRejectsMiss CommitOnlyApplied NoPartialCommit RejectedBuildPreservesIndex \
        FullRecovery PublishedBuildClearsRecord InterruptedBuildKeepsRecord RejectedBuildKeepsRecord \
        ForwardConflictRollsBack ForwardConflictResult RollbackAcceptsOriginal \
        AcceptedOriginalUntouched NoNeedlessRecord
fi

if [ "$mode" = all ] || [ "$mode" = mutations ]; then
    check no-record counterexample InterruptedBuildReported
    check no-build-notice counterexample InterruptedBuildReported
    check no-mutation-notice counterexample InterruptedMutationReported
    check reuse-on-recovery counterexample FullRecovery
    check keep-recovered-record counterexample PublishedBuildClearsRecord
    check clear-interrupted-build-record counterexample InterruptedBuildKeepsRecord
    check clear-rejected-record counterexample RejectedBuildKeepsRecord
    check ignore-changed-signatures counterexample BuildMatchesFull
    check publish-rejected-build counterexample RejectedBuildPreservesIndex
    check no-write-check counterexample ForwardPreservesEdit
    check no-interrupted-write-check counterexample ForwardPreservesEdit
    check no-rollback-check counterexample RollbackPreservesEdit
    check no-interrupted-rollback-check counterexample RollbackPreservesEdit
    check no-first-conflict-error counterexample ConflictIsError
    check no-conflict-error counterexample ConflictIsError
    check clear-conflict-record counterexample InterruptedBuildReported
    check keep-partial-on-conflict counterexample ForwardConflictRollsBack
    check forward-conflict-reports-error counterexample ForwardConflictResult
    check original-is-conflict counterexample RollbackAcceptsOriginal
    check rewrite-original counterexample AcceptedOriginalUntouched
    check record-before-prepare counterexample NoNeedlessRecord
    check keep-record-on-first-conflict counterexample NoNeedlessRecord
    check keep-record-after-rollback counterexample NoNeedlessRecord
    check keep-record-on-success counterexample NoNeedlessRecord
    check next-mutation-writes-note action NextMutationNoEffect
    check next-mutation-reindexes action NextMutationNoEffect
    check next-mutation-clears-record action NextMutationNoEffect
    check next-mutation-moves-note action NextMutationNoEffect
    check next-mutation-invalidates action NextMutationNoEffect
    check no-prepare-check counterexample PreparationRejectsMiss
    check no-commit-check counterexample CommitOnlyApplied
    check partial-index-on-rejection counterexample NoPartialCommit
fi

if [ "$mode" = all ] || [ "$mode" = coverage ]; then
    for invariant in NoMoveCommit NoMoveDirCommit NoAddCommit NoDisambiguateCommit \
        NoPartialRename NoPartialWrite NoPhantomRecovery NoAmbiguousRecovery NoInterruptedRecovery \
        NoIncrementalBuildWithChangedExternalLink NoFullRecoveryWithChangedExternalLink \
        NoFirstWriteConflict NoForwardConflict NoRollbackConflict \
        NoPreparationRejection NoCommitRejection NoCommitContentRejection NoAcceptedOriginal \
        NoForwardThenRollbackConflict; do
        check current counterexample "$invariant"
    done
    for property in NoInterruptedRollback NoInterruptedWrite \
        NoNextMutationAfterRejectedBuild NoNextMutationAfterInterruptedBuild; do
        check current action "$property"
    done
fi
printf 'Elapsed: %ss\n' "$(( $(date +%s) - start ))"
