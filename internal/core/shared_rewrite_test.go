package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
)

func TestUpdateRejectsExternalSaveAfterReadingSharedFile(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			for _, tc := range []struct {
				name  string
				files []string
			}{
				{"select-note", []string{"Alias.md"}},
				{"select-asset", []string{"asset.bin"}},
				{"select-hardlink", []string{"hard.bin"}},
				{"select-all", []string{"asset.bin", "Alias.md", "Note.md", "hard.bin"}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					vault, location, target := sharedRewriteTestVault(t, mode)
					if err := os.Link(target, filepath.Join(vault, "hard.bin")); err != nil {
						t.Fatal(err)
					}
					if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
						t.Fatal(err)
					}
					before := mustReadFile(t, location.DBPath)
					buildTestWrite(t, vault, "Note.md", "[pending](Pending.md)\n")
					const external = "[external](External.md)\nExternal line\n"
					externalTime := time.Unix(1234567890, 0)
					editBeforeUpdateWrite(t, func() {
						writeSharedExternalSave(t, target, external, externalTime)
					})

					_, err := runMutationUpdate(t, vault, UpdateOptions{Files: tc.files}, location)
					var conflict *mutation.ForwardRewriteConflict
					if !errors.As(err, &conflict) {
						t.Errorf("update error = %v, want a rewrite conflict", err)
					}
					if !bytes.Equal(mustReadFile(t, location.DBPath), before) {
						t.Error("update changed the index after a conflicting save")
					}
					assertSharedExternalSave(t, target, external, externalTime)
					status, err := Status(vault, location)
					want := []string{"Alias.md", "Note.md", "asset.bin", "hard.bin"}
					if err != nil || !slices.Equal(status.Modified, want) {
						t.Errorf("status = %+v, %v, want modified %v", status, err, want)
					}
					assertPathAbsent(t, location.DBPath+mutationRecordSuffix)
				})
			}
		})
	}
}

func TestSetPreservesExternalSaveAfterReadingSharedFile(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			for _, tc := range []struct {
				name    string
				content string
			}{
				{"different-content", "[external](External.md)\nExternal line\n"},
				{"published-content", "---\nstate: new\n---\n[old](Old.md)\n"},
				{"original-content", sharedRewriteOriginal},
			} {
				t.Run(tc.name, func(t *testing.T) {
					vault, location, target := sharedRewriteTestVault(t, mode)
					before := mustReadFile(t, location.DBPath)
					externalTime := time.Unix(1234567890, 0)
					var published os.FileInfo
					editBeforeUpdateWrite(t, func() {
						requireMutationRecord(t, location.DBPath)
						var err error
						published, err = os.Stat(target)
						if err != nil {
							t.Fatal(err)
						}
						writeSharedExternalSave(t, target, tc.content, externalTime)
					})

					_, err := runMutationSet(t, vault, SetOptions{File: "Alias.md", Key: "state", Value: SetScalar("new")}, location)
					var conflict *mutation.ForwardRewriteConflict
					var rollback *mutation.FailedMutationRollback
					if !errors.As(err, &conflict) || !errors.As(err, &rollback) {
						t.Errorf("set error = %v, want a rewrite conflict and failed rollback", err)
					}
					if !bytes.Equal(mustReadFile(t, location.DBPath), before) {
						t.Error("set changed the index after a conflicting save")
					}
					if info := assertSharedExternalSave(t, target, tc.content, externalTime); published == nil || !os.SameFile(info, published) {
						t.Error("set replaced the externally saved file")
					}
					status, err := Status(vault, location)
					want := []string{"Alias.md", "Note.md", "asset.bin"}
					if err != nil || !slices.Equal(status.Modified, want) {
						t.Errorf("status = %+v, %v, want modified %v", status, err, want)
					}
					if record := requireMutationRecord(t, location.DBPath); record.Op != "set" || !slices.Equal(record.Files, []string{"Alias.md"}) {
						t.Errorf("retained interruption record = %+v", record)
					}
					assertNoSetTempFiles(t, vault)
				})
			}
		})
	}
}

func TestSetPreservesExternalSaveDuringRollback(t *testing.T) {
	vault, location, target := sharedRewriteTestVault(t, linkmodel.WikilinkNearest)
	alias := filepath.Join(vault, "Alias.md")
	before := mustReadFile(t, location.DBPath)
	buildTestWrite(t, vault, "Other.md", "Independent file\n")
	const published = "---\nstate: new\n---\n[old](Old.md)\n"
	externalTime := time.Unix(1234567890, 0)
	var rollbackStarted bool
	var rollbackReads int
	editBeforeUpdateWrite(t, func() {
		retargetSetTestLink(t, alias, "Other.md")
		rollbackStarted = true
	})
	beforeRewriteRead(t, func(string) error {
		if rollbackStarted {
			rollbackReads++
			if rollbackReads == 2 {
				writeSharedExternalSave(t, target, published, externalTime)
			}
		}
		return nil
	})

	_, err := runMutationSet(t, vault, SetOptions{File: "Alias.md", Key: "state", Value: SetScalar("new")}, location)
	var conflict *mutation.ForwardRewriteConflict
	var rollback *mutation.FailedMutationRollback
	if !errors.As(err, &conflict) || !errors.As(err, &rollback) {
		t.Errorf("set error = %v, want an alias conflict and failed rollback", err)
	}
	assertSharedExternalSave(t, target, published, externalTime)
	if got := readTestFile(t, alias); got != "Independent file\n" {
		t.Errorf("externally retargeted alias = %q, want its new content", got)
	}
	if !bytes.Equal(mustReadFile(t, location.DBPath), before) {
		t.Error("set changed the index after a conflicting save")
	}
	requireMutationRecord(t, location.DBPath)
	assertNoSetTempFiles(t, vault)
}

const sharedRewriteOriginal = "---\nstate: old\n---\n[old](Old.md)\n"

func sharedRewriteTestVault(t *testing.T, mode linkmodel.WikilinkMode) (string, Locations, string) {
	t.Helper()
	vault := t.TempDir()
	location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	buildTestWrite(t, vault, "Note.md", sharedRewriteOriginal)
	for _, path := range []string{"Alias.md", "asset.bin"} {
		if err := os.Symlink("Note.md", filepath.Join(vault, path)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
		t.Fatal(err)
	}
	return vault, location, filepath.Join(vault, "Note.md")
}

func editBeforeUpdateWrite(t *testing.T, edit func()) {
	t.Helper()
	previous := ConcurrentIndexReplayPoint
	t.Cleanup(func() { ConcurrentIndexReplayPoint = previous })
	ConcurrentIndexReplayPoint = func(point string) {
		if point == "update-first-write" {
			edit()
		}
	}
}

func writeSharedExternalSave(t *testing.T, path, content string, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func assertSharedExternalSave(t *testing.T, path, content string, mtime time.Time) os.FileInfo {
	t.Helper()
	if got := readTestFile(t, path); got != content {
		t.Errorf("body = %q, want external save %q", got, content)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(mtime) {
		t.Errorf("mtime = %s, want external mtime %s", info.ModTime(), mtime)
	}
	return info
}
