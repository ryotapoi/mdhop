package core

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPlanAddPreservesWALIndexFiles(t *testing.T) {
	vault, indexDir := t.TempDir(), t.TempDir()
	location := Locations{DBPath: filepath.Join(indexDir, "index.sqlite")}
	buildTestWrite(t, vault, "Source.md", "[[New]]\n")
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, "New.md", "")
	db := openTestDB(t, location.DBPath)
	var mode string
	if err := db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil || mode != "wal" {
		db.Close()
		t.Fatalf("journal mode = %q, %v", mode, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	assertPathAbsent(t, location.DBPath+"-wal")
	assertPathAbsent(t, location.DBPath+"-shm")

	opts := AddOptions{Files: []string{"New.md"}}
	result, err := PlanAdd(vault, opts, location)
	if err != nil || !reflect.DeepEqual(result.Promoted, []string{"New.md"}) {
		t.Fatalf("plan = %+v, %v", result, err)
	}
	assertPathAbsent(t, location.DBPath+"-wal")
	assertPathAbsent(t, location.DBPath+"-shm")

	db = openTestDB(t, location.DBPath)
	defer db.Close()
	if _, err := db.Exec("DELETE FROM edges"); err != nil {
		t.Fatal(err)
	}
	walPath := location.DBPath + "-wal"
	wal, err := os.Stat(walPath)
	if err != nil || wal.Size() == 0 {
		t.Fatalf("pending WAL = %v, %v", wal, err)
	}
	result, err = PlanAdd(vault, opts, location)
	if err != nil || len(result.Promoted) != 0 {
		t.Fatalf("plan with pending WAL = %+v, %v", result, err)
	}

	detached := Locations{DBPath: filepath.Join(t.TempDir(), "detached.sqlite")}
	for _, suffix := range []string{"", "-wal"} {
		if err := os.WriteFile(detached.DBPath+suffix, mustReadFile(t, location.DBPath+suffix), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result, err = PlanAdd(vault, opts, detached)
	if err != nil || len(result.Promoted) != 0 {
		t.Fatalf("plan with detached WAL = %+v, %v", result, err)
	}
	assertPathAbsent(t, detached.DBPath+"-shm")
	applied, err := runMutationWithoutOracle(t, "The WAL deliberately removes indexed edges without editing their source files.", func() (*AddResult, error) { return Add(vault, opts, detached) })
	if err != nil || !reflect.DeepEqual(result.Added, applied.Added) || len(applied.Promoted) != 0 {
		t.Fatalf("add with detached WAL = %+v, %v, plan = %+v", applied, err, result)
	}
}

func TestPlanAddPreservesHotRollbackJournal(t *testing.T) {
	vault, indexDir := t.TempDir(), t.TempDir()
	location := Locations{DBPath: filepath.Join(indexDir, "index.sqlite")}
	for i := range 120 {
		buildTestWrite(t, vault, fmt.Sprintf("Note-%03d.md", i), "[[New]] #topic\n")
	}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	journal := leaveHotBuildJournal(t, location.DBPath)
	original := mustReadFile(t, location.DBPath)
	const added = "New.md"
	buildTestWrite(t, vault, added, "# New\n")

	opts := AddOptions{Files: []string{added}}
	planned, err := PlanAdd(vault, opts, location)
	if err != nil {
		t.Fatalf("plan with hot rollback journal: %v", err)
	}
	if !bytes.Equal(mustReadFile(t, location.DBPath), original) ||
		!bytes.Equal(mustReadFile(t, location.DBPath+rollbackJournalSuffix), journal) {
		t.Fatal("planning recovered the original database")
	}

	applied, err := runMutationWithoutOracle(t, "A hot journal requires recovery by the mutation itself before the index can be read.", func() (*AddResult, error) {
		return Add(vault, opts, location)
	})
	if err != nil {
		t.Fatalf("add with hot rollback journal: %v", err)
	}
	if !reflect.DeepEqual(planned.Added, []string{added}) ||
		!reflect.DeepEqual(planned.Promoted, []string{added}) ||
		!reflect.DeepEqual(planned.Added, applied.Added) ||
		!reflect.DeepEqual(planned.Promoted, applied.Promoted) ||
		!reflect.DeepEqual(planned.Rewritten, applied.Rewritten) ||
		len(planned.Retargeted) != 0 {
		t.Fatalf("plan = %+v, add = %+v", planned, applied)
	}
	assertPathAbsent(t, location.DBPath+rollbackJournalSuffix)
}

func TestPlanAddDoesNotStageInsideProtectedDirectories(t *testing.T) {
	root := t.TempDir()
	vault := filepath.Join(root, "VaultName")
	published := filepath.Join(root, "PublishedIndex")
	selected := filepath.Join(root, "SelectedIndex")
	dirs := []string{vault, published, selected}
	for _, dir := range dirs {
		if err := os.MkdirAll(filepath.Join(dir, "temp"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	location := Locations{DBPath: filepath.Join(published, "index.sqlite")}
	buildTestWrite(t, vault, "Ref.md", "[[New]]\n")
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, location.DBPath)
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(selected, "index.sqlite")
	if err := os.Symlink(location.DBPath, alias); err != nil {
		t.Fatal(err)
	}
	location.DBPath = alias
	buildTestWrite(t, vault, "New.md", "# New\n")

	opts := AddOptions{Files: []string{"New.md"}}
	want := []string{"New.md"}
	for _, dir := range dirs {
		alternate := filepath.Join(root, strings.ToLower(filepath.Base(dir)))
		for _, tc := range []struct {
			name string
			temp string
			real string
		}{
			{"exact", dir, dir},
			{"case alias", alternate, dir},
			{"descendant of case alias", filepath.Join(alternate, "temp"), filepath.Join(dir, "temp")},
		} {
			t.Run(filepath.Base(dir)+"/"+tc.name, func(t *testing.T) {
				if _, err := os.Stat(tc.temp); os.IsNotExist(err) && tc.temp != tc.real {
					t.Skip("case-sensitive filesystem")
				} else if err != nil {
					t.Fatal(err)
				}
				t.Setenv("TMPDIR", tc.temp)
				stamp := time.Unix(1700000000, 0)
				if err := os.Chtimes(tc.real, stamp, stamp); err != nil {
					t.Fatal(err)
				}

				plan, err := PlanAdd(vault, opts, location)
				if err != nil || !reflect.DeepEqual(plan.Added, want) || !reflect.DeepEqual(plan.Promoted, want) ||
					len(plan.Rewritten) != 0 || len(plan.Retargeted) != 0 {
					t.Fatalf("plan = %+v, %v", plan, err)
				}
				if info, err := os.Stat(tc.real); err != nil || !info.ModTime().Equal(stamp) {
					t.Errorf("temporary path %q modified protected directory %q: %v, %v", tc.temp, tc.real, info, err)
				}
			})
		}
	}
	applied, err := runMutationAdd(t, vault, opts, location)
	if err != nil || !reflect.DeepEqual(applied.Added, want) || !reflect.DeepEqual(applied.Promoted, want) ||
		len(applied.Rewritten) != 0 {
		t.Fatalf("add = %+v, %v", applied, err)
	}
}
