package mutation

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/indexfs"
)

type Plan struct {
	payload *planPayload
}

type planPayload struct {
	op          string
	args        any
	paths       []string
	rewrites    []Rewrite
	renames     []Rename
	removals    []disk.Path
	indexUpdate IndexUpdate
}

func NewPlan(op string, args any, paths []string, rewrites []Rewrite, renames []Rename, removals []disk.Path, update IndexUpdate) (Plan, error) {
	if update.Write == nil {
		return Plan{}, errors.New("mutation.NewPlan: index update is missing")
	}
	valid := false
	switch op {
	case "add", "disambiguate":
		valid = len(renames) == 0 && len(removals) == 0
	case "move":
		valid = len(removals) == 0
	case "delete":
		valid = len(rewrites) == 0 && len(renames) == 0
	case "set":
		valid = len(rewrites) == 1 && rewrites[0].Set != nil && len(renames) == 0 && len(removals) == 0
	case "update":
		valid = len(rewrites) == 0 && len(renames) == 0 && len(removals) == 0
	}
	if !valid || (op != "delete" && update.DeleteCleanup != nil) {
		return Plan{}, diagnostic.Errorf("mutation.NewPlan: side effects do not match operation %q", op)
	}
	paths = slices.Clone(paths)
	rewrites = slices.Clone(rewrites)
	for i := range rewrites {
		rewrite := &rewrites[i]
		if rewrite.Content == nil || rewrite.Info == nil || (op != "set" && rewrite.Set != nil) {
			return Plan{}, fmt.Errorf("mutation.NewPlan: rewrite for %s has no prepared content", rewrite.Path)
		}
		rewrite.Original = slices.Clone(rewrite.Original)
		rewrite.Content = slices.Clone(rewrite.Content)
		if rewrite.SourceID != nil {
			rewrite.SourceID = new(*rewrite.SourceID)
		}
		paths = append(paths, rewrite.Path.String())
	}
	for _, rename := range renames {
		paths = append(paths, rename.From.String(), rename.To.String())
	}
	return Plan{payload: &planPayload{
		op: op, args: args, paths: paths, rewrites: rewrites,
		renames: slices.Clone(renames), removals: slices.Clone(removals), indexUpdate: update,
	}}, nil
}

func (plan Plan) Operation() string {
	if plan.payload == nil {
		return ""
	}
	return plan.payload.op
}

type CheckedLinkMeaning struct {
	payload *planPayload
	db      *indexdb.MutationWriter
}

func AttestLinkMeaning(plan Plan, db *indexdb.MutationWriter) CheckedLinkMeaning {
	return CheckedLinkMeaning{payload: plan.payload, db: db}
}

type Prepared struct {
	payload *planPayload
	owner   any
	db      *indexdb.MutationWriter
}

func (s *Session[C]) Prepare(plan Plan, db *indexdb.MutationWriter, checked CheckedLinkMeaning) (Prepared, error) {
	if err := s.Check(); err != nil {
		return Prepared{}, err
	}
	if plan.payload == nil || db == nil {
		return Prepared{}, errors.New("mutation: cannot prepare without a plan and an open index")
	}
	switch plan.payload.op {
	case "move", "add", "disambiguate":
		if checked.db != db || checked.payload != plan.payload {
			return Prepared{}, errors.New("mutation plan requires link meaning validation for this plan and index")
		}
	}
	if err := ValidateRewrites(s.state.vault, plan.payload.rewrites); err != nil {
		return Prepared{}, err
	}
	for _, rename := range plan.payload.renames {
		if err := validateLogicalVaultPath(s.state.vault, rename.FromDisk); err != nil {
			return Prepared{}, err
		}
		if err := validateLogicalVaultPath(s.state.vault, rename.ToDisk); err != nil {
			return Prepared{}, err
		}
	}
	for _, path := range plan.payload.removals {
		if err := validateLogicalVaultPath(s.state.vault, path); err != nil {
			return Prepared{}, err
		}
	}
	if cleanup := plan.payload.indexUpdate.DeleteCleanup; cleanup != nil {
		for _, paths := range [][]disk.Path{cleanup.roots, cleanup.assets, cleanup.registered} {
			for _, path := range paths {
				if err := validateLogicalVaultPath(s.state.vault, path); err != nil {
					return Prepared{}, err
				}
			}
		}
		for _, path := range cleanup.assets {
			if err := ValidateDeleteParent(cleanup.vaultReal, path, path.String()); err != nil {
				return Prepared{}, err
			}
		}
	}
	return Prepared{payload: plan.payload, owner: s.state, db: db}, nil
}

