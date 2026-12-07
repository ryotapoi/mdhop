package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/ryotapoi/mdhop/internal/disk"
)

const indexLockSuffix = ".lock"

// ErrIndexLocked reports a conflicting writer of the selected index.
var ErrIndexLocked = errors.New("index is being updated by another mdhop process")

func acquireIndexLock(indexFiles *indexFileMatcher, configPath disk.Path, beforeCreate func() error) (release func(), err error) {
	path := indexFiles.lockPath
	if !indexLockSupported {
		return nil, fmt.Errorf("index writer locking is unsupported on %s (lock: %s)", runtime.GOOS, path)
	}
	flags := os.O_RDWR | indexLockOpenFlags
	file, err := disk.OpenFile(path, flags, 0)
	if os.IsNotExist(err) {
		if beforeCreate != nil {
			if err := beforeCreate(); err != nil {
				return nil, err
			}
		}
		parent := disk.Dir(path)
		if _, parentErr := disk.Stat(parent); os.IsNotExist(parentErr) {
			if err := checkNewLockPlacement(path, configPath); err != nil {
				return nil, err
			}
			if err := disk.MkdirAll(parent, 0o755); err != nil {
				return nil, err
			}
			file, err = disk.OpenFile(path, flags, 0)
		}
		if os.IsNotExist(err) {
			// Creating the DB parent can make a configuration symlink resolve.
			if err := checkNewLockPlacement(path, configPath); err != nil {
				return nil, err
			}
			file, err = disk.OpenFile(path, flags|os.O_CREATE, 0o644)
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
		indexFiles.parentInfo, err = disk.Stat(indexFiles.parent)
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

func checkExistingLockPlacement(lockPath disk.Path, lockEntry os.FileInfo, configPath disk.Path) error {
	info, err := disk.Stat(configPath)
	if err != nil || !os.SameFile(lockEntry, info) {
		return nil
	}
	config, err := disk.EvalSymlinks(configPath)
	if err != nil {
		return nil
	}
	lockParent, lockName := disk.Dir(lockPath), disk.Base(lockPath)
	configParent, configName := disk.Dir(config), disk.Base(config)
	if lockParent != configParent {
		lockInfo, lockErr := disk.Stat(disk.Path(lockParent))
		configInfo, configErr := disk.Stat(disk.Path(configParent))
		if lockErr != nil || configErr != nil || !os.SameFile(lockInfo, configInfo) {
			return nil
		}
	}
	if configName == lockName {
		return configLockConflict(configPath)
	}
	entries, err := disk.ReadDir(lockParent)
	if err != nil {
		sameName, err := probeLockNames(lockParent, lockName, configName)
		if sameName {
			return errors.Join(configLockConflict(configPath), err)
		}
		if err != nil {
			return fmt.Errorf("cannot verify configuration placement against the index lock: %s: %w", configPath, err)
		}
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

func configLockConflict(path disk.Path) error {
	return fmt.Errorf("configuration file conflicts with the index lock: %s", path)
}

func checkNewLockPlacement(lockPath, configPath disk.Path) error {
	configTarget := configPath
	for {
		if _, err := disk.Stat(configTarget); !os.IsNotExist(err) {
			return nil
		}
		target, err := disk.Readlink(configTarget)
		if err != nil {
			break
		}
		if filepath.IsAbs(target) {
			configTarget = disk.Path(target)
		} else {
			// A symlink followed by .. must be resolved before .. is applied.
			dir, _ := filepath.Split(string(configTarget))
			configTarget = disk.Path(dir + target)
		}
	}

	if configTarget == lockPath {
		return configLockConflict(configPath)
	}
	lockParent, lockName := filepath.Split(string(lockPath))
	lockInfo, err := disk.Stat(disk.Path(lockParent))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	configParent, configName := filepath.Split(string(configTarget))
	if configParent == "" {
		configParent = "."
	}
	configInfo, err := disk.Stat(disk.Path(configParent))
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

	sameName, err := probeLockNames(disk.Path(lockParent), lockName, configName)
	if sameName {
		return errors.Join(configLockConflict(configPath), err)
	}
	return err
}

func probeLockNames(parent disk.Path, lockName, configName string) (sameName bool, err error) {
	probe, err := disk.MkdirTemp(parent, ".mdhop-lock-check-*")
	if err != nil {
		return false, err
	}
	probeLock := disk.Join(probe, lockName)
	defer func() {
		removeLockErr := disk.Remove(probeLock)
		if os.IsNotExist(removeLockErr) {
			removeLockErr = nil
		}
		err = errors.Join(err, removeLockErr, disk.Remove(probe))
	}()
	if err := disk.WriteFile(probeLock, nil, 0o600); err != nil {
		return false, err
	}
	_, err = disk.Stat(disk.Join(probe, configName))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}
