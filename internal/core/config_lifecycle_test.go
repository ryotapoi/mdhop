package core

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
)

func TestBuildAndMigrateRecheckConfigBeforePublication(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(string) (*BuildResult, error)
	}{
		{"build", func(vault string) (*BuildResult, error) { return Build(vault) }},
		{"migrate", Migrate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			vault := newMoveVault(t, map[string]string{
				"mdhop.toml":   "[meta.types]\nrank = 'string'\n",
				"group/Old.md": "Old\n",
			})
			index := dbPath(vault)
			before, err := os.ReadFile(index)
			if err != nil {
				t.Fatal(err)
			}
			writeVaultFile(t, vault, "group/New.md", "New\n")
			replaceConfigDuringScan(t, vault, "[meta.types]\nrank = 'number'\n")

			if _, err := tc.run(vault); err == nil || !strings.Contains(err.Error(), "build input changed during build") {
				t.Fatalf("%s accepted a changed effective configuration: %v", tc.name, err)
			}
			after, err := os.ReadFile(index)
			if err != nil || !bytes.Equal(after, before) {
				t.Fatalf("%s changed the published DB: %v", tc.name, err)
			}
		})
	}
}

func TestInitMetaUsesTOMLReadAfterScanWhenSaving(t *testing.T) {
	for _, tc := range []struct {
		name    string
		refresh bool
		want    string
	}{
		{"stdout", false, "before"},
		{"write", true, "after"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			writeVaultFile(t, vault, "mdhop.toml", "generation = 'before'\n")
			writeVaultFile(t, vault, "group/Note.md", "---\nrank: 42\n---\n")
			configured, err := LoadVaultConfig(vault, Locations{})
			if err != nil {
				t.Fatal(err)
			}
			replaceConfigDuringScan(t, vault, "generation = 'after'\n")

			result, err := configured.InitMeta(InitMetaOptions{Scan: true, RefreshTOML: tc.refresh})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(result.TOML, "generation = '"+tc.want+"'") || !strings.Contains(result.TOML, "rank = 'number'") {
				t.Fatalf("expected generation %q and inferred type, got %s", tc.want, result.TOML)
			}
		})
	}
}

func replaceConfigDuringScan(t *testing.T, vault, replacement string) {
	t.Helper()
	noteDir := filepath.Join(vault, "group")
	canonicalNoteDir, err := filepath.EvalSymlinks(noteDir)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(vault, "mdhop.toml")
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	readDir := disk.ReadDir
	changed := false
	disk.ReadDir = func(path disk.Path) ([]os.DirEntry, error) {
		if !changed && (string(path) == noteDir || string(path) == canonicalNoteDir) {
			writeVaultFile(t, vault, "mdhop.toml", replacement)
			if err := os.Chtimes(configPath, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
			changed = true
		}
		return readDir(path)
	}
	t.Cleanup(func() {
		disk.ReadDir = readDir
		if !changed {
			t.Error("the configuration did not change during the scan")
		}
	})
}
