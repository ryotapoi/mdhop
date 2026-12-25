---- MODULE ConcurrentIndex ----
EXTENDS Naturals, FiniteSets

CONSTANTS Variant, Scenario
Scenarios == {"update-early", "update-late", "update-signature", "delete-early",
              "delete-late", "move", "builds", "mentions", "busy", "detached-write",
              "reader-build", "interruption", "full", "unchanged", "input-race"}
ASSUME Scenario \in Scenarios \cup {"all"}

VARIABLES scenario, disk, edited, published, indexes, builds, mutation, reader,
          writer, commits, pending, serialIndex, serialEvents

vars == <<scenario, disk, edited, published, indexes, builds, mutation, reader,
          writer, commits, pending, serialIndex, serialEvents>>

Slots == 0..2
Builders == 1..2
BuildActors == IF scenario \in {"builds", "unchanged"} THEN Builders
               ELSE IF scenario = "busy" THEN {} ELSE {1}
HasMutation == scenario \in {"update-early", "update-late", "update-signature",
                               "delete-early", "delete-late", "move", "mentions",
                               "busy", "interruption", "full", "detached-write"}
HasReader == scenario \in {"mentions", "busy", "reader-build", "full"}
Moves == scenario \in {"move", "interruption"}
Deletes == scenario \in {"delete-early", "delete-late"}
ExtraOnDisk == scenario \notin {"unchanged", "mentions", "busy"}
WaitBound == 2

Signature(note) ==
    IF scenario = "update-signature" /\ note = "ready" THEN "draft" ELSE note

Index(note, extra, stamp, reusable, revision) ==
    [note |-> note, extra |-> extra, stamp |-> stamp,
     reusable |-> reusable, revision |-> revision]
InitialIndex == Index("draft", FALSE, "draft", TRUE, 0)

\* The serial reference describes the logical index, independent of the candidate,
\* the copied generation, and the actual invalidation and publication code.
BuildReference(before, note) ==
    [note |-> IF scenario = "full" \/ ~before.reusable \/ before.stamp # Signature(note)
              THEN note ELSE before.note,
     stamp |-> Signature(note), reusable |-> TRUE, extra |-> ExtraOnDisk]

InitialBuild ==
    [phase |-> "idle", mode |-> "undecided", signature |-> "draft",
     base |-> 0, startCommit |-> 0, cached |-> InitialIndex,
     parsed |-> "draft", source |-> 0, copied |-> InitialIndex,
     candidate |-> InitialIndex, verified |-> FALSE,
     published |-> FALSE, replaced |-> 0, previous |-> InitialIndex,
     commitsAtPublish |-> 0, signatureAtPublish |-> "draft", recovering |-> FALSE, notified |-> FALSE,
     afterMutationKill |-> FALSE, referenceDisk |-> "draft", verifiedAt |-> 0]
InitialMutation ==
    [phase |-> "idle", generation |-> 0, effect |-> "draft", diskChanged |-> FALSE,
     conflict |-> FALSE, ticks |-> 0, nextAttempt |-> FALSE, notified |-> FALSE, afterBuildKill |-> FALSE,
     detachedCommit |-> FALSE]
InitialReader ==
    [phase |-> "idle", generation |-> 0, transaction |-> FALSE,
     first |-> InitialIndex, linked |-> FALSE, secondGeneration |-> 0,
     second |-> InitialIndex, answer |-> FALSE]

Init ==
    /\ scenario \in IF Scenario = "all" THEN Scenarios ELSE {Scenario}
    /\ disk = CASE scenario \in {"update-early", "update-signature", "mentions",
                                   "busy", "reader-build"} -> "ready"
                [] scenario = "delete-early" -> "absent"
                [] OTHER -> "draft"
    /\ edited = FALSE
    /\ published = 0
    /\ indexes = [g \in Slots |-> InitialIndex]
    /\ builds = [b \in Builders |-> InitialBuild]
    /\ mutation = InitialMutation /\ reader = InitialReader
    /\ writer = 0 /\ commits = 0 /\ pending = FALSE
    /\ serialIndex = [note |-> "draft", stamp |-> "draft", reusable |-> TRUE, extra |-> FALSE]
    /\ serialEvents = 0

