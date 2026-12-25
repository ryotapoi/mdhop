package core

import (
	"errors"
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/mutation"
)

type InterruptedMutation = mutation.InterruptedMutation

type IndexOperations struct {
	vaultPath  string
	location   Locations
	config     Config
	indexFiles *indexFileMatcher
	session    *mutation.Session
}

func WithIndexMutation[T any](vaultPath string, location Locations, operation func(*IndexOperations) (T, error)) (T, error) {
	return withIndexMutation(vaultPath, location, "", operation)
}

type SetOperation struct {
	writer *IndexOperations
	file   string
}

func (operation SetOperation) Set(opts SetOptions) (*SetResult, error) {
	if operation.writer == nil || opts.File != operation.file {
		return nil, fmt.Errorf("set target differs from the selected mutation target: %s", opts.File)
	}
	return operation.writer.set(opts)
}

func WithSetMutation[T any](vaultPath string, location Locations, file string, operation func(SetOperation) (T, error)) (T, error) {
	return withIndexMutation(vaultPath, location, file, func(writer *IndexOperations) (T, error) {
		return operation(SetOperation{writer: writer, file: file})
	})
}

func withIndexMutation[T any](vaultPath string, location Locations, setFile string, operation func(*IndexOperations) (T, error)) (result T, err error) {
	files, err := resolveIndexFiles(vaultPath, location)
	if err != nil {
		return result, err
	}
	var beforeCreate func() error
	if setFile != "" {
		beforeCreate = func() error {
			if target := setTargetForLock(vaultPath, setFile); target != (disk.Path{}) {
				if err := mutation.ProbeSetLinkCount(target); errors.Is(err, mutation.ErrSetHardlinked) {
					return err
				}
			}
			return nil
		}
	}
	err = mutation.WithIndexMutation(
		disk.FromOS(vaultPath), files.dbPath, files.lockPath,
		indexLockPlacement(files, location.ConfigFile(vaultPath), beforeCreate),
		func(session *mutation.Session) error {
			config, err := LoadConfig(vaultPath, location)
			if err != nil {
				return err
			}
			result, err = operation(&IndexOperations{vaultPath: vaultPath, location: location, config: config, indexFiles: files, session: session})
			return err
		},
	)
	var lockErr *mutation.IndexLockError
	if errors.As(err, &lockErr) {
		err = lockErr.Unwrap()
		if setFile != "" && errors.Is(err, os.ErrPermission) {
			err = mutation.ColocatedSetPermissionError(files.dbPath.Disk(), setTargetForLock(vaultPath, setFile), err)
		}
	}
	return result, err
}

func openWriteIndexAt(path indexfs.Path) (*indexdb.MutationWriter, error) {
	return indexdb.OpenMutation(path, beforeIndexOpen)
}
