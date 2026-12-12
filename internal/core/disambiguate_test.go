package core

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestDisambiguateReportsRewriteRollbackFailure(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if err := os.WriteFile(filepath.Join(vault, "D.md"), []byte("[[A]]\n"), 0o644); err != nil {
		t.Fatalf("write D.md: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	oldRewriteWriteFile := mutation.TestHooks.Write
	writeCalls := 0
	mutation.TestHooks.Write = func(diskPath disk.Path, data []byte, perm os.FileMode) error {
		writeCalls++
		if writeCalls == 2 {
			if err := oldRewriteWriteFile(diskPath, data, perm); err != nil {
				return err
			}
			return errors.New("primary rewrite blocked")
		}
		return oldRewriteWriteFile(diskPath, data, perm)
	}
	t.Cleanup(func() { mutation.TestHooks.Write = oldRewriteWriteFile })

	oldRollbackWriteFile := mutation.TestHooks.Restore
	mutation.TestHooks.Restore = func(disk.Path, []byte, os.FileMode) error {
		return errors.New("restore blocked")
	}
	t.Cleanup(func() { mutation.TestHooks.Restore = oldRollbackWriteFile })

	_, err := runMutationDisambiguate(t, vault, DisambiguateOptions{Name: "A"})
	assertRollbackFailureReported(t, err, "primary rewrite blocked", "restore blocked")
}

func TestDisambiguateReportsRestoreFailureAfterTransactionError(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	primaryErr := errors.New("transaction update blocked")
	oldRewriteWriteFile := mutation.TestHooks.Write
	applySucceeded := false
	mutation.TestHooks.Write = func(diskPath disk.Path, data []byte, perm os.FileMode) error {
		path := string(diskPath)
		err := oldRewriteWriteFile(diskPath, data, perm)
		if err == nil && filepath.Base(path) == "B.md" && strings.Contains(string(data), "[[sub/A]]") {
			applySucceeded = true
		}
		return err
	}
	t.Cleanup(func() { mutation.TestHooks.Write = oldRewriteWriteFile })

	oldRewriteTxExec := rewriteTxExec
	txAttempted := false
	rewriteTxExec = func(dbExecer, string, ...any) (sql.Result, error) {
		txAttempted = true
		return nil, primaryErr
	}
	t.Cleanup(func() { rewriteTxExec = oldRewriteTxExec })

	oldRollbackWriteFile := mutation.TestHooks.Restore
	restoreAttempted := false
	mutation.TestHooks.Restore = func(disk.Path, []byte, os.FileMode) error {
		restoreAttempted = true
		return errors.New("restore blocked")
	}
	t.Cleanup(func() { mutation.TestHooks.Restore = oldRollbackWriteFile })

	_, err := runMutationDisambiguate(t, vault, DisambiguateOptions{Name: "A"})
	if !applySucceeded {
		t.Error("expected file rewrite to succeed before transaction failure")
	}
	if !txAttempted {
		t.Error("expected transaction update after file rewrite")
	}
	if !restoreAttempted {
		t.Error("expected deferred backup restore after transaction failure")
	}
	if !errors.Is(err, primaryErr) {
		t.Errorf("errors.Is(err, primaryErr) = false; err = %v", err)
	}
	assertRollbackFailureReported(t, err, primaryErr.Error(), "restore blocked")
}

func TestDisambiguateBasic(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := runMutationDisambiguate(t, vault, DisambiguateOptions{Name: "A"})
	if err != nil {
		t.Fatalf("disambiguate: %v", err)
	}
	assertDisambiguatedVault(t, vault, result)

	// The rewritten edges stay on sub/A.md and B.md's stored mtime matches disk.
	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	rows, err := db.Query(`SELECT e.raw_link FROM edges e
		JOIN nodes sn ON sn.id = e.source_id JOIN nodes tn ON tn.id = e.target_id
		WHERE sn.path = 'B.md' AND tn.node_key = ? ORDER BY e.line_start`, vaultpath.Normalize("sub/A.md").NoteKey().String())
	if err != nil {
		t.Fatalf("query edges: %v", err)
	}
	defer rows.Close()
	var rawLinks []string
	for rows.Next() {
		var rawLink string
		if err := rows.Scan(&rawLink); err != nil {
			t.Fatalf("scan: %v", err)
		}
		rawLinks = append(rawLinks, rawLink)
	}
	if want := []string{"[[sub/A]]", "[[sub/A|alias]]", "[[sub/A#Heading]]"}; !slices.Equal(rawLinks, want) {
		t.Errorf("B.md edges to sub/A.md = %v, want %v", rawLinks, want)
	}
	var dbMtime int64
	if err := db.QueryRow("SELECT mtime FROM nodes WHERE path = 'B.md'").Scan(&dbMtime); err != nil {
		t.Fatalf("query mtime: %v", err)
	}
	info, err := os.Stat(filepath.Join(vault, "B.md"))
	if err != nil {
		t.Fatalf("stat B.md: %v", err)
	}
	if info.ModTime().Unix() != dbMtime {
		t.Errorf("B.md mtime mismatch: disk=%d, db=%d", info.ModTime().Unix(), dbMtime)
	}
}

func TestDisambiguateNearestPinsScopedLinksToRoot(t *testing.T) {
	vault := t.TempDir()
	actual := Locations{DBPath: filepath.Join(t.TempDir(), "actual.sqlite")}
	oracle := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
	const source = "---\nnote: '[[N]]'\n---\n![[N.md#Heading|display]]\n[see [[N]]](/N.md)\n[[Other]]\n[[a/N]]\n"
	buildTestWrite(t, vault, "N.md", "# Root\n")
	buildTestWrite(t, vault, "a/N.md", "# Nearest\n")
	buildTestWrite(t, vault, "a/Other.md", "# Other\n")
	buildTestWrite(t, vault, "RootReader.md", "[[N]]\n")
	buildTestWrite(t, vault, "a/Reader.md", source)
	buildTestWrite(t, vault, "a/OutsideScope.md", "[[N]]\n")
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode = 'strict'\n")
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, true, &mode, nil, actual); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "a/Reader.md", "[[N.md#Heading|display]]", "a/N.md", 4, actual)

	opts := DisambiguateOptions{Name: "N", Target: "N.md"}
	result, err := runMutationDisambiguate(t, vault, opts, actual)
	if err != nil {
		t.Fatal(err)
	}
	if want := []RewrittenLink{{File: "RootReader.md", OldLink: "[[N]]", NewLink: "[[/N]]"}}; !slices.Equal(result.Rewritten, want) {
		t.Fatalf("unscoped rewrites = %+v, want %+v", result.Rewritten, want)
	}
	if got := string(mustReadFile(t, filepath.Join(vault, "a/Reader.md"))); got != source {
		t.Fatalf("unscoped call changed a/Reader.md to %q", got)
	}

	opts.Files = []string{"a/Reader.md", "./a/Reader.md"}
	result, err = runMutationDisambiguate(t, vault, opts, actual)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rewritten) != 3 {
		t.Fatalf("scoped rewrites = %+v, want 3 matching links", result.Rewritten)
	}
	const pinned = "---\nnote: '[[/N]]'\n---\n![[/N#Heading|display]]\n[see [[/N]]](/N.md)\n[[Other]]\n[[a/N]]\n"
	if got := string(mustReadFile(t, filepath.Join(vault, "a/Reader.md"))); got != pinned {
		t.Fatalf("scoped file = %q, want %q", got, pinned)
	}
	requireWikilinkTarget(t, vault, "a/Reader.md", "[[/N]]", "N.md", 2, actual)
	requireWikilinkTarget(t, vault, "a/Reader.md", "[[/N#Heading|display]]", "N.md", 4, actual)
	requireWikilinkTarget(t, vault, "a/Reader.md", "[see [[/N]]](/N.md)", "N.md", 5, actual)
	requireWikilinkTarget(t, vault, "a/OutsideScope.md", "[[N]]", "a/N.md", 1, actual)
	if _, err := BuildWithMode(vault, true, &mode, nil, oracle); err != nil {
		t.Fatal(err)
	}
	if got, want := buildSemantics(t, actual.DBPath), buildSemantics(t, oracle.DBPath); !slices.Equal(got, want) {
		mutationOnly, fullOnly := mutationIndexDifference(got, want), mutationIndexDifference(want, got)
		t.Fatalf("index differs from full build\nindex only: %v\nfull only: %v", mutationOnly, fullOnly)
	}
}

