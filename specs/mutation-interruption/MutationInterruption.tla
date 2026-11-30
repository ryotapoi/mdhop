---- MODULE MutationInterruption ----
EXTENDS Naturals, Sequences, FiniteSets

CONSTANT Variant
VARIABLES operation, phase, disk, location, index, reusable, read, written,
          renamed, pending, interrupted, reported, result, savedEdit, overwrites, usedFull

vars == <<operation, phase, disk, location, index, reusable, read, written,
          renamed, pending, interrupted, reported, result, savedEdit, overwrites, usedFull>>

Operations == {"move", "move-dir", "add", "disambiguate"}
Moves == operation \in {"move", "move-dir"}
Sources == {1, 2}
Files == IF operation = "add" THEN 1..4 ELSE 1..3
MoveOrder == CASE operation = "move-dir" -> <<3, 2>>
               [] operation = "move" -> <<3>>
               [] OTHER -> <<>>
Original == [link |-> "old", shifted |-> FALSE, edit |-> FALSE, dirty |-> FALSE]
Empty == [link |-> "missing", shifted |-> FALSE, edit |-> FALSE, dirty |-> FALSE]
InitialDisk == [f \in 1..4 |-> IF f \in Sources THEN Original ELSE Empty]
InitialLocations == [f \in 1..4 |-> IF f = 4 THEN "new" ELSE "old"]
NoResult == "none"

\* Two indexed links. Links in move-dir's note 2 are outgoing. Both add
\* links can be ambiguous until path-qualified, while the extra note is
\* already on disk but absent from the original index.
Resolve(f, form, paths, files) ==
    CASE form = "missing" -> "absent"
      [] form = "other" -> "unmoved"
      [] operation = "add" /\ form = "old" /\ 4 \in files -> "ambiguous"
      [] ~Moves -> "target"
      [] paths[3] = form /\ (f # 2 \/ operation # "move-dir" \/
                              paths[2] = form) -> "target"
      [] OTHER -> "phantom"

Edge(f, body, paths, files) ==
    [raw |-> body.link, shifted |-> body.shifted,
     target |-> Resolve(f, body.link, paths, files)]
Reindex(bodies, paths, files) ==
    [files |-> files, paths |-> [f \in files |-> paths[f]],
     edges |-> [f \in Sources |-> Edge(f, bodies[f], paths, files)]]
Ambiguous(idx) == \E f \in Sources : idx.edges[f].target = "ambiguous"