\* One detectable editor save/removal, separate from the mutation command.
\* For two builds, replay the older candidate overtaken after final validation.
ExternalEdit ==
    /\ ~edited
    /\ IF scenario = "input-race" THEN builds[1].phase = "complete"
       ELSE /\ scenario \in {"update-late", "delete-late", "builds", "full", "detached-write"}
            /\ builds[1].phase \in {"verified", "published", "done"}
    /\ disk' = IF scenario = "delete-late" THEN "absent" ELSE "ready"
    /\ edited' = TRUE
    /\ UNCHANGED <<scenario, published, indexes, builds, mutation, reader,
                   writer, commits, pending, serialIndex, serialEvents>>

\* DB-path lock, taken before either opening the DB or sampling vault inputs.
\* Entry: build_incremental.go BuildWithOptions calls index_mutation.go BeginIndexWrite.
\* Lock owner 3 denotes mutation.
BuildEnter(b) ==
    /\ builds[b].phase = "idle"
    /\ LET useLock == Variant # "skip-build-lock"
           admitted == ~useLock \/ writer = 0
       IN /\ builds' = [builds EXCEPT ![b].phase = IF admitted THEN "entered" ELSE
                           IF Variant = "silent-lock-refusal" THEN "done" ELSE "lock-error",
                         ![b].recovering = admitted /\ mutation.phase = "killed" /\ pending,
                         ![b].afterMutationKill = mutation.phase = "killed"]
          /\ writer' = IF admitted /\ useLock THEN b ELSE writer
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, mutation, reader,
                   commits, pending, serialIndex, serialEvents>>

BuildRecoveryNotice(b) ==
    /\ Variant # "forget-notice"
    /\ builds[b].phase = "entered" /\ builds[b].recovering /\ ~builds[b].notified
    /\ builds' = [builds EXCEPT ![b].notified = TRUE]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, mutation, reader,
                   writer, commits, pending, serialIndex, serialEvents>>

\* build_incremental.go collectBuildInputs and its call in BuildWithOptions.
\* The walk is abstracted as one sample.
BuildScan(b) ==
    /\ builds[b].phase = "entered"
    /\ ~builds[b].recovering \/ builds[b].notified \/ Variant = "forget-notice"
    /\ builds' = [builds EXCEPT ![b].phase = "scanned", ![b].signature = Signature(disk)]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, mutation, reader,
                   writer, commits, pending, serialIndex, serialEvents>>

\* build_incremental.go BuildWithOptions (loadBuildState call), loadBuildState,
\* and the change detection in buildIncremental. Full does not reuse old indexed data. Mode selection is abstracted.
\* base and startCommit are observations for the invariants, even for full.
BuildPlan(b) ==
    /\ builds[b].phase = "scanned"
    /\ LET old == indexes[published]
           full == scenario = "full" \/ ~old.reusable
           same == old.stamp = builds[b].signature /\ old.extra = ExtraOnDisk
       IN builds' = [builds EXCEPT ![b].phase = IF full THEN "full-scan" ELSE "planned",
                      ![b].mode = IF full THEN "full" ELSE IF same THEN "unchanged" ELSE "incremental",
                      ![b].base = published, ![b].startCommit = commits,
                      ![b].cached = IF full THEN InitialIndex ELSE old]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, mutation, reader,
                   writer, commits, pending, serialIndex, serialEvents>>

\* build_incremental.go BuildWithOptions (prepareBuild call);
\* build_prepare.go prepareBuild uses the input inventory. The model samples
\* the signature again here; no modeled edit can run between these samples.
BuildRescan(b) ==
    /\ builds[b].phase = "full-scan"
    /\ builds' = [builds EXCEPT ![b].phase = "planned", ![b].signature = Signature(disk)]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, mutation, reader,
                   writer, commits, pending, serialIndex, serialEvents>>