func TestDisambiguateNearestReindexesSharedNotes(t *testing.T) {
	const alias = "south/Alias.md"
	const note = "north/Note.md"
	for _, scope := range []struct {
		name  string
		files []string
	}{
		{name: "alias", files: []string{alias}},
		{name: "note", files: []string{note}},
		{name: "both", files: []string{alias, note}},
	} {
		t.Run(scope.name, func(t *testing.T) {
			vault := t.TempDir()
			actual := Locations{DBPath: filepath.Join(t.TempDir(), "actual.sqlite")}
			oracle := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
			buildTestWrite(t, vault, note, "---\nrelated: '[[N]]'\n---\n[[N|display]]\n[[P]]\n")
			for _, target := range []string{"N.md", "north/N.md", "south/N.md", "north/P.md", "south/P.md"} {
				buildTestWrite(t, vault, target, "# Target\n")
			}
			if err := os.Symlink("../north/Note.md", filepath.Join(vault, alias)); err != nil {
				t.Fatal(err)
			}
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, true, &mode, nil, actual); err != nil {
				t.Fatal(err)
			}
			requireWikilinkTarget(t, vault, alias, "[[N]]", "south/N.md", 2, actual)
			requireWikilinkTarget(t, vault, note, "[[N]]", "north/N.md", 2, actual)

			result, err := runMutationDisambiguate(t, vault, DisambiguateOptions{Name: "N", Target: "N.md", Files: scope.files}, actual)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Rewritten) != 2*len(scope.files) {
				t.Fatalf("rewrites = %+v, want two entries for each of %v", result.Rewritten, scope.files)
			}
			for _, link := range result.Rewritten {
				if !slices.Contains(scope.files, link.File) {
					t.Errorf("rewrite %v is outside the selected files %v", link, scope.files)
				}
			}
			for _, path := range []string{alias, note} {
				const want = "---\nrelated: '[[/N]]'\n---\n[[/N|display]]\n[[P]]\n"
				if got := string(mustReadFile(t, filepath.Join(vault, path))); got != want {
					t.Fatalf("%s content = %q, want %q", path, got, want)
				}
				requireWikilinkTarget(t, vault, path, "[[/N]]", "N.md", 2, actual)
				requireWikilinkTarget(t, vault, path, "[[/N|display]]", "N.md", 4, actual)
				requireWikilinkTarget(t, vault, path, "[[P]]", filepath.ToSlash(filepath.Join(filepath.Dir(path), "P.md")), 5, actual)
			}
			if destination, err := os.Readlink(filepath.Join(vault, alias)); err != nil || destination != "../north/Note.md" {
				t.Fatalf("symlink destination = %q, error %v", destination, err)
			}
			if _, err := BuildWithMode(vault, true, &mode, nil, oracle); err != nil {
				t.Fatal(err)
			}
			if got, want := buildSemantics(t, actual.DBPath), buildSemantics(t, oracle.DBPath); !slices.Equal(got, want) {
				t.Fatalf("index differs from full build\nindex only: %v\nfull only: %v", mutationIndexDifference(got, want), mutationIndexDifference(want, got))
			}
		})
	}
}

