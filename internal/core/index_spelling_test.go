package core

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type indexSpelling struct {
	description string
	selected    string
	alternate   string
}

func indexSpellings() []indexSpelling {
	marks := strings.Repeat("\u0315", 30)
	return []indexSpelling{
		{"case", "Index.sqlite", "index.sqlite"},
		{"combining-marks", "testa" + marks + "\u0300.sqlite", "testa\u0300" + marks + ".sqlite"},
	}
}

func requireSameIndexEntry(t *testing.T, original, alternate string) {
	t.Helper()
	selected, err := os.Lstat(original)
	if err != nil {
		t.Fatal(err)
	}
	other, err := os.Lstat(alternate)
	if os.IsNotExist(err) {
		t.Skip("filesystem distinguishes the two spellings")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(selected, other) {
		t.Fatalf("%q and %q resolve to different entries", original, alternate)
	}
}

func TestBuildProtectsAlternateIndexSpellings(t *testing.T) {
	for _, spelling := range indexSpellings() {
		t.Run(spelling.description, func(t *testing.T) {
			for mode, full := range map[string]bool{"incremental": false, "full": true} {
				t.Run(mode, func(t *testing.T) {
					vault := t.TempDir()
					original := filepath.Join(vault, spelling.selected)
					alternate := Locations{DBPath: filepath.Join(vault, spelling.alternate)}
					writeStatusFile(t, vault, "Note.md", "# Note\n")
					if _, err := Build(vault, Locations{DBPath: original}); err != nil {
						t.Fatal(err)
					}
					requireSameIndexEntry(t, original, alternate.DBPath)

					if err := os.Remove(original + indexLockSuffix); err != nil {
						t.Fatal(err)
					}
					assets := []string{"photo.png", spelling.selected + ".tmp", "other/" + spelling.selected + ".tmp-left"}
					for _, name := range assets {
						writeStatusFile(t, vault, name, name)
					}
					leftovers := []string{spelling.selected + ".tmp-left", spelling.selected + mutationRecordSuffix + ".tmp-left"}
					for _, name := range leftovers {
						writeStatusFile(t, vault, name, "interrupted")
					}

					if _, err := BuildWithRecovery(vault, full, nil, alternate); err != nil {
						t.Fatal(err)
					}
					assertIndexAssets(t, alternate.DBPath, assets)
					record, err := startMutationRecord(indexfs.FromLocation(disk.Path(original)), "move", struct{}{}, []string{"Note.md"})
					if err != nil {
						t.Fatal(err)
					}
					var interrupted *InterruptedMutation
					if mutation, err := BeginIndexWrite(vault, IndexWritePolicy{}, alternate); err == nil {
						mutation.Close()
						t.Fatal("mutation ignored the interrupted operation")
					} else if !errors.As(err, &interrupted) || interrupted.Op != "move" {
						t.Fatalf("mutation error = %v, want interrupted move", err)
					}
					var notifications []*InterruptedMutation
					if _, err := BuildWithRecovery(vault, full, func(record *InterruptedMutation) {
						notifications = append(notifications, record)
					}, alternate); err != nil {
						t.Fatal(err)
					}
					if len(notifications) != 1 || notifications[0].Op != "move" ||
						!slices.Equal(notifications[0].Files, []string{"Note.md"}) {
						t.Fatalf("notifications = %+v, want one interrupted move of Note.md", notifications)
					}
					assertPathAbsent(t, record.String())
					assertIndexAssets(t, alternate.DBPath, assets)
					status, err := Status(vault, alternate)
					if err != nil || len(status.Untracked)+len(status.Modified)+len(status.Deleted) != 0 {
						t.Fatalf("status = %+v, %v, want a clean index", status, err)
					}
					entries, err := os.ReadDir(vault)
					if err != nil {
						t.Fatal(err)
					}
					var names []string
					for _, entry := range entries {
						names = append(names, entry.Name())
					}
					want := append([]string{"Note.md", spelling.selected, spelling.selected + indexLockSuffix, "photo.png", "other", spelling.selected + ".tmp"}, leftovers...)
					slices.Sort(want)
					if !slices.Equal(names, want) {
						t.Fatalf("entries = %q, want %q", names, want)
					}
				})
			}
		})
	}
}

func TestBuildAndStatusIgnoreTemporaryFilesWithAlternateIndexSpellings(t *testing.T) {
	vault := t.TempDir()
	original := filepath.Join(vault, "Index.sqlite")
	location := Locations{DBPath: original}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	for _, alternate := range []string{"index.sqlite", "INDEX.SQLITE"} {
		requireSameIndexEntry(t, original, filepath.Join(vault, alternate))
	}
	for _, name := range []string{"index.sqlite.tmp-123", "INDEX.SQLITE.mutation.json.tmp-9"} {
		writeStatusFile(t, vault, name, "interrupted")
	}
	status, err := Status(vault, location)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	assertIndexAssets(t, original, nil)
	if len(status.Untracked)+len(status.Modified)+len(status.Deleted) != 0 {
		t.Fatalf("status = %+v, want a clean index", status)
	}
}

func TestBuildKeepsIndexSpellingThatIsADifferentFile(t *testing.T) {
	vault := t.TempDir()
	original := filepath.Join(vault, "Index.sqlite")
	alternate := filepath.Join(vault, "index.sqlite")
	writeStatusFile(t, vault, "Note.md", "# Note\n")
	location := Locations{DBPath: original}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(alternate, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if os.IsExist(err) {
		t.Skip("filesystem resolves the two spellings to the same entry")
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	writeStatusFile(t, vault, "Index.sqlite.tmp-left", "reserved")
	writeStatusFile(t, vault, "index.sqlite.tmp-left", "ordinary")
	if _, err := BuildFull(vault, location); err != nil {
		t.Fatal(err)
	}
	assertIndexAssets(t, original, []string{"index.sqlite", "index.sqlite.tmp-left"})
}

func TestBuildAndStatusKeepHardLinkedIndexAsAsset(t *testing.T) {
	vault := t.TempDir()
	original := filepath.Join(vault, "Index.sqlite")
	location := Locations{DBPath: original}
	writeStatusFile(t, vault, "Note.md", "# Note\n")
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(vault, "A-linked.sqlite")
	if err := os.Link(original, link); err != nil {
		t.Fatal(err)
	}
	writeStatusFile(t, vault, "sub/ordinary.png", "keep")
	if err := os.Link(original, filepath.Join(vault, "sub", "other.sqlite")); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(link)
	if err != nil {
		t.Fatal(err)
	}
	wantAssets := []string{"A-linked.sqlite", "sub/ordinary.png", "sub/other.sqlite"}
	for _, full := range []bool{false, true} {
		if full {
			wantAssets = append(wantAssets, "Another-linked.sqlite")
			if err := os.Link(original, filepath.Join(vault, "Another-linked.sqlite")); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := BuildWithRecovery(vault, full, nil, location); err != nil {
			t.Fatal(err)
		}
		published, err := os.Stat(original)
		if err != nil || os.SameFile(before, published) {
			t.Fatalf("selected entry was not replaced: %v", err)
		}
		kept, err := os.Stat(link)
		if err != nil || !os.SameFile(before, kept) {
			t.Fatalf("other hard link was replaced: %v", err)
		}
		assertIndexAssets(t, original, wantAssets)
		status, err := Status(vault, location)
		if err != nil || len(status.Untracked)+len(status.Modified)+len(status.Deleted) != 0 {
			t.Fatalf("status = %+v, %v, want a clean index", status, err)
		}
	}
}

func TestBuildAcceptsAlternateSpellingWithHardlinks(t *testing.T) {
	vault := t.TempDir()
	original := filepath.Join(vault, "Index.sqlite")
	alternate := filepath.Join(vault, "index.sqlite")
	writeStatusFile(t, vault, "Note.md", "# Note\n")
	if _, err := Build(vault, Locations{DBPath: original}); err != nil {
		t.Fatal(err)
	}
	requireSameIndexEntry(t, original, alternate)
	if err := os.Link(original, filepath.Join(vault, "A-linked.sqlite")); err != nil {
		t.Fatal(err)
	}
	if _, err := BuildFull(vault, Locations{DBPath: alternate}); err != nil {
		t.Fatal(err)
	}
	assertIndexAssets(t, alternate, nil)
}

func TestIndexFileMatcherUsesActualAuxiliarySpellings(t *testing.T) {
	vault := t.TempDir()
	const index = "Index.sqlite"
	writeStatusFile(t, vault, index, "")
	names := []string{"-JOURNAL", "-WAL", "-SHM", ".LOCK", ".MUTATION.JSON"}
	for _, suffix := range names {
		path := filepath.Join(vault, index+suffix)
		writeStatusFile(t, vault, index+suffix, "")
		requireSameIndexEntry(t, path, filepath.Join(vault, index+strings.ToLower(suffix)))
	}
	names = append(names, ".MUTATION.JSON.tmp-left")
	ordinary := "Ordinary.sqlite"
	if err := os.Link(filepath.Join(vault, index+"-WAL"), filepath.Join(vault, ordinary)); err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, suffix := range names {
		files = append(files, index+suffix)
	}
	const alternateRecord = "index.sqlite.MUTATION.JSON"
	requireSameIndexEntry(t, filepath.Join(vault, index+".MUTATION.JSON"), filepath.Join(vault, alternateRecord))
	writeStatusFile(t, vault, alternateRecord+".tmp-left", "")
	files = append(files, alternateRecord+".tmp-left")
	files = append(files, ordinary)
	got, err := filterIndexFiles(vault, files, []Locations{{DBPath: filepath.Join(vault, index)}})
	// The WAL lookup is ambiguous and includes both names in this fixture.
	if err != nil || len(got) != 0 {
		t.Fatalf("assets = %v, %v, want neither spelling nor ambiguous link", got, err)
	}
}

func TestExternalIndexPathWorksWithoutListingItsParent(t *testing.T) {
	vault, parent := t.TempDir(), t.TempDir()
	writeStatusFile(t, vault, "Note.md", "# Note\n")
	location := Locations{DBPath: filepath.Join(parent, "Index.sqlite")}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(location.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(parent, 0o700); err != nil {
			t.Error(err)
		}
	})
	if _, err := os.ReadDir(parent); err == nil {
		t.Skip("filesystem/user can list the directory despite its permissions")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	if stats, err := Stats(vault, StatsOptions{}, location); err != nil || stats.NotesExists != 1 {
		t.Fatalf("stats = %+v, %v, want one note", stats, err)
	}
	if _, err := BuildFull(vault, location); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(location.DBPath)
	if err != nil || os.SameFile(before, after) {
		t.Fatalf("full build did not publish a new index: %v", err)
	}
}

func TestIndexLockChecksConfigThroughAnInitiallyDanglingParent(t *testing.T) {
	for _, name := range []string{"Index.sqlite", "index.sqlite"} {
		t.Run(name, func(t *testing.T) {
			vault := t.TempDir()
			if name == "index.sqlite" {
				probe := t.TempDir()
				writeStatusFile(t, probe, "Index.sqlite.lock", "")
				requireSameIndexEntry(t, filepath.Join(probe, "Index.sqlite.lock"), filepath.Join(probe, name+indexLockSuffix))
			}
			parent := filepath.Join(vault, "Future")
			alias := filepath.Join(vault, "Alias")
			if err := os.Symlink("Future", alias); err != nil {
				t.Fatal(err)
			}
			location := Locations{DBPath: filepath.Join(parent, "Index.sqlite"), ConfigPath: filepath.Join(alias, name+indexLockSuffix)}
			assertPathAbsent(t, parent)
			if _, err := Build(vault, location); err == nil || !strings.Contains(err.Error(), "configuration file conflicts with the index lock") {
				t.Fatalf("configuration collision = %v", err)
			}
			assertPathAbsent(t, location.DBPath)
			assertPathAbsent(t, location.DBPath+indexLockSuffix)
			assertPathAbsent(t, location.ConfigPath)
			if target, err := os.Readlink(alias); err != nil || target != "Future" {
				t.Fatalf("configuration parent symlink changed: %q, %v", target, err)
			}
		})
	}
}

func TestIndexLockResolvesConfigSymlinksBeforeDotDot(t *testing.T) {
	for _, name := range []string{"Index.sqlite.lock", "index.sqlite.lock"} {
		for _, mode := range []string{"default-symlink", "direct-config"} {
			t.Run(mode+"/"+name, func(t *testing.T) {
				vault := t.TempDir()
				indexDir := filepath.Join(vault, "Indexes")
				if err := os.MkdirAll(filepath.Join(indexDir, "Nested"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join("Indexes", "Nested"), filepath.Join(vault, "Shortcut")); err != nil {
					t.Fatal(err)
				}
				location := Locations{DBPath: filepath.Join(indexDir, "Index.sqlite")}
				target := strings.Join([]string{"Shortcut", "..", name}, string(os.PathSeparator))
				config := vault + string(os.PathSeparator) + target
				if mode == "default-symlink" {
					config = filepath.Join(vault, "mdhop.toml")
					if err := os.Symlink(target, config); err != nil {
						t.Fatal(err)
					}
				} else {
					location.ConfigPath = config
				}
				lock := location.DBPath + indexLockSuffix
				if err := os.WriteFile(lock, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				requireSameIndexEntry(t, lock, indexDir+string(os.PathSeparator)+name)
				lockInfo, err := os.Stat(lock)
				if err != nil {
					t.Fatal(err)
				}
				configInfo, err := os.Stat(config)
				if err != nil || !os.SameFile(lockInfo, configInfo) {
					t.Fatalf("configuration does not resolve to the test lock: %v", err)
				}
				if err := os.Remove(lock); err != nil {
					t.Fatal(err)
				}

				if _, err := BuildFull(vault, location); err == nil || !strings.Contains(err.Error(), "configuration file conflicts with the index lock") {
					t.Fatalf("configuration collision = %v", err)
				}
				assertPathAbsent(t, location.DBPath)
				assertPathAbsent(t, lock)
				if _, err := os.Stat(config); !os.IsNotExist(err) {
					t.Fatalf("configuration resolves after rejection: %v", err)
				}
				if mode == "default-symlink" {
					if got, err := os.Readlink(config); err != nil || got != target {
						t.Fatalf("configuration symlink changed: %q, %v", got, err)
					}
				}
			})
		}
	}
}

func TestIndexLockChecksAlternateConfigurationSpelling(t *testing.T) {
	for _, spelling := range indexSpellings() {
		t.Run(spelling.description, func(t *testing.T) {
			vault := t.TempDir()
			original := filepath.Join(vault, spelling.selected)
			lock := original + indexLockSuffix
			alternate := filepath.Join(vault, spelling.alternate+indexLockSuffix)
			location := Locations{DBPath: original}
			writeStatusFile(t, vault, filepath.Base(lock), "")
			requireSameIndexEntry(t, lock, alternate)
			if err := os.Remove(lock); err != nil {
				t.Fatal(err)
			}

			location.ConfigPath = alternate
			assertConflict := func() {
				t.Helper()
				if _, err := BuildFull(vault, location); err == nil || !strings.Contains(err.Error(), "configuration file conflicts with the index lock") {
					t.Fatalf("configuration collision = %v", err)
				}
			}
			assertConflict()
			assertPathAbsent(t, lock)
			assertPathAbsent(t, alternate)
			assertPathAbsent(t, original)
			if entries, err := os.ReadDir(vault); err != nil || len(entries) != 0 {
				t.Fatalf("new entries after rejection = %v, %v", entries, err)
			}

			config := filepath.Join(vault, "mdhop.toml")
			if err := os.Symlink(filepath.Base(alternate), config); err != nil {
				t.Fatal(err)
			}
			location.ConfigPath = ""
			assertConflict()
			assertPathAbsent(t, lock)
			if err := os.Remove(config); err != nil {
				t.Fatal(err)
			}

			mutation, err := BeginIndexWrite(vault, IndexWritePolicy{}, location)
			if err != nil {
				t.Fatal(err)
			}
			location.ConfigPath = alternate
			_, err = BuildFull(vault, location)
			mutation.Close()
			if !errors.Is(err, ErrIndexLocked) {
				t.Fatalf("configuration collision with active writer = %v, want ErrIndexLocked", err)
			}
			assertConflict()
			assertPathAbsent(t, original)
		})
	}
}

func TestIndexLockChecksConfigurationWithoutParentListing(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configName string
		parentMode os.FileMode
		wantError  string
	}{
		{"alternate", "index.sqlite.lock", 0o300, "configuration file conflicts with the index lock"},
		{"alternate without probe access", "index.sqlite.lock", 0o100, "cannot verify configuration placement against the index lock"},
		{"hard link", "linked.toml", 0o300, ""},
		{"independent file", "independent.toml", 0o100, ""},
		{"missing file", "missing.toml", 0o100, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault, parent := t.TempDir(), t.TempDir()
			location := Locations{DBPath: filepath.Join(parent, "Index.sqlite"), ConfigPath: filepath.Join(parent, tc.configName)}
			lock := location.DBPath + indexLockSuffix
			writeStatusFile(t, parent, filepath.Base(lock), "")
			switch tc.configName {
			case "index.sqlite.lock":
				requireSameIndexEntry(t, lock, location.ConfigPath)
			case "linked.toml":
				if err := os.Link(lock, location.ConfigPath); err != nil {
					t.Fatal(err)
				}
			case "independent.toml":
				writeStatusFile(t, parent, tc.configName, "")
			}
			before, err := os.ReadDir(parent)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Chmod(parent, 0o700); err != nil {
					t.Error(err)
				}
			})
			if err := os.Chmod(parent, tc.parentMode); err != nil {
				t.Fatal(err)
			}
			if _, err := os.ReadDir(parent); err == nil {
				t.Skip("directory listing remains available after chmod")
			} else if !os.IsPermission(err) {
				t.Fatal(err)
			}
			if _, err := os.Stat(lock); err != nil {
				t.Fatalf("lock lookup without parent listing: %v", err)
			}
			if tc.configName == "index.sqlite.lock" {
				requireSameIndexEntry(t, lock, location.ConfigPath)
			}

			writer, err := BeginIndexWrite(vault, IndexWritePolicy{}, location)
			if writer != nil {
				writer.Close()
			}
			if tc.wantError == "" {
				if err != nil {
					t.Fatalf("writer rejected configuration: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) || !strings.Contains(err.Error(), location.ConfigPath) {
				t.Fatalf("writer error = %v, want %q with configuration path %q", err, tc.wantError, location.ConfigPath)
			}
			if err := os.Chmod(parent, 0o700); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadDir(parent)
			if err != nil || !slices.EqualFunc(before, after, func(a, b os.DirEntry) bool { return a.Name() == b.Name() }) {
				t.Fatalf("parent entries changed: %v → %v, %v", before, after, err)
			}
		})
	}
}

func assertIndexAssets(t *testing.T, dbPath string, expected []string) {
	t.Helper()
	db, err := openWriteIndexAt(indexfs.FromLocation(disk.Path(dbPath)))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT path FROM nodes WHERE type = 'asset' ORDER BY path")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			t.Fatal(err)
		}
		got = append(got, path)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := slices.Clone(expected)
	for i, path := range want {
		want[i] = vaultpath.Normalize(path).String()
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("assets = %q, want %q", got, want)
	}
}
