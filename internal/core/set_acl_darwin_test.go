package core

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/testutil"
)

const testPlatformReasonSetAclDarwin = "the fixture exercises macOS deny-delete ACLs and Finder extended attributes"

func TestSetCleansTemporaryFileWithDenyDeleteACL(t *testing.T) {
	const vaultEnv = "MDHOP_TEST_SET_INHERITED_ACL_VAULT"
	const indexEnv = "MDHOP_TEST_SET_INHERITED_ACL_INDEX"
	const limit = 512
	options := SetOptions{File: "Note.md", Key: "status", Value: SetScalar("ready")}
	if vault := os.Getenv(vaultEnv); vault != "" {
		signal.Ignore(syscall.SIGXFSZ)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: limit, Max: limit}); err != nil {
			t.Fatal(err)
		}
		_, err := runMutationSet(t, vault, options, Locations{DBPath: os.Getenv(indexEnv)})
		var writeErr *os.PathError
		if !errors.Is(err, syscall.EFBIG) || !errors.As(err, &writeErr) || writeErr.Op != "write" ||
			!strings.HasPrefix(filepath.Base(writeErr.Path), ".mdhop-set-") {
			t.Fatalf("set error = %v, want file-size limit during temporary-file write", err)
		}
		t.Logf("set error: %v", err)
		return
	}

	for _, fixture := range []struct {
		name, inheritedRights string
	}{
		{name: "inherited", inheritedRights: "delete"},
		{name: "inherited-read-and-delete", inheritedRights: "read,delete"},
		{name: "explicit"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			inherited := fixture.inheritedRights != ""
			vault := t.TempDir()
			path := filepath.Join(vault, options.File)
			original := "---\nstatus: draft\n---\nNote\n"
			if inherited {
				original += strings.Repeat("Original body\n", 1024)
			}
			buildTestWrite(t, vault, options.File, original)
			if err := os.Chmod(path, 0o640); err != nil {
				t.Fatal(err)
			}

			aclPath, entry := path, "group:everyone deny delete"
			if inherited {
				aclPath, entry = vault, "group:everyone deny "+fixture.inheritedRights+",file_inherit,only_inherit"
			}
			if output, err := exec.Command("/bin/chmod", "+a", entry, aclPath).CombinedOutput(); err != nil {
				t.Fatalf("create %s ACL: %v, %s", fixture.name, err, output)
			}
			t.Cleanup(func() {
				if output, err := exec.Command("/bin/chmod", "-N", aclPath).CombinedOutput(); err != nil {
					t.Errorf("remove fixture ACL: %v, %s", err, output)
				}
			})
			originalACL := readSetTestACL(t, path)
			parentACL := readSetTestACL(t, vault)
			index := filepath.Join(t.TempDir(), "index.sqlite")
			location := Locations{DBPath: index}
			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			indexBefore := mustReadFile(t, index)

			if inherited {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				cmd := testutil.ChildCommand(ctx, "-test.run=^TestSetCleansTemporaryFileWithDenyDeleteACL$", "-test.v")
				cmd.Env = append(os.Environ(), vaultEnv+"="+vault, indexEnv+"="+index)
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("set child failed: %v\n%s", err, output)
				} else {
					t.Logf("%s", output)
				}
			} else {
				_, err := runMutationSet(t, vault, options, location)
				var renameErr *os.LinkError
				if !errors.Is(err, os.ErrPermission) || !errors.As(err, &renameErr) ||
					renameErr.Op != "rename" || filepath.Base(renameErr.New) != options.File ||
					!strings.HasPrefix(filepath.Base(renameErr.Old), ".mdhop-set-") {
					t.Fatalf("set error = %v, want permission denied while renaming over %s", err, path)
				}
				t.Logf("set error: %v", err)
			}

			if got := readTestFile(t, path); got != original {
				t.Error("failed set changed the original note")
			}
			if got := readSetTestACL(t, path); got != originalACL {
				t.Errorf("failed set changed the original ACL from %q to %q", originalACL, got)
			}
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
				t.Errorf("mode after failed set = %v, error %v", info, err)
			}
			if got := readSetTestACL(t, vault); got != parentACL {
				t.Errorf("failed set changed the parent ACL from %q to %q", parentACL, got)
			}
			if !slices.Equal(indexBefore, mustReadFile(t, index)) {
				t.Error("failed set changed the index")
			}
			if _, err := os.Stat(index + mutationRecordSuffix); !os.IsNotExist(err) {
				t.Errorf("mutation record was not removed: %v", err)
			}
			leftovers, err := filepath.Glob(filepath.Join(vault, ".mdhop-set-*"))
			if err != nil {
				t.Fatal(err)
			}
			for _, leftover := range leftovers {
				info, statErr := os.Stat(leftover)
				if statErr != nil {
					t.Fatal(statErr)
				}
				acl := readSetTestACL(t, leftover)
				if output, err := exec.Command("/bin/chmod", "-N", leftover).CombinedOutput(); err != nil {
					t.Errorf("remove leaked fixture ACL: %v, %s", err, output)
				}
				t.Errorf("failed set left %s (%d bytes) with ACL %q", leftover, info.Size(), acl)
			}
		})
	}
}

