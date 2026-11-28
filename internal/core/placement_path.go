package core

import (
	"os"
	"path/filepath"
	"strings"
)

// Resolve links in placement paths even when the destination has not been created.
func resolvePlacementPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if !os.IsNotExist(err) {
		return resolved, err
	}
	minRoot := len(filepath.VolumeName(path)) + 1
	for len(path) > minRoot && os.IsPathSeparator(path[len(path)-1]) {
		path = path[:len(path)-1]
	}
	parent, name := filepath.Split(path)
	if name == "" {
		return "", err
	}
	if target, err := os.Readlink(path); err == nil {
		if !filepath.IsAbs(target) {
			target = parent + target
		}
		return resolvePlacementPath(target)
	}
	if parent == "" {
		parent = "."
	}
	resolved, err = resolvePlacementPath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, name), nil
}

func samePlacementPath(path, other string) bool {
	missingCaseDifference := false
	for {
		if path == other && !missingCaseDifference {
			return true
		}
		entry, err := os.Stat(path)
		otherEntry, otherErr := os.Stat(other)
		if err == nil && otherErr == nil {
			return os.SameFile(entry, otherEntry) && (!missingCaseDifference || placementDirectoryIgnoresCase(path))
		}
		if !os.IsNotExist(err) || !os.IsNotExist(otherErr) {
			return false
		}
		name, otherName := filepath.Base(path), filepath.Base(other)
		if !strings.EqualFold(name, otherName) {
			return false
		}
		missingCaseDifference = missingCaseDifference || name != otherName
		parent, otherParent := filepath.Dir(path), filepath.Dir(other)
		if parent == path || otherParent == other {
			return false
		}
		path, other = parent, otherParent
	}
}
