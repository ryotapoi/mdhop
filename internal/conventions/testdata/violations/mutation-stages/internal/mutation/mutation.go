package mutation

import "database/sql"

type MigrationWriter struct{}
type RecoveringIndexWriter struct{}
type ScanSession struct{}
type Session[C any] struct{}
type Plan struct{}

func BeginBuildWriter() *RecoveringIndexWriter                         { return nil }
func (*RecoveringIndexWriter) Close()                                  {}
func (*RecoveringIndexWriter) Interruption() error                     { return nil }
func (*RecoveringIndexWriter) ClearInterruption(func()) error          { return nil }
func BeginMigrateWriter() *MigrationWriter                             { return nil }
func (*MigrationWriter) Close()                                        {}
func (*MigrationWriter) WriteConfig() error                            { return nil }
func (*MigrationWriter) RollbackConfig(error) error                    { return nil }
func (*MigrationWriter) ClearInterruption(func()) error                { return nil }
func (*MigrationWriter) CleanupLegacy() error                          { return nil }
func WithScan(func(*ScanSession) error) error                          { return nil }
func (*ScanSession) Prepare([]string) error                            { return nil }
func (*ScanSession) Input(string) error                                { return nil }
func (*ScanSession) Rewrite() error                                    { return nil }
func (*ScanSession) Execute() error                                    { return nil }
func WithIndexMutation[C any](func() C, func(*Session[C]) error) error { return nil }
func (*Session[C]) Config() C                                          { return *new(C) }
func (*Session[C]) Prepare(Plan) error                                 { return nil }
func (*Session[C]) Execute(Plan) error                                 { return nil }
func NewPlan() Plan                                                    { return Plan{} }
func AttestLinkMeaning(Plan, *sql.DB) struct{}                         { return struct{}{} }
func CleanupEmptyDirs()                                                {}
