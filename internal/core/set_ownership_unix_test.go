//go:build !windows

package core

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/ryotapoi/mdhop/internal/indexdb"
)

const testPlatformReasonSetOwnershipUnix = "the fixture checks Unix UID/GID and chown semantics"

func TestSetPreservesOwnership(t *testing.T) {
	const original = "---\nstatus: draft\n---\nNote\n"
	const edited = "---\nstatus: ready\n---\nNote\n"
	for _, rollback := range []bool{false, true} {
		name := "publish"
		if rollback {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			vault := t.TempDir()
			path := filepath.Join(vault, "Note.md")
			buildTestWrite(t, vault, "Note.md", original)
			initial, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			parent, err := os.Stat(vault)
			if err != nil {
				t.Fatal(err)
			}
			newFileGroup := initial.Sys().(*syscall.Stat_t).Gid
			parentGroup := parent.Sys().(*syscall.Stat_t).Gid
			groups, err := os.Getgroups()
			if err != nil {
				t.Fatal(err)
			}
			if os.Geteuid() == 0 {
				groups = append(groups, int(newFileGroup)+1, int(newFileGroup)+2)
			}
			changedGroup := false
			for _, gid := range groups {
				if gid != int(parentGroup) && gid != int(newFileGroup) && os.Chown(path, -1, gid) == nil {
					changedGroup = true
					break
				}
			}
			if !changedGroup {
				t.Skip("test credentials cannot set a file group different from its parent's")
			}
			if err := os.Chmod(path, 0o660); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			identity := info.Sys().(*syscall.Stat_t)
			assertAccess := func() {
				t.Helper()
				got, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				actual := got.Sys().(*syscall.Stat_t)
				if actual.Uid != identity.Uid || actual.Gid != identity.Gid || got.Mode().Perm() != 0o660 {
					t.Fatalf("access after set = (%d,%d,%#o), want (%d,%d,0660)",
						actual.Uid, actual.Gid, got.Mode().Perm(), identity.Uid, identity.Gid)
				}
			}

			index := filepath.Join(t.TempDir(), "index.sqlite")
			location := Locations{DBPath: index}
			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			before := mustReadFile(t, index)

			want, wantErr := edited, error(nil)
			if rollback {
				want, wantErr = original, errors.New("index update blocked")
				normalUpdate := setUpdate
				t.Cleanup(func() { setUpdate = normalUpdate })
				setUpdate = func(_ string, _ UpdateOptions, _ *indexdb.MutationWriter, _ *UpdateResult, _ *updateNoteSnapshot, _ ...Locations) (updateIndexWrite, error) {
					if got := readTestFile(t, path); got != edited {
						t.Fatalf("published content = %q, want %q", got, edited)
					}
					return nil, wantErr
				}
			}
			_, err = runMutationSet(t, vault, SetOptions{File: "Note.md", Key: "status", Value: SetScalar("ready")}, location)
			if !errors.Is(err, wantErr) {
				t.Fatalf("set error = %v, want %v", err, wantErr)
			}
			assertAccess()
			if got := readTestFile(t, path); got != want {
				t.Fatalf("file = %q, want %q", got, want)
			}
			if rollback && !slices.Equal(before, mustReadFile(t, index)) {
				t.Fatal("failed set changed the index")
			}
			assertPathAbsent(t, index+mutationRecordSuffix)
			assertNoSetTempFiles(t, vault)
		})
	}
}
