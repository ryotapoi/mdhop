package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
)

const indexLockSuffix = ".lock"

// ErrIndexLocked reports a conflicting writer of the selected index.
var ErrIndexLocked = errors.New("index is being updated by another mdhop process")

func acquireIndexLock(indexFiles *indexFileMatcher, configPath string, beforeCreate func() error) (release func(), err error) {
	path := indexFiles.lockPath
	if !indexLockSupported {
		return nil, fmt.Errorf("index writer locking is unsupported on %s (lock: %s)", runtime.GOOS, path)
	}
	flags := os.O_RDWR | indexLockOpenFlags
	file, err := os.OpenFile(path, flags, 0)
	if os.IsNotExist(err) {
		if beforeCreate != nil {
			if err := beforeCreate(); err != nil {
				return nil, err
			}
		}
		parent := filepath.Dir(path)
		if _, parentErr := os.Stat(parent); os.IsNotExist(parentErr) {
			if err := checkNewLockPlacement(path, configPath); err != nil {
				return nil, err
			}
			if err := os.MkdirAll(parent, 0o755); err != nil {
				return nil, err
			}
			file, err = os.OpenFile(path, flags, 0)
		}
		if os.IsNotExist(err) {
			// Creating the DB parent can make a configuration symlink resolve.
			if err := checkNewLockPlacement(path, configPath); err != nil {
				return nil, err
			}
			file, err = os.OpenFile(path, flags|os.O_CREATE, 0o644)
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
	if err := lockIndexFile(file); err != nil {
		file.Close()
		if errors.Is(err, ErrIndexLocked) {
			return nil, fmt.Errorf("%w (lock: %s); retry after it finishes", err, path)
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	release = func() {
		unlockIndexFile(file)
		file.Close()
	}
	if indexFiles.parentInfo == nil {
		indexFiles.parentInfo, err = os.Stat(indexFiles.parent)
		if err != nil {
			release()
			return nil, err
		}
	}
	if err := checkExistingLockPlacement(path, entry, configPath); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func checkExistingLockPlacement(lockPath string, lockEntry os.FileInfo, configPath string) error {
	info, err := os.Stat(configPath)
	if err != nil || !os.SameFile(lockEntry, info) {
		return nil
	}
	config, err := filepath.EvalSymlinks(configPath)
	if err != nil {
		return nil
	}
	lockParent, lockName := filepath.Dir(lockPath), filepath.Base(lockPath)
	configParent, configName := filepath.Dir(config), filepath.Base(config)
	if lockParent != configParent {
		lockInfo, lockErr := os.Stat(lockParent)
		configInfo, configErr := os.Stat(configParent)
		if lockErr != nil || configErr != nil || !os.SameFile(lockInfo, configInfo) {
			return nil
		}
	}
	if configName == lockName {
		return configLockConflict(configPath)
	}
	entries, err := os.ReadDir(lockParent)
	if err != nil {
		return nil
	}
	directory := directoryEntries{parent: lockParent, entries: entries}
	names, err := directory.names(configName)
	if err != nil {
		return err
	}
	if slices.Contains(names, lockName) {
		return configLockConflict(configPath)
	}
	return nil
}

func configLockConflict(path string) error {
	return fmt.Errorf("configuration file conflicts with the index lock: %s", path)
}

func checkNewLockPlacement(lockPath, configPath string) (err error) {
	configTarget := configPath
	for {
		if _, err := os.Stat(configTarget); !os.IsNotExist(err) {
			return nil
		}
		target, err := os.Readlink(configTarget)
		if err != nil {
			break
		}
		if filepath.IsAbs(target) {
			configTarget = target
		} else {
			// A symlink followed by .. must be resolved before .. is applied.
			dir, _ := filepath.Split(configTarget)
			configTarget = dir + target
		}
	}

	if configTarget == lockPath {
		return configLockConflict(configPath)
	}
	lockParent, lockName := filepath.Split(lockPath)
	lockInfo, err := os.Stat(lockParent)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	configParent, configName := filepath.Split(configTarget)
	if configParent == "" {
		configParent = "."
	}
	configInfo, err := os.Stat(configParent)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(lockInfo, configInfo) {
		return nil
	}
	if lockName == configName {
		return configLockConflict(configPath)
	}

	// Neither name exists. Let the filesystem compare them in a private
	// directory before placing the lock at a possible configuration path.
	probe, err := os.MkdirTemp(lockParent, ".mdhop-lock-check-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(probe)) }()
	probeLock := filepath.Join(probe, lockName)
	if err := os.WriteFile(probeLock, nil, 0o600); err != nil {
		return err
	}
	_, err = os.Stat(filepath.Join(probe, configName))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return configLockConflict(configPath)
}
