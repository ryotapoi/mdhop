package core

import "github.com/ryotapoi/mdhop/internal/mutation"

var rollback = new(mutation.MigrationWriter).RollbackConfig
var _ = mutation.AttestLinkMeaning(mutation.Plan{}, nil)
var _ = new(mutation.MigrationWriter).ClearInterruption(nil)
var _ = mutation.CleanupEmptyDirs

func scanOutsideTraversal() error {
	return mutation.WithScan(func(scan *mutation.ScanSession) error {
		_ = scan.Prepare([]string{"Note.md"})
		_ = scan.Input("Note.md")
		rewrite := scan.Rewrite
		_ = rewrite()
		return (*mutation.ScanSession).Execute(scan)
	})
}

func indexMutationOutsideCoreBoundary() error {
	withMutation := mutation.WithIndexMutation[struct{}]
	return withMutation(func() struct{} { return struct{}{} }, func(session *mutation.Session[struct{}]) error {
		_ = session.Config()
		plan := mutation.NewPlan()
		_ = (*mutation.Session[struct{}]).Prepare(session, plan)
		execute := session.Execute
		return execute(plan)
	})
}

var _ = mutation.BeginBuildWriter
var _ = (*mutation.RecoveringIndexWriter).Close
var _ = (*mutation.RecoveringIndexWriter).Interruption
var _ = (*mutation.RecoveringIndexWriter).ClearInterruption
var _ = mutation.BeginMigrateWriter()
var _ = (*mutation.MigrationWriter).Close
var _ = (*mutation.MigrationWriter).WriteConfig
var _ = (*mutation.MigrationWriter).CleanupLegacy