\* build_incremental.go buildIncremental (readBuildNote for changed notes);
\* build_prepare.go prepareBuild and readBuildNote.
BuildRead(b) ==
    /\ builds[b].phase = "planned"
    /\ LET job == builds[b]
           readsNote == job.mode = "full" \/ job.cached.stamp # job.signature
           changed == readsNote /\ Signature(disk) # job.signature
       IN builds' = [builds EXCEPT ![b].phase = IF changed THEN "input-error" ELSE "read",
                      ![b].parsed = IF readsNote THEN disk ELSE job.cached.note]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, mutation, reader,
                   writer, commits, pending, serialIndex, serialEvents>>

\* build_incremental.go copyBuildDB and its call in buildIncremental.
\* This is a raw file copy, not SQLite backup.
BuildCopyStart(b) ==
    /\ builds[b].phase = "read" /\ builds[b].mode = "incremental"
    /\ builds' = [builds EXCEPT ![b].phase = "copying", ![b].source = published]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, mutation, reader,
                   writer, commits, pending, serialIndex, serialEvents>>

BuildCopyEnd(b) ==
    /\ builds[b].phase = "copying"
    /\ builds' = [builds EXCEPT ![b].phase = "copied",
                   ![b].copied = indexes[builds[b].source]]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, mutation, reader,
                   writer, commits, pending, serialIndex, serialEvents>>

\* build_incremental.go buildIncremental and build.go buildPrepared.
\* One private DB transaction.
BuildComplete(b) ==
    /\ LET job == builds[b]
           redraw == job.mode = "full" \/ job.cached.stamp # job.signature
           content == IF redraw THEN job.parsed ELSE job.copied.note
           reusable == job.mode = "full" \/ job.copied.reusable
       IN /\ job.phase = IF job.mode = "incremental" THEN "copied" ELSE "read"
          /\ job.mode # "unchanged"
          /\ builds' = [builds EXCEPT ![b].phase = "complete",
                         ![b].candidate = Index(content, ExtraOnDisk, job.signature, reusable, 0)]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, mutation, reader,
                   writer, commits, pending, serialIndex, serialEvents>>

\* build_incremental.go verifyBuildInputs and buildIncremental (no-change
\* path); build.go confirmBuildInputs and publishBuildDB.
\* The final check and rename are separate actions, even with the writer lock.
BuildVerify(b) ==
    /\ LET job == builds[b]
           unchanged == job.mode = "unchanged"
           valid == job.signature = Signature(disk)
       IN /\ \/ job.phase = IF unchanged THEN "read" ELSE "complete"
             \/ Variant = "publish-incomplete" /\ job.mode = "full" /\ job.phase = "read"
          /\ builds' = [builds EXCEPT ![b].verified = valid,
                         ![b].referenceDisk = disk, ![b].verifiedAt = serialEvents,
                         ![b].phase = IF ~valid /\ Variant # "ignore-input-change"
                                       THEN "input-error"
                                       ELSE IF unchanged /\ Variant # "publish-unchanged"
                                            THEN "done" ELSE "verified"]
          /\ writer' = IF writer = b /\ Variant = "release-before-rename"
                        THEN 0 ELSE writer
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, mutation, reader,
                   commits, pending, serialIndex, serialEvents>>

\* build.go publishBuildDB (rename, from buildIncremental and buildPrepared).
\* Capture prior state as evidence.
BuildPublish(b) ==
    /\ builds[b].phase = "verified"
    /\ builds' = [builds EXCEPT ![b].phase = "published", ![b].published = TRUE,
                   ![b].replaced = published, ![b].previous = indexes[published],
                   ![b].commitsAtPublish = commits, ![b].signatureAtPublish = Signature(disk)]
    /\ indexes' = [indexes EXCEPT ![b] = builds[b].candidate]
    /\ published' = b
    \* External edits may follow the final check. If another writer succeeded
    \* since then, its preceding place in serial order requires a fresh input.
    /\ LET job == builds[b]
           input == IF job.verifiedAt = serialEvents THEN job.referenceDisk ELSE disk
       IN serialIndex' = BuildReference(serialIndex, input)
    /\ serialEvents' = serialEvents + 1
    /\ UNCHANGED <<scenario, disk, edited, mutation, reader, writer,
                   commits, pending>>

