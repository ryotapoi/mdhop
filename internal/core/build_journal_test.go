package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

func TestBuildRecoversHotJournalBeforePublication(t *testing.T) {
	if index := os.Getenv("MDHOP_TEST_INTERRUPTED_SQLITE_INDEX"); index != "" {
		db := openTestDB(t, index)
		for _, pragma := range []string{"PRAGMA journal_mode = DELETE", "PRAGMA synchronous = FULL", "PRAGMA cache_size = 1"} {
			if _, err := db.Exec(pragma); err != nil {
				t.Fatal(err)
			}
		}
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if version := os.Getenv("MDHOP_TEST_INTERRUPTED_SQLITE_VERSION"); version != "" {
			if _, err := tx.Exec("PRAGMA user_version = " + version); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := tx.Exec("DELETE FROM edges"); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec("DELETE FROM nodes"); err != nil {
			t.Fatal(err)
		}
		os.Exit(99)
	}

	for _, mode := range []string{"full", "interrupted-mutation", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			vault := t.TempDir()
			location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
			for i := range 120 {
				buildTestWrite(t, vault, fmt.Sprintf("Note-%03d.md", i), "#topic\n")
			}
			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			var journal []byte
			if mode == "symlink" {
				journal = leaveHotBuildJournal(t, location.DBPath)
			} else {
				journal = leaveHotBuildJournal(t, location.DBPath, indexdb.InterpretationVersion+1)
			}
			for i := 1; i < 120; i++ {
				if err := os.Remove(filepath.Join(vault, fmt.Sprintf("Note-%03d.md", i))); err != nil {
					t.Fatal(err)
				}
			}

			switch mode {
			case "symlink":
				base := filepath.Dir(location.DBPath)
				target := filepath.Join(base, "original.sqlite")
				if err := os.Rename(location.DBPath, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Base(target), location.DBPath); err != nil {
					t.Fatal(err)
				}
				const file = "Note-000.md"
				record, err := startMutationRecord(indexfs.FromLocation(disk.Path(location.DBPath)), "set", setMutationArguments{File: file}, []string{file})
				if err != nil {
					t.Fatal(err)
				}
				previousDB, previousRecord := mustReadFile(t, target), mustReadFile(t, record.String())
				if _, err := BuildFull(vault, location); err == nil {
					t.Fatal("build published a new index with a hot journal at the symlink path")
				}
				if got, err := os.Readlink(location.DBPath); err != nil || got != filepath.Base(target) {
					t.Fatalf("build changed the index symlink: %q, %v", got, err)
				}
				if !bytes.Equal(mustReadFile(t, target), previousDB) ||
					!bytes.Equal(mustReadFile(t, record.String()), previousRecord) ||
					!bytes.Equal(mustReadFile(t, location.DBPath+rollbackJournalSuffix), journal) {
					t.Fatal("build changed the previous database, journal, or mutation record")
				}
				return
			case "full":
				if _, err := BuildFull(vault, location); err != nil {
					t.Fatal(err)
				}
			case "interrupted-mutation":
				const file = "Note-000.md"
				path, err := startMutationRecord(indexfs.FromLocation(disk.Path(location.DBPath)), "set", setMutationArguments{File: file}, []string{file})
				if err != nil {
					t.Fatal(err)
				}
				var notice *InterruptedMutation
				if _, err := BuildWithRecovery(vault, false, func(record *InterruptedMutation) { notice = record }, location); err != nil {
					t.Fatal(err)
				}
				if notice == nil || notice.Op != "set" {
					t.Fatalf("interruption notice = %v", notice)
				}
				assertPathAbsent(t, path.String())
			}

			result, err := Query(vault, EntrySpec{Tag: "topic"}, QueryOptions{Relations: []string{FieldQueryBacklinks}}, location)
			if err != nil {
				t.Fatalf("first query after build: %v", err)
			}
			if got := len(result.Backlinks.Value()); got != 1 {
				t.Fatalf("first query after build returned %d backlinks, want 1", got)
			}
			requireWikilinkMode(t, vault, linkmodel.WikilinkNearest, location)
		})
	}
}