func TestDisambiguateScanNearestUsesDiskScopeAndLeavesIndex(t *testing.T) {
	vault := t.TempDir()
	location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	for _, file := range []string{"N.md", "a/N.md", "a/One.md", "Two.md"} {
		buildTestWrite(t, vault, file, "[[N]]\n")
	}
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode = 'nearest'\n")
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
		t.Fatal(err)
	}
	before := string(mustReadFile(t, location.DBPath))
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode = 'strict'\n")
	buildTestWrite(t, vault, "a/Unindexed.md", "[[N.md|disk-only]]\n")
	opts := DisambiguateOptions{Name: "N", Target: "N.md", Files: []string{"a/Unindexed.md"}}
	result, err := DisambiguateScan(vault, opts, location)
	if err != nil {
		t.Fatal(err)
	}
	if want := []RewrittenLink{{File: "a/Unindexed.md", OldLink: "[[N.md|disk-only]]", NewLink: "[[/N|disk-only]]"}}; !slices.Equal(result.Rewritten, want) {
		t.Fatalf("scoped scan rewrites = %+v, want %+v", result.Rewritten, want)
	}
	if got := string(mustReadFile(t, filepath.Join(vault, "a/Unindexed.md"))); got != "[[/N|disk-only]]\n" {
		t.Fatalf("scoped scan content = %q", got)
	}
	if got := string(mustReadFile(t, filepath.Join(vault, "a/One.md"))); got != "[[N]]\n" {
		t.Fatalf("scoped scan changed a/One.md to %q", got)
	}
	opts.Files = nil
	result, err = DisambiguateScan(vault, opts, location)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rewritten) != 4 {
		t.Fatalf("unscoped scan rewrites = %+v, want 4 remaining links", result.Rewritten)
	}
	for _, file := range []string{"N.md", "a/N.md", "a/One.md", "Two.md"} {
		if got := string(mustReadFile(t, filepath.Join(vault, file))); got != "[[/N]]\n" {
			t.Errorf("unscoped scan left %s = %q", file, got)
		}
	}
	if after := string(mustReadFile(t, location.DBPath)); after != before {
		t.Fatal("scan changed the index")
	}
}

func TestDisambiguateNearestRejectsUnrepresentablePinBeforeWriting(t *testing.T) {
	for _, directory := range []string{"folder#tag", "folder|label"} {
		t.Run(directory, func(t *testing.T) {
			vault := t.TempDir()
			location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
			target := directory + "/N.md"
			const source = "[[N#heading|label]]\n"
			buildTestWrite(t, vault, "Source.md", source)
			buildTestWrite(t, vault, "N.md", "# Root\n")
			buildTestWrite(t, vault, target, "# Alternate\n")
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
				t.Fatal(err)
			}
			before := string(mustReadFile(t, location.DBPath))
			for _, run := range []func(string, DisambiguateOptions, ...Locations) (*DisambiguateResult, error){func(vault string, options DisambiguateOptions, locations ...Locations) (*DisambiguateResult, error) {
				return runMutationDisambiguate(t, vault, options, locations...)
			}, DisambiguateScan} {
				_, err := run(vault, DisambiguateOptions{Name: "N", Target: target, Files: []string{"Source.md"}}, location)
				if err == nil || !strings.Contains(err.Error(), "cannot pin wikilink") || !strings.Contains(err.Error(), target) {
					t.Fatalf("error for %s = %v, want pin diagnostic naming the target", target, err)
				}
				if got := string(mustReadFile(t, filepath.Join(vault, "Source.md"))); got != source {
					t.Fatalf("rejected pin changed the source to %q", got)
				}
				if got := string(mustReadFile(t, location.DBPath)); got != before {
					t.Fatal("rejected pin changed the index")
				}
			}
		})
	}
}

func assertDisambiguatedVault(t *testing.T, vault string, result *DisambiguateResult) {
	t.Helper()
	// B.md has 3 basename wikilinks; unresolved Markdown paths stay unchanged.
	if len(result.Rewritten) != 3 {
		t.Errorf("Rewritten = %+v, want 3 links in B.md", result.Rewritten)
	}
	for _, r := range result.Rewritten {
		if r.File != "B.md" {
			t.Errorf("unexpected rewrite in %s: %s → %s", r.File, r.OldLink, r.NewLink)
		}
	}
	for path, want := range map[string]string{
		"B.md": "[[sub/A]]\n[[sub/A|alias]]\n[[sub/A#Heading]]\n[link](A.md)\n[link2](A.md#frag)\n",
		"C.md": "[[sub/A]]\n",
	} {
		got, err := os.ReadFile(filepath.Join(vault, path))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
}

func TestDisambiguateMultipleCandidatesNoTarget(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")

	writeVaultFile(t, vault, "B.md", "[[sub/A]]\n")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	writeVaultFile(t, vault, "A.md", "[[sub/A]]\n")
	if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{"A.md"}}); err != nil {
		t.Fatalf("add: %v", err)
	}

	_, err := runMutationDisambiguate(t, vault, DisambiguateOptions{Name: "A"})
	const want = "multiple candidates for basename A, --target is required: A.md, sub/A.md"
	if err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
}