\* Simulated I/O failure preserves the public path and private data stays private.
BuildRenameError(b) ==
    /\ builds[b].phase = "verified"
    /\ builds' = [builds EXCEPT ![b].phase = "io-error"]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, mutation, reader,
                   writer, commits, pending, serialIndex, serialEvents>>

BuildExit(b) ==
    /\ builds[b].phase \in {"published", "input-error", "io-error", "done"}
    /\ builds' = [builds EXCEPT ![b].phase = IF @ = "published" THEN "done" ELSE @]
    /\ writer' = IF writer = b THEN 0 ELSE writer
    /\ pending' = IF pending /\ builds[b].recovering /\ builds[b].published /\
                     Variant # "keep-record-after-recovery"
                  THEN FALSE ELSE pending
    /\ <<builds, writer, pending>> # <<builds', writer', pending'>>
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, mutation, reader,
                   commits, serialIndex, serialEvents>>

\* The process can stop while still holding the lock, even after rename.
BuildKill(b) ==
    /\ scenario = "interruption" /\ b = 1
    /\ builds[b].phase \in {"entered", "complete", "verified", "published"}
    /\ builds' = [builds EXCEPT ![b].phase = "killed"]
    /\ writer' = IF writer = b /\ Variant # "keep-build-lock-on-kill" THEN 0 ELSE writer
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, mutation, reader,
                   commits, pending, serialIndex, serialEvents>>

\* db.go openDBCheckedAt; Update, Delete, and Move with their IndexMutation
\* methods in update.go, delete.go, and move.go.
MutationEnter ==
    /\ HasMutation /\ mutation.phase = "idle"
    /\ LET useLock == Variant \notin {"skip-mutation-lock", "late-mutation-lock"}
           admitted == ~useLock \/ writer = 0
       IN /\ mutation' = [mutation EXCEPT !.phase = IF admitted THEN "entered" ELSE
                             IF Variant = "silent-lock-refusal" THEN "done" ELSE "lock-error",
                             !.afterBuildKill = builds[1].phase = "killed"]
          /\ writer' = IF admitted /\ useLock THEN 3 ELSE writer
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, builds, reader,
                   commits, pending, serialIndex, serialEvents>>

MutationOpen ==
    /\ mutation.phase = "entered"
    /\ mutation' = [mutation EXCEPT !.phase = "opened", !.generation = published]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, builds, reader,
                   writer, commits, pending, serialIndex, serialEvents>>

\* mutation_plan.go mutationPlan.execute records and applies disk changes
\* before Begin.
\* The durable interruption record is the contract from mutation-interruption.
MutationDisk ==
    /\ Moves /\ mutation.phase = "opened"
    /\ pending' = TRUE
    /\ mutation' = [mutation EXCEPT !.phase = "disk-written", !.diskChanged = TRUE]
    /\ disk' = "moved"
    /\ UNCHANGED <<scenario, edited, published, indexes, builds, reader, writer,
                   commits, serialIndex, serialEvents>>

\* mutation_plan.go mutationPlan.execute opens the SQL transaction.
MutationBegin ==
    /\ mutation.phase = IF Moves THEN "disk-written" ELSE "opened"
    /\ scenario # "detached-write" \/ disk = "ready"
    /\ IF Deletes THEN disk = "absent" ELSE ~Moves => disk # "absent"
    /\ LET late == Variant = "late-mutation-lock"
           denied == late /\ writer # 0
       IN /\ mutation' = [mutation EXCEPT !.phase = IF denied THEN "lock-error" ELSE "begun",
                             !.effect = disk]
          /\ writer' = IF late /\ ~denied THEN 3 ELSE writer
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, builds, reader,
                   commits, pending, serialIndex, serialEvents>>