type IndexUpdate struct {
	PrepareIndex  func() error
	Write         func(*indexdb.MutationTx, map[int64]os.FileInfo) error
	BeforeCommit  func()
	AfterCommit   func(recorded bool)
	DeleteCleanup *DirectoryCleanup
}

func (s *Session[C]) Execute(plan Prepared) (err error) {
	if s == nil || s.state == nil {
		return errInactiveSession
	}
	state := s.state
	state.mu.Lock()
	if !state.active || plan.payload == nil || plan.owner != state {
		state.mu.Unlock()
		return errInactiveSession
	}
	if state.executed {
		state.mu.Unlock()
		return errors.New("mutation: Execute called twice in one session")
	}
	state.executed = true
	state.inFlight.Add(1)
	state.mu.Unlock()
	defer state.inFlight.Done()
	p := plan.payload
	update := p.indexUpdate
	record, err := StartMutationRecord(state.index, p.op, p.args, p.paths)
	if err != nil {
		if len(p.rewrites) == 1 && p.rewrites[0].Set != nil {
			return ColocatedSetPermissionError(state.index.Disk(), p.rewrites[0].Set.target, err)
		}
		return err
	}
	committed, removedFile, succeeded := false, false, false
	destinations := NewMoveDestinations(state.vault)
	var backups []RewriteBackup
	var completedRenames int
	defer func() {
		if !committed {
			err = WrapRollbackFailures(err, rollbackDisk(state.vault, p.renames[:completedRenames], backups, destinations.directories))
		}
		var rollbackErr *FailedMutationRollback
		if succeeded || (err != nil && !committed && !removedFile && !errors.As(err, &rollbackErr)) {
			if cleanupErr := RemoveMutationRecord(record); cleanupErr != nil {
				err = errors.Join(err, cleanupErr)
			}
		}
	}()
	var written map[int64]os.FileInfo
	written, backups, err = WriteRewrites(p.rewrites)
	if err != nil {
		return err
	}
	for _, rename := range p.renames {
		if err := destinations.rename(rename); err != nil {
			return err
		}
		completedRenames++
	}
	for _, path := range p.removals {
		if err := removeEntry(path); err == nil {
			removedFile = true
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if update.PrepareIndex != nil {
		if err := update.PrepareIndex(); err != nil {
			return err
		}
	}
	tx, err := plan.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := update.Write(tx, written); err != nil {
		return err
	}
	for _, rewrite := range p.rewrites {
		if rewrite.Set != nil {
			if err := rewrite.Set.verifySaved(rewrite.FullPath, rewrite.Content); err != nil {
				return err
			}
			continue
		}
		path, fullPath := rewrite.Path, rewrite.FullPath
		if rewrite.SavedFullPath != (disk.Path{}) {
			path, fullPath = rewrite.SavedPath, rewrite.SavedFullPath
		}
		if err := VerifySavedRewrite(path.String(), fullPath, rewrite.Content); err != nil {
			return err
		}
	}
	if update.BeforeCommit != nil {
		update.BeforeCommit()
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	if update.AfterCommit != nil {
		update.AfterCommit(record != (indexfs.Path{}))
	}
	if cleanup := update.DeleteCleanup; cleanup != nil {
		if err := cleanupDeletedDirectory(state.vault, cleanup.vaultReal, cleanup.roots, cleanup.assets, cleanup.registered, cleanup.scanErr); err != nil {
			return fmt.Errorf("post-delete cleanup failed after registered files and database updates completed: %w", err)
		}
	}
	succeeded = true
	return nil
}
