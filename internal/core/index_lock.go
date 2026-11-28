package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const indexLockSuffix = ".lock"

// ErrIndexLocked reports a conflicting writer of the selected index.
var ErrIndexLocked = errors.New("index is being updated by another mdhop process")

func acquireIndexLock(dbPath, configPath string) (release func(), err error) {
	path := dbPath + indexLockSuffix
	if !indexLockSupported {
		return nil, fmt.Errorf("index writer locking is unsupported on %s (lock: %s)", runtime.GOOS, path)
	}
	flags := os.O_RDWR | indexLockOpenFlags
	file, err := os.OpenFile(path, flags, 0)
	if os.IsNotExist(err) {
		if err := checkConfigLockPlacement(configPath, path); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, err
		}
		file, err = os.OpenFile(path, flags|os.O_CREATE, 0o644)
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
	if err := checkConfigLockPlacement(configPath, path); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func checkConfigLockPlacement(configPath, lockPath string) error {
	resolved, err := resolvePlacementPath(configPath)
	if err != nil {
		return nil
	}
	config, err := filepath.Abs(resolved)
	if err == nil && samePlacementPath(config, lockPath) {
		return fmt.Errorf("configuration file conflicts with the index lock: %s", configPath)
	}
	return nil
}