\* SQLite BEGIN is deferred. The first write after rename can fail with
\* SQLITE_READONLY_DBMOVED (1032), even if BEGIN preceded rename.
MutationFirstWrite ==
    /\ mutation.phase = "begun"
    /\ mutation' = [mutation EXCEPT !.phase = IF mutation.generation = published
                                             THEN "tx" ELSE "db-moved"]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, builds, reader,
                   writer, commits, pending, serialIndex, serialEvents>>

ReadLockBlocks == Variant # "ignore-read-lock" /\ reader.transaction /\
                  reader.generation = mutation.generation

\* Once SQLite has written, it can commit to the opened file after rename.
\* A successful commit belongs in the serial reference even on a detached file.
CommitMutation ==
    /\ mutation.phase \in {"tx", "waiting"} /\ ~ReadLockBlocks
    /\ Variant # "drop-waiting-commit" \/ mutation.phase # "waiting"
    /\ LET generation == mutation.generation
           old == indexes[generation]
       IN /\ mutation' = [mutation EXCEPT !.phase = "committed",
                             !.detachedCommit = generation # published]
          /\ indexes' = [indexes EXCEPT ![generation] =
                           Index(mutation.effect, old.extra, old.stamp,
                                 Variant = "keep-reuse-on-commit" /\ old.reusable,
                                 old.revision + 1)]
    /\ commits' = commits + 1
    /\ serialIndex' = [serialIndex EXCEPT !.note = mutation.effect, !.reusable = FALSE]
    /\ serialEvents' = serialEvents + 1
    /\ UNCHANGED <<scenario, disk, edited, published, builds, reader, writer,
                   pending>>

\* db.go openDBAt; tx.Commit in mutation_plan.go mutationPlan.execute.
\* busy_timeout makes a blocked commit wait instead of failing at once.
\* Waiting is bounded in abstract steps, independent of the writer lock.
TryBlockedCommit ==
    /\ mutation.phase = "tx" /\ ReadLockBlocks
    /\ mutation' = [mutation EXCEPT !.conflict = TRUE,
                   !.phase = IF Variant = "no-busy-wait" THEN "timeout" ELSE "waiting"]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, builds, reader,
                   writer, commits, pending, serialIndex, serialEvents>>

WaitTick ==
    /\ mutation.phase = "waiting" /\ ReadLockBlocks
    /\ LET expired == mutation.ticks + 1 >= WaitBound /\ Variant # "no-timeout"
           badCommit == expired /\ Variant = "commit-on-timeout"
       IN /\ mutation' = [mutation EXCEPT !.ticks = IF @ < WaitBound THEN @ + 1 ELSE @,
                          !.phase = IF expired THEN "timeout" ELSE @]
          /\ commits' = IF badCommit THEN commits + 1 ELSE commits
          /\ indexes' = IF badCommit THEN [indexes EXCEPT ![mutation.generation].note = mutation.effect,
                                             ![mutation.generation].revision = @ + 1]
                        ELSE indexes
    /\ UNCHANGED <<scenario, disk, edited, published, builds, reader,
                   writer, pending, serialIndex, serialEvents>>

\* A non-kill error rolls back disk changes before releasing the writer lock.
MutationExit ==
    /\ mutation.phase \in {"committed", "db-moved", "timeout"}
    /\ LET failed == mutation.phase # "committed"
       IN /\ disk' = IF failed /\ mutation.diskChanged THEN "draft" ELSE disk
    /\ pending' = FALSE
    /\ writer' = IF writer = 3 THEN 0 ELSE writer
    /\ mutation' = [mutation EXCEPT !.phase = IF @ = "committed" THEN "done" ELSE @,
                   !.diskChanged = FALSE]
    /\ <<mutation, disk, writer, pending>> # <<mutation', disk', writer', pending'>>
    /\ UNCHANGED <<scenario, edited, published, indexes, builds, reader,
                   commits, serialIndex, serialEvents>>

