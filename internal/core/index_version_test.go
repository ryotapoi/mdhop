package core

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestBuildFullRebuildsDamagedWALIndex(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprintf("explicit=%t", explicit), func(t *testing.T) {
			vault := t.TempDir()
			location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
			makeDamagedWALIndex(t, vault, location)
			var mode *linkmodel.WikilinkMode
			if explicit {
				strict := linkmodel.WikilinkStrict
				mode = &strict
			}
			if _, err := BuildWithMode(vault, true, mode, nil, location); err != nil {
				t.Fatal(err)
			}
			requireRebuiltIndex(t, vault, location)
		})
	}
}

func TestMigrateRebuildsDamagedLegacyWALIndex(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	vault := t.TempDir()
	legacyDir := filepath.Join(vault, dataDirName)
	makeDamagedWALIndex(t, vault, Locations{DBPath: filepath.Join(legacyDir, dbFileName)})
	legacyConfig := filepath.Join(vault, "mdhop.yaml")
	mustMigrationWrite(t, legacyConfig, "exclude: {tags: [hidden]}\n")
	if _, err := Migrate(vault); err != nil {
		t.Fatal(err)
	}
	assertPathAbsent(t, legacyDir)
	assertPathAbsent(t, legacyConfig)
	config, err := LoadConfig(vault)
	if err != nil || !slices.Equal(config.Exclude.Tags, []string{"hidden"}) {
		t.Fatalf("migrated configuration = %+v, %v", config, err)
	}
	requireRebuiltIndex(t, vault, Locations{DBPath: dbPath(vault)})
}

func TestBuildFullRebuildsDamagedIndexWithHotJournal(t *testing.T) {
	vault := t.TempDir()
	location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	for i := range 120 {
		buildTestWrite(t, vault, fmt.Sprintf("Note-%03d.md", i), "#topic\n")
	}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	journal := leaveHotBuildJournal(t, location.DBPath)
	database := mustReadFile(t, location.DBPath)
	// SQLite needs the journal header to recognize a hot journal. Leave
	// that header intact and make sure playback cannot restore page one.
	sectorSize := int(binary.BigEndian.Uint32(journal[20:24]))
	if sectorSize < 512 || sectorSize+1 >= len(journal) {
		t.Fatalf("invalid journal sector size %d for %d bytes", sectorSize, len(journal))
	}
	if err := os.Truncate(location.DBPath+rollbackJournalSuffix, int64(sectorSize+1)); err != nil {
		t.Fatal(err)
	}
	clear(database[21:24]) // SQLite rejects these invalid payload fractions.
	if err := os.WriteFile(location.DBPath, database[:100], 0o600); err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, "A.md", "[[B]]\n")
	buildTestWrite(t, vault, "B.md", "# B\n")
	if _, err := BuildFull(vault, location); err != nil {
		t.Fatal(err)
	}
	assertPathAbsent(t, location.DBPath+rollbackJournalSuffix)
	requireRebuiltIndex(t, vault, location)
}

func makeDamagedWALIndex(t *testing.T, vault string, location Locations) {
	t.Helper()
	buildTestWrite(t, vault, "A.md", "# A\n")
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, location.DBPath)
	var mode string
	err := db.QueryRow("PRAGMA journal_mode = WAL").Scan(&mode)
	if err := errors.Join(err, db.Close()); err != nil || mode != "wal" {
		t.Fatalf("set WAL mode: %q, %v", mode, err)
	}
	const headerSize = 100
	if err := os.Truncate(location.DBPath, headerSize); err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, "A.md", "[[B]]\n")
	buildTestWrite(t, vault, "B.md", "# B\n")
}

func requireRebuiltIndex(t *testing.T, vault string, location Locations) {
	t.Helper()
	requireWikilinkMode(t, vault, linkmodel.WikilinkStrict, location)
	requireWikilinkTarget(t, vault, "A.md", "[[B]]", "B.md", 1, location)
}