func TestSetPreservesACLAndFinderTags(t *testing.T) {
	const original = "---\nstatus: draft\n---\nNote\n"
	const edited = "---\nstatus: ready\n---\nNote\n"
	const tagsAttribute = "com.apple.metadata:_kMDItemUserTags"
	const tagsPlist = "62706c6973743030a101585265766965770a36080a0000000000000101000000000000000200000000000000000000000000000013"
	for _, rollback := range []bool{false, true} {
		name := "publish"
		if rollback {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			vault := t.TempDir()
			path := filepath.Join(vault, "Note.md")
			if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			if output, err := exec.Command("/bin/chmod", "+a", "group:everyone allow read", path).CombinedOutput(); err != nil {
				t.Fatalf("create explicit ACL: %v, %s", err, output)
			}
			wantACL := readSetTestACL(t, path)
			if !strings.Contains(wantACL, " allow read") {
				t.Fatalf("fixture ACL missing the explicit entry: %q", wantACL)
			}
			if output, err := exec.Command("/usr/bin/xattr", "-wx", tagsAttribute, tagsPlist, path).CombinedOutput(); err != nil {
				t.Fatalf("create Finder tag: %v, %s", err, output)
			}
			checkFinderTags := func() {
				t.Helper()
				output, err := exec.Command("/usr/bin/xattr", "-px", tagsAttribute, path).CombinedOutput()
				if got := strings.ToLower(strings.Join(strings.Fields(string(output)), "")); err != nil || got != tagsPlist {
					t.Errorf("Finder tags = %q, error %v, want %s", output, err, tagsPlist)
				}
			}
			checkFinderTags()

			index := filepath.Join(t.TempDir(), "index.sqlite")
			location := Locations{DBPath: index}
			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			indexBefore := mustReadFile(t, index)
			want, wantErr := edited, error(nil)
			if rollback {
				want, wantErr = original, errors.New("index update blocked")
				normalUpdate := setUpdate
				t.Cleanup(func() { setUpdate = normalUpdate })
				setUpdate = func(_ string, _ UpdateOptions, _ *indexdb.MutationWriter, _ *UpdateResult, _ *updateNoteSnapshot, _ ...Locations) (updateIndexWrite, error) {
					if got := readTestFile(t, path); got != edited {
						t.Fatalf("published content = %q, want %q", got, edited)
					}
					checkFinderTags()
					return nil, wantErr
				}
			}
			if _, err := runMutationSet(t, vault, SetOptions{File: "Note.md", Key: "status", Value: SetScalar("ready")}, location); !errors.Is(err, wantErr) {
				t.Fatalf("set error = %v, want %v", err, wantErr)
			}
			if got := readSetTestACL(t, path); got != wantACL {
				t.Fatalf("ACL after %s = %q, want %q", name, got, wantACL)
			}
			checkFinderTags()
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("mode after %s = %v, error %v", name, info, err)
			}
			if got := readTestFile(t, path); got != want {
				t.Fatalf("file = %q, want %q", got, want)
			}
			if rollback && !slices.Equal(indexBefore, mustReadFile(t, index)) {
				t.Fatal("failed set changed the index")
			}
			assertPathAbsent(t, index+mutationRecordSuffix)
			assertNoSetTempFiles(t, vault)
		})
	}
}

func readSetTestACL(t *testing.T, path string) string {
	t.Helper()
	output, err := exec.Command("/bin/ls", "-lde", path).CombinedOutput()
	if err != nil {
		t.Fatalf("read filesystem ACL: %v, %s", err, output)
	}
	_, acl, _ := strings.Cut(string(output), "\n")
	return acl
}
