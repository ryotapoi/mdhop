package core

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Locations selects index and configuration files independently of the vault.
// Relative paths are relative to the process working directory.
// Empty paths select the default cache index and vault-local configuration.
type Locations struct {
	DBPath     string
	ConfigPath string
}

// ConfigFile returns the selected configuration filename.
func (l Locations) ConfigFile(vaultPath string) string {
	if l.ConfigPath != "" {
		return l.ConfigPath
	}
	return filepath.Join(vaultPath, "mdhop.toml")
}

func selectedLocations(locations []Locations) Locations {
	if len(locations) > 0 {
		return locations[0]
	}
	return Locations{}
}

func canonicalVault(vault string) (string, error) {
	absolute, err := filepath.Abs(vault)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func resolveDBPath(vaultPath string, locations ...Locations) (string, error) {
	if p := selectedLocations(locations).DBPath; p != "" {
		return filepath.Abs(p)
	}
	vault, err := canonicalVault(vaultPath)
	if err != nil {
		return "", err
	}
	cache, err := cacheVaultsRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, fmt.Sprintf("%x", sha256.Sum256([]byte(vault))), dbFileName), nil
}

func resolveIndexPath(vaultPath string, locations ...Locations) (string, error) {
	path, err := resolveDBPath(vaultPath, locations...)
	if err != nil {
		return "", err
	}
	parent, base := filepath.Dir(path), filepath.Base(path)
	for range 2 {
		selected, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return path, nil
		}
		if err != nil {
			return "", err
		}
		entries, err := os.ReadDir(parent)
		if errors.Is(err, os.ErrPermission) {
			// Lookup can succeed in a searchable directory that cannot be listed.
			return path, nil
		}
		if err != nil {
			return "", err
		}
		for _, entry := range entries {
			if entry.Name() == base {
				return path, nil
			}
		}

		var names []string
		for _, entry := range entries {
			info, err := entry.Info()
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return "", err
			}
			if os.SameFile(selected, info) {
				names = append(names, entry.Name())
			}
		}
		// A build may have replaced the index while the directory was read.
		current, err := os.Lstat(path)
		if os.IsNotExist(err) || (err == nil && !os.SameFile(selected, current)) {
			continue
		}
		if err != nil {
			return "", err
		}
		if len(names) != 1 {
			return "", fmt.Errorf("cannot identify a unique index entry for %s; use its directory entry name", path)
		}
		return filepath.Join(parent, names[0]), nil
	}
	return "", fmt.Errorf("index changed while resolving its directory entry: %s", path)
}

func cacheVaultsRoot() (string, error) {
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
	return filepath.Join(cache, "mdhop", "vaults"), nil
}