func leaveHotBuildJournal(t *testing.T, dbPath string, uncommittedVersion ...int) []byte {
	t.Helper()
	cmd := testutil.ChildCommand(context.Background(), "-test.run=^TestBuildRecoversHotJournalBeforePublication$")
	cmd.Env = append(os.Environ(), "MDHOP_TEST_INTERRUPTED_SQLITE_INDEX="+dbPath)
	if len(uncommittedVersion) != 0 {
		cmd.Env = append(cmd.Env, fmt.Sprintf("MDHOP_TEST_INTERRUPTED_SQLITE_VERSION=%d", uncommittedVersion[0]))
	}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 99 {
		t.Fatalf("interrupted SQLite writer: %v\n%s", err, out)
	}
	journal := mustReadFile(t, dbPath+rollbackJournalSuffix)
	if len(journal) <= 512 || !bytes.HasPrefix(journal, []byte("\xd9\xd5\x05\xf9\x20\xa1\x63\xd7")) {
		t.Fatal("interrupted write did not leave a hot rollback journal")
	}
	if len(uncommittedVersion) != 0 {
		// SQLite may keep page one cached until commit; simulate a crash after
		// that page was written, with the real rollback journal still present.
		var version [4]byte
		binary.BigEndian.PutUint32(version[:], uint32(uncommittedVersion[0]))
		file, err := os.OpenFile(dbPath, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = file.WriteAt(version[:], 60)
		if err := errors.Join(err, file.Close()); err != nil {
			t.Fatal(err)
		}
	}
	return journal
}

func TestQueryPreservesHotRollbackJournal(t *testing.T) {
	vault := t.TempDir()
	path := filepath.Join(t.TempDir(), "index.sqlite")
	location := Locations{DBPath: path}
	for i := range 120 {
		buildTestWrite(t, vault, fmt.Sprintf("Note-%03d.md", i), "#topic\n")
	}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	entry := EntrySpec{Tag: "topic"}
	options := QueryOptions{Relations: []string{FieldQueryBacklinks}}
	before, err := Query(vault, entry, options, location)
	if err != nil {
		t.Fatal(err)
	}
	journal := leaveHotBuildJournal(t, path, indexdb.InterpretationVersion+1)
	database := mustReadFile(t, path)

	after, err := Query(vault, entry, options, location)
	if err != nil {
		t.Fatalf("query with hot rollback journal: %v", err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("query results changed after the interrupted write")
	}
	if !bytes.Equal(mustReadFile(t, path), database) ||
		!bytes.Equal(mustReadFile(t, path+rollbackJournalSuffix), journal) {
		t.Fatal("query recovered the original database")
	}
}

func TestBuildFullWithoutDatabaseWithPersistedJournal(t *testing.T) {
	vault := t.TempDir()
	location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	buildTestWrite(t, vault, "Note.md", "#topic\n")
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, location.DBPath)
	defer db.Close()
	for _, pragma := range []string{"PRAGMA journal_mode = PERSIST", "PRAGMA user_version = 901"} {
		if _, err := db.Exec(pragma); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	journal := mustReadFile(t, location.DBPath+rollbackJournalSuffix)
	if len(journal) <= 512 || journal[0] != 0 {
		t.Fatal("commit did not leave an invalidated rollback journal")
	}
	if err := os.Remove(location.DBPath); err != nil {
		t.Fatal(err)
	}
	if _, err := BuildFull(vault, location); err != nil {
		t.Fatal(err)
	}
	result, err := Query(vault, EntrySpec{Tag: "topic"}, QueryOptions{Relations: []string{FieldQueryBacklinks}}, location)
	if err != nil {
		t.Fatalf("first query after build: %v", err)
	}
	if got := len(result.Backlinks.Value()); got != 1 {
		t.Fatalf("first query after build returned %d backlinks, want 1", got)
	}
}
