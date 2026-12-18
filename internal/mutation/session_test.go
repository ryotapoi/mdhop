package mutation

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"

	_ "modernc.org/sqlite"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func testPlacement() LockPlacement {
	return LockPlacement{CheckNew: func() error { return nil }, CheckLocked: func(os.FileInfo) error { return nil }}
}

func TestZeroIndexWritePolicyRejectsInterruptedMutation(t *testing.T) {
	vault := disk.FromOS(t.TempDir())
	index := indexfs.FromLocation(disk.Join(vault, "index.sqlite"))
	if _, err := StartMutationRecord(index, "move", struct{}{}, []string{"Note.md"}); err != nil {
		t.Fatal(err)
	}
	called := false
	err := WithIndexMutation(vault, index, index.WithSuffix(".lock"), testPlacement(), func() (struct{}, error) {
		called = true
		return struct{}{}, nil
	}, func(*Session[struct{}]) error {
		called = true
		return nil
	})
	var record *InterruptedMutation
	if called || !errors.As(err, &record) {
		t.Fatalf("callback called = %v, error = %v", called, err)
	}
}

func TestSessionOwnsOnePreparedExecution(t *testing.T) {
	vault := disk.FromOS(t.TempDir())
	index := indexfs.FromLocation(disk.Join(vault, "index.sqlite"))
	db := openMutationFixture(t, index)

	path := disk.Join(vault, "Note.md")
	if err := os.WriteFile(path.String(), []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := disk.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	draft := []byte("after")
	candidate := Rewrite{Path: vaultpath.Normalize("Note.md"), FullPath: path, Original: []byte("before"), Content: draft, Info: info}
	update := IndexUpdate{Write: func(*indexdb.MutationTx, map[int64]os.FileInfo) error { return nil }}
	if _, err := NewPlan("add", struct{}{}, nil, []Rewrite{{Info: info}}, nil, nil, update); err == nil {
		t.Fatal("unprepared content accepted")
	}
	if _, err := NewPlan("add", struct{}{}, nil, []Rewrite{{Info: info, Content: []byte{}}}, nil, nil, update); err != nil {
		t.Fatalf("empty content rejected: %v", err)
	}

	plan, err := NewPlan("add", struct{}{}, nil, []Rewrite{candidate}, nil, nil, update)
	if err != nil {
		t.Fatal(err)
	}
	draft[0] = 'B'
	var expired Session[struct{}]
	var prepared Prepared
	err = WithIndexMutation(vault, index, index.WithSuffix(".lock"), testPlacement(), func() (struct{}, error) { return struct{}{}, nil },
		func(session *Session[struct{}]) error {
			copy := *session
			expired = copy
			var err error
			prepared, err = session.Prepare(plan, db, AttestLinkMeaning(plan, db))
			if err != nil {
				return err
			}
			if err := session.Execute(prepared); err != nil {
				return err
			}
			if err := copy.Execute(prepared); err == nil || !strings.Contains(err.Error(), "twice") {
				t.Fatalf("copied session allowed a second execution: %v", err)
			}
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if err := expired.Execute(prepared); !errors.Is(err, errInactiveSession) {
		t.Fatalf("expired Execute = %v", err)
	}
	if err := new(Session[struct{}]).Execute(prepared); !errors.Is(err, errInactiveSession) {
		t.Fatalf("zero Execute = %v", err)
	}
	if content, err := os.ReadFile(path.String()); err != nil || string(content) != "after" {
		t.Fatalf("saved content = %q, %v", content, err)
	}
}

func TestScanSessionUsesPreparedInputsOnce(t *testing.T) {
	vault := t.TempDir()
	path := filepath.Join(vault, "Note.md")
	if err := os.WriteFile(path, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var expired ScanSession
	var rewrite ScanRewrite
	err = WithScan(disk.FromOS(vault), func(session *ScanSession) error {
		selected := vaultpath.Normalize("Note.md")
		if err := session.Prepare([]vaultpath.Path{selected}); err != nil {
			return err
		}
		if _, err := session.Input(vaultpath.Normalize("Other.md")); err == nil {
			t.Fatal("out-of-set input accepted")
		}
		input, err := session.Input(selected)
		if err != nil {
			return err
		}
		if _, err := session.Rewrite(input, disk.Join(disk.FromOS(vault), "Other.md"), nil, []byte("wrong"), info); err == nil {
			t.Fatal("disk path substituted for prepared input")
		}
		rewrite, err = session.Rewrite(input, disk.FromOS(path), []byte("before"), []byte("after"), info)
		if err != nil {
			return err
		}
		expired = *session
		if err := session.Execute([]ScanRewrite{rewrite}); err != nil {
			return err
		}
		if err := expired.Execute([]ScanRewrite{rewrite}); err == nil {
			t.Fatal("copied scan session executed twice")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := expired.Execute([]ScanRewrite{rewrite}); !errors.Is(err, errInactiveSession) {
		t.Fatalf("expired scan executed: %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "after" {
		t.Fatalf("saved content = %q, %v", content, err)
	}
}

func TestPlanRequiresCheckedLinkMeaningForItsPlanAndIndex(t *testing.T) {
	vault := disk.FromOS(t.TempDir())
	index := indexfs.FromLocation(disk.Join(vault, "index.sqlite"))
	db := openMutationFixture(t, index)

	update := IndexUpdate{Write: func(*indexdb.MutationTx, map[int64]os.FileInfo) error {
		t.Fatal("index write")
		return nil
	}}
	plan, err := NewPlan("add", struct{}{}, []string{"Note.md"}, nil, nil, nil, update)
	if err != nil {
		t.Fatal(err)
	}
	otherPlan, err := NewPlan("add", struct{}{}, []string{"Other.md"}, nil, nil, nil, update)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name    string
		meaning CheckedLinkMeaning
	}{
		{"unchecked", CheckedLinkMeaning{}},
		{"different plan for the same operation and index", AttestLinkMeaning(otherPlan, db)},
		{"different index", AttestLinkMeaning(plan, new(indexdb.MutationWriter))},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := WithIndexMutation(vault, index, index.WithSuffix(".lock"), testPlacement(), func() (struct{}, error) { return struct{}{}, nil },
				func(session *Session[struct{}]) error {
					_, err := session.Prepare(plan, db, test.meaning)
					return err
				})
			if err == nil || !strings.Contains(err.Error(), "requires link meaning validation") {
				t.Fatalf("Prepare = %v", err)
			}
			if _, err := disk.Lstat(index.WithSuffix(RecordSuffix).Disk()); !os.IsNotExist(err) {
				t.Fatalf("unexpected record: %v", err)
			}
		})
	}
}

func TestRecoveryWritersRejectSideEffectsOutsideTheirLock(t *testing.T) {
	vault := disk.FromOS(t.TempDir())
	config := disk.Join(vault, "mdhop.toml")
	legacy := disk.Join(vault, "mdhop.yaml")
	index := indexfs.FromLocation(disk.Join(vault, "index.sqlite"))
	for _, path := range []disk.Path{config, legacy} {
		if err := os.WriteFile(path.String(), []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	recordPath, err := StartMutationRecord(index, "set", struct{}{}, []string{"Note.md"})
	if err != nil {
		t.Fatal(err)
	}
	migration, err := BeginMigrateWriter(index, index.WithSuffix(".lock"), testPlacement(), config, legacy, disk.Path{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	migrationCopy := *migration
	migration.Close()
	build, err := BeginBuildWriter(index, index.WithSuffix(".lock"), testPlacement(), nil)
	if err != nil {
		t.Fatal(err)
	}
	buildCopy := *build
	build.Close()
	for _, writer := range []*MigrationWriter{new(MigrationWriter), migration, &migrationCopy} {
		for _, run := range []func() error{
			func() error { return writer.WriteConfig(0o600, []byte("replaced")) },
			func() error { return writer.RollbackConfig(nil) },
			writer.CleanupLegacy,
			func() error { return writer.ClearInterruption(nil) },
		} {
			if err := run(); !errors.Is(err, errInactiveSession) {
				t.Fatalf("inactive migration writer: %v", err)
			}
		}
	}
	for _, writer := range []*RecoveringIndexWriter{new(RecoveringIndexWriter), build, &buildCopy} {
		if err := writer.ClearInterruption(nil); !errors.Is(err, errInactiveSession) {
			t.Fatalf("inactive build writer: %v", err)
		}
	}
	for _, path := range []disk.Path{config, legacy} {
		content, err := disk.ReadFile(path)
		if err != nil || string(content) != "original" {
			t.Fatalf("%s = %q, %v", path, content, err)
		}
	}
	if _, err := disk.Lstat(recordPath.Disk()); err != nil {
		t.Fatalf("interruption record changed: %v", err)
	}
}

func openMutationFixture(t *testing.T, index indexfs.Path) *indexdb.MutationWriter {
	t.Helper()
	writer, err := indexdb.StageBuild(index, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Discard()
	if err := writer.InitSchema(linkmodel.WikilinkNearest); err != nil {
		t.Fatal(err)
	}
	if err := writer.CloseDatabase(); err != nil {
		t.Fatal(err)
	}
	if err := writer.Publish(index); err != nil {
		t.Fatal(err)
	}
	db, err := indexdb.OpenMutation(index, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
