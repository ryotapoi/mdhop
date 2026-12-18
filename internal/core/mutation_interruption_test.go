package core

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

const (
	interruptedMoveFrom = "old/A.md"
	interruptedMoveTo   = "new/A.md"
	interruptedMoveBody = "[A](/new/A.md)\n"
)

func TestMoveRollbackPreservesNewEntryAtSource(t *testing.T) {
	const original = "[B](./B.md)\n"
	const moved = "[B](../old/B.md)\n"
	const originalRef = "[A](/old/A.md)\n"
	for _, tc := range []struct {
		name, content, symlink string
		atRename               bool
	}{
		{name: "different-content", content: "external save\n"},
		{name: "same-as-rewrite", content: moved},
		{name: "same-as-rewrite-at-rename", content: moved, atRename: true},
		{name: "same-as-original", content: original},
		{name: "symlink", content: interruptedMoveBody, symlink: "../Ref.md"},
		{name: "dangling-symlink", symlink: "missing.md"},
		{name: "directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, interruptedMoveFrom, original)
			buildTestWrite(t, vault, "old/B.md", "B\n")
			buildTestWrite(t, vault, "Ref.md", originalRef)
			buildTestWrite(t, vault, "Other.md", originalRef)
			if _, err := buildStrict(vault); err != nil {
				t.Fatal(err)
			}
			index := dbPath(vault)
			before := mustReadFile(t, index)
			oldPath := filepath.Join(vault, interruptedMoveFrom)
			newPath := filepath.Join(vault, interruptedMoveTo)
			externalTime := time.Unix(1234567890, 0)
			var saved os.FileInfo
			primary := errors.New("transaction failed")
			saveAtSource := func() {
				var err error
				switch {
				case tc.symlink != "":
					err = os.Symlink(tc.symlink, oldPath)
				case tc.content == "":
					err = os.Mkdir(oldPath, 0o700)
				default:
					err = os.WriteFile(oldPath, []byte(tc.content), 0o600)
				}
				if err != nil {
					t.Fatal(err)
				}
				if tc.content != "" {
					if err := os.Chtimes(oldPath, externalTime, externalTime); err != nil {
						t.Fatal(err)
					}
				}
				saved, err = os.Lstat(oldPath)
				if err != nil {
					t.Fatal(err)
				}
			}
			if tc.atRename {
				rename := mutation.TestHooks.Rename
				t.Cleanup(func() { mutation.TestHooks.Rename = rename })
				mutation.TestHooks.Rename = func(from, to disk.Path) error {
					if to == disk.FromOS(oldPath) {
						saveAtSource()
					}
					return rename(from, to)
				}
			}
			exec := rewriteTxExec
			t.Cleanup(func() { rewriteTxExec = exec })
			rewriteTxExec = func(indexdb.Writer, string, ...any) (sql.Result, error) {
				assertPathAbsent(t, oldPath)
				if got := string(mustReadFile(t, newPath)); got != moved {
					t.Fatalf("destination before transaction failure = %q, want %q", got, moved)
				}
				if !tc.atRename {
					saveAtSource()
				}
				return nil, primary
			}

			_, err := runMutationMove(t, vault, MoveOptions{From: interruptedMoveFrom, To: interruptedMoveTo})
			if !errors.Is(err, primary) {
				t.Fatalf("move error = %v", err)
			}
			if !bytes.Equal(before, mustReadFile(t, index)) {
				t.Error("failed move published an index update")
			}
			info, statErr := os.Lstat(oldPath)
			if statErr != nil || !os.SameFile(info, saved) || info.Mode() != saved.Mode() {
				t.Errorf("source entry after rollback = %v, %v, want %v", info, statErr, saved)
			}
			if tc.content != "" {
				got := string(mustReadFile(t, oldPath))
				info, statErr := os.Stat(oldPath)
				if got != tc.content || statErr != nil || !info.ModTime().Equal(externalTime) {
					t.Errorf("external save after rollback = %q, %v, %v, want %q and mtime %v", got, info, statErr, tc.content, externalTime)
				}
			}
			if got, readErr := os.ReadFile(newPath); readErr != nil || string(got) != moved {
				t.Errorf("destination after rollback = %q, %v, want %q", got, readErr, moved)
			}
			if got := readVaultFile(t, vault, "Other.md"); got != originalRef {
				t.Errorf("unrelated reference after rollback = %q, want %q", got, originalRef)
			}
			var rollback *mutation.FailedMutationRollback
			if !errors.As(err, &rollback) || !strings.Contains(err.Error(), "could not move back new/A.md -> old/A.md: "+ErrAlreadyExistsOnDisk.Error()) {
				t.Errorf("move error does not report the blocked rollback: %v", err)
			}
			record := requireMutationRecord(t, index)
			if !slices.Contains(record.Files, interruptedMoveFrom) || !slices.Contains(record.Files, interruptedMoveTo) {
				t.Fatalf("mutation record paths = %v", record.Files)
			}
		})
	}
}