\* OS releases the lock. Only the durable record survives a partial mutation.
KillMutation ==
    /\ scenario = "interruption" /\ mutation.phase \in {"disk-written", "begun", "tx"}
    /\ mutation' = [mutation EXCEPT !.phase = "killed"]
    /\ writer' = IF writer = 3 /\ Variant # "keep-lock-on-kill" THEN 0 ELSE writer
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, builds, reader,
                   commits, pending, serialIndex, serialEvents>>

\* Abstract only the next mutation entering and reporting the existing record.
\* index_mutation.go BeginIndexWrite with the default policy returns the
\* record as an error before any side effect. The next-mutation-* variants each break one part of that.
NextMutationNotice ==
    /\ mutation.phase = "killed" /\ writer = 0
    /\ pending /\ ~mutation.nextAttempt
    /\ mutation' = [mutation EXCEPT !.nextAttempt = TRUE,
                                     !.notified = Variant # "forget-next-mutation-notice"]
    /\ disk' = IF Variant = "next-mutation-writes-note" THEN "draft" ELSE disk
    /\ IF Variant = "next-mutation-reindexes"
       THEN /\ indexes' = [indexes EXCEPT ![published].revision = @ + 1]
            /\ commits' = commits + 1
       ELSE UNCHANGED <<indexes, commits>>
    /\ pending' = (pending /\ Variant # "next-mutation-clears-record")
    /\ UNCHANGED <<scenario, edited, published, builds,
                   reader, writer, serialIndex, serialEvents>>

\* db.go openReadIndex; mentions.go Mentions, mentionLinkedIDs,
\* mentionCandidates, and loadMentionOrder. Hold a read lock
\* from first data read to the last SQL. The busy scenario supplies an
\* independent explicit read transaction even in the no-read-tx variant.
ReaderOpen ==
    /\ HasReader /\ reader.phase = "idle"
    /\ reader' = [reader EXCEPT !.phase = "opened", !.generation = published]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, builds, mutation,
                   writer, commits, pending, serialIndex, serialEvents>>

Links(idx) == scenario = "mentions" /\ idx.note = "ready"
Matches(idx) == idx.note = "ready"

ReaderLinks ==
    /\ reader.phase = "opened"
    /\ LET view == indexes[reader.generation]
       IN reader' = [reader EXCEPT !.phase = "linked", !.first = view, !.linked = Links(view),
                     !.transaction = scenario = "busy" \/ Variant # "no-read-tx"]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, builds, mutation,
                   writer, commits, pending, serialIndex, serialEvents>>

ReaderEndEarly ==
    /\ Variant = "end-read-tx-early" /\ reader.phase = "linked" /\ reader.transaction
    /\ reader' = [reader EXCEPT !.transaction = FALSE]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, builds, mutation,
                   writer, commits, pending, serialIndex, serialEvents>>

ReaderCandidates ==
    /\ reader.phase = "linked"
    /\ LET generation == IF Variant = "reopen-reader" THEN published ELSE reader.generation
           view == indexes[generation]
       IN reader' = [reader EXCEPT !.phase = "selected", !.second = view,
                     !.secondGeneration = generation, !.answer = ~reader.linked /\ Matches(view)]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, builds, mutation,
                   writer, commits, pending, serialIndex, serialEvents>>

ReaderClose ==
    /\ reader.phase = "selected"
    /\ reader' = [reader EXCEPT !.phase = "done", !.transaction = FALSE]
    /\ UNCHANGED <<scenario, disk, edited, published, indexes, builds, mutation,
                   writer, commits, pending, serialIndex, serialEvents>>

