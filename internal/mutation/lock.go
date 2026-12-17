package mutation

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/disk/platform"
	"github.com/ryotapoi/mdhop/internal/indexfs"
)

var ErrIndexLocked = platform.ErrIndexLocked

type LockPlacement struct {
	BeforeCreate func() error
	CheckNew     func() error
	CheckLocked  func(os.FileInfo) error
}

func acquireIndexLock(path indexfs.Path, placement LockPlacement) (release func(), err error) {
	if !platform.IndexLockSupported {
		return nil, fmt.Errorf("index writer locking is unsupported on %s (lock: %s)", runtime.GOOS, path)
	}
	flags := os.O_RDWR | platform.IndexLockOpenFlags
	file, err := indexfs.OpenFile(path, flags, 0)
	if os.IsNotExist(err) {
		if placement.BeforeCreate != nil {
			if err := placement.BeforeCreate(); err != nil {
				return nil, err
			}
		}
		parent := path.Parent()
		if _, parentErr := disk.Stat(parent.Disk()); os.IsNotExist(parentErr) {
			if err := placement.CheckNew(); err != nil {
				return nil, err
			}
			if err := indexfs.MkdirAll(parent, 0o755); err != nil {
				return nil, err
			}
			file, err = indexfs.OpenFile(path, flags, 0)
		}
		if os.IsNotExist(err) {
			if err := placement.CheckNew(); err != nil {
				return nil, err
			}
			file, err = indexfs.OpenFile(path, flags|os.O_CREATE, 0o644)
		}
	}
	if err != nil {
		return nil, err
	}
	entry, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !entry.Mode().IsRegular() {
		file.Close()
		return nil, fmt.Errorf("index lock is not a regular file: %s", path)
	}
	if err := platform.LockIndexFile(file); err != nil {
		file.Close()
		if errors.Is(err, ErrIndexLocked) {
			return nil, fmt.Errorf("%w (lock: %s); retry after it finishes", err, path)
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	release = func() {
		platform.UnlockIndexFile(file)
		file.Close()
	}
	if err := placement.CheckLocked(entry); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func WithLockedScan(vault disk.Path, lockPath indexfs.Path, placement LockPlacement, operation func(*ScanSession) error) error {
	release, err := acquireIndexLock(lockPath, placement)
	if err != nil {
		return err
	}
	defer release()
	return WithScan(vault, operation)
}

type RecoveringIndexWriter struct {
	state *recoveryWriterState
}

type recoveryWriterState struct {
	mu      sync.Mutex
	release func()
	index   indexfs.Path
	record  *InterruptedMutation
}

func BeginBuildWriter(index, lock indexfs.Path, placement LockPlacement, notify func(*InterruptedMutation)) (*RecoveringIndexWriter, error) {
	return beginRecoveryWriter(index, lock, placement, notify)
}

type MigrationWriter struct {
	recovery *RecoveringIndexWriter
	targets  *migrationTargets
}

type migrationTargets struct {
	config, legacy, oldDir disk.Path
	configCreated          bool
}

func BeginMigrateWriter(index, lock indexfs.Path, placement LockPlacement, config, legacy, oldDir disk.Path, notify func(*InterruptedMutation)) (*MigrationWriter, error) {
	writer, err := beginRecoveryWriter(index, lock, placement, notify)
	if err != nil {
		return nil, err
	}
	return &MigrationWriter{recovery: writer, targets: &migrationTargets{config: config, legacy: legacy, oldDir: oldDir}}, nil
}

func beginRecoveryWriter(index, lock indexfs.Path, placement LockPlacement, notify func(*InterruptedMutation)) (*RecoveringIndexWriter, error) {
	release, err := acquireIndexLock(lock, placement)
	if err != nil {
		return nil, err
	}
	succeeded := false
	defer func() {
		if !succeeded {
			release()
		}
	}()
	record, err := ReadInterruptedMutation(index.Disk())
	if err != nil {
		return nil, err
	}
	if record != nil && notify != nil {
		notify(record)
	}
	succeeded = true
	return &RecoveringIndexWriter{state: &recoveryWriterState{release: release, index: index, record: record}}, nil
}

func (w *RecoveringIndexWriter) Close() {
	if w == nil || w.state == nil {
		return
	}
	state := w.state
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.release != nil {
		state.release()
		state.release = nil
	}
}

func (w *RecoveringIndexWriter) Interruption() *InterruptedMutation {
	if w == nil || w.state == nil {
		return nil
	}
	return w.state.record
}

func (w *RecoveringIndexWriter) ClearInterruption(beforeCleanup func()) error {
	return w.withActiveLock(func(state *recoveryWriterState) error {
		return clearPublishedMutationRecord(state.index, state.record, beforeCleanup)
	})
}

func (w *RecoveringIndexWriter) withActiveLock(operation func(*recoveryWriterState) error) error {
	if w == nil || w.state == nil {
		return errInactiveSession
	}
	state := w.state
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.release == nil {
		return errInactiveSession
	}
	return operation(state)
}