func TestMoveRollbackProtectsExternalEdit(t *testing.T) {
	const oldLink = "[A](/old/A.md)\n"
	const oldMovedLink = "[B](./B.md)\n"
	const newMovedLink = "[B](../old/B.md)\n"
	const externalEdit = "external edit\n"
	opts := MoveOptions{From: interruptedMoveFrom, To: interruptedMoveTo}
	for _, edited := range []string{"Ref.md", interruptedMoveTo, ""} {
		name := edited
		if name == "" {
			name = "mtime-only"
		}
		t.Run(name, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, interruptedMoveFrom, oldMovedLink)
			buildTestWrite(t, vault, "old/B.md", "B\n")
			buildTestWrite(t, vault, "Ref.md", oldLink)
			if _, err := buildStrict(vault); err != nil {
				t.Fatal(err)
			}
			index := dbPath(vault)
			before := mustReadFile(t, index)
			primaryErr := errors.New("transaction failed")
			normalExec := rewriteTxExec
			t.Cleanup(func() { rewriteTxExec = normalExec })
			editedTime := time.Unix(1234567890, 0)
			rewriteTxExec = func(_ indexdb.Writer, _ string, _ ...any) (sql.Result, error) {
				if got := readVaultFile(t, vault, interruptedMoveTo); got != newMovedLink {
					t.Fatalf("moved note before failure = %q", got)
				}
				if got := readVaultFile(t, vault, "Ref.md"); got != interruptedMoveBody {
					t.Fatalf("reference before failure = %q", got)
				}
				path := filepath.Join(vault, "Ref.md")
				if edited != "" {
					path = filepath.Join(vault, edited)
					if err := os.WriteFile(path, append(mustReadFile(t, path), externalEdit...), 0o600); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(path, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Chtimes(path, editedTime, editedTime); err != nil {
					t.Fatal(err)
				}
				return nil, primaryErr
			}

			_, err := runMutationMove(t, vault, opts)
			if !errors.Is(err, primaryErr) {
				t.Fatalf("move error = %v", err)
			}
			if !bytes.Equal(before, mustReadFile(t, index)) {
				t.Fatal("failed move published an index update")
			}
			assertPathAbsent(t, filepath.Join(vault, interruptedMoveTo))
			wantRef, wantMoved, conflict := oldLink, oldMovedLink, edited
			switch edited {
			case "Ref.md":
				wantRef = interruptedMoveBody + externalEdit
			case interruptedMoveTo:
				wantRef, wantMoved, conflict = interruptedMoveBody, newMovedLink+externalEdit, interruptedMoveFrom
			}
			if got := readVaultFile(t, vault, "Ref.md"); got != wantRef {
				t.Fatalf("reference after rollback = %q, want %q", got, wantRef)
			}
			if got := readVaultFile(t, vault, interruptedMoveFrom); got != wantMoved {
				t.Fatalf("moved note after rollback = %q, want %q", got, wantMoved)
			}
			if conflict == "" {
				assertPathAbsent(t, index+mutationRecordSuffix)
				return
			}

			assertRollbackFailureReported(t, err, primaryErr.Error(), "could not restore "+conflict+": file changed before rollback")
			info, err := os.Stat(filepath.Join(vault, conflict))
			if err != nil || info.Mode().Perm() != 0o600 || !info.ModTime().Equal(editedTime) {
				t.Fatalf("external edit attributes after rollback = %v, %v", info, err)
			}
			requireMutationRecord(t, index)
			recordBefore := mustReadFile(t, index+mutationRecordSuffix)
			_, err = runMutationMove(t, vault, opts)
			var prior *InterruptedMutation
			if !errors.As(err, &prior) || prior.Op != "move" {
				t.Fatalf("next move error = %v, want interruption notice", err)
			}
			if !bytes.Equal(before, mustReadFile(t, index)) ||
				!bytes.Equal(recordBefore, mustReadFile(t, index+mutationRecordSuffix)) ||
				readVaultFile(t, vault, "Ref.md") != wantRef ||
				readVaultFile(t, vault, interruptedMoveFrom) != wantMoved {
				t.Fatal("rejected move changed the index, interruption record, or note")
			}

			var notice *InterruptedMutation
			if _, err := BuildWithRecovery(vault, false, func(record *InterruptedMutation) { notice = record }); err != nil || notice == nil || notice.Op != "move" {
				t.Fatalf("recovery error = %v, notice = %+v", err, notice)
			}
			assertPathAbsent(t, index+mutationRecordSuffix)
			edges := queryEdges(t, vault, "Ref.md", Locations{DBPath: index})
			if len(edges) != 1 || edges[0].rawLink != strings.TrimSpace(interruptedMoveBody) || edges[0].targetType != linkmodel.NodeTypePhantom {
				t.Fatalf("index did not recover from surviving reference: %+v", edges)
			}
		})
	}
}

