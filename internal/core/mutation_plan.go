package core

import (
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/mutation"
)

type mutationPlanInput struct {
	op            string
	args          any
	recordPaths   []string
	rewrites      []mutation.Rewrite
	renames       []mutation.Rename
	removals      []disk.Path
	linkMeaning   mutationLinkMeaning
	prepareIndex  func() error
	writeIndex    func(*indexdb.MutationTx, map[int64]fileSignature) error
	beforeCommit  string
	deleteCleanup *mutation.DirectoryCleanup
}

func executeMutation(session *mutation.Session[configSnapshot], db *indexdb.MutationWriter, input mutationPlanInput) error {
	plan, err := mutation.NewPlan(input.op, input.args, input.recordPaths, input.rewrites, input.renames, input.removals, mutation.IndexUpdate{
		PrepareIndex: input.prepareIndex,
		Write: func(tx *indexdb.MutationTx, written map[int64]os.FileInfo) error {
			signatures := make(map[int64]fileSignature, len(written))
			for id, info := range written {
				signatures[id] = signatureOf(info)
			}
			if err := input.writeIndex(tx, signatures); err != nil {
				return err
			}
			return invalidateBuildState(tx)
		},
		BeforeCommit: func() {
			if input.beforeCommit != "" {
				replayPoint(input.beforeCommit)
			}
		},
		DeleteCleanup: input.deleteCleanup,
		AfterCommit: func(recorded bool) {
			if recorded {
				replayPoint("mutation-after-commit")
			}
		},
	})
	if err != nil {
		return err
	}
	meaning, err := input.linkMeaning.check(plan, db)
	if err != nil {
		return err
	}
	prepared, err := session.Prepare(plan, db, meaning)
	if err != nil {
		return err
	}
	return session.Execute(prepared)
}