func TestNewerIndexOperationsPreserveFiles(t *testing.T) {
	if index := os.Getenv("MDHOP_TEST_WAL_INDEX"); index != "" {
		db := openTestDB(t, index)
		version := os.Getenv("MDHOP_TEST_WAL_VERSION")
		for _, statement := range []string{"PRAGMA journal_mode=WAL", "PRAGMA user_version=" + version} {
			if _, err := db.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
		os.Exit(99)
	}
	strict := linkmodel.WikilinkStrict
	for _, tc := range []struct {
		name string
		run  func(string, Locations) error
	}{
		{"stats", func(vault string, location Locations) error {
			_, err := Stats(vault, StatsOptions{}, location)
			return err
		}},
		{"set", func(vault string, location Locations) error {
			_, err := runMutationSet(t, vault, SetOptions{File: "A.md", Key: "title", Value: "A"}, location)
			return err
		}},
		{"simplify dry run", func(vault string, location Locations) error {
			_, err := Simplify(vault, SimplifyOptions{DryRun: true}, location)
			return err
		}},
		{"simplify", func(vault string, location Locations) error {
			_, err := Simplify(vault, SimplifyOptions{}, location)
			return err
		}},
		{"build", func(vault string, location Locations) error {
			_, err := Build(vault, location)
			return err
		}},
		{"build with explicit mode", func(vault string, location Locations) error {
			_, err := BuildWithMode(vault, false, &strict, nil, location)
			return err
		}},
		{"full build with explicit mode", func(vault string, location Locations) error {
			_, err := BuildWithMode(vault, true, &strict, nil, location)
			return err
		}},
		{"full build with configured mode", func(vault string, location Locations) error {
			if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte("[build]\nwikilink_mode = 'strict'\n"), 0o600); err != nil {
				return err
			}
			_, err := BuildFull(vault, location)
			return err
		}},
	} {
		for _, storage := range []string{"database", "wal"} {
			t.Run(tc.name+"/"+storage, func(t *testing.T) {
				vault := t.TempDir()
				location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
				buildTestWrite(t, vault, "A.md", "[[sub/B]]\n")
				buildTestWrite(t, vault, "sub/B.md", "# B\n")
				if _, err := Build(vault, location); err != nil {
					t.Fatal(err)
				}
				files := []string{location.DBPath}
				if storage == "wal" {
					leaveWALIndexVersion(t, location.DBPath, indexInterpretationVersion+1)
					files = append(files, location.DBPath+"-wal", location.DBPath+"-shm")
				} else {
					setNewerIndexVersion(t, location.DBPath)
				}
				before := make(map[string][]byte, len(files))
				for _, file := range files {
					before[file] = mustReadFile(t, file)
				}
				err := tc.run(vault, location)
				assertNewerIndexError(t, err)
				assertMigrationFile(t, filepath.Join(vault, "A.md"), "[[sub/B]]\n")
				assertMigrationFile(t, filepath.Join(vault, "sub/B.md"), "# B\n")
				for _, file := range files {
					if !bytes.Equal(mustReadFile(t, file), before[file]) {
						t.Errorf("index file %s changed", file)
					}
				}
				assertPathAbsent(t, location.DBPath+".mutation.json")
			})
		}
	}
}

func TestSimplifyPropagatesIndexVersionCheckIOError(t *testing.T) {
	for _, storage := range []string{"wal", "hot journal"} {
		t.Run(storage, func(t *testing.T) {
			vault := t.TempDir()
			location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
			tempBlocker := filepath.Join(filepath.Dir(location.DBPath), "file")
			mustMigrationWrite(t, tempBlocker, "not a directory")
			const source = "[[sub/B]]\n"
			buildTestWrite(t, vault, "A.md", source)
			buildTestWrite(t, vault, "sub/B.md", "# B\n")
			if storage == "hot journal" {
				for i := range 120 {
					buildTestWrite(t, vault, fmt.Sprintf("Note-%03d.md", i), "#topic\n")
				}
			}
			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			if storage == "wal" {
				leaveWALIndexVersion(t, location.DBPath, indexInterpretationVersion+1)
			} else {
				setNewerIndexVersion(t, location.DBPath)
				leaveHotBuildJournal(t, location.DBPath, indexInterpretationVersion)
			}
			for _, dryRun := range []bool{true, false} {
				t.Run(fmt.Sprintf("dry-run=%t", dryRun), func(t *testing.T) {
					t.Setenv("TMPDIR", tempBlocker)
					result, err := Simplify(vault, SimplifyOptions{DryRun: dryRun}, location)
					if !errors.Is(err, syscall.ENOTDIR) || errors.Is(err, ErrIndexTooNew) || result != nil {
						t.Errorf("simplify = %+v, %v, want ENOTDIR from snapshot setup", result, err)
					}
					assertMigrationFile(t, filepath.Join(vault, "A.md"), source)
				})
			}
		})
	}
}

