package mutation

import (
	"errors"
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
)

func (w *MigrationWriter) Close() {
	if w != nil {
		w.recovery.Close()
	}
}

func (w *MigrationWriter) ClearInterruption(beforeCleanup func()) error {
	if w == nil {
		return errInactiveSession
	}
	return w.recovery.ClearInterruption(beforeCleanup)
}

func (w *MigrationWriter) withTargets(operation func(*migrationTargets) error) error {
	if w == nil || w.targets == nil {
		return errInactiveSession
	}
	return w.recovery.withActiveLock(func(*recoveryWriterState) error {
		return operation(w.targets)
	})
}

func (w *MigrationWriter) WriteConfig(mode os.FileMode, data []byte) error {
	return w.withTargets(func(targets *migrationTargets) error {
		if targets.configCreated {
			return fmt.Errorf("migration configuration already generated: %s", targets.config)
		}
		file, err := createMigrationConfig(targets.config, mode)
		if err != nil {
			return fmt.Errorf("save %s: %w", targets.config, err)
		}
		targets.configCreated = true
		if err := file.Chmod(mode); err != nil {
			err = errors.Join(err, file.Close())
			return targets.rollbackConfig(fmt.Errorf("save %s: %w", targets.config, err))
		}
		_, writeErr := file.Write(data)
		if err := errors.Join(writeErr, file.Close()); err != nil {
			return targets.rollbackConfig(fmt.Errorf("save %s: %w", targets.config, err))
		}
		return nil
	})
}

func (w *MigrationWriter) RollbackConfig(cause error) error {
	return w.withTargets(func(targets *migrationTargets) error {
		return targets.rollbackConfig(cause)
	})
}

func (targets *migrationTargets) rollbackConfig(cause error) error {
	if !targets.configCreated {
		return cause
	}
	if err := removeEntry(targets.config); err != nil {
		return errors.Join(cause, fmt.Errorf("rollback failed; generated configuration remains at %s: %w", targets.config, err))
	}
	targets.configCreated = false
	return cause
}

func (w *MigrationWriter) CleanupLegacy() error {
	return w.withTargets(func(targets *migrationTargets) error {
		var failures []error
		if err := removeEntry(targets.legacy); err != nil && !os.IsNotExist(err) {
			failures = append(failures, fmt.Errorf("cleanup failed; legacy configuration remains at %s: %w", targets.legacy, err))
		}
		if targets.oldDir != (disk.Path{}) {
			if err := removeLegacyIndex(targets.oldDir); err != nil {
				failures = append(failures, fmt.Errorf("cleanup failed; legacy index may remain at %s: %w", targets.oldDir, err))
			}
		}
		return errors.Join(failures...)
	})
}
