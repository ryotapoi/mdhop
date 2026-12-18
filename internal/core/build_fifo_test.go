//go:build darwin || linux

package core

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
	"golang.org/x/sys/unix"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

const testPlatformReasonBuildFifo = "the fixture creates POSIX FIFOs with the Darwin and Linux mkfifo interfaces"

func runBuildFIFOTestChild(t *testing.T) bool {
	t.Helper()
	const child = "MDHOP_BUILD_FIFO_TEST_CHILD"
	if os.Getenv(child) == t.Name() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := testutil.ChildCommand(ctx, "-test.run=^"+regexp.QuoteMeta(t.Name())+"$", "-test.v")
	cmd.Env = append(os.Environ(), child+"="+t.Name(), "TMPDIR="+t.TempDir())
	output, err := cmd.CombinedOutput()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("FIFO test subprocess timed out: %s", output)
	}
	if err != nil {
		t.Fatalf("FIFO test subprocess: %v\n%s", err, output)
	}
	return true
}

func makeBuildFIFO(t *testing.T, path string) {
	t.Helper()
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
}

func makeBuildFIFOSymlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func TestBuildFIFOInputs(t *testing.T) {
	if runBuildFIFOTestChild(t) {
		return
	}
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			vault, targetDir := t.TempDir(), t.TempDir()
			index := filepath.Join(vault, "Index.md")
			location := Locations{DBPath: index}
			pipe := filepath.Join(vault, "Pipe.md")
			alias := filepath.Join(vault, "PipeAlias.md")
			target := filepath.Join(targetDir, "pipe")
			buildTestWrite(t, vault, "mdhop.toml", "[build]\nexclude_paths = ['Ignored.md']\n")
			buildTestWrite(t, vault, "Keep.md", "keep")
			buildTestWrite(t, vault, "Pipe.md", "before")
			makeBuildFIFOSymlink(t, "Keep.md", filepath.Join(vault, "KeepAlias.md"))
			makeBuildFIFOSymlink(t, targetDir, filepath.Join(vault, "DirectoryAsset"))
			makeBuildFIFO(t, filepath.Join(vault, "Ignored.md"))
			makeBuildFIFO(t, target)
			build := func(full bool) *BuildResult {
				t.Helper()
				result, err := BuildWithMode(vault, full, &mode, nil, location)
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			assertStrictRejects := func(path string) {
				t.Helper()
				before, err := os.Stat(index)
				if err != nil {
					t.Fatal(err)
				}
				strict := linkmodel.WikilinkStrict
				for _, full := range []bool{false, true} {
					result, err := BuildWithMode(vault, full, &strict, nil, location)
					var pathErr *os.PathError
					if result != nil || !errors.Is(err, errNonRegularBuildNote) || !errors.As(err, &pathErr) || filepath.Base(pathErr.Path) != path {
						t.Fatalf("strict build (full=%t) = %v, %v, want input failure for %s", full, result, err, path)
					}
					sameBuildDB(t, index, before)
				}
			}
			assertNotes := func(want ...string) {
				t.Helper()
				var got []string
				for _, note := range queryNodes(t, vault, linkmodel.NodeTypeNote, Locations{DBPath: index}) {
					got = append(got, note.path)
				}
				slices.Sort(got)
				if !slices.Equal(got, want) {
					t.Fatalf("indexed notes = %v, want %v", got, want)
				}
			}

			requireBuildSkips(t, build(false))
			assertNotes("Keep.md", "KeepAlias.md", "Pipe.md")
			if err := os.Remove(pipe); err != nil {
				t.Fatal(err)
			}
			makeBuildFIFO(t, pipe)
			assertStrictRejects("Pipe.md")
			requireBuildSkips(t, build(false), "Pipe.md")
			assertNotes("Keep.md", "KeepAlias.md")

			before, err := os.Stat(index)
			if err != nil {
				t.Fatal(err)
			}
			makeBuildFIFOSymlink(t, target, alias)
			requireBuildSkips(t, build(false), "Pipe.md", "PipeAlias.md")
			sameBuildDB(t, index, before)
			requireBuildSkips(t, build(true), "Pipe.md", "PipeAlias.md")
			assertNotes("Keep.md", "KeepAlias.md")
			if !slices.ContainsFunc(queryNodes(t, vault, linkmodel.NodeTypeAsset, Locations{DBPath: index}), func(row nodeRow) bool {
				return row.path == "DirectoryAsset"
			}) {
				t.Fatal("directory asset symlink is missing from the index")
			}

			if err := os.Remove(pipe); err != nil {
				t.Fatal(err)
			}
			buildTestWrite(t, vault, "Pipe.md", "restored")
			assertStrictRejects("PipeAlias.md")
			requireBuildSkips(t, build(false), "PipeAlias.md")
			assertNotes("Keep.md", "KeepAlias.md", "Pipe.md")
			if err := os.Remove(alias); err != nil {
				t.Fatal(err)
			}
			requireBuildSkips(t, build(false))
		})
	}
}

