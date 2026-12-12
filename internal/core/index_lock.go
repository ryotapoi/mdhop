package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/disk/platform"
	"github.com/ryotapoi/mdhop/internal/indexfs"
)

const indexLockSuffix = ".lock"

var ErrIndexLocked = platform.ErrIndexLocked

func acquireIndexLock(indexFiles *indexFileMatcher, configPath disk.Path, beforeCreate func() error) (release func(), err error) {
	path := indexFiles.lockPath
	if !platform.IndexLockSupported {
		return nil, fmt.Errorf("index writer locking is unsupported on %s (lock: %s)", runtime.GOOS, path)
	}
	flags := os.O_RDWR | platform.IndexLockOpenFlags
	file, err := indexfs.OpenFile(path, flags, 0)
	if os.IsNotExist(err) {
		if beforeCreate != nil {
			if err := beforeCreate(); err != nil {
				return nil, err
			}
		}
		parent := path.Parent()
		if _, parentErr := disk.Stat(parent.Disk()); os.IsNotExist(parentErr) {
			if err := checkNewLockPlacement(path, configPath); err != nil {
				return nil, err
			}
			if err := indexfs.MkdirAll(parent, 0o755); err != nil {
				return nil, err
			}
			file, err = indexfs.OpenFile(path, flags, 0)
		}
		if os.IsNotExist(err) {
			// Creating the DB parent can make a configuration symlink resolve.
			if err := checkNewLockPlacement(path, configPath); err != nil {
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

func checkExistingLockPlacement(lockPath indexfs.Path, lockEntry os.FileInfo, configPath disk.Path) error {
	info, err := disk.Stat(configPath)
	if err != nil || !os.SameFile(lockEntry, info) {
		return nil
	}
	config, err := disk.EvalSymlinks(configPath)
	if err != nil {
		return nil
	}
	lockParent, lockName := lockPath.Parent(), disk.Base(lockPath.Disk())
	configParent, configName := disk.Dir(config), disk.Base(config)
	if lockParent.Disk() != configParent {
		lockInfo, lockErr := disk.Stat(lockParent.Disk())
		configInfo, configErr := disk.Stat(configParent)
		if lockErr != nil || configErr != nil || !os.SameFile(lockInfo, configInfo) {
			return nil
		}
	}
	if configName == lockName {
		return configLockConflict(configPath)
	}
	entries, err := disk.ReadDir(lockParent.Disk())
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
	directory := directoryEntries{parent: lockParent.Disk(), entries: entries}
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

func checkNewLockPlacement(lockPath indexfs.Path, configPath disk.Path) error {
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
			configTarget = diskPathFromOS(target)
		} else {
			// A symlink followed by .. must be resolved before .. is applied.
			dir, _ := filepath.Split(string(configTarget))
			configTarget = diskPathFromOS(dir + target)
		}
	}

	if configTarget == lockPath.Disk() {
		return configLockConflict(configPath)
	}
	lockParent, lockName := lockPath.Parent(), disk.Base(lockPath.Disk())
	lockInfo, err := disk.Stat(lockParent.Disk())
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
	configInfo, err := disk.Stat(diskPathFromOS(configParent))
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

	sameName, err := probeLockNames(lockParent, lockName, configName)
	if sameName {
		return errors.Join(configLockConflict(configPath), err)
	}
	return err
}

func probeLockNames(parent indexfs.Path, lockName, configName string) (sameName bool, err error) {
	probe, err := indexfs.MkdirTemp(parent, ".mdhop-lock-check-*")
	if err != nil {
		return false, err
	}
	probeLock := probe.Child(lockName)
	defer func() {
		removeLockErr := indexfs.Remove(probeLock)
		if os.IsNotExist(removeLockErr) {
			removeLockErr = nil
		}
		err = errors.Join(err, removeLockErr, indexfs.Remove(probe))
	}()
	if err := indexfs.WriteFile(probeLock, nil, 0o600); err != nil {
		return false, err
	}
	_, err = disk.Stat(disk.Join(probe.Disk(), configName))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}
