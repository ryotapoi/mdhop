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

func TestInitMetaConfigChangedDuringScan(t *testing.T) {
	const before = "# before!\n[meta.types]\nrank = 'string'\n"
	for _, tc := range []struct {
		name     string
		explicit bool
		missing  bool
		remove   bool
		preview  bool
		after    string
	}{
		{name: "preview", preview: true, after: "[meta.types]\nlate = 'number'\n"},
		{name: "comment and same size and mtime", after: "# changed\n[meta.types]\nrank = 'string'\n"},
		{name: "external type at explicit path", explicit: true, after: "[meta.types]\nlate = 'number'\n"},
		{name: "create default", missing: true, after: before},
		{name: "create empty default", missing: true},
		{name: "remove default", remove: true},
		{name: "remove explicit", explicit: true, remove: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			locations := Locations{}
			if tc.explicit {
				locations.ConfigPath = filepath.Join(t.TempDir(), "selected.toml")
				writeVaultFile(t, vault, "mdhop.toml", "invalid = [\n")
			}
			path := locations.ConfigFile(vault)
			var write *InitMetaWriteOptions
			if !tc.preview {
				write = &InitMetaWriteOptions{}
			}
			if !tc.missing {
				if err := os.WriteFile(path.String(), []byte(before), 0600); err != nil {
					t.Fatal(err)
				}
				if write != nil {
					info, err := disk.Lstat(path)
					if err != nil {
						t.Fatal(err)
					}
					write.ConfigInfo = info
				}
			}
			writeVaultFile(t, vault, "group/Note.md", "---\nrank: 42\n---\n")
			configured, err := LoadVaultConfig(vault, locations)
			if err != nil {
				t.Fatal(err)
			}
			duringConfigLifecycleScan(t, vault, func() {
				if tc.remove {
					if err := os.Remove(path.String()); err != nil {
						t.Fatal(err)
					}
					return
				}
				if err := os.WriteFile(path.String(), []byte(tc.after), 0600); err != nil {
					t.Fatal(err)
				}
				if write != nil && write.ConfigInfo != nil {
					modTime := write.ConfigInfo.ModTime()
					if err := os.Chtimes(path.String(), modTime, modTime); err != nil {
						t.Fatal(err)
					}
				}
			})

			result, err := configured.InitMeta(InitMetaOptions{Scan: true, Write: write})
			if tc.preview {
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(result.TOML, "rank = 'string'") || strings.Contains(result.TOML, "late") {
					t.Fatalf("preview did not use the original configuration: %s", result.TOML)
				}
			} else if err == nil || !strings.Contains(err.Error(), "changed during init-meta") || !strings.Contains(err.Error(), path.String()) {
				t.Fatalf("expected selected configuration conflict, got %v", err)
			}

			got, err := disk.ReadFile(path)
			if tc.remove {
				if !os.IsNotExist(err) {
					t.Fatalf("removed configuration was restored: %q, %v", got, err)
				}
			} else if err != nil || string(got) != tc.after {
				t.Fatalf("external configuration = %q, %v; want %q", got, err, tc.after)
			}
		})
	}
}

func replaceConfigDuringScan(t *testing.T, vault, replacement string) {
	t.Helper()
	configPath := filepath.Join(vault, "mdhop.toml")
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	duringConfigLifecycleScan(t, vault, func() {
		writeVaultFile(t, vault, "mdhop.toml", replacement)
		if err := os.Chtimes(configPath, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	})
}

func duringConfigLifecycleScan(t *testing.T, vault string, change func()) {
	t.Helper()
	noteDir := filepath.Join(vault, "group")
	canonicalNoteDir, err := filepath.EvalSymlinks(noteDir)
	if err != nil {
		t.Fatal(err)
	}
	readDir := disk.ReadDir
	changed := false
	disk.ReadDir = func(path disk.Path) ([]os.DirEntry, error) {
		if !changed && (path.String() == noteDir || path.String() == canonicalNoteDir) {
			change()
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