func TestInterruptedMove(t *testing.T) {
	opts := MoveOptions{From: interruptedMoveFrom, To: interruptedMoveTo}
	if vault := os.Getenv("MDHOP_INTERRUPTED_MOVE_VAULT"); vault != "" {
		location := Locations{DBPath: os.Getenv("MDHOP_INTERRUPTED_MOVE_INDEX")}
		normalWrite := mutation.TestHooks.Write
		mutation.TestHooks.Write = func(diskPath disk.Path, content []byte, perm os.FileMode) error {
			record := requireMutationRecord(t, location.DBPath)
			if record.Op != "move" || !slices.Equal(record.Files, []string{"Ref.md", interruptedMoveTo, interruptedMoveFrom}) {
				t.Fatalf("record before write = %+v", record)
			}
			if err := normalWrite(diskPath, content, perm); err != nil {
				return err
			}
			os.Exit(99)
			return nil
		}
		_, err := runMutationMove(t, vault, opts, location)
		t.Fatalf("expected exit during move, got %v", err)
	}
	for _, recover := range []bool{true, false} {
		name := "next-mutation"
		if recover {
			name = "notification"
		}
		t.Run(name, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, interruptedMoveFrom, "A\n")
			buildTestWrite(t, vault, "Ref.md", "[A](/old/A.md)\n")
			ref := filepath.Join(vault, "Ref.md")
			info, err := os.Stat(ref)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := buildStrict(vault); err != nil {
				t.Fatal(err)
			}
			index := dbPath(vault)
			before := mustReadFile(t, index)
			started := time.Now()
			cmd := testutil.ChildCommand(context.Background(), "-test.run=^TestInterruptedMove$")
			cmd.Env = append(os.Environ(), "MDHOP_INTERRUPTED_MOVE_VAULT="+vault, "MDHOP_INTERRUPTED_MOVE_INDEX="+index)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 99 {
				t.Fatalf("unexpected child result: %v %s", err, out)
			}
			pending := requireMutationRecord(t, index)
			var args MoveOptions
			if err := json.Unmarshal(pending.Args, &args); err != nil || args != opts ||
				pending.StartedAt.Before(started) || pending.StartedAt.After(time.Now()) {
				t.Fatalf("record args %v started %v: %v", args, pending.StartedAt, err)
			}
			recordBefore := mustReadFile(t, index+mutationRecordSuffix)
			if got := string(mustReadFile(t, ref)); got != interruptedMoveBody {
				t.Fatalf("rewritten body = %q", got)
			}
			assertPathAbsent(t, filepath.Join(vault, interruptedMoveTo))
			if !recover {
				_, err := runMutationMove(t, vault, opts)
				var record *InterruptedMutation
				if !errors.As(err, &record) || record.Op != pending.Op || !slices.Equal(record.Files, pending.Files) {
					t.Fatalf("move error = %v, want preceding mutation", err)
				}
				if !bytes.Equal(before, mustReadFile(t, index)) ||
					!bytes.Equal(recordBefore, mustReadFile(t, index+mutationRecordSuffix)) ||
					string(mustReadFile(t, ref)) != interruptedMoveBody {
					t.Fatal("rejected move changed the index, record, or vault file")
				}
				assertPathAbsent(t, filepath.Join(vault, interruptedMoveTo))
				return
			}
			if err := os.Chtimes(ref, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
			var notice *InterruptedMutation
			result, err := BuildWithRecovery(vault, false, func(record *InterruptedMutation) {
				notice = record
				if !bytes.Equal(before, mustReadFile(t, index)) ||
					!bytes.Equal(recordBefore, mustReadFile(t, index+mutationRecordSuffix)) {
					t.Fatal("index or mutation record changed before the recovery notice")
				}
			})
			if err != nil || notice == nil || notice.Op != "move" {
				t.Fatalf("build result = %v, error = %v, notice = %+v", result, err, notice)
			}
			assertPathAbsent(t, index+mutationRecordSuffix)
			edges := queryEdges(t, vault, "Ref.md", Locations{DBPath: index})
			if len(edges) != 1 || edges[0].rawLink != strings.TrimSpace(interruptedMoveBody) || edges[0].targetType != linkmodel.NodeTypePhantom {
				t.Fatalf("expected a phantom from surviving disk content, got %+v", edges)
			}
			fullPath := filepath.Join(t.TempDir(), "full.sqlite")
			full, err := buildFullStrict(vault, Locations{DBPath: fullPath})
			if err != nil {
				t.Fatal(err)
			}
			assertBuildMatchesFullResults(t, result, full, index, fullPath)
		})
	}
}