Next ==
    \/ \E b \in BuildActors :
           BuildEnter(b) \/ BuildRecoveryNotice(b) \/ BuildScan(b) \/ BuildPlan(b) \/ BuildRescan(b) \/ BuildRead(b) \/
           BuildCopyStart(b) \/ BuildCopyEnd(b) \/ BuildComplete(b) \/
           BuildVerify(b) \/ BuildPublish(b) \/ BuildRenameError(b) \/ BuildExit(b) \/ BuildKill(b)
    \/ ExternalEdit \/ MutationEnter \/ MutationOpen \/ MutationDisk \/ MutationBegin
    \/ MutationFirstWrite \/ CommitMutation \/ TryBlockedCommit \/ WaitTick \/ MutationExit \/ KillMutation
    \/ NextMutationNotice \/ ReaderOpen \/ ReaderLinks \/ ReaderEndEarly \/ ReaderCandidates \/ ReaderClose

Spec == Init /\ [][Next]_vars /\ WF_vars(WaitTick \/ CommitMutation)
WaitTerminates == (mutation.phase = "waiting") ~> (mutation.phase # "waiting")

\* Publication witnesses record the prior state independently of the candidate.
OvertakesMutation(job) == job.published /\ job.startCommit < job.commitsAtPublish
NoLostMutation ==
    \A b \in BuildActors :
        OvertakesMutation(builds[b]) => builds[b].candidate.note = builds[b].previous.note
InvalidationPreserved ==
    \A b \in BuildActors :
        OvertakesMutation(builds[b]) /\ builds[b].mode = "incremental" =>
            ~builds[b].candidate.reusable
NoOlderBuildPublish ==
    \A b \in BuildActors :
        LET job == builds[b] IN
        job.published /\ job.replaced # 0 /\ job.replaced # job.base /\
        job.previous.stamp = job.signatureAtPublish =>
            job.candidate.stamp = job.previous.stamp
PublicationValidated ==
    \A b \in BuildActors : builds[b].published => builds[b].verified

ActiveBuilds == {b \in BuildActors :
                 builds[b].phase \in {"entered", "scanned", "full-scan", "planned", "read", "copying",
                                       "copied", "complete", "verified", "published"}}
MutationActive == mutation.phase \in {"entered", "opened", "disk-written", "begun", "tx",
                                       "waiting", "committed"} \/
                  (mutation.phase \in {"timeout", "db-moved"} /\ mutation.diskChanged)
WriterExclusion ==
    /\ \A b \in ActiveBuilds : writer = b
    /\ MutationActive => writer = 3
QuiescentCopy ==
    \A b \in BuildActors :
        builds[b].phase = "copying" /\ builds[b].source = mutation.generation =>
            mutation.phase \notin {"tx", "waiting"}
LockRejectionIsError ==
    /\ \A b \in BuildActors : builds[b].phase = "done" =>
                                builds[b].published \/
                                (builds[b].mode = "unchanged" /\ builds[b].verified)
    /\ mutation.phase = "done" => commits = 1
LockRejectionPreservesWrites ==
    mutation.phase = "lock-error" => ~mutation.diskChanged /\ commits = 0

NextWriterCanAcquire ==
    /\ \A b \in BuildActors : builds[b].afterMutationKill => builds[b].phase # "lock-error"
    /\ mutation.afterBuildKill => mutation.phase # "lock-error"

RecoveryNotifies ==
    /\ mutation.nextAttempt => mutation.notified
    /\ \A b \in BuildActors :
           LET job == builds[b]
           IN /\ job.recovering /\ (job.published \/ job.phase \in {"done", "input-error", "io-error"})
                 => job.notified
              /\ job.recovering /\ job.published => job.candidate.note = disk
    /\ (mutation.phase = "killed" /\ ~pending) =>
           mutation.notified \/ (\E b \in BuildActors : builds[b].notified)

AllStopped ==
    /\ ActiveBuilds = {} /\ ~MutationActive
    /\ reader.phase \in {"idle", "done"}
    /\ writer = 0
SerialIndexMatches ==
    AllStopped =>
        /\ indexes[published].note = serialIndex.note
        /\ indexes[published].reusable = serialIndex.reusable
        /\ indexes[published].extra = serialIndex.extra

ReaderSelected == reader.phase \in {"selected", "done"}
SingleReadVersion ==
    ReaderSelected =>
       /\ reader.generation = reader.secondGeneration
       /\ reader.first.revision = reader.second.revision
       /\ reader.answer = (~Links(reader.first) /\ Matches(reader.first))
NoFalseMention == scenario = "mentions" /\ ReaderSelected => ~reader.answer
WaitBeforeTimeout ==
    mutation.phase = "timeout" => mutation.conflict /\ mutation.ticks = WaitBound
TimeoutPreservesCommit == mutation.phase = "timeout" => commits = 0
UnchangedKeepsIndex ==
    \A b \in BuildActors : builds[b].mode = "unchanged" => ~builds[b].published
RecoveryClearsRecord ==
    \A b \in BuildActors :
        builds[b].recovering /\ builds[b].published /\ builds[b].phase = "done" => ~pending
RecoveryFailureKeepsRecord ==
    \A b \in BuildActors :
        builds[b].recovering /\ builds[b].phase = "io-error" => pending
NextMutationNoEffect ==
    [][~mutation.nextAttempt /\ mutation'.nextAttempt =>
       UNCHANGED <<pending, commits, indexes, published, disk>>]_vars

\* Negated coverage predicates are run individually.
NoIncremental == ~\E b \in BuildActors : builds[b].published /\ builds[b].mode = "incremental"
NoFull == ~\E b \in BuildActors : builds[b].published /\ builds[b].mode = "full"
NoUnchanged == ~(builds[1].phase = "done" /\ builds[1].mode = "unchanged" /\ published = 0)
NoConsecutiveUnchangedBuilds ==
    ~(writer = 0 /\ \A b \in Builders : builds[b].phase = "done" /\ builds[b].mode = "unchanged")
NoRejectedInput == builds[1].phase # "input-error"
NoRenameError == builds[1].phase # "io-error"
NoBuildThenMutation == ~(builds[1].published /\ commits = 1 /\ mutation.generation = 1)
NoMutationThenBuild == ~(builds[1].published /\ builds[1].startCommit = 1 /\ builds[1].mode = "full")
NoWriterRejectsBuild == ~(builds[1].phase = "lock-error" /\ writer = 3)
NoWriterRejectsMutation == ~(mutation.phase = "lock-error" /\ writer = 1)
NoBuildRejectsBuild == ~(builds[2].phase = "lock-error" /\ writer = 1)
NoOldReader == ~(ReaderSelected /\ published # 0 /\ reader.generation = 0)
NoNewReader == ~(ReaderSelected /\ reader.generation # 0)
NoReaderAfterCommit == ~(scenario = "mentions" /\ ReaderSelected /\ reader.first.revision = 1)
NoWaitSuccess == ~(commits = 1 /\ mutation.conflict /\ mutation.ticks > 0)
NoTimeout == mutation.phase # "timeout"
NoDetachedCommit == ~mutation.detachedCommit
NoDetachedFirstWriteError == mutation.phase # "db-moved"
NoSerialBuildAndMutation == ~(AllStopped /\ builds[1].published /\ commits = 1)
NoSerialBuilds == ~(AllStopped /\ builds[1].published /\ builds[2].published)
NoWaitRejectsSecondWriter == ~(mutation.phase = "waiting" /\ builds[1].phase = "lock-error")
NoOldReaderNewWriter == ~(ReaderSelected /\ reader.transaction /\ reader.generation = 0 /\
                         mutation.generation = 1 /\ commits = 1)
NoRecoveryBuildAfterMutationNotice ==
    ~(mutation.notified /\ builds[1].recovering /\ builds[1].notified /\ builds[1].phase = "published")
NoRecoveryRenameError ==
    ~(builds[1].recovering /\ builds[1].phase = "io-error" /\ writer = 0)
NoRecoveryMutation == ~mutation.notified
NoMutationAfterKilledBuild ==
    ~(builds[1].phase = "killed" /\ writer = 3 /\ mutation.phase = "opened")
====
