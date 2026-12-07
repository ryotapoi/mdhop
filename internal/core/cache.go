package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
)

const cacheOriginName = "origin.json"

// CacheEntry describes one existing default cache folder.
type CacheEntry struct {
	CachePath string  `json:"cache_path"`
	SizeBytes int64   `json:"size_bytes"`
	Vault     *string `json:"vault"`
}

type cacheOrigin struct {
	Vault string `json:"vault"`
}

func isCacheHash(name string) bool {
	return len(name) == 64 && strings.Trim(name, "0123456789abcdef") == ""
}

// ListCaches reads the current default cache without opening a vault or DB.
// Sizes sum allocated 512-byte blocks for all entries, including directories;
// symlinks are not followed and hardlinks are counted per entry.
// On Windows, measuring a cache directory returns an error.
func ListCaches() ([]CacheEntry, error) {
	root, err := cacheVaultsRoot()
	if err != nil {
		return nil, err
	}
	entries, err := disk.ReadDir(disk.Path(root))
	result := make([]CacheEntry, 0)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	// ReadDir sorts names, which also sorts these absolute cache paths.
	for _, entry := range entries {
		if !entry.IsDir() || !isCacheHash(entry.Name()) {
			continue
		}
		path := filepath.Join(root, entry.Name())
		vault, err := readCacheOrigin(disk.Path(path))
		if err != nil {
			return nil, err
		}
		size, err := cacheDiskUsage(path)
		if err != nil {
			return nil, err
		}
		result = append(result, CacheEntry{CachePath: path, SizeBytes: size, Vault: vault})
	}
	return result, nil
}

func readCacheOrigin(folder disk.Path) (*string, error) {
	path := disk.Join(folder, cacheOriginName)
	_, err := disk.Lstat(disk.Path(path))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := disk.ReadFile(disk.Path(path))
	if err != nil {
		return nil, err
	}
	var origin cacheOrigin
	if err := json.Unmarshal(data, &origin); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if !filepath.IsAbs(origin.Vault) {
		return nil, fmt.Errorf("%s: vault must be an absolute path", path)
	}
	return &origin.Vault, nil
}

func writeCacheOrigin(vaultPath string, folder disk.Path) error {
	vault, err := canonicalVault(vaultPath)
	if err != nil {
		return err
	}
	data, err := json.Marshal(cacheOrigin{Vault: string(vault)})
	if err != nil {
		return err
	}
	tmp, err := disk.CreateTemp(folder, cacheOriginName+indexTempSuffix+"*")
	if err != nil {
		return err
	}
	defer disk.Remove(disk.Path(tmp.Name()))
	_, writeErr := tmp.Write(append(data, '\n'))
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return disk.Rename(disk.Path(tmp.Name()), disk.Join(folder, cacheOriginName))
}