func TestInterruptedMutationRefusesAmbiguousRecovery(t *testing.T) {
	vault := t.TempDir()
	index := dbPath(vault)
	buildTestWrite(t, vault, "one/A.md", "A")
	buildTestWrite(t, vault, "Ref.md", "[[A]]")
	if _, err := buildStrict(vault); err != nil {
		t.Fatal(err)
	}
	recordPath, err := startMutationRecord(indexfs.FromLocation(disk.FromOS(index)), "add", AddOptions{Files: []string{"two/A.md"}}, []string{"Ref.md"})
	if err != nil {
		t.Fatal(err)
	}
	recordBefore, indexBefore := mustReadFile(t, recordPath.String()), mustReadFile(t, index)
	buildTestWrite(t, vault, "two/A.md", "second A")
	noticed := false
	_, err = BuildWithRecovery(vault, false, func(record *InterruptedMutation) { noticed = record.Op == "add" })
	if err == nil || !strings.Contains(err.Error(), "ambiguous link") || !noticed {
		t.Fatalf("build error = %v, noticed = %t", err, noticed)
	}
	if !bytes.Equal(indexBefore, mustReadFile(t, index)) ||
		!bytes.Equal(recordBefore, mustReadFile(t, recordPath.String())) {
		t.Fatal("failed build changed the index or mutation record")
	}
}

