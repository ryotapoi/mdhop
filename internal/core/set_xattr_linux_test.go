package core

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ryotapoi/mdhop/internal/indexdb"

	"golang.org/x/sys/unix"
)

const testPlatformReasonSetXattrLinux = "the fixture uses Linux user.* extended attributes and Linux xattr syscalls"

func TestSetPreservesLinuxUserXattrs(t *testing.T) {
	const original = "---\nstatus: draft\n---\nNote\n"
	const edited = "---\nstatus: ready\n---\nNote\n"
	attrs := []struct {
		name  string
		value []byte
	}{
		{name: "user.mdhop-test-binary", value: []byte{0x00, 0xff, 0x10}},
		{name: "user.mdhop-test-empty"},
	}
	for _, fixture := range []struct {
		name     string
		rollback bool
	}{
		{name: "publish"},
		{name: "rollback", rollback: true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			vault := t.TempDir()
			note := filepath.Join(vault, "Note.md")
			buildTestWrite(t, vault, "Note.md", original)
			for _, attr := range attrs {
				if err := unix.Setxattr(note, attr.name, attr.value, 0); err != nil {
					t.Fatalf("set fixture attribute %s: %v", attr.name, err)
				}
			}
			assertAttrs := func() {
				t.Helper()
				for _, attr := range attrs {
					got := make([]byte, len(attr.value)+1)
					n, err := unix.Getxattr(note, attr.name, got)
					if err != nil {
						t.Errorf("get attribute %s: %v", attr.name, err)
					} else if !slices.Equal(got[:n], attr.value) {
						t.Errorf("attribute %s = %x, want %x", attr.name, got[:n], attr.value)
					}
				}
			}
			assertAttrs()
			index := filepath.Join(t.TempDir(), "index.sqlite")
			location := Locations{DBPath: index}
			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			indexBefore := mustReadFile(t, index)
			want, wantErr := edited, error(nil)
			if fixture.rollback {
				want, wantErr = original, errors.New("index update blocked")
				normalUpdate := setUpdate
				t.Cleanup(func() { setUpdate = normalUpdate })
				setUpdate = func(_ string, _ UpdateOptions, _ *indexdb.MutationWriter, _ *UpdateResult, _ *updateNoteSnapshot, _ ...Locations) (updateIndexWrite, error) {
					if got := readTestFile(t, note); got != edited {
						t.Fatalf("published content = %q, want %q", got, edited)
					}
					assertAttrs()
					return nil, wantErr
				}
			}
			if _, err := runMutationSet(t, vault, SetOptions{File: "Note.md", Key: "status", Value: SetScalar("ready")}, location); !errors.Is(err, wantErr) {
				t.Fatalf("set error = %v, want %v", err, wantErr)
			}
			if got := readTestFile(t, note); got != want {
				t.Fatalf("note = %q, want %q", got, want)
			}
			assertAttrs()
			if fixture.rollback && !slices.Equal(indexBefore, mustReadFile(t, index)) {
				t.Error("failed set changed the index")
			}
			assertPathAbsent(t, index+mutationRecordSuffix)
			assertNoSetTempFiles(t, vault)
		})
	}
}