func TestStatus_OmitsSkippedBuildInputs(t *testing.T) {
	if runBuildFIFOTestChild(t) {
		return
	}
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkNearest, linkmodel.WikilinkOff, linkmodel.WikilinkStrict} {
		t.Run(string(mode), func(t *testing.T) {
			for _, tc := range []struct {
				name string
				fail func(*testing.T, string)
			}{
				{"Pipe.md", makeBuildFIFO},
				{"Broken.md", func(t *testing.T, path string) { makeBuildFIFOSymlink(t, "missing", path) }},
				{"Loop.md", func(t *testing.T, path string) { makeBuildFIFOSymlink(t, filepath.Base(path), path) }},
				{"Missing.png", func(t *testing.T, path string) { makeBuildFIFOSymlink(t, "missing", path) }},
				{"Unreadable.md", func(t *testing.T, path string) {
					buildTestWrite(t, filepath.Dir(path), filepath.Base(path), "edited and unreadable")
					denyBuildTestPath(t, path, false)
				}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					vault := t.TempDir()
					locations := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
					buildTestWrite(t, vault, "Keep.md", "keep")
					buildTestWrite(t, vault, tc.name, "before")
					build := func() *BuildResult {
						t.Helper()
						result, err := BuildWithMode(vault, false, &mode, nil, locations)
						if err != nil {
							t.Fatal(err)
						}
						return result
					}
					requireBuildSkips(t, build())
					path := filepath.Join(vault, tc.name)
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
					tc.fail(t, path)
					newFault := "New" + tc.name
					tc.fail(t, filepath.Join(vault, newFault))
					buildTestWrite(t, vault, "Added.md", "new")
					buildTestWrite(t, vault, "Keep.md", "edited")
					checkStatus := func(untracked, modified, deleted []string) {
						t.Helper()
						got, err := Status(vault, locations)
						if err != nil {
							t.Fatal(err)
						}
						if !slices.Equal(got.Untracked, untracked) || !slices.Equal(got.Modified, modified) || !slices.Equal(got.Deleted, deleted) {
							t.Errorf("status = %+v, want untracked %v, modified %v, deleted %v", got, untracked, modified, deleted)
						}
					}
					checkStatus([]string{"Added.md"}, []string{"Keep.md"}, []string{tc.name})
					if mode != linkmodel.WikilinkStrict {
						wantSkips := []string{tc.name, newFault}
						slices.Sort(wantSkips)
						requireBuildSkips(t, build(), wantSkips...)
						checkStatus(nil, nil, nil)
					}
				})
			}
		})
	}
}

func TestStatus_RegisteredAssetReplacedByFIFO(t *testing.T) {
	if runBuildFIFOTestChild(t) {
		return
	}
	vault := t.TempDir()
	buildTestWrite(t, vault, "Registered.png", "before")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(vault, "Registered.png")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	makeBuildFIFO(t, path)
	makeBuildFIFO(t, filepath.Join(vault, "Untracked.png"))
	got, err := Status(vault)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Untracked, []string{"Untracked.png"}) || len(got.Modified) != 0 || !slices.Equal(got.Deleted, []string{"Registered.png"}) {
		t.Fatalf("status = %+v, want only Untracked.png untracked and Registered.png deleted", got)
	}
}

func TestBuildFIFOAfterInputCollection(t *testing.T) {
	if runBuildFIFOTestChild(t) {
		return
	}
	for _, symlink := range []bool{false, true} {
		name := "direct"
		if symlink {
			name = "symlink"
		}
		t.Run(name, func(t *testing.T) {
			vault, targetDir := t.TempDir(), t.TempDir()
			index := filepath.Join(t.TempDir(), "index.sqlite")
			location := Locations{DBPath: index}
			note := filepath.Join(vault, "Note.md")
			target := note
			if symlink {
				target = filepath.Join(targetDir, "target")
				makeBuildFIFOSymlink(t, target, note)
			}
			if err := os.WriteFile(target, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			stamp := time.Unix(1700000000, 0)
			if err := os.Chtimes(target, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			originalDB := mustReadFile(t, index)
			root, err := canonicalVault(vault)
			if err != nil {
				t.Fatal(err)
			}
			writer, err := holdMutationWriter(root.String(), location)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			inputs, err := collectBuildInputs(root, writer.indexFiles, "", buildWikilinkMode{full: true}, location)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(target); err != nil {
				t.Fatal(err)
			}
			makeBuildFIFO(t, target)
			if err := os.Chtimes(target, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			changed, err := os.Stat(note)
			if err != nil {
				t.Fatal(err)
			}
			if signatureOf(changed) != inputs.files[vaultpath.Normalize("Note.md")] {
				t.Fatal("FIFO replacement should have the same mtime and size as the collected note")
			}
			if _, err := prepareBuild(inputs); err == nil || !strings.Contains(err.Error(), "build input changed during build: Note.md") {
				t.Fatalf("prepare after replacement = %v, want input changed error", err)
			}
			if !bytes.Equal(mustReadFile(t, index), originalDB) {
				t.Fatal("previous index changed")
			}
		})
	}
}