func TestMigrateClearsOnlyDefaultMutationRecord(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "A.md", "A")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	index := dbPath(vault)
	record, err := startMutationRecord(indexfs.FromLocation(disk.FromOS(index)), "set", setMutationArguments{File: "A.md"}, []string{"A.md"})
	if err != nil {
		t.Fatal(err)
	}
	otherIndex := filepath.Join(t.TempDir(), "other.sqlite")
	otherRecord, err := startMutationRecord(indexfs.FromLocation(disk.FromOS(otherIndex)), "set", setMutationArguments{File: "A.md"}, []string{"A.md"})
	if err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, "New.md", "new")
	if _, err := Migrate(vault); err != nil {
		t.Fatal(err)
	}
	assertPathAbsent(t, record.String())
	if _, err := os.Stat(otherRecord.String()); err != nil {
		t.Fatalf("other mutation record: %v", err)
	}
	if nodes := queryNodes(t, vault, linkmodel.NodeTypeNote, Locations{DBPath: index}); len(nodes) != 2 {
		t.Fatalf("published notes = %v", nodes)
	}
}

func TestBuildExcludesSelectedMutationResources(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "A.md", "A")
	loc := Locations{DBPath: filepath.Join(vault, "index.sqlite")}
	record, err := startMutationRecord(indexfs.FromLocation(disk.FromOS(loc.DBPath)), "set", setMutationArguments{File: "A.md"}, []string{"A.md"})
	if err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, filepath.Base(record.String())+".tmp-abandoned", "unfinished")
	buildTestWrite(t, vault, filepath.Base(record.String())+".tmp-excluded.md", "not a note")
	buildTestWrite(t, vault, "elsewhere.mutation.json", "ordinary asset")
	if _, err := BuildFull(vault, loc); err != nil {
		t.Fatal(err)
	}
	assertPathAbsent(t, record.String())
	if nodes := queryNodes(t, vault, linkmodel.NodeTypeAsset, loc); len(nodes) != 1 || nodes[0].path != "elsewhere.mutation.json" {
		t.Fatalf("indexed assets = %v", nodes)
	}
	if notes := queryNodes(t, vault, linkmodel.NodeTypeNote, loc); len(notes) != 1 || notes[0].path != "A.md" {
		t.Fatalf("indexed notes = %v", notes)
	}
}