func leaveWALIndexVersion(t *testing.T, path string, version int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestNewerIndexOperationsPreserveFiles$")
	cmd.Env = append(os.Environ(), "MDHOP_TEST_WAL_INDEX="+path, fmt.Sprintf("MDHOP_TEST_WAL_VERSION=%d", version))
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 99 {
		t.Fatalf("WAL writer: %v\n%s", err, out)
	}
	if got := binary.BigEndian.Uint32(mustReadFile(t, path)[60:64]); got != indexInterpretationVersion {
		t.Fatalf("main database header version = %d", got)
	}
	if info, err := os.Stat(path + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("detached WAL not found: %v, %v", info, err)
	}
}

func TestIndexVersionCommittedInWAL(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "A.md", "# A\n")
	location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	leaveWALIndexVersion(t, location.DBPath, 29)
	if _, err := Stats(vault, StatsOptions{}, location); !errors.Is(err, ErrIndexRequiresRebuild) {
		t.Fatalf("stats with old index version committed in WAL = %v, want rebuild", err)
	}
	if _, err := runMutationSet(t, vault, SetOptions{File: "A.md", Key: "title", Value: "A"}, location); !errors.Is(err, ErrIndexRequiresRebuild) {
		t.Fatalf("set with old index version committed in WAL = %v, want rebuild", err)
	}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	requireWikilinkMode(t, vault, linkmodel.WikilinkNearest, location)
}

func TestNewerIndexSymlinkSurvivesFullBuild(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "A.md", "# A\n")
	parent := t.TempDir()
	target := filepath.Join(parent, "target.sqlite")
	if _, err := Build(vault, Locations{DBPath: target}); err != nil {
		t.Fatal(err)
	}
	setNewerIndexVersion(t, target)
	before := mustReadFile(t, target)
	link := filepath.Join(parent, "index.sqlite")
	if err := os.Symlink(filepath.Base(target), link); err != nil {
		t.Fatal(err)
	}
	strict := linkmodel.WikilinkStrict
	_, err := BuildWithMode(vault, true, &strict, nil, Locations{DBPath: link})
	assertNewerIndexError(t, err)
	if got, err := os.Readlink(link); err != nil || got != filepath.Base(target) {
		t.Errorf("index link target = %q, %v", got, err)
	}
	if !bytes.Equal(mustReadFile(t, target), before) {
		t.Error("index target contents changed")
	}
}

func TestExplicitFullBuildReplacesSymlinkToDirectory(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "A.md", "# A\n")
	target := t.TempDir()
	buildTestWrite(t, target, "kept.txt", "kept\n")
	link := filepath.Join(t.TempDir(), "index.sqlite")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	location := Locations{DBPath: link}
	strict := linkmodel.WikilinkStrict
	if _, err := BuildWithMode(vault, true, &strict, nil, location); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("expected a regular index at the symlink path: %v, %v", info, err)
	}
	requireWikilinkMode(t, vault, strict, location)
	assertMigrationFile(t, filepath.Join(target, "kept.txt"), "kept\n")
}

func TestExplicitFullBuildReplacesSymlinkToSupportedIndexWithHotJournal(t *testing.T) {
	vault := t.TempDir()
	for i := range 120 {
		buildTestWrite(t, vault, fmt.Sprintf("Note-%03d.md", i), "#topic\n")
	}
	target := filepath.Join(t.TempDir(), "target.sqlite")
	if _, err := Build(vault, Locations{DBPath: target}); err != nil {
		t.Fatal(err)
	}
	journal := leaveHotBuildJournal(t, target)
	database := mustReadFile(t, target)
	link := filepath.Join(t.TempDir(), "index.sqlite")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	location := Locations{DBPath: link}
	strict := linkmodel.WikilinkStrict
	if _, err := BuildWithMode(vault, true, &strict, nil, location); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("expected a regular index at the symlink path: %v, %v", info, err)
	}
	requireWikilinkMode(t, vault, strict, location)
	if !bytes.Equal(database, mustReadFile(t, target)) || !bytes.Equal(journal, mustReadFile(t, target+rollbackJournalSuffix)) {
		t.Error("symlink target database or journal changed")
	}
}