\* Full-build oracle reads the surviving disk, never the cached parse or the
\* mutation plan. A rejected build preserves the old index.
FullIndex == Reindex(disk, location, Files)
CachedBodies == [f \in Sources |->
    IF (disk[f].dirty /\ Variant # "ignore-changed-signatures") \/
       location[f] # InitialLocations[f]
    THEN disk[f] ELSE InitialDisk[f]]
UseFullBuild == ~reusable \/ (pending /\ Variant # "reuse-on-recovery")
RebuiltIndex == IF UseFullBuild THEN FullIndex ELSE Reindex(CachedBodies, location, Files)
FullOutcome == IF Ambiguous(FullIndex) THEN "build-error" ELSE "build-ok"

Init ==
    /\ operation \in Operations
    /\ phase = "ready"
    /\ disk = InitialDisk /\ location = InitialLocations
    /\ index = Reindex(InitialDisk, InitialLocations, 1..3) /\ reusable = TRUE
    /\ read = <<>> /\ written = <<>> /\ renamed = 0
    /\ pending = FALSE /\ interrupted = FALSE /\ reported = FALSE
    /\ result = NoResult /\ savedEdit = 0 /\ overwrites = {} /\ usedFull = FALSE

\* move.go IndexMutation.Move and move_dir.go IndexMutation.MoveDir call
\* checkMovedFilesNotStale (move_load.go); move_dir.go executeMoves calls
\* validateMoveDestinations. add.go IndexMutation.Add and disambiguate.go
\* IndexMutation.Disambiguate call checkRewriteSourcesFresh (rewrite.go).
\* Enter after existing stale/destination checks pass. An admitted save can
\* preserve second-resolution mtime or arrive after those checks.
Begin ==
    /\ phase = "ready"
    /\ phase' = "prepare"
    /\ UNCHANGED <<operation, disk, location, index, reusable, read, written,
                   renamed, pending, interrupted, reported, result, savedEdit, overwrites>>

\* rewrite.go prepareFileRewrites and rewriteContentCandidate;
\* move_rewrite.go buildMovedFileRewrites.
\* Each read stores the original body used for forward writes and rollback.
ReadOrder == IF operation = "move-dir" THEN <<2, 1>> ELSE <<1, 2>>
ReadBody(f) == read[IF operation = "move-dir" THEN 3 - f ELSE f]
ReadSource ==
    /\ phase = "prepare" /\ Len(read) < Cardinality(Sources)
    /\ read' = Append(read, disk[ReadOrder[Len(read) + 1]])
    /\ UNCHANGED <<operation, phase, disk, location, index, reusable, written,
                   renamed, pending, interrupted, reported, result, savedEdit, overwrites>>

MatchesPlan(body) == body.link = "old" /\ ~body.shifted
Candidate(body) ==
    IF MatchesPlan(body)
    THEN [body EXCEPT !.link = "new", !.dirty = TRUE]
    ELSE body
AnyMiss == \E f \in Sources : ~MatchesPlan(ReadBody(f))
Prepare ==
    /\ phase = "prepare" /\ Len(read) = Cardinality(Sources)
    /\ LET reject == Variant # "no-prepare-check" /\ AnyMiss
       IN /\ phase' = IF reject THEN "done" ELSE "write"
          /\ pending' = (~reject /\ Variant # "no-record")
          /\ result' = IF reject THEN "prepare-error" ELSE result
    /\ UNCHANGED <<operation, disk, location, index, reusable, read, written,
                   renamed, interrupted, reported, savedEdit, overwrites>>

\* checkRewriteContent precedes backup registration and the forward write in
\* applyPreparedFileRewrites and applyMovedFileRewrites. The model excludes
\* interleavings between that reread and the start of the corresponding write.
\* os.WriteFile truncation gets its own crash outcome (InterruptedWrite).
SameContent(a, b) == a.link = b.link /\ a.shifted = b.shifted /\ a.edit = b.edit
ForwardConflict(f) == ~SameContent(disk[f], ReadBody(f))
ForwardWriteAllowed(f) == Variant = "no-write-check" \/ ~ForwardConflict(f)
ConflictAbort ==
    /\ phase' = IF Len(written) > 0 THEN "stopped" ELSE "conflict-done"
    /\ pending' = IF Len(written) > 0 /\ Variant # "clear-conflict-record" /\
                     ~(Variant = "clear-rollback-conflict-record" /\ phase = "rollback")
                  THEN pending ELSE FALSE
    /\ interrupted' = (Len(written) > 0)
    /\ result' = IF (Variant = "no-conflict-error" /\ Len(written) > 0) \/
                   (Variant = "no-first-conflict-error" /\ Len(written) = 0)
               THEN "success" ELSE "conflict"
    /\ UNCHANGED <<disk, written, reported, overwrites>>

Write ==
    /\ phase = "write" /\ Len(written) < Cardinality(Sources)
    /\ LET f == Len(written) + 1
           conflict == ForwardConflict(f)
       IN IF ~ForwardWriteAllowed(f)
          THEN ConflictAbort
          ELSE /\ disk' = [disk EXCEPT ![f] = Candidate(ReadBody(f))]
               /\ written' = Append(written, f)
               /\ overwrites' = IF conflict THEN overwrites \cup {"write"} ELSE overwrites
               /\ UNCHANGED <<phase, pending, interrupted, reported, result>>
    /\ UNCHANGED <<operation, location, index, reusable, read, renamed, savedEdit>>

AfterWrites ==
    /\ phase = "write" /\ Len(written) = Cardinality(Sources)
    /\ phase' = IF Moves THEN "rename" ELSE "commit"
    /\ UNCHANGED <<operation, disk, location, index, reusable, read, written,
                   renamed, pending, interrupted, reported, result, savedEdit, overwrites>>

\* move_dir.go executeMoves (renameOnDisk). Each tracked file is renamed
\* separately.
Rename ==
    /\ phase = "rename" /\ renamed < Len(MoveOrder)
    /\ location' = [location EXCEPT ![MoveOrder[renamed + 1]] = "new"]
    /\ renamed' = renamed + 1
    /\ phase' = IF renamed' = Len(MoveOrder) THEN "commit" ELSE phase
    /\ UNCHANGED <<operation, disk, index, reusable, read, written,
                   pending, interrupted, reported, result, savedEdit, overwrites>>

\* executeMoves, Add and Disambiguate verify saved candidates just before
\* committing their SQL transaction. Moved notes are read at their final
\* paths; their outgoing edges were parsed from the in-memory candidate.
\* This single action abstracts the sequential file rereads and the gap
\* between each reread and SQLite publication.
Applied == \A f \in Sources : disk[f].link = "new" /\ ~disk[f].shifted
SavedCandidatesMatch ==
    \A f \in Sources : SameContent(disk[f], Candidate(ReadBody(f)))
PlannedBodies ==
    [f \in Sources |-> [ReadBody(f) EXCEPT !.link =
       IF f = 2 /\ operation = "move-dir" THEN Candidate(ReadBody(f)).link ELSE "new",
       !.shifted = FALSE]]
Commit ==
    /\ phase = "commit"
    /\ IF Variant # "no-commit-check" /\ ~SavedCandidatesMatch
       THEN /\ phase' = "undo-rename" /\ result' = "commit-error"
            /\ index' = IF Variant = "partial-index-on-rejection"
                         THEN Reindex(PlannedBodies, location, Files) ELSE index
            /\ UNCHANGED reusable
       ELSE /\ phase' = "committed" /\ result' = result
            /\ index' = Reindex(PlannedBodies, location, Files)
            /\ reusable' = FALSE
    /\ UNCHANGED <<operation, disk, location, read, written, renamed,
                   pending, interrupted, reported, savedEdit, overwrites>>

Finish ==
    /\ phase = "committed" /\ phase' = "done" /\ pending' = FALSE
    /\ result' = "success"
    /\ UNCHANGED <<operation, disk, location, index, reusable, read, written,
                   renamed, interrupted, reported, savedEdit, overwrites>>

\* Ordinary failure (disk/transaction error), with the process still alive.
\* move_dir.go executeMoves (rollback defer); rewrite.go restoreBackupFiles
\* and applyPreparedFileRewrites; add.go IndexMutation.Add and
\* disambiguate.go IndexMutation.Disambiguate (transaction rollback defer).
Fail ==
    /\ phase \in {"write", "rename", "commit"} /\ Len(written) > 0
    /\ phase' = "undo-rename" /\ result' = "error"
    /\ UNCHANGED <<operation, disk, location, index, reusable, read, written,
                   renamed, pending, interrupted, reported, savedEdit, overwrites>>

UndoRename ==
    /\ phase = "undo-rename"
    /\ IF renamed = 0
       THEN /\ phase' = "rollback" /\ UNCHANGED <<location, renamed>>
       ELSE /\ location' = [location EXCEPT ![MoveOrder[renamed]] = "old"]
            /\ renamed' = renamed - 1 /\ UNCHANGED phase
    /\ UNCHANGED <<operation, disk, index, reusable, read, written,
                   pending, interrupted, reported, result, savedEdit, overwrites>>

\* restoreBackupFiles unwinds the combined write order. writeRollbackContent
\* compares immediately before each restore. Backups of aliased files carry
\* the preceding contents; this model gives each source a distinct file.
RollbackFile == written[Len(written)]
RollbackConflict(f) == ~SameContent(disk[f], Candidate(ReadBody(f)))
Rollback ==
    /\ phase = "rollback"
    /\ IF Len(written) = 0
       THEN /\ phase' = "done" /\ pending' = FALSE
            /\ UNCHANGED <<disk, written, interrupted, result, overwrites>>
       ELSE LET f == RollbackFile
            IN IF RollbackConflict(f) /\ Variant # "no-rollback-check"
               THEN ConflictAbort
               ELSE /\ disk' = [disk EXCEPT ![f] = ReadBody(f)]
                    /\ written' = SubSeq(written, 1, Len(written) - 1)
                    /\ overwrites' = IF RollbackConflict(f) THEN overwrites \cup {"rollback"} ELSE overwrites
                    /\ UNCHANGED <<phase, pending, interrupted, result>>
    /\ UNCHANGED <<operation, location, index, reusable, read, renamed, savedEdit>>
    /\ (phase' = "stopped" \/ UNCHANGED reported)

\* External saves in this model preserve mtime and size only when the link
\* keeps its meaning and position.
\* SameContent also ignores touches that change only the signature.
ExternalSave ==
    /\ savedEdit = 0
    /\ phase \in {"prepare", "write", "rename", "commit", "undo-rename", "rollback"}
    /\ \E f \in Sources :
        /\ savedEdit' = f
        /\ \/ disk' = [disk EXCEPT ![f].edit = TRUE]
            \/ disk' = [disk EXCEPT ![f].dirty = TRUE]
            \/ disk' = [disk EXCEPT ![f].edit = TRUE, ![f].dirty = TRUE]
            \/ disk' = [disk EXCEPT ![f].edit = TRUE, ![f].shifted = TRUE, ![f].dirty = TRUE]
            \/ disk' = [disk EXCEPT ![f].edit = TRUE, ![f].link = "other", ![f].dirty = TRUE]
            \/ /\ disk[f].link = "new"
               /\ disk' = [disk EXCEPT ![f].edit = TRUE, ![f].link = "old", ![f].dirty = TRUE]
    /\ UNCHANGED <<operation, phase, location, index, reusable, read, written,
                   renamed, pending, interrupted, reported, result, overwrites>>

Active == {"prepare", "write", "rename", "commit", "committed", "undo-rename", "rollback"}
Kill ==
    /\ phase \in Active
    /\ phase' = "stopped" /\ interrupted' = (phase # "prepare") /\ result' = NoResult
    /\ UNCHANGED <<operation, disk, location, index, reusable, read, written,
                   renamed, pending, reported, savedEdit, overwrites>>

\* rewrite.go writeFilePreservePerm calls os.WriteFile on the live path.
\* A kill after truncate can leave an empty note. The edit check precedes
\* that action.
InterruptedWrite ==
    /\ (phase = "write" /\ Len(written) < Cardinality(Sources))
       \/ (phase = "rollback" /\ Len(written) > 0)
    /\ LET rollback == phase = "rollback"
           f == IF rollback THEN RollbackFile ELSE Len(written) + 1
           conflict == IF rollback THEN RollbackConflict(f) ELSE ForwardConflict(f)
           writeKind == IF rollback THEN "rollback" ELSE "write"
           allowed == IF rollback
                      THEN Variant = "no-interrupted-rollback-check" \/ ~conflict
                      ELSE Variant = "no-interrupted-write-check" \/ ForwardWriteAllowed(f)
       IN /\ allowed
          /\ disk' = [disk EXCEPT ![f] = [Empty EXCEPT !.dirty = TRUE]]
          /\ overwrites' = IF conflict THEN overwrites \cup {writeKind} ELSE overwrites
    /\ phase' = "stopped" /\ interrupted' = TRUE /\ result' = NoResult
    /\ UNCHANGED <<operation, location, index, reusable, read, written,
                   renamed, pending, reported, savedEdit>>

\* BuildWithRecovery publishes via buildPrepared's rename. A failed build
\* preserves the old generation. The vault is static during recovery.
Build ==
    /\ phase \in {"stopped", "build-interrupted"}
    /\ reported' = (pending /\ Variant # "no-build-notice")
    /\ usedFull' = UseFullBuild
    /\ IF Ambiguous(RebuiltIndex)
       THEN /\ phase' = "built" /\ result' = "build-error"
            /\ pending' = (pending /\ Variant # "clear-rejected-record")
            /\ index' = IF Variant = "publish-rejected-build" THEN RebuiltIndex ELSE index
       ELSE /\ phase' = "build-published" /\ result' = "build-ok"
            /\ index' = RebuiltIndex /\ UNCHANGED pending
    /\ UNCHANGED <<operation, disk, location, reusable, read, written,
                   renamed, interrupted, savedEdit, overwrites>>

\* clearPublishedMutationRecord runs after the rename. A process exit or
\* removal failure at that boundary leaves the new generation and record.
FinishBuild ==
    /\ phase = "build-published" /\ phase' = "built"
    /\ pending' = (pending /\ Variant = "keep-recovered-record")
    /\ UNCHANGED <<operation, disk, location, index, reusable, read, written,
                   renamed, interrupted, reported, result, savedEdit, overwrites>>

InterruptBuild ==
    /\ phase = "build-published" /\ phase' = "build-interrupted"
    /\ pending' = (pending /\ Variant # "clear-interrupted-build-record")
    /\ UNCHANGED <<operation, disk, location, index, reusable, read, written,
                   renamed, interrupted, reported, result, savedEdit, overwrites>>

\* Only the next mutation's entry and notification are modeled.
NextMutation ==
    /\ phase = "stopped" /\ phase' = "next-mutation"
    /\ reported' = (pending /\ Variant # "no-mutation-notice")
    /\ result' = IF reported' THEN "interruption-notice" ELSE "proceeded"
    /\ UNCHANGED <<operation, disk, location, index, reusable, read, written,
                   renamed, pending, interrupted, savedEdit, overwrites>>

NextWithoutBuild ==
    Begin \/ ReadSource \/ Prepare \/ Write \/ AfterWrites \/ Rename \/
    Commit \/ Finish \/ Fail \/ UndoRename \/ Rollback \/ ExternalSave \/ Kill \/
    InterruptedWrite \/ NextMutation \/ FinishBuild \/ InterruptBuild
Next == Build \/ (NextWithoutBuild /\ UNCHANGED usedFull)
Spec == Init /\ [][Next]_vars

BuildPhases == {"build-published", "build-interrupted", "built"}
InterruptedBuildReported == phase \in BuildPhases /\ interrupted => reported
InterruptedMutationReported == phase = "next-mutation" /\ interrupted
                               => reported /\ result = "interruption-notice"
FullRecovery == phase \in BuildPhases /\ reported => usedFull
PublishedBuildClearsRecord == phase = "built" /\ result = "build-ok" => ~pending
InterruptedBuildKeepsRecord == phase \in {"build-published", "build-interrupted"} /\ reported => pending
RejectedBuildKeepsRecord == phase = "built" /\ reported /\ result = "build-error" => pending
BuildMatchesFull ==
    phase \in BuildPhases => result = FullOutcome /\ (result = "build-ok" => index = FullIndex)
ForwardPreservesEdit == "write" \notin overwrites
RollbackPreservesEdit == "rollback" \notin overwrites
ConflictIsError == phase \in {"stopped", "conflict-done"} => result # "success"
PreparationRejectsMiss ==
    phase = "write" /\ Len(written) = 0 => ~AnyMiss
CommitOnlyApplied ==
    phase = "committed" => Applied /\ SavedCandidatesMatch
NoPartialCommit ==
    reusable /\ phase \notin BuildPhases => index = Reindex(InitialDisk, InitialLocations, 1..3)
RejectedBuildPreservesIndex ==
    phase = "built" /\ result = "build-error" /\ reusable
    => index = Reindex(InitialDisk, InitialLocations, 1..3)


\* Each negated predicate is expected to fail in a separate current-model run.
\* This checks that the corresponding useful or adverse state was explored.
NoMoveCommit == ~(phase = "committed" /\ operation = "move")
NoMoveDirCommit == ~(phase = "committed" /\ operation = "move-dir")
NoAddCommit == ~(phase = "committed" /\ operation = "add")
NoDisambiguateCommit == ~(phase = "committed" /\ operation = "disambiguate")
NoPartialRename == ~(phase = "stopped" /\ operation = "move-dir" /\ renamed = 1)
NoPartialWrite == ~(phase = "stopped" /\ Len(written) = 1)
NoPhantomRecovery == ~(phase = "built" /\ reported /\ result = "build-ok" /\
                       \E f \in Sources : index.edges[f].target = "phantom")
NoAmbiguousRecovery == ~(phase = "built" /\ reported /\ result = "build-error")
NoInterruptedRecovery == ~(phase = "build-interrupted" /\ pending /\ index = FullIndex)
NoIncrementalBuildWithChangedExternalLink ==
    ~(phase = "built" /\ ~usedFull /\ result = "build-ok" /\
      savedEdit \in Sources /\ disk[savedEdit].dirty /\ index.edges[savedEdit].raw = "other")
NoFullRecoveryWithChangedExternalLink ==
    ~(phase = "built" /\ reported /\ usedFull /\ result = "build-ok" /\
      savedEdit \in Sources /\ disk[savedEdit].dirty /\ index.edges[savedEdit].raw = "other")
NoForwardConflict == ~(phase = "stopped" /\ result = "conflict" /\
                       renamed = 0 /\ written = <<1>> /\ savedEdit = 2 /\
                       disk[2].edit)
NoRollbackConflict == ~(phase = "stopped" /\ result = "conflict" /\
                        renamed = 0 /\ written = <<1, 2>> /\ savedEdit = 2 /\
                        disk[2].edit /\ SameContent(disk[1], Candidate(ReadBody(1))))
NoInterruptedWrite == ~(phase = "stopped" /\
                        \E f \in Sources : disk[f].link = "missing")
NoInterruptedRollback == ~(phase = "stopped" /\ result = NoResult /\
                            Len(written) > 0 /\ disk[RollbackFile].link = "missing")
NoFirstWriteConflict == ~(phase = "conflict-done" /\ result = "conflict" /\ disk[savedEdit].edit)
NoPreparationRejection == ~(phase = "done" /\ result = "prepare-error")
NoCommitRejection == ~(phase = "undo-rename" /\ result = "commit-error")
NoCommitContentRejection == ~(phase = "undo-rename" /\ result = "commit-error" /\ Applied)
====