func TestDisambiguateTargetNotFound(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := runMutationDisambiguate(t, vault, DisambiguateOptions{
		Name:   "A",
		Target: "nonexistent/A.md",
	})
	if err == nil {
		t.Fatal("expected error for target not found")
	}
	if !strings.Contains(err.Error(), "target not found") {
		t.Errorf("error = %q, want containing 'target not found'", err.Error())
	}
}

func TestDisambiguateFileScope(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate_file_scope")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := runMutationDisambiguate(t, vault, DisambiguateOptions{
		Name:  "A",
		Files: []string{"B.md"},
	})
	if err != nil {
		t.Fatalf("disambiguate: %v", err)
	}

	for _, r := range result.Rewritten {
		if r.File != "B.md" {
			t.Errorf("unexpected rewrite in %s", r.File)
		}
	}
	if len(result.Rewritten) != 1 {
		t.Errorf("Rewritten count = %d, want 1", len(result.Rewritten))
	}

	content, err := os.ReadFile(filepath.Join(vault, "D.md"))
	if err != nil {
		t.Fatalf("read D.md: %v", err)
	}
	if !strings.Contains(string(content), "[[A]]") {
		t.Errorf("D.md should still contain [[A]], got: %s", content)
	}
}

func TestDisambiguateFileNotRegistered(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := runMutationDisambiguate(t, vault, DisambiguateOptions{
		Name:  "A",
		Files: []string{"nonexistent.md"},
	})
	if err == nil {
		t.Fatal("expected error for unregistered file")
	}
	if !strings.Contains(err.Error(), "file not registered") {
		t.Errorf("error = %q, want containing 'file not registered'", err.Error())
	}
}

func TestDisambiguateNoDB(t *testing.T) {
	vault := t.TempDir()

	_, err := runMutationDisambiguate(t, vault, DisambiguateOptions{Name: "A"})
	if err == nil {
		t.Fatal("expected error for no DB")
	}
	if !strings.Contains(err.Error(), "index not found") {
		t.Errorf("error = %q, want containing 'index not found'", err.Error())
	}
}

func TestDisambiguateCandidateValidationByMode(t *testing.T) {
	for _, mode := range []string{"off", "strict", "nearest"} {
		t.Run(mode, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='"+mode+"'\n")
			buildTestWrite(t, vault, "A.md", "")
			buildTestWrite(t, vault, "dir/A.md", "")
			buildTestWrite(t, vault, "Source.md", "[[A]]\n")
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			for _, route := range []struct {
				name    string
				run     func(string, DisambiguateOptions, ...Locations) (*DisambiguateResult, error)
				fileErr error
			}{
				{"index", func(vault string, options DisambiguateOptions, locations ...Locations) (*DisambiguateResult, error) {
					return runMutationDisambiguate(t, vault, options, locations...)
				}, ErrFileNotRegistered},
				{"scan", DisambiguateScan, ErrFileNotFound},
			} {
				t.Run(route.name, func(t *testing.T) {
					for _, tc := range []struct {
						name           string
						basename       string
						target         string
						candidateError string
					}{
						{"missing name", "Missing", "", "no note found with basename: Missing"},
						{"ambiguous name", "A", "", "multiple candidates for basename A, --target is required: A.md, dir/A.md"},
						{"noncandidate target", "A", "bad/A.md", "target not found among candidates: bad/A.md"},
					} {
						t.Run(tc.name, func(t *testing.T) {
							for _, file := range []string{"Source.md", "Missing.md"} {
								got, err := route.run(vault, DisambiguateOptions{Name: tc.basename, Target: tc.target, Files: []string{file}})
								switch {
								case mode != "off":
									if err == nil || err.Error() != tc.candidateError {
										t.Errorf("file %q: error = %v, want %q", file, err, tc.candidateError)
									}
								case file == "Missing.md":
									if !errors.Is(err, route.fileErr) {
										t.Errorf("file %q: error = %v, want %v", file, err, route.fileErr)
									}
								default:
									if err != nil || got == nil || len(got.Rewritten) != 0 {
										t.Errorf("file %q: result = %+v, error = %v, want no rewrites", file, got, err)
									}
								}
							}
						})
					}
				})
			}
		})
	}
}

func TestDisambiguateRejectsSizeChangeAtSameMtime(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	path := filepath.Join(vault, "B.md")
	stamp := time.Unix(1700000000, 100000000)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	edited := readVaultFile(t, vault, "B.md") + "\nmodified\n"
	writeVaultFile(t, vault, "B.md", edited)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	index := dbPath(vault)
	before := mustReadFile(t, index)

	_, err := runMutationDisambiguate(t, vault, DisambiguateOptions{Name: "A"})
	if !errors.Is(err, ErrSourceStale) {
		t.Fatalf("error = %v, want ErrSourceStale", err)
	}
	assertUnchangedRewriteIndex(t, index, before)
	assertPathAbsent(t, index+mutationRecordSuffix)
	if got := readVaultFile(t, vault, "B.md"); got != edited {
		t.Fatalf("B.md changed on rejection: %q", got)
	}
}

func TestDisambiguateScanBasic(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")

	// No build — scan works without DB.
	result, err := DisambiguateScan(vault, DisambiguateOptions{Name: "A"})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	assertDisambiguatedVault(t, vault, result)
}