func TestNewerIndexWithHotJournalPreservesFiles(t *testing.T) {
	vault := t.TempDir()
	for i := range 120 {
		buildTestWrite(t, vault, fmt.Sprintf("Note-%03d.md", i), "#topic\n")
	}
	path := filepath.Join(t.TempDir(), "original.sqlite")
	if _, err := Build(vault, Locations{DBPath: path}); err != nil {
		t.Fatal(err)
	}
	setNewerIndexVersion(t, path)
	journal := leaveHotBuildJournal(t, path, indexInterpretationVersion)
	database := mustReadFile(t, path)
	if got := binary.BigEndian.Uint32(database[60:64]); got != indexInterpretationVersion {
		t.Fatalf("uncommitted version in database header = %d", got)
	}
	strict := linkmodel.WikilinkStrict
	const note = "Note-000.md"
	for _, tc := range []struct {
		name string
		run  func(Locations) error
	}{
		{"stats", func(location Locations) error {
			_, err := Stats(vault, StatsOptions{}, location)
			return err
		}},
		{"set", func(location Locations) error {
			_, err := runMutationSet(t, vault, SetOptions{File: note, Key: "title", Value: "A"}, location)
			return err
		}},
		{"full build with explicit mode", func(location Locations) error {
			_, err := BuildWithMode(vault, true, &strict, nil, location)
			return err
		}},
		{"simplify dry run", func(location Locations) error {
			_, err := Simplify(vault, SimplifyOptions{DryRun: true}, location)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "index.sqlite")
			for name, content := range map[string][]byte{path: database, path + rollbackJournalSuffix: journal} {
				if err := os.WriteFile(name, content, 0600); err != nil {
					t.Fatal(err)
				}
			}
			assertNewerIndexError(t, tc.run(Locations{DBPath: path}))
			assertMigrationFile(t, filepath.Join(vault, note), "#topic\n")
			if !bytes.Equal(mustReadFile(t, path), database) {
				t.Error("database changed")
			}
			if !bytes.Equal(mustReadFile(t, path+rollbackJournalSuffix), journal) {
				t.Error("rollback journal changed")
			}
		})
	}
}

func TestNewerIndexMigrationPreservesInputs(t *testing.T) {
	for _, location := range []string{"legacy", "destination"} {
		t.Run(location, func(t *testing.T) {
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			vault := t.TempDir()
			buildTestWrite(t, vault, "A.md", "# A\n")
			buildTestWrite(t, vault, "mdhop.yaml", "{}\n")
			if location == "destination" {
				for i := range 120 {
					buildTestWrite(t, vault, fmt.Sprintf("Note-%03d.md", i), "#topic\n")
				}
			}
			legacy := filepath.Join(vault, dataDirName, dbFileName)
			destination := dbPath(vault)
			strict := linkmodel.WikilinkStrict
			if _, err := BuildWithMode(vault, false, &strict, nil, Locations{DBPath: legacy}); err != nil {
				t.Fatal(err)
			}
			if _, err := Build(vault, Locations{DBPath: destination}); err != nil {
				t.Fatal(err)
			}
			var journal []byte
			if location == "legacy" {
				setNewerIndexVersion(t, legacy)
			} else {
				setNewerIndexVersion(t, destination)
				journal = leaveHotBuildJournal(t, legacy)
			}
			legacyBefore := mustReadFile(t, legacy)
			destinationBefore := mustReadFile(t, destination)
			_, err := Migrate(vault)
			assertNewerIndexError(t, err)
			assertMigrationFile(t, filepath.Join(vault, "mdhop.yaml"), "{}\n")
			assertMigrationFile(t, filepath.Join(vault, "A.md"), "# A\n")
			assertPathAbsent(t, filepath.Join(vault, "mdhop.toml"))
			if !bytes.Equal(mustReadFile(t, legacy), legacyBefore) ||
				!bytes.Equal(mustReadFile(t, destination), destinationBefore) {
				t.Error("migration indexes changed")
			}
			if journal != nil && !bytes.Equal(mustReadFile(t, legacy+rollbackJournalSuffix), journal) {
				t.Error("legacy rollback journal changed")
			}
			if location == "destination" {
				db := openTestDB(t, destination)
				_, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", indexInterpretationVersion))
				if err := errors.Join(err, db.Close()); err != nil {
					t.Fatal(err)
				}
				if _, err := Migrate(vault); err != nil {
					t.Fatal(err)
				}
				requireWikilinkMode(t, vault, strict)
			}
		})
	}
}

func setNewerIndexVersion(t *testing.T, path string) {
	t.Helper()
	db := openTestDB(t, path)
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", indexInterpretationVersion+1)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func assertNewerIndexError(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrIndexTooNew) {
		t.Errorf("error = %v, want %v", err, ErrIndexTooNew)
	}
}
