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
    all|current|fixed|mutations|coverage) ;;
    *) printf 'Usage: %s [all|current|fixed|mutations|coverage]\n' "$0" >&2; exit 2 ;;
esac
if [ "$#" -gt 1 ]; then
    printf 'Expected at most one mode.\n' >&2
    exit 2
fi

temp_root=${TMPDIR:-/tmp}
work=$(mktemp -d "${temp_root%/}/mdhop-tlc.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
cp "$spec_dir/ConcurrentIndex.tla" "$work/"
cd "$work"
start=$(date +%s)

check() {
    variant=$1
    scenario=$2
    expected=$3
    shift 3
    {
        printf 'SPECIFICATION Spec\nCONSTANT Variant = "%s"\nCONSTANT Scenario = "%s"\n' "$variant" "$scenario"
        # Each actor runs once, so completed executions may stutter indefinitely.
        printf 'CHECK_DEADLOCK FALSE\n'
        if [ "$expected" = pass ] && [ "$variant" = fixed ]; then
            printf 'PROPERTY WaitTerminates\n'
        fi
        if [ "$expected" = temporal ]; then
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
        -metadir "$state_dir" -config check.cfg ConcurrentIndex.tla > "$work/output" 2>&1 || status=$?

    if [ "$expected" = pass ] &&
        [ "$status" -eq 0 ] &&
        grep -q 'Model checking completed. No error has been found.' "$work/output"; then
        printf '%s/%s: PASS\n' "$variant" "$scenario"
    elif [ "$expected" = counterexample ] &&
        [ "$status" -eq 12 ] &&
        grep -Fqx "Error: Invariant $1 is violated." "$work/output"; then
        printf '%s/%s: expected counterexample for %s\n' "$variant" "$scenario" "$1"
    elif [ "$expected" = temporal ] &&
        [ "$status" -eq 13 ] &&
        grep -Fq 'Temporal properties were violated.' "$work/output"; then
        printf '%s/%s: expected temporal counterexample for %s\n' "$variant" "$scenario" "$1"
    else
        cat "$work/output" >&2
        printf '%s/%s: unexpected result (TLC exit %s)\n' "$variant" "$scenario" "$status" >&2
        exit 1
    fi
    if [ "${TRACE:-0}" = 1 ]; then
        cat "$work/output"
    fi
    awk '/^[0-9]+ states generated, .*distinct states found/ || /^Finished in /' "$work/output"
}

if [ "$mode" = all ] || [ "$mode" = current ]; then
    for scenario in update-late update-signature delete-late move full; do
        check current "$scenario" counterexample NoLostMutation
    done
    for scenario in update-early delete-early; do
        check current "$scenario" counterexample InvalidationPreserved
    done
    check current builds counterexample NoOlderBuildPublish
    check current detached-write counterexample NoDetachedCommit
    check current detached-write counterexample SerialIndexMatches
    check current detached-write counterexample NoDetachedFirstWriteError
    check current mentions counterexample SingleReadVersion
    check current mentions counterexample NoFalseMention
    check current busy counterexample WaitBeforeTimeout
    check current move counterexample NoMoveVerificationReject
    check current update-early counterexample NoSameInputMutationSurvives
    check current delete-early counterexample NoSameInputMutationSurvives
    check current all pass PublicationValidated
fi

if [ "$mode" = all ] || [ "$mode" = fixed ]; then
    check fixed all pass NoLostMutation InvalidationPreserved NoOlderBuildPublish \
        PublicationValidated WriterExclusion QuiescentCopy LockRejectionIsError \
        LockRejectionPreservesWrites NextWriterCanAcquire RecoveryNotifies NoDetachedCommit \
        NoDetachedFirstWriteError SerialIndexMatches SingleReadVersion NoFalseMention \
        WaitBeforeTimeout TimeoutPreservesCommit
fi

if [ "$mode" = all ] || [ "$mode" = mutations ]; then
    check skip-build-lock builds counterexample WriterExclusion
    check skip-mutation-lock update-late counterexample NoLostMutation
    check skip-mutation-lock update-early counterexample QuiescentCopy
    check late-mutation-lock move counterexample LockRejectionPreservesWrites
    check late-mutation-lock update-late counterexample NoDetachedFirstWriteError
    check keep-reuse-on-commit busy counterexample SerialIndexMatches
    check release-before-rename builds counterexample NoOlderBuildPublish
    check release-before-rename update-early counterexample InvalidationPreserved
    check silent-lock-refusal builds counterexample LockRejectionIsError
    check publish-incomplete full counterexample SerialIndexMatches
    check ignore-input-change input-race counterexample PublicationValidated
    check keep-lock-on-kill interruption counterexample NextWriterCanAcquire
    check keep-build-lock-on-kill interruption counterexample NextWriterCanAcquire
    check forget-notice interruption counterexample RecoveryNotifies
    check forget-next-mutation-notice interruption counterexample RecoveryNotifies
    check no-read-tx mentions counterexample NoFalseMention
    check no-read-tx mentions counterexample SingleReadVersion
    check end-read-tx-early mentions counterexample SingleReadVersion
    check reopen-reader reader-build counterexample SingleReadVersion
    check no-busy-wait busy counterexample WaitBeforeTimeout
    check no-timeout busy temporal WaitTerminates
    check drop-waiting-commit busy temporal WaitTerminates
    check ignore-read-lock mentions counterexample SingleReadVersion
    check commit-on-timeout busy counterexample TimeoutPreservesCommit
fi

if [ "$mode" = all ] || [ "$mode" = coverage ]; then
    check fixed update-early counterexample NoIncremental
    check fixed full counterexample NoFull
    check fixed unchanged counterexample NoUnchanged
    check fixed input-race counterexample NoRejectedInput
    check fixed full counterexample NoRenameError
    check fixed update-early counterexample NoBuildThenMutation
    check fixed update-early counterexample NoMutationThenBuild
    check fixed update-early counterexample NoWriterRejectsBuild
    check fixed update-early counterexample NoWriterRejectsMutation
    check fixed builds counterexample NoBuildRejectsBuild
    check fixed builds counterexample NoSerialBuilds
    check fixed update-early counterexample NoSerialBuildAndMutation
    check fixed reader-build counterexample NoOldReader
    check fixed reader-build counterexample NoNewReader
    check fixed mentions counterexample NoReaderAfterCommit
    check fixed busy counterexample NoWaitSuccess
    check fixed busy counterexample NoTimeout
    check fixed mentions counterexample NoWaitSuccess
    check fixed mentions counterexample NoTimeout
    check fixed mentions counterexample NoWaitRejectsSecondWriter
    check fixed full counterexample NoOldReaderNewWriter
    check fixed interruption counterexample NoRecoveryBuild
    check fixed interruption counterexample NoRecoveryMutation
    check fixed interruption counterexample NoMutationAfterKilledBuild
fi

printf 'Elapsed: %ss\n' "$(( $(date +%s) - start ))"
