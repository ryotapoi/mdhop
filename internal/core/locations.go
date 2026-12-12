package core

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
	"golang.org/x/text/cases"
)

// Locations selects index and configuration files independently of the vault.
// Relative paths are relative to the process working directory.
// Empty paths select the default cache index and vault-local configuration.
type Locations struct {
	DBPath     string
	ConfigPath string
}

func (l Locations) ConfigFile(vaultPath string) disk.Path {
	if l.ConfigPath != "" {
		return disk.Path(l.ConfigPath)
	}
	return disk.Join(disk.Path(vaultPath), "mdhop.toml")
}

func selectedLocations(locations []Locations) Locations {
	if len(locations) > 0 {
		return locations[0]
	}
	return Locations{}
}

func canonicalVault(vault string) (disk.Path, error) {
	absolute, err := disk.Abs(disk.Path(vault))
	if err != nil {
		return "", err
	}
	resolved, err := disk.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	return diskSpelling(resolved)
}

func resolveDBPath(vaultPath string, locations ...Locations) (disk.Path, error) {
	path, err := resolveIndexPath(vaultPath, selectedLocations(locations))
	return path.Disk(), err
}

func resolveIndexPath(vaultPath string, location Locations) (indexfs.Path, error) {
	var root disk.Path
	if location.DBPath == "" {
		var err error
		root, err = canonicalVault(vaultPath)
		if err != nil {
			return indexfs.Path{}, err
		}
	}
	return indexPathForRoot(root, location)
}

func indexPathForRoot(root disk.Path, location Locations) (indexfs.Path, error) {
	if location.DBPath != "" {
		path, err := disk.Abs(diskPathFromOS(location.DBPath))
		if err != nil {
			return indexfs.Path{}, err
		}
		if disk.Dir(path) == path {
			return indexfs.Path{}, fmt.Errorf("index path must name a file: %s", path)
		}
		return indexfs.FromLocation(path), nil
	}
	cache, err := cacheVaultsRoot()
	if err != nil {
		return indexfs.Path{}, err
	}
	return indexfs.FromLocation(disk.Join(cache, fmt.Sprintf("%x", sha256.Sum256([]byte(root))), dbFileName)), nil
}

func DefaultCacheDir() (disk.Path, error) {
	cache := os.Getenv("XDG_CACHE_HOME")
	if !filepath.IsAbs(cache) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		cache, err = filepath.Abs(filepath.Join(home, ".cache"))
		if err != nil {
			return "", err
		}
	}
	return disk.Join(diskPathFromOS(cache), "mdhop"), nil
}

func cacheVaultsRoot() (disk.Path, error) {
	cache, err := DefaultCacheDir()
	if err != nil {
		return "", err
	}
	return disk.Join(cache, "vaults"), nil
}

func diskPathFromOS(path string) disk.Path { return disk.Path(path) }

func indexTemporaryRoot() indexfs.Path { return indexfs.FromLocation(diskPathFromOS(os.TempDir())) }

func addSnapshotRoots() []indexfs.Path {
	return []indexfs.Path{indexTemporaryRoot(), indexfs.FromLocation("/tmp"), indexfs.FromLocation("/var/tmp")}
}

func diskSpelling(path disk.Path) (disk.Path, error) {
	parent := disk.Dir(path)
	if parent == path {
		return path, nil
	}
	actualParent, err := diskSpelling(parent)
	if err != nil {
		return "", err
	}
	return diskChildSpelling(actualParent, disk.Base(path))
}

func diskChildSpelling(parent disk.Path, name string) (disk.Path, error) {
	return diskChildSpellingWith(parent, name, func(dir disk.Path) (*directoryEntries, error) {
		return readSpellingDirectory(dir, disk.ReadDir)
	})
}

func readSpellingDirectory(parent disk.Path, readDir func(disk.Path) ([]os.DirEntry, error)) (*directoryEntries, error) {
	entries, err := readDir(parent)
	if err != nil {
		return nil, err
	}
	return &directoryEntries{parent: parent, entries: entries}, nil
}

func diskChildSpellingWith(parent disk.Path, name string, directoryFor func(disk.Path) (*directoryEntries, error)) (disk.Path, error) {
	path := disk.Join(parent, name)
	selected, err := disk.Lstat(path)
	if err != nil {
		return "", err
	}
	directory, err := directoryFor(parent)
	if os.IsPermission(err) {
		return path, nil
	}
	if err != nil {
		return "", err
	}
	for _, entry := range directory.entries {
		if entry.Name() == name {
			return path, nil
		}
	}
	var candidates []string
	for _, entry := range directory.entries {
		if entry.Type() != selected.Mode().Type() {
			continue
		}
		info, err := directory.cachedInfo(entry.Name(), entry.Info)
		if err != nil {
			return "", err
		}
		if info != nil && os.SameFile(selected, info) {
			candidates = append(candidates, entry.Name())
		}
	}
	if len(candidates) == 1 {
		return disk.Join(parent, candidates[0]), nil
	}
	if len(candidates) > 1 {
		if actualName := disk.ExistingEntryName(path); slices.Contains(candidates, actualName) {
			return disk.Join(parent, actualName), nil
		}
		fold := cases.Fold()
		requested := fold.String(vaultpath.NFC(name))
		var matching string
		for _, candidate := range candidates {
			if fold.String(vaultpath.NFC(candidate)) != requested {
				continue
			}
			if matching != "" {
				return path, nil
			}
			matching = candidate
		}
		if matching != "" {
			return disk.Join(parent, matching), nil
		}
	}
	return path, nil
}
