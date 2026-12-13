package core

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/ryotapoi/mdhop/internal/indexdb"
)

const testCacheEnv = "MDHOP_CORE_TEST_CACHE"

func TestMain(m *testing.M) {
	// Test binaries re-executed as child processes often exit before cleanup,
	// so they reuse the parent's cache instead of leaving their own behind.
	if cache := os.Getenv(testCacheEnv); cache != "" {
		if err := os.Setenv("XDG_CACHE_HOME", cache); err != nil {
			panic(err)
		}
		os.Exit(m.Run())
	}
	cache, err := os.MkdirTemp("", "mdhop-core-cache-*")
	if err != nil {
		panic(err)
	}
	for key, value := range map[string]string{"XDG_CACHE_HOME": cache, testCacheEnv: cache} {
		if err := os.Setenv(key, value); err != nil {
			panic(err)
		}
	}
	code := m.Run()
	os.RemoveAll(cache)
	os.Exit(code)
}

// dbPath keeps existing integration assertions on the selected index.
func dbPath(vault string, locations ...Locations) string {
	path, err := resolveDBPath(vault, locations...)
	if err != nil {
		panic(err)
	}
	return string(path)
}

func openDBChecked(vaultPath string, locations ...Locations) (*sql.DB, error) {
	indexFiles, err := resolveIndexFiles(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	_, closeIndex, err := openReadIndexAt(indexFiles.dbPath.Disk())
	if err != nil {
		return nil, err
	}
	closeIndex()
	db, err := openSQLiteFixture(indexFiles.dbPath)
	if err != nil {
		return nil, err
	}
	if _, err := indexdb.Version(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func ensureDataDir(vault string) (string, error) {
	dir := filepath.Dir(dbPath(vault))
	return dir, os.MkdirAll(dir, 0755)
}