func TestDisambiguateScanPreservesAssetLinks(t *testing.T) {
	vault := t.TempDir()
	for _, dir := range []string{"sub", "assets", "notes"} {
		if err := os.MkdirAll(filepath.Join(vault, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	assets := "[[image.png]]\n[[assets/image.png]]\n[asset](assets/image.png)\n[[../assets/image.png]]\n[relative asset](../assets/image.png)\n[[assets/image]]\n[extensionless asset](../assets/image)\n"
	source := assets + "[[image]]\n[[missing/image]]\n[note](missing/image.md)\n"
	for path, content := range map[string]string{
		"sub/image.md":     "# Image\n",
		"assets/image.png": "asset bytes\n",
		"assets/image":     "extensionless asset bytes\n",
		"notes/source.md":  source,
	} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	result, err := DisambiguateScan(vault, DisambiguateOptions{Name: "image"})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(result.Rewritten) != 1 {
		t.Errorf("Rewritten = %+v, want only 1 basename link", result.Rewritten)
	}
	for _, rewrite := range result.Rewritten {
		if strings.Contains(rewrite.OldLink, ".png") || strings.Contains(rewrite.OldLink, "assets/") {
			t.Errorf("asset link rewritten: %+v", rewrite)
		}
	}
	want := assets + "[[sub/image]]\n[[missing/image]]\n[note](missing/image.md)\n"
	for path, expected := range map[string]string{
		"notes/source.md":  want,
		"assets/image.png": "asset bytes\n",
		"assets/image":     "extensionless asset bytes\n",
	} {
		content, err := os.ReadFile(filepath.Join(vault, path))
		if err != nil {
			t.Fatal(err)
		}
		if string(content) != expected {
			t.Errorf("%s = %q, want %q", path, content, expected)
		}
	}
	if _, err := os.Stat(filepath.Join(vault, ".mdhop")); !os.IsNotExist(err) {
		t.Errorf("scan created .mdhop or stat failed: %v", err)
	}
}

func TestDisambiguateScanDottedBasename(t *testing.T) {
	vault := t.TempDir()
	for _, dir := range []string{"sub", "assets", "notes"} {
		if err := os.MkdirAll(filepath.Join(vault, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	unchanged := "[[sub/Note.v1]]\n[[assets/Note.v1]]\n[asset](../assets/Note.v1)\n[[Note.v1.png]]\n"
	source := unchanged + "[[Note.v1]]\n[[NOTE.V1.MD]]\n[[missing/Note.v1]]\n[note](missing/Note.v1.md)\n"
	files := map[string]string{
		"sub/Note.v1.md":  "# Note\n",
		"assets/Note.v1":  "dotted asset bytes\n",
		"notes/source.md": source,
		"unaffected.md":   "unchanged bytes\n",
	}
	for path, content := range files {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	result, err := DisambiguateScan(vault, DisambiguateOptions{Name: "Note.v1", Target: "sub/Note.v1.md"})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	wantLinks := []string{"[[Note.v1]]", "[[NOTE.V1.MD]]"}
	if len(result.Rewritten) != len(wantLinks) {
		t.Errorf("Rewritten = %+v, want %d note links", result.Rewritten, len(wantLinks))
	}
	for i, rewrite := range result.Rewritten {
		if i >= len(wantLinks) || rewrite.OldLink != wantLinks[i] || rewrite.File != "notes/source.md" {
			t.Errorf("unexpected rewrite: %+v", rewrite)
		}
	}
	files["notes/source.md"] = unchanged + "[[sub/Note.v1]]\n[[sub/Note.v1]]\n[[missing/Note.v1]]\n[note](missing/Note.v1.md)\n"
	for path, expected := range files {
		content, err := os.ReadFile(filepath.Join(vault, path))
		if err != nil {
			t.Fatal(err)
		}
		if string(content) != expected {
			t.Errorf("%s = %q, want %q", path, content, expected)
		}
	}
	if _, err := os.Stat(filepath.Join(vault, ".mdhop")); !os.IsNotExist(err) {
		t.Errorf("scan created .mdhop or stat failed: %v", err)
	}
}

func TestDisambiguateRepeatedMarkdownSuffix(t *testing.T) {
	const oldLink = "[[Topic.md.md]]"
	const target = "notes/Topic.md.md"
	const newLink = "[[notes/Topic.md.md]]"
	const untouched = "[[notes/Topic]]\n[[Other]]\n"
	const source = oldLink + "\n" + untouched
	for _, tc := range []struct {
		name       string
		mode       linkmodel.WikilinkMode
		indexed    bool
		selectName string
		wantChange bool
		wantError  bool
	}{
		{name: "strict scan selects longer name", mode: linkmodel.WikilinkStrict, selectName: "Topic.md.md", wantChange: true},
		{name: "strict scan ignores longer link for shorter name", mode: linkmodel.WikilinkStrict, selectName: "Topic.md"},
		{name: "nearest scan", mode: linkmodel.WikilinkNearest, selectName: "Topic.md.md", wantChange: true},
		{name: "nearest indexed", mode: linkmodel.WikilinkNearest, indexed: true, selectName: "Topic.md.md", wantChange: true},
		{name: "strict indexed", mode: linkmodel.WikilinkStrict, indexed: true, selectName: "Topic.md.md", wantError: true},
		{name: "off scan", mode: linkmodel.WikilinkOff, selectName: "Topic.md.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
			buildTestWrite(t, vault, target, "# Longer name\n")
			buildTestWrite(t, vault, "notes/Topic.md", "# Shorter name\n")
			buildTestWrite(t, vault, "source.md", source)
			if _, err := BuildWithMode(vault, true, &tc.mode, nil, location); err != nil {
				t.Fatal(err)
			}
			before := string(mustReadFile(t, location.DBPath))
			disambiguate := DisambiguateScan
			if tc.indexed {
				disambiguate = func(vault string, options DisambiguateOptions, locations ...Locations) (*DisambiguateResult, error) {
					return runMutationDisambiguate(t, vault, options, locations...)
				}
			}
			result, err := disambiguate(vault, DisambiguateOptions{Name: tc.selectName}, location)
			if (err != nil) != tc.wantError {
				t.Fatalf("disambiguate returned %v, want error = %t", err, tc.wantError)
			}
			wantLink := oldLink
			var wantRewrites []RewrittenLink
			if tc.wantChange {
				wantLink = newLink
				wantRewrites = []RewrittenLink{{File: "source.md", OldLink: oldLink, NewLink: newLink}}
			}
			if !tc.wantError && !slices.Equal(result.Rewritten, wantRewrites) {
				t.Errorf("rewrites = %+v, want %+v", result.Rewritten, wantRewrites)
			}
			if got, want := string(mustReadFile(t, filepath.Join(vault, "source.md"))), wantLink+"\n"+untouched; got != want {
				t.Errorf("source = %q, want %q", got, want)
			}
			if !tc.indexed || tc.wantError {
				if after := string(mustReadFile(t, location.DBPath)); after != before {
					t.Error("index changed")
				}
			}
			if tc.wantChange {
				if !tc.indexed {
					if _, err := BuildWithMode(vault, true, &tc.mode, nil, location); err != nil {
						t.Fatal(err)
					}
				}
				resolved, err := ResolveAtLine(vault, "source.md", wantLink, 1, location)
				if err != nil || resolved.Path != target {
					t.Errorf("resolved %+v (%v), want %s", resolved, err, target)
				}
			}
		})
	}
}

func TestDisambiguateScanMultipleCandidatesNoTarget(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")

	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("# root A\n"), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}

	_, err := DisambiguateScan(vault, DisambiguateOptions{Name: "A"})
	if err == nil {
		t.Fatal("expected error for multiple candidates without --target")
	}
	if !strings.Contains(err.Error(), "--target is required") {
		t.Errorf("error = %q, want containing '--target is required'", err.Error())
	}
}

func TestDisambiguateScanFileScope(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate_file_scope")

	result, err := DisambiguateScan(vault, DisambiguateOptions{
		Name:  "A",
		Files: []string{"B.md"},
	})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}

	for _, r := range result.Rewritten {
		if r.File != "B.md" {
			t.Errorf("unexpected rewrite in %s", r.File)
		}
	}
	if len(result.Rewritten) != 1 {
		t.Errorf("Rewritten count = %d, want 1", len(result.Rewritten))
	}

	content, err := os.ReadFile(filepath.Join(vault, "D.md"))
	if err != nil {
		t.Fatalf("read D.md: %v", err)
	}
	if !strings.Contains(string(content), "[[A]]") {
		t.Errorf("D.md should still contain [[A]], got: %s", content)
	}
}

func TestDisambiguateScanFileNotFound(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")

	_, err := DisambiguateScan(vault, DisambiguateOptions{
		Name:  "A",
		Files: []string{"nonexistent.md"},
	})
	if err == nil {
		t.Fatal("expected error for nonexistent file")
	}
	if !strings.Contains(err.Error(), "file not found") {
		t.Errorf("error = %q, want containing 'file not found'", err.Error())
	}
}

func TestDisambiguateScanRootTarget(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	// Add A.md at root. Target is root file → rewrite result is [[A]] (unchanged) → 0 rewrites.
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("# A at root\n"), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}

	writeStrictWikilinkConfig(t, vault)
	result, err := DisambiguateScan(vault, DisambiguateOptions{
		Name:   "A",
		Target: "A.md",
	})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(result.Rewritten) != 0 {
		t.Errorf("Rewritten count = %d, want 0 (root file target → no change)", len(result.Rewritten))
		for _, r := range result.Rewritten {
			t.Logf("  %s: %s → %s", r.File, r.OldLink, r.NewLink)
		}
	}
}

func TestDisambiguateScanPinsRootWithDefaultMode(t *testing.T) {
	vault := t.TempDir()
	location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	buildTestWrite(t, vault, "N.md", "[[N]]\n")
	result, err := DisambiguateScan(vault, DisambiguateOptions{Name: "N"}, location)
	want := []RewrittenLink{{File: "N.md", OldLink: "[[N]]", NewLink: "[[/N]]"}}
	if err != nil || !slices.Equal(result.Rewritten, want) {
		t.Fatalf("scan rewrites = %+v (%v), want %+v", result, err, want)
	}
	if got := string(mustReadFile(t, filepath.Join(vault, "N.md"))); got != "[[/N]]\n" {
		t.Fatalf("pinned note = %q, want [[/N]]", got)
	}
	if _, err := os.Stat(location.DBPath); !os.IsNotExist(err) {
		t.Fatalf("index-free disambiguate created an index: %v", err)
	}
}

func TestDisambiguatePhantomPathLink(t *testing.T) {
	for _, scan := range []bool{false, true} {
		t.Run(map[bool]string{false: "DB", true: "scan"}[scan], func(t *testing.T) {
			vault := copyVault(t, "vault_disambiguate_phantom")
			var result *DisambiguateResult
			var err error
			if scan {
				result, err = DisambiguateScan(vault, DisambiguateOptions{Name: "X", Target: "dir1/X.md"})
			} else {
				if _, err := Build(vault); err != nil {
					t.Fatal(err)
				}
				result, err = runMutationDisambiguate(t, vault, DisambiguateOptions{Name: "X", Target: "dir1/X.md"})
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Rewritten) != 0 {
				t.Errorf("unexpected rewrites: %+v", result.Rewritten)
			}
			for path, want := range map[string]string{
				"A.md": "[[old/X]]\n[text](broken/X.md)\n",
				"B.md": "[[wrong/X]]\n",
			} {
				got, err := os.ReadFile(filepath.Join(vault, path))
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != want {
					t.Errorf("%s = %q, want %q", path, got, want)
				}
			}
		})
	}
}

// A.md frontmatter has bare `parent: [[B]]` (ignored) and quoted
// `related: "[[B]]"` as the only basename link to ambiguous B.
// Disambiguating to Sub/B.md should rewrite the quoted occurrence only.
func TestDisambiguateScan_FrontmatterWikilink(t *testing.T) {
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "Sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	aContent := `---
related: "[[B]]"
parent: [[B]]
---
# A
`
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte(aContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("# B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Sub", "B.md"), []byte("# Sub B\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := DisambiguateScan(vault, DisambiguateOptions{
		Name:   "B",
		Target: "Sub/B.md",
	})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}

	var rewriteCount int
	for _, r := range result.Rewritten {
		if r.File == "A.md" && r.OldLink == "[[B]]" {
			rewriteCount++
			if r.NewLink != "[[Sub/B]]" {
				t.Errorf("rewrite NewLink = %q, want [[Sub/B]]", r.NewLink)
			}
		}
	}
	if rewriteCount != 1 {
		t.Errorf("A.md frontmatter [[B]] rewrite count = %d, want 1 (quoted only)", rewriteCount)
		for _, r := range result.Rewritten {
			t.Logf("  %s: %s → %s", r.File, r.OldLink, r.NewLink)
		}
	}

	content, err := os.ReadFile(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatalf("read A.md: %v", err)
	}
	got := string(content)
	if !strings.Contains(got, `related: "[[Sub/B]]"`) {
		t.Errorf("A.md should contain quoted form, got:\n%s", got)
	}
	if !strings.Contains(got, `parent: [[B]]`) {
		t.Errorf("bare parent line must remain untouched, got:\n%s", got)
	}
}

func TestDisambiguatePreservesExcludedPaths(t *testing.T) {
	for _, scan := range []bool{false, true} {
		name := "DB"
		if scan {
			name = "scan"
		}
		t.Run(name, func(t *testing.T) {
			vault := t.TempDir()
			for _, dir := range []string{"excluded", "sub"} {
				if err := os.MkdirAll(filepath.Join(vault, dir), 0755); err != nil {
					t.Fatal(err)
				}
			}
			for path, content := range map[string]string{
				"mdhop.toml":    "[build]\nexclude_paths = ['excluded/**']\n",
				"excluded/A.md": "# Excluded A\n",
				"sub/A.md":      "# Included A\n",
				"source.md":     "[[excluded/A]]\n[A](excluded/A.md)\n[[A]]\n",
			} {
				if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			db := openTestDB(t, dbPath(vault))
			defer func() { db.Close() }()
			var phantomID, targetID int64
			if err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ? AND type = 'phantom'", vaultpath.PhantomName("a").String()).Scan(&phantomID); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ? AND exists_flag = 1", vaultpath.Normalize("sub/A.md").NoteKey().String()).Scan(&targetID); err != nil {
				t.Fatal(err)
			}
			assertEdge := func(raw string, wantID int64, wantType linkmodel.NodeType) {
				t.Helper()
				var id int64
				var nodeType linkmodel.NodeType
				if err := db.QueryRow(`SELECT tn.id, tn.type FROM edges e
					JOIN nodes sn ON sn.id = e.source_id JOIN nodes tn ON tn.id = e.target_id
					WHERE sn.path = 'source.md' AND e.raw_link = ?`, raw).Scan(&id, &nodeType); err != nil {
					t.Fatal(err)
				}
				if id != wantID || nodeType != wantType {
					t.Errorf("%s target = (%d, %s), want (%d, %s)", raw, id, nodeType, wantID, wantType)
				}
			}
			assertEdge("[[excluded/A]]", phantomID, linkmodel.NodeTypePhantom)
			assertEdge("[A](excluded/A.md)", phantomID, linkmodel.NodeTypePhantom)
			assertEdge("[[A]]", targetID, linkmodel.NodeTypeNote)

			var result *DisambiguateResult
			var err error
			if scan {
				result, err = DisambiguateScan(vault, DisambiguateOptions{Name: "A"})
			} else {
				result, err = runMutationDisambiguate(t, vault, DisambiguateOptions{Name: "A"})
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Rewritten) != 1 || result.Rewritten[0] != (RewrittenLink{File: "source.md", OldLink: "[[A]]", NewLink: "[[sub/A]]"}) {
				t.Fatalf("unexpected rewrites: %+v", result.Rewritten)
			}
			got, err := os.ReadFile(filepath.Join(vault, "source.md"))
			if err != nil {
				t.Fatal(err)
			}
			if want := "[[excluded/A]]\n[A](excluded/A.md)\n[[sub/A]]\n"; string(got) != want {
				t.Errorf("source.md = %q, want %q", got, want)
			}
			if scan {
				if _, err := Build(vault); err != nil {
					t.Fatal(err)
				}
				db.Close()
				db = openTestDB(t, dbPath(vault))
				// A full build replaces the DB; reopen it and inspect the new IDs.
				if err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", vaultpath.PhantomName("a").String()).Scan(&phantomID); err != nil {
					t.Fatal(err)
				}
				if err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", vaultpath.Normalize("sub/A.md").NoteKey().String()).Scan(&targetID); err != nil {
					t.Fatal(err)
				}
			}
			assertEdge("[[excluded/A]]", phantomID, linkmodel.NodeTypePhantom)
			assertEdge("[A](excluded/A.md)", phantomID, linkmodel.NodeTypePhantom)
			assertEdge("[[sub/A]]", targetID, linkmodel.NodeTypeNote)
		})
	}
}

func TestDisambiguateUnicodeNames(t *testing.T) {
	const original = "[[Caf\u00e9]]\n[[Cafe\u0301|alias]]\n[[Cafe\u0301.md#Heading]]\n[[sub/Cafe\u0301]]\n`[[Cafe\u0301]]`\n"
	const expected = "[[sub/Caf\u00e9]]\n[[sub/Caf\u00e9|alias]]\n[[sub/Caf\u00e9#Heading]]\n[[sub/Cafe\u0301]]\n`[[Cafe\u0301]]`\n"
	for _, scan := range []bool{false, true} {
		mode := "DB"
		if scan {
			mode = "scan"
		}
		t.Run(mode, func(t *testing.T) {
			for _, tc := range []struct {
				label  string
				name   string
				reject bool
			}{
				{label: "NFC", name: "Caf\u00e9"},
				{label: "NFD", name: "Cafe\u0301"},
				{label: "uppercase_suffix", name: "CAFE\u0301.MD"},
				{label: "subdirectory", name: "sub/Cafe\u0301", reject: true},
				{label: "dot_prefix", name: "./Caf\u00e9", reject: true},
			} {
				t.Run(tc.label, func(t *testing.T) {
					vault := t.TempDir()
					if err := os.Mkdir(filepath.Join(vault, "sub"), 0755); err != nil {
						t.Fatal(err)
					}
					for path, content := range map[string]string{
						"sub/Caf\u00e9.md": "# Target\n",
						"source.md":        original,
					} {
						if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0644); err != nil {
							t.Fatal(err)
						}
					}
					var beforeDB []byte
					if !scan {
						if _, err := Build(vault); err != nil {
							t.Fatal(err)
						}
						var err error
						beforeDB, err = os.ReadFile(dbPath(vault))
						if err != nil {
							t.Fatal(err)
						}
					}
					var result *DisambiguateResult
					var err error
					if scan {
						result, err = DisambiguateScan(vault, DisambiguateOptions{Name: tc.name})
					} else {
						result, err = runMutationDisambiguate(t, vault, DisambiguateOptions{Name: tc.name})
					}
					want := expected
					if tc.reject {
						if err == nil || !strings.Contains(err.Error(), "no note found with basename:") {
							t.Fatalf("error = %v, want no candidate", err)
						}
						want = original
					} else {
						if err != nil {
							t.Fatal(err)
						}
						wantRewrites := []RewrittenLink{
							{File: "source.md", OldLink: "[[Caf\u00e9]]", NewLink: "[[sub/Caf\u00e9]]"},
							{File: "source.md", OldLink: "[[Cafe\u0301|alias]]", NewLink: "[[sub/Caf\u00e9|alias]]"},
							{File: "source.md", OldLink: "[[Cafe\u0301.md#Heading]]", NewLink: "[[sub/Caf\u00e9#Heading]]"},
						}
						if len(result.Rewritten) != len(wantRewrites) {
							t.Fatalf("rewrites = %+v, want %+v", result.Rewritten, wantRewrites)
						}
						for i, rewrite := range result.Rewritten {
							if rewrite != wantRewrites[i] {
								t.Errorf("rewrite %d = %+v, want %+v", i, rewrite, wantRewrites[i])
							}
						}
					}
					got, err := os.ReadFile(filepath.Join(vault, "source.md"))
					if err != nil || string(got) != want {
						t.Fatalf("source = %q, want %q (error %v)", got, want, err)
					}
					target, err := os.ReadFile(filepath.Join(vault, "sub/Caf\u00e9.md"))
					if err != nil || string(target) != "# Target\n" {
						t.Fatalf("target changed: %q (error %v)", target, err)
					}
					if scan {
						if _, err := os.Stat(dbPath(vault)); !os.IsNotExist(err) {
							t.Fatalf("scan created DB: %v", err)
						}
					} else if tc.reject {
						afterDB, err := os.ReadFile(dbPath(vault))
						if err != nil || string(afterDB) != string(beforeDB) {
							t.Fatalf("rejected name changed DB (error %v)", err)
						}
					} else {
						db := openTestDB(t, dbPath(vault))
						defer db.Close()
						rows, err := db.Query(`SELECT e.raw_link, tn.path FROM edges e
							JOIN nodes sn ON sn.id = e.source_id JOIN nodes tn ON tn.id = e.target_id
							WHERE sn.path = 'source.md' ORDER BY e.line_start`)
						if err != nil {
							t.Fatal(err)
						}
						defer rows.Close()
						wantRaw := []string{"[[sub/Caf\u00e9]]", "[[sub/Caf\u00e9|alias]]", "[[sub/Caf\u00e9#Heading]]", "[[sub/Cafe\u0301]]"}
						i := 0
						for rows.Next() {
							var raw, path string
							if err := rows.Scan(&raw, &path); err != nil {
								t.Fatal(err)
							}
							if i >= len(wantRaw) || raw != wantRaw[i] || path != "sub/Caf\u00e9.md" {
								t.Fatalf("edge %d = (%q, %q), want rewritten raw link and NFC target", i, raw, path)
							}
							i++
						}
						if err := rows.Err(); err != nil || i != len(wantRaw) {
							t.Fatalf("edges count = %d, want %d (error %v)", i, len(wantRaw), err)
						}
					}
				})
			}
		})
	}
}