func TestRecoveryPreservesNonMutationData(t *testing.T) {
	for _, test := range []struct {
		name    string
		recover func(string) (*BuildResult, error)
		data    string
	}{
		{"build", func(vault string) (*BuildResult, error) { return Build(vault) }, `{"project":"user data"}`},
		{"migrate", Migrate, "plain text owned by the user"},
		{"unrecognized-record", Migrate, `{"op":"move","args":{},"started_at":"2026-11-29T00:00:00Z","files":["A.md"]}`},
		{"incomplete-record", Migrate, `{"kind":"mdhop-mutation-v1","op":"move","args":{},"files":["A.md"]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, "A.md", "A")
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			index := dbPath(vault)
			path := index + mutationRecordSuffix
			if err := os.WriteFile(path, []byte(test.data), 0o600); err != nil {
				t.Fatal(err)
			}
			buildTestWrite(t, vault, "New.md", "N")
			if _, err := test.recover(vault); err != nil {
				t.Fatal(err)
			}
			if got := string(mustReadFile(t, path)); got != test.data {
				t.Fatalf("user file = %q, want %q", got, test.data)
			}
			if notes := queryNodes(t, vault, linkmodel.NodeTypeNote, Locations{DBPath: index}); len(notes) != 2 {
				t.Fatalf("published notes = %v", notes)
			}
			_, err := runMutationMove(t, vault, MoveOptions{From: "A.md", To: "B.md"})
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("mutation record path already exists: %q. Check this file and move it to another path", path)) {
				t.Fatalf("move with occupied record path = %v", err)
			}
			if got := string(mustReadFile(t, path)); got != test.data {
				t.Fatalf("move changed user file to %q", got)
			}
			if got := string(mustReadFile(t, filepath.Join(vault, "A.md"))); got != "A" {
				t.Fatalf("move changed source to %q", got)
			}
			assertPathAbsent(t, filepath.Join(vault, "B.md"))
		})
	}
}

func TestBuildPreservesFileThatReplacedMutationRecord(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "A.md", "A")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	index := dbPath(vault)
	record, err := startMutationRecord(indexfs.FromLocation(disk.FromOS(index)), "move", MoveOptions{From: "A.md", To: "B.md"}, []string{"A.md", "B.md"})
	if err != nil {
		t.Fatal(err)
	}
	const userData = "user data written while recovering"
	if _, err := BuildWithRecovery(vault, false, func(*InterruptedMutation) {
		if err := os.WriteFile(record.String(), []byte(userData), 0o600); err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if got := string(mustReadFile(t, record.String())); got != userData {
		t.Fatalf("replacement = %q", got)
	}
}

func TestMoveMutationResourceDestination(t *testing.T) {
	for _, test := range []struct {
		name        string
		destination string
		reserved    bool
	}{
		{"temporary-name", "index.sqlite.mutation.json.tmp-owned.png", true},
		{"record-name", "index.sqlite.mutation.json", true},
		{"different-spelling", "INDEX.SQLITE.MUTATION.JSON.TMP-owned.png", false},
		{"other-directory", "ordinary/index.sqlite.mutation.json.tmp-owned.png", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			vault := t.TempDir()
			const body = "[photo](photo.png)\n"
			buildTestWrite(t, vault, "photo.png", "photo")
			buildTestWrite(t, vault, "Ref.md", body)
			placement := Locations{DBPath: filepath.Join(vault, "index.sqlite")}
			if _, err := Build(vault, placement); err != nil {
				t.Fatal(err)
			}

			indexBefore := mustReadFile(t, placement.DBPath)
			opts := MoveOptions{From: "photo.png", To: test.destination}
			destination := filepath.Join(vault, opts.To)
			_, err := runMutationMove(t, vault, opts, placement)
			if test.reserved {
				if err == nil || !strings.Contains(err.Error(), "selected index resource cannot be mutated") {
					t.Fatalf("move into a reserved path = %v", err)
				}
				assertPathAbsent(t, destination)
				if !bytes.Equal(indexBefore, mustReadFile(t, placement.DBPath)) ||
					string(mustReadFile(t, filepath.Join(vault, "Ref.md"))) != body ||
					string(mustReadFile(t, filepath.Join(vault, opts.From))) != "photo" {
					t.Fatal("rejected move changed the index, source asset, or referring note")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if got := string(mustReadFile(t, destination)); got != "photo" {
					t.Fatalf("moved asset = %q", got)
				}
				assertPathAbsent(t, filepath.Join(vault, opts.From))
				bodyAfter := string(mustReadFile(t, filepath.Join(vault, "Ref.md")))
				if !strings.Contains(bodyAfter, opts.To) {
					t.Fatalf("rewritten link = %q", bodyAfter)
				}
				assertTarget := func() {
					t.Helper()
					edges := queryEdges(t, vault, "Ref.md", placement)
					if len(edges) != 1 || edges[0].targetType != linkmodel.NodeTypeAsset || edges[0].targetLabel != opts.To {
						t.Fatalf("link does not target moved asset: %v", edges)
					}
				}
				assertTarget()
				for _, rebuild := range []func(string, ...Locations) (*BuildResult, error){Build, BuildFull} {
					if _, err := rebuild(vault, placement); err != nil {
						t.Fatal(err)
					}
					assertTarget()
				}
			}
			assertPathAbsent(t, placement.DBPath+mutationRecordSuffix)
		})
	}
}

func requireMutationRecord(t *testing.T, index string) InterruptedMutation {
	t.Helper()
	var record InterruptedMutation
	if err := json.Unmarshal(mustReadFile(t, index+mutationRecordSuffix), &record); err != nil {
		t.Fatal(err)
	}
	return record
}

func assertPathAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("expected no %s: %v", path, err)
	}
}
