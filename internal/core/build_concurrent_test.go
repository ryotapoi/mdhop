package core

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
)

func assertNoBuildTemps(t *testing.T, vault string) {
	t.Helper()
	paths, err := filepath.Glob(dbPath(vault) + ".tmp-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 0 {
		t.Fatalf("build left temporary resources: %v", paths)
	}
}

func prepareBuildSnapshot(t *testing.T, destination, owner string) *preparedBuild {
	t.Helper()
	vault := t.TempDir()
	for i := 0; i < 100; i++ {
		name := fmt.Sprintf("%s-%03d.md", owner, i)
		content := fmt.Sprintf("---\nowner: %s\n---\n[[%s-%03d]]\n", owner, owner, (i+1)%100)
		if err := os.WriteFile(filepath.Join(vault, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	inputs, err := collectBuildInputs(disk.FromOS(vault), testIndexFiles(t, destination, false), "", buildWikilinkMode{}, Locations{DBPath: destination})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareBuild(inputs)
	if err != nil {
		t.Fatal(err)
	}
	return prepared
}

func changePreparedBuildInput(t *testing.T, prepared *preparedBuild) {
	t.Helper()
	path := filepath.Join(prepared.inputs.root.String(), prepared.notes[0].path.String())
	if err := os.WriteFile(path, []byte("changed after preparation"), 0600); err != nil {
		t.Fatal(err)
	}
}

func assertBuildSnapshot(t *testing.T, vault string, owners ...string) {
	t.Helper()
	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	var integrity string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity = %q, error %v", integrity, err)
	}
	result, err := Search(vault, SearchOptions{Fields: []string{"meta", FieldOutgoingCount}})
	if err != nil || result.Total != 100 || len(result.Items) != 100 {
		t.Fatalf("snapshot = %+v, error %v, want 100 notes", result, err)
	}
	first := result.Items[0].Meta
	if len(first) != 1 || first[0].Key != "owner" || !slices.Contains(owners, first[0].Value) {
		t.Fatalf("snapshot owner = %+v, want one of %v", first, owners)
	}
	owner := first[0].Value
	for _, item := range result.Items {
		if !strings.HasPrefix(item.Node.Path, owner+"-") || item.OutgoingCount != 1 || !slices.Equal(item.Meta, first) {
			t.Fatalf("mixed snapshot row %+v for owner %q", item, owner)
		}
	}
	if count := countEdges(t, vault); count != 100 {
		t.Fatalf("index has %d edges, want 100", count)
	}
	var storedMetaCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM meta").Scan(&storedMetaCount); err != nil || storedMetaCount != 100 {
		t.Fatalf("stored meta rows = %d, error %v; want 100", storedMetaCount, err)
	}
	var dangling int
	if err := db.QueryRow(`SELECT COUNT(*) FROM edges e
		LEFT JOIN nodes s ON s.id=e.source_id LEFT JOIN nodes d ON d.id=e.target_id
		WHERE s.id IS NULL OR d.id IS NULL`).Scan(&dangling); err != nil || dangling != 0 {
		t.Fatalf("dangling edges = %d, error %v", dangling, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM meta m LEFT JOIN nodes n ON n.id=m.node_id
		WHERE n.id IS NULL`).Scan(&dangling); err != nil || dangling != 0 {
		t.Fatalf("dangling meta = %d, error %v", dangling, err)
	}
}

func TestBuildConcurrentSnapshots(t *testing.T) {
	for _, failing := range []bool{false, true} {
		t.Run(fmt.Sprintf("failing=%v", failing), func(t *testing.T) {
			vault := t.TempDir()
			if _, err := ensureDataDir(vault); err != nil {
				t.Fatal(err)
			}
			if _, err := buildPrepared(prepareBuildSnapshot(t, dbPath(vault), "existing")); err != nil {
				t.Fatal(err)
			}
			first := prepareBuildSnapshot(t, dbPath(vault), "first")
			second := prepareBuildSnapshot(t, dbPath(vault), "second")
			if failing {
				changePreparedBuildInput(t, second)
			}
			start := make(chan struct{})
			results := make(chan error, 2)
			for _, prepared := range []*preparedBuild{first, second} {
				go func(p *preparedBuild) {
					<-start
					_, err := buildPrepared(p)
					results <- err
				}(prepared)
			}
			close(start)
			completed := []error{<-results, <-results}
			failures := 0
			for _, err := range completed {
				if err != nil {
					if !failing || !strings.Contains(err.Error(), "build input changed") {
						t.Fatalf("unexpected build failure: %v", err)
					}
					failures++
				}
			}
			if failing && failures != 1 {
				t.Fatalf("failures = %d, want 1", failures)
			}
			if failing {
				assertBuildSnapshot(t, vault, "first")
			} else {
				assertBuildSnapshot(t, vault, "first", "second")
			}
			assertNoBuildTemps(t, vault)
		})
	}
}

func TestBuildPreparedFailurePreservesIndexAndForeignTemp(t *testing.T) {
	vault := t.TempDir()
	if _, err := ensureDataDir(vault); err != nil {
		t.Fatal(err)
	}
	if _, err := buildPrepared(prepareBuildSnapshot(t, dbPath(vault), "existing")); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(dbPath(vault))
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := os.CreateTemp(filepath.Dir(dbPath(vault)), dbFileName+".tmp-*")
	if err != nil {
		t.Fatal(err)
	}
	defer foreign.Close()
	defer os.Remove(foreign.Name())
	if _, err := foreign.WriteString("other build"); err != nil {
		t.Fatal(err)
	}
	prepared := prepareBuildSnapshot(t, dbPath(vault), "failed")
	changePreparedBuildInput(t, prepared)
	if _, err := buildPrepared(prepared); err == nil || !strings.Contains(err.Error(), "build input changed") {
		t.Fatalf("build error = %v, want build input changed", err)
	}
	after, err := os.ReadFile(dbPath(vault))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("index changed after failed DB construction, error %v", err)
	}
	if got, err := os.ReadFile(foreign.Name()); err != nil || string(got) != "other build" {
		t.Fatalf("foreign temp = %q, error %v", got, err)
	}
	paths, err := filepath.Glob(dbPath(vault) + ".tmp-*")
	if err != nil || len(paths) != 1 || paths[0] != foreign.Name() {
		t.Fatalf("remaining temp paths = %v, error %v; want only foreign temp", paths, err)
	}
	assertBuildSnapshot(t, vault, "existing")
}

func TestBuildPublishFailureCleansPrivateTemp(t *testing.T) {
	vault := t.TempDir()
	if _, err := ensureDataDir(vault); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(dbPath(vault), "keep")
	t.Cleanup(func() { ConcurrentIndexReplayPoint = nil })
	ConcurrentIndexReplayPoint = func(point string) {
		if point != "before-rename" {
			return
		}
		if err := os.Mkdir(dbPath(vault), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sentinel, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, err := buildPrepared(prepareBuildSnapshot(t, dbPath(vault), "failed"))
	var pathErr *os.LinkError
	if !errors.As(err, &pathErr) || pathErr.Op != "rename" {
		t.Fatalf("build error = %v, want rename failure", err)
	}
	if got, err := os.ReadFile(sentinel); err != nil || string(got) != "keep" {
		t.Fatalf("publish destination changed: %q, error %v", got, err)
	}
	assertNoBuildTemps(t, vault)
}
