package core

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
)

func TestAddReportsRewriteRollbackFailure(t *testing.T) {
	vault := copyVault(t, "vault_add_disambiguate")
	if err := os.WriteFile(filepath.Join(vault, "C.md"), []byte("[[B]]\n"), 0o644); err != nil {
		t.Fatalf("write C.md: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("# B root\n"), 0o644); err != nil {
		t.Fatalf("write B.md: %v", err)
	}

	oldRewriteWriteFile := rewriteWriteFile
	writeCalls := 0
	rewriteWriteFile = func(diskPath disk.Path, data []byte, perm os.FileMode) error {
		writeCalls++
		if writeCalls == 2 {
			if err := oldRewriteWriteFile(diskPath, data, perm); err != nil {
				return err
			}
			return errors.New("primary rewrite blocked")
		}
		return oldRewriteWriteFile(diskPath, data, perm)
	}
	t.Cleanup(func() { rewriteWriteFile = oldRewriteWriteFile })

	oldRollbackWriteFile := rollbackWriteFile
	rollbackWriteFile = func(disk.Path, []byte, os.FileMode) error {
		return errors.New("restore blocked")
	}
	t.Cleanup(func() { rollbackWriteFile = oldRollbackWriteFile })

	_, err := Add(vault, AddOptions{Files: []string{"B.md"}, AutoDisambiguate: true})
	assertRollbackFailureReported(t, err, "primary rewrite blocked", "restore blocked")
}

func TestAddReportsRestoreFailureAfterTransactionError(t *testing.T) {
	vault := copyVault(t, "vault_add_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("# B root\n"), 0o644); err != nil {
		t.Fatalf("write B.md: %v", err)
	}

	primaryErr := errors.New("transaction update blocked")
	oldRewriteWriteFile := rewriteWriteFile
	applySucceeded := false
	rewriteWriteFile = func(diskPath disk.Path, data []byte, perm os.FileMode) error {
		path := string(diskPath)
		err := oldRewriteWriteFile(diskPath, data, perm)
		if err == nil && filepath.Base(path) == "A.md" && strings.Contains(string(data), "[[sub/B]]") {
			applySucceeded = true
		}
		return err
	}
	t.Cleanup(func() { rewriteWriteFile = oldRewriteWriteFile })

	oldRewriteTxExec := rewriteTxExec
	txAttempted := false
	rewriteTxExec = func(dbExecer, string, ...any) (sql.Result, error) {
		txAttempted = true
		return nil, primaryErr
	}
	t.Cleanup(func() { rewriteTxExec = oldRewriteTxExec })

	oldRollbackWriteFile := rollbackWriteFile
	restoreAttempted := false
	rollbackWriteFile = func(disk.Path, []byte, os.FileMode) error {
		restoreAttempted = true
		return errors.New("restore blocked")
	}
	t.Cleanup(func() { rollbackWriteFile = oldRollbackWriteFile })

	_, err := Add(vault, AddOptions{Files: []string{"B.md"}, AutoDisambiguate: true})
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

func TestAddNewFile(t *testing.T) {
	vault := copyVault(t, "vault_add")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	newPath := filepath.Join(vault, "C.md")
	if err := os.WriteFile(newPath, []byte("[[A]]\n#newtag\n"), 0o644); err != nil {
		t.Fatalf("write C.md: %v", err)
	}

	result, err := Add(vault, AddOptions{Files: []string{"C.md"}})
	if err != nil {
		t.Fatalf("add: %v", err)
	}

	if len(result.Added) != 1 || result.Added[0] != "C.md" {
		t.Errorf("Added = %v, want [C.md]", result.Added)
	}

	notes := queryNodes(t, dbPath(vault), "note")
	var foundC bool
	for _, n := range notes {
		if n.path == "C.md" {
			foundC = true
			if n.existsFlag != 1 {
				t.Errorf("C.md exists_flag = %d, want 1", n.existsFlag)
			}
		}
	}
	if !foundC {
		t.Error("C.md note not found after add")
	}

	edges := queryEdges(t, dbPath(vault), "C.md")
	if len(edges) != 2 {
		t.Fatalf("C.md edges = %d, want 2", len(edges))
	}

	var hasA bool
	for _, e := range edges {
		if e.targetName == "A" && e.linkType == LinkTypeWikilink {
			hasA = true
		}
	}
	if !hasA {
		t.Error("expected edge C→A (wikilink)")
	}

	var hasTag bool
	for _, e := range edges {
		if e.targetName == "#newtag" && e.linkType == LinkTypeTag {
			hasTag = true
		}
	}
	if !hasTag {
		t.Error("expected edge C→#newtag (tag)")
	}
}

func TestAddNormalizesUnicodePathToExistingPhantom(t *testing.T) {
	vault := t.TempDir()
	nfdPath := "Cafe\u0301.md"
	nfcPath := "Caf\u00e9.md"
	if err := os.WriteFile(filepath.Join(vault, "Ref.md"), []byte("[[Caf\u00e9]]\n"), 0o644); err != nil {
		t.Fatalf("write ref: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, nfdPath), []byte("# Cafe\n"), 0o644); err != nil {
		t.Fatalf("write NFD note: %v", err)
	}

	result, err := Add(vault, AddOptions{Files: []string{nfdPath}})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if len(result.Added) != 1 || result.Added[0] != nfcPath {
		t.Fatalf("Added = %v, want [%s]", result.Added, nfcPath)
	}
	if len(result.Promoted) != 1 || result.Promoted[0] != nfcPath {
		t.Fatalf("Promoted = %v, want [%s]", result.Promoted, nfcPath)
	}

	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	var noteCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM nodes WHERE type='note' AND path = ?", nfcPath).Scan(&noteCount); err != nil {
		t.Fatalf("count NFC note: %v", err)
	}
	if noteCount != 1 {
		t.Fatalf("NFC note count = %d, want 1", noteCount)
	}
	var nfdCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM nodes WHERE type='note' AND path = ?", nfdPath).Scan(&nfdCount); err != nil {
		t.Fatalf("count NFD note: %v", err)
	}
	if nfdCount != 0 {
		t.Fatalf("NFD note count = %d, want 0", nfdCount)
	}
}

func TestAddRejectsUnicodeEquivalentExistingIndexPath(t *testing.T) {
	vault := t.TempDir()
	nfdPath := "Cafe\u0301.md"
	nfcPath := "Caf\u00e9.md"
	if err := os.WriteFile(filepath.Join(vault, nfdPath), []byte("# Cafe\n"), 0o644); err != nil {
		t.Fatalf("write NFD note: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	db := openTestDB(t, dbPath(vault))
	_, err := db.Exec(
		"UPDATE nodes SET node_key = ?, path = ?, name = ? WHERE node_key = ?",
		"note:path:"+nfdPath, nfdPath, "Cafe\u0301", noteKey(nfcPath),
	)
	if err != nil {
		db.Close()
		t.Fatalf("simulate pre-v0.12 NFD row: %v", err)
	}
	db.Close()

	_, err = Add(vault, AddOptions{Files: []string{nfcPath}})
	if err == nil {
		t.Fatal("add succeeded, want already registered error")
	}
	if !strings.Contains(err.Error(), ErrFileAlreadyRegistered.Error()) {
		t.Fatalf("error = %v, want %v", err, ErrFileAlreadyRegistered)
	}
}

func TestAddMultipleFiles(t *testing.T) {
	vault := copyVault(t, "vault_add")
	// Build with only A.md and B.md.
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.WriteFile(filepath.Join(vault, "C.md"), []byte("[[D]]\n"), 0o644); err != nil {
		t.Fatalf("write C.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "D.md"), []byte("[[C]]\n"), 0o644); err != nil {
		t.Fatalf("write D.md: %v", err)
	}

	result, err := Add(vault, AddOptions{Files: []string{"C.md", "D.md"}})
	if err != nil {
		t.Fatalf("add: %v", err)
	}

	if len(result.Added) != 2 {
		t.Errorf("Added = %v, want 2 files", result.Added)
	}

	// Cross-references should resolve to actual notes, not phantoms.
	edgesC := queryEdges(t, dbPath(vault), "C.md")
	if len(edgesC) != 1 {
		t.Fatalf("C.md edges = %d, want 1", len(edgesC))
	}
	if edgesC[0].targetType != NodeTypeNote || edgesC[0].targetName != "D" {
		t.Errorf("C→D edge: type=%s name=%s, want note/D", edgesC[0].targetType, edgesC[0].targetName)
	}

	edgesD := queryEdges(t, dbPath(vault), "D.md")
	if len(edgesD) != 1 {
		t.Fatalf("D.md edges = %d, want 1", len(edgesD))
	}
	if edgesD[0].targetType != NodeTypeNote || edgesD[0].targetName != "C" {
		t.Errorf("D→C edge: type=%s name=%s, want note/C", edgesD[0].targetType, edgesD[0].targetName)
	}
}

func TestAddFileNotOnDisk(t *testing.T) {
	vault := copyVault(t, "vault_add")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := Add(vault, AddOptions{Files: []string{"NotOnDisk.md"}})
	if err == nil || !strings.Contains(err.Error(), "file not found") {
		t.Errorf("expected file not found error, got: %v", err)
	}
}

func TestAddNoDB(t *testing.T) {
	vault := copyVault(t, "vault_add")
	_, err := Add(vault, AddOptions{Files: []string{"A.md"}})
	if err == nil || !strings.Contains(err.Error(), "index not found") {
		t.Errorf("expected index not found error, got: %v", err)
	}
}

func TestAddPhantomPromotion(t *testing.T) {
	// A.md links to [[NonExistent]] and [[Missing|alias]]; only NonExistent is added.
	vault := copyVault(t, "vault_build_phantom")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "NonExistent.md"), []byte("# NonExistent\n\nNow I exist.\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	result, err := Add(vault, AddOptions{Files: []string{"NonExistent.md"}})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if len(result.Promoted) != 1 || result.Promoted[0] != "NonExistent.md" {
		t.Errorf("Promoted = %v, want [NonExistent.md]", result.Promoted)
	}
	want := map[string]string{"[[NonExistent]]": noteKey("NonExistent.md"), "[[Missing|alias]]": phantomKey("missing")}
	for _, edge := range queryEdges(t, dbPath(vault), "A.md") {
		if key, ok := want[edge.rawLink]; ok && edge.targetKey != key {
			t.Errorf("%s targets %s, want %s", edge.rawLink, edge.targetKey, key)
		}
	}
	// The full build drops the promoted phantom and keeps the referenced one.
	before := indexSnapshot(t, vault)
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	if after := indexSnapshot(t, vault); !reflect.DeepEqual(before, after) {
		t.Fatalf("incremental graph differs from build:\n%v\n%v", before, after)
	}
}

func TestAddCausesExistingAmbiguityNoRoot(t *testing.T) {
	// sub/B.md is the old unique target. Adding sub2/B.md → Pattern A, old target NOT root → error.
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(vault, "sub2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[B]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub", "B.md"), []byte("# B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.WriteFile(filepath.Join(vault, "sub2", "B.md"), []byte("# B2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	beforeNotes := countNotes(t, dbPath(vault))
	beforeEdges := countEdges(t, dbPath(vault))

	_, err := Add(vault, AddOptions{Files: []string{"sub2/B.md"}})
	if err == nil {
		t.Fatal("expected existing ambiguity error, got nil")
	}
	if !errors.Is(err, ErrAddingMakesAmbiguous) {
		t.Errorf("errors.Is(err, ErrAddingMakesAmbiguous) = false, err: %v", err)
	}
	if !strings.Contains(err.Error(), "B") {
		t.Errorf("expected conflicting basename B in error, got: %v", err)
	}

	afterNotes := countNotes(t, dbPath(vault))
	afterEdges := countEdges(t, dbPath(vault))
	if beforeNotes != afterNotes {
		t.Errorf("notes changed: %d → %d", beforeNotes, afterNotes)
	}
	if beforeEdges != afterEdges {
		t.Errorf("edges changed: %d → %d", beforeEdges, afterEdges)
	}
}

func TestAddPartialErrorNoChanges(t *testing.T) {
	vault := copyVault(t, "vault_add")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.WriteFile(filepath.Join(vault, "C.md"), []byte("# C\n"), 0o644); err != nil {
		t.Fatalf("write C.md: %v", err)
	}

	beforeNotes := countNotes(t, dbPath(vault))
	beforeEdges := countEdges(t, dbPath(vault))

	_, err := Add(vault, AddOptions{Files: []string{"C.md", "A.md"}})
	if err == nil || !strings.Contains(err.Error(), "file already registered") {
		t.Errorf("expected file already registered error, got: %v", err)
	}

	afterNotes := countNotes(t, dbPath(vault))
	afterEdges := countEdges(t, dbPath(vault))
	if beforeNotes != afterNotes {
		t.Errorf("notes changed: %d → %d", beforeNotes, afterNotes)
	}
	if beforeEdges != afterEdges {
		t.Errorf("edges changed: %d → %d", beforeEdges, afterEdges)
	}
}

func TestAddRejectsOutsideFile(t *testing.T) {
	for _, input := range []string{"../Outside.md", "sub/../../Outside.md", ".."} {
		t.Run(input, func(t *testing.T) {
			vault := copyVault(t, "vault_add_disambiguate")
			outside := filepath.Join(filepath.Dir(vault), "Outside.md")
			outsideContent := []byte("---\ntitle: External marker\n---\n[[ExternalTarget]]\n")
			if err := os.WriteFile(outside, outsideContent, 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := Build(vault); err != nil {
				t.Fatalf("build: %v", err)
			}
			// This valid input would rewrite existing basename links if applied.
			if err := os.MkdirAll(filepath.Join(vault, "sub2"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(vault, "sub2/B.md"), []byte("---\ntitle: Inside marker\n---\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			paths := []string{dbPath(vault), outside, filepath.Join(vault, "A.md"), filepath.Join(vault, "sub2/B.md")}
			before := make([][]byte, len(paths))
			for i, path := range paths {
				var err error
				before[i], err = os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, files := range [][]string{{input}, {"sub2/B.md", input}} {
				result, err := Add(vault, AddOptions{Files: files, AutoDisambiguate: true})
				if err == nil || !strings.Contains(err.Error(), "path escapes vault: "+input) {
					t.Fatalf("Add(%v) = %v, want path escape error", files, err)
				}
				if result != nil {
					t.Fatalf("Add(%v) returned result on rejection: %+v", files, result)
				}
				// Byte equality of the DB covers nodes, meta, and edges together.
				for i, path := range paths {
					after, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(before[i], after) {
						t.Errorf("Add(%v) changed %s", files, path)
					}
				}
			}
		})
	}
}

func TestAddAcceptsParentReferenceWithinVault(t *testing.T) {
	vault := copyVault(t, "vault_add")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Inside.md"), []byte("---\ntitle: Inside\n---\n[[A]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := Add(vault, AddOptions{Files: []string{"sub/../Inside.md", "Inside.md"}})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if len(result.Added) != 1 || result.Added[0] != "Inside.md" {
		t.Fatalf("added = %v, want [Inside.md]", result.Added)
	}
	meta := queryMetaForPath(t, dbPath(vault), "Inside.md")
	if len(meta) != 1 || meta[0].Value != "Inside" {
		t.Fatalf("meta = %+v, want title=Inside", meta)
	}
}

func TestAddVaultEscape(t *testing.T) {
	for name, content := range map[string]string{
		"relative":             "[link](../outside.md)\n",
		"non-relative":         "[link](sub/../../outside.md)\n",
		"frontmatter wikilink": "---\nparent: \"[[../escape]]\"\n---\n# C\n",
	} {
		t.Run(name, func(t *testing.T) {
			vault := copyVault(t, "vault_add")
			if _, err := Build(vault); err != nil {
				t.Fatalf("build: %v", err)
			}
			if err := os.WriteFile(filepath.Join(vault, "Escape.md"), []byte(content), 0o644); err != nil {
				t.Fatalf("write: %v", err)
			}
			beforeDB, err := os.ReadFile(dbPath(vault))
			if err != nil {
				t.Fatal(err)
			}
			_, err = Add(vault, AddOptions{Files: []string{"Escape.md"}})
			if !errors.Is(err, ErrLinkEscapesVault) {
				t.Fatalf("Add error = %v, want %v", err, ErrLinkEscapesVault)
			}
			afterDB, err := os.ReadFile(dbPath(vault))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(beforeDB, afterDB) {
				t.Error("rejected add changed DB bytes")
			}
		})
	}
}

func TestAddAutoDisambiguateBasic(t *testing.T) {
	// Pattern A: existing unique note (sub/B.md) becomes ambiguous when adding B.md.
	// With AutoDisambiguate enabled, A.md's links should be rewritten to sub/B.
	vault := copyVault(t, "vault_add_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Create B.md at root to cause basename collision.
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("# B root\n"), 0o644); err != nil {
		t.Fatalf("write B.md: %v", err)
	}

	result, err := Add(vault, AddOptions{
		Files:            []string{"B.md"},
		AutoDisambiguate: true,
	})
	if err != nil {
		t.Fatalf("add: %v", err)
	}

	if len(result.Added) != 1 || result.Added[0] != "B.md" {
		t.Errorf("Added = %v, want [B.md]", result.Added)
	}

	if len(result.Rewritten) != 3 {
		t.Fatalf("Rewritten = %d, want 3", len(result.Rewritten))
	}

	content, err := os.ReadFile(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatalf("read A.md: %v", err)
	}
	lines := strings.Split(string(content), "\n")
	// [[B]] → [[sub/B]]
	if lines[0] != "[[sub/B]]" {
		t.Errorf("line 1 = %q, want [[sub/B]]", lines[0])
	}
	// [[B|alias]] → [[sub/B|alias]]
	if lines[1] != "[[sub/B|alias]]" {
		t.Errorf("line 2 = %q, want [[sub/B|alias]]", lines[1])
	}
	// [[B#Heading]] → [[sub/B#Heading]]
	if lines[2] != "[[sub/B#Heading]]" {
		t.Errorf("line 3 = %q, want [[sub/B#Heading]]", lines[2])
	}
	// Markdown paths stay source-relative and are not collateral basename rewrites.
	if lines[3] != "[link](B.md)" {
		t.Errorf("line 4 = %q, want [link](B.md)", lines[3])
	}
	// The unchanged destination retains its fragment.
	if lines[4] != "[link2](B.md#frag)" {
		t.Errorf("line 5 = %q, want [link2](B.md#frag)", lines[4])
	}

	for _, e := range queryEdges(t, dbPath(vault), "A.md") {
		if isPathLinkType(e.linkType) && isBasenameRawLink(e.rawLink, "", e.linkType) {
			t.Errorf("edge raw_link %q is still a basename link after rewrite", e.rawLink)
		}
	}
	// The stored mtime must match disk, or the next mutation sees A.md as stale.
	info, err := os.Stat(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatalf("stat A.md: %v", err)
	}
	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	var dbMtime int64
	if err := db.QueryRow("SELECT mtime FROM nodes WHERE path = 'A.md'").Scan(&dbMtime); err != nil {
		t.Fatalf("query mtime: %v", err)
	}
	if dbMtime != info.ModTime().Unix() {
		t.Errorf("A.md mtime: DB=%d, disk=%d", dbMtime, info.ModTime().Unix())
	}
}

func TestAddRootTargetKeepsBasenameLinks(t *testing.T) {
	// Old target B.md is at root, so adding sub/B.md keeps [[B]] resolving to it
	// (Pattern A skip). The skip must not depend on auto-disambiguate.
	vault := copyVault(t, "vault_add_disambiguate_root")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub", "B.md"), []byte("# B sub\n"), 0o644); err != nil {
		t.Fatalf("write sub/B.md: %v", err)
	}

	result, err := Add(vault, AddOptions{Files: []string{"sub/B.md"}})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if len(result.Added) != 1 || len(result.Rewritten) != 0 {
		t.Errorf("Added = %v, Rewritten = %v; want sub/B.md added without rewrites", result.Added, result.Rewritten)
	}
	for _, source := range []string{"A.md", "sub/Source.md"} {
		content, err := os.ReadFile(filepath.Join(vault, source))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(string(content)); got != "[[B]]" {
			t.Errorf("%s = %q, want [[B]] (unchanged)", source, got)
		}
		for _, edge := range queryEdges(t, dbPath(vault), source) {
			if edge.targetKey != noteKey("B.md") {
				t.Errorf("%s %s targets %s, want root B.md", source, edge.rawLink, edge.targetKey)
			}
		}
	}
	// A full rebuild accepts the same vault and yields the same index.
	before := indexSnapshot(t, vault)
	if _, err := Build(vault); err != nil {
		t.Fatalf("rebuild after add: %v", err)
	}
	if after := indexSnapshot(t, vault); !reflect.DeepEqual(before, after) {
		t.Fatalf("incremental graph differs from build:\n%v\n%v", before, after)
	}
}

func TestAddAutoDisambiguatePatternBNoRoot(t *testing.T) {
	// Pattern B: phantom + 2 new files, both in subdirs (no root) → error.
	vault := copyVault(t, "vault_build_phantom")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(vault, "sub1"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(vault, "sub2"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub1", "NonExistent.md"), []byte("# NE1\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub2", "NonExistent.md"), []byte("# NE2\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	beforeNotes := countNotes(t, dbPath(vault))
	beforeEdges := countEdges(t, dbPath(vault))
	beforeA, err := os.ReadFile(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	var phantomID int64
	if err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ? AND type = 'phantom'", phantomKey("nonexistent")).Scan(&phantomID); err != nil {
		t.Fatalf("query phantom: %v", err)
	}
	var targetBefore int64
	if err := db.QueryRow(`SELECT e.target_id FROM edges e JOIN nodes n ON n.id = e.source_id
		WHERE n.path = 'A.md' AND e.raw_link = '[[NonExistent]]'`).Scan(&targetBefore); err != nil {
		t.Fatalf("query link target: %v", err)
	}
	if targetBefore != phantomID {
		t.Fatalf("link target = %d, want phantom %d", targetBefore, phantomID)
	}

	_, err = Add(vault, AddOptions{
		Files:            []string{"sub1/NonExistent.md", "sub2/NonExistent.md"},
		AutoDisambiguate: true,
	})
	if !errors.Is(err, ErrAddingMakesAmbiguous) {
		t.Errorf("expected ErrAddingMakesAmbiguous, got: %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), "nonexistent") {
		t.Errorf("expected conflicting basename in error, got: %v", err)
	}
	if got := countNotes(t, dbPath(vault)); got != beforeNotes {
		t.Errorf("notes changed: %d → %d", beforeNotes, got)
	}
	if got := countEdges(t, dbPath(vault)); got != beforeEdges {
		t.Errorf("edges changed: %d → %d", beforeEdges, got)
	}
	var phantomType, phantomName string
	if err := db.QueryRow("SELECT type, name FROM nodes WHERE id = ?", phantomID).Scan(&phantomType, &phantomName); err != nil {
		t.Fatalf("query phantom after add: %v", err)
	}
	if phantomType != "phantom" || phantomName != "NonExistent" {
		t.Errorf("phantom changed: type=%q name=%q", phantomType, phantomName)
	}
	var targetAfter int64
	if err := db.QueryRow(`SELECT e.target_id FROM edges e JOIN nodes n ON n.id = e.source_id
		WHERE n.path = 'A.md' AND e.raw_link = '[[NonExistent]]'`).Scan(&targetAfter); err != nil {
		t.Fatalf("query link target after add: %v", err)
	}
	if targetAfter != targetBefore {
		t.Errorf("link target changed: %d → %d", targetBefore, targetAfter)
	}
	for path, want := range map[string]string{
		"A.md":                string(beforeA),
		"sub1/NonExistent.md": "# NE1\n",
		"sub2/NonExistent.md": "# NE2\n",
	} {
		got, err := os.ReadFile(filepath.Join(vault, path))
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if string(got) != want {
			t.Errorf("%s changed: %q", path, got)
		}
	}
	for _, dir := range []string{"sub1", "sub2"} {
		entries, err := os.ReadDir(filepath.Join(vault, dir))
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != "NonExistent.md" {
			t.Errorf("unexpected files in %s: %v", dir, entries)
		}
	}
}

func TestAddAutoDisambiguateNewFileWithRootPriority(t *testing.T) {
	// New file C.md has [[B]]. B.md at root + sub/B.md → root priority → success.
	vault := copyVault(t, "vault_add_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("# B root\n"), 0o644); err != nil {
		t.Fatalf("write B.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "C.md"), []byte("[[B]]\n"), 0o644); err != nil {
		t.Fatalf("write C.md: %v", err)
	}

	result, err := Add(vault, AddOptions{
		Files:            []string{"B.md", "C.md"},
		AutoDisambiguate: true,
	})
	if err != nil {
		t.Fatalf("expected success (root priority), got: %v", err)
	}
	if len(result.Added) != 2 {
		t.Errorf("Added = %v, want 2 files", result.Added)
	}
	edges := queryEdges(t, dbPath(vault), "C.md")
	if len(edges) != 1 || edges[0].targetKey != noteKey("B.md") {
		t.Errorf("C.md edges = %+v, want [[B]] to root B.md", edges)
	}
}

func TestAddAutoDisambiguateNewFileAmbiguousNoRoot(t *testing.T) {
	// New file has [[B]], sub/B.md exists, add sub2/B.md (no root B) → ambiguous → error.
	vault := copyVault(t, "vault_add_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(vault, "sub2"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub2", "B.md"), []byte("# B2\n"), 0o644); err != nil {
		t.Fatalf("write sub2/B.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "C.md"), []byte("[[B]]\n"), 0o644); err != nil {
		t.Fatalf("write C.md: %v", err)
	}

	beforeA, err := os.ReadFile(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatal(err)
	}
	beforeDB, err := os.ReadFile(dbPath(vault))
	if err != nil {
		t.Fatal(err)
	}

	// A.md's collateral rewrite is valid; the new file's link must still reject the batch.
	_, err = Add(vault, AddOptions{
		Files:            []string{"sub2/B.md", "C.md"},
		AutoDisambiguate: true,
	})
	if !errors.Is(err, ErrAmbiguousLink) {
		t.Fatalf("Add error = %v, want %v", err, ErrAmbiguousLink)
	}
	if afterA, err := os.ReadFile(filepath.Join(vault, "A.md")); err != nil || !bytes.Equal(beforeA, afterA) {
		t.Errorf("A.md changed on rejection: %q (error %v)", afterA, err)
	}
	if afterDB, err := os.ReadFile(dbPath(vault)); err != nil || !bytes.Equal(beforeDB, afterDB) {
		t.Errorf("rejected add changed DB bytes (error %v)", err)
	}
}

func TestAddAutoDisambiguateStaleMtimeErrors(t *testing.T) {
	// If source file mtime doesn't match DB, error should occur with no changes.
	vault := copyVault(t, "vault_add_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Tamper with A.md's mtime in DB to simulate stale state. We edit the DB
	// directly rather than rewriting the file because os.WriteFile within the
	// same second yields the same Unix mtime, so a file write alone cannot
	// simulate staleness.
	db := openTestDB(t, dbPath(vault))
	if _, err := db.Exec("UPDATE nodes SET mtime_ns = mtime_ns - 100000000000 WHERE path = 'A.md'"); err != nil {
		db.Close()
		t.Fatalf("update mtime: %v", err)
	}
	db.Close()

	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("# B root\n"), 0o644); err != nil {
		t.Fatalf("write B.md: %v", err)
	}

	beforeNotes := countNotes(t, dbPath(vault))
	_, err := Add(vault, AddOptions{
		Files:            []string{"B.md"},
		AutoDisambiguate: true,
	})
	if err == nil || !strings.Contains(err.Error(), "source file is stale") {
		t.Errorf("expected stale error, got: %v", err)
	}

	// DB should be unchanged (no new notes added).
	afterNotes := countNotes(t, dbPath(vault))
	if beforeNotes != afterNotes {
		t.Errorf("notes changed: %d → %d", beforeNotes, afterNotes)
	}

	// A.md content should not have been rewritten.
	content, err := os.ReadFile(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatalf("read A.md: %v", err)
	}
	if strings.Contains(string(content), "sub/B") {
		t.Error("A.md should not have been rewritten on stale error")
	}
}

func TestAddSelfLinkNotBlockedByAmbiguity(t *testing.T) {
	// A self-link like [[#Heading]] should not be treated as a basename link,
	// so adding a file with the same basename should be allowed.
	vault := copyVault(t, "vault_add")

	if err := os.MkdirAll(filepath.Join(vault, "existing"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "existing", "Note.md"), []byte("# Note\n\n[[#Heading]]\n[self](./Note.md#other)\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Add a same-basename file without a root note to exercise ambiguity checks.
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub", "Note.md"), []byte("# Note2\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	_, err := Add(vault, AddOptions{Files: []string{"sub/Note.md"}})
	if err != nil {
		t.Fatalf("add should succeed but got: %v", err)
	}

	nodes := queryNodes(t, dbPath(vault), NodeTypeNote)
	for _, path := range []string{"existing/Note.md", "sub/Note.md"} {
		var found bool
		for _, node := range nodes {
			if node.nodeKey == noteKey(path) {
				found = true
				if node.path != path || node.existsFlag != 1 {
					t.Errorf("node %s = %+v, want path %s and exists_flag=1", path, node, path)
				}
			}
		}
		if !found {
			t.Errorf("node %s not found", path)
		}
	}

	edges := queryEdges(t, dbPath(vault), "existing/Note.md")
	if len(edges) != 2 {
		t.Fatalf("existing/Note.md edges = %+v, want 2 self-links", edges)
	}
	for i, want := range []struct {
		linkType LinkType
		rawLink  string
		subpath  string
	}{
		{LinkTypeWikilink, "[[#Heading]]", "#Heading"},
		{LinkTypeMarkdown, "[self](./Note.md#other)", "#other"},
	} {
		edge := edges[i]
		if edge.targetKey != noteKey("existing/Note.md") || edge.targetType != NodeTypeNote ||
			edge.linkType != want.linkType || edge.rawLink != want.rawLink || edge.subpath != want.subpath {
			t.Errorf("edge %d = %+v, want target %s, type note, link type %s, raw link %q, subpath %q",
				i, edge, noteKey("existing/Note.md"), want.linkType, want.rawLink, want.subpath)
		}
	}
	if edges := queryEdges(t, dbPath(vault), "sub/Note.md"); len(edges) != 0 {
		t.Errorf("sub/Note.md edges = %+v, want none", edges)
	}
}

// --- Meta add tests ---

func TestAddMetaInsert(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"),
		[]byte("[meta]\n[meta.types]\ndate = 'date'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("---\ntitle: Hello\nauthor: Alice\ndate: not-a-date\n---\ncontent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := Add(vault, AddOptions{Files: []string{"B.md"}})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if len(result.Warnings) != 1 {
		t.Errorf("expected 1 warning for the invalid date, got %d: %v", len(result.Warnings), result.Warnings)
	}

	got := map[string]string{}
	for _, m := range queryMetaForPath(t, dbPath(vault), "B.md") {
		got[m.Key] = m.Value
	}
	if got["author"] != "Alice" || got["title"] != "Hello" {
		t.Errorf("meta = %v, want author=Alice and title=Hello", got)
	}
}

func TestAddInvalidConfig(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	beforeNotes := countNotes(t, dbPath(vault))

	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte("[meta]\n[meta.types]\ndate = 'invalid_type'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Add(vault, AddOptions{Files: []string{"B.md"}})
	if err == nil {
		t.Fatal("expected error for invalid config")
	}
	if !strings.Contains(err.Error(), "unknown type") {
		t.Errorf("unexpected error: %v", err)
	}

	afterNotes := countNotes(t, dbPath(vault))
	if beforeNotes != afterNotes {
		t.Errorf("notes changed: %d → %d", beforeNotes, afterNotes)
	}
}

// Pattern A with a frontmatter wikilink: sub/B.md is the unique B at build
// time, A.md frontmatter has a quoted basename link to B and a bare parent
// line that must stay untouched. Adding root B.md must trigger
// auto-disambiguate and rewrite only the quoted occurrence to [[sub/B]].
func TestAddAutoDisambiguateFrontmatterWikilink(t *testing.T) {
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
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
	if err := os.WriteFile(filepath.Join(vault, "sub", "B.md"), []byte("# B sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Create root B.md to trigger Pattern A auto-disambiguate.
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("# B root\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := Add(vault, AddOptions{
		Files:            []string{"B.md"},
		AutoDisambiguate: true,
	})
	if err != nil {
		t.Fatalf("add: %v", err)
	}

	// Only the quoted [[B]] is a frontmatter_wikilink edge.
	var rewriteCount int
	for _, r := range result.Rewritten {
		if r.File == "A.md" && r.OldLink == "[[B]]" {
			rewriteCount++
			if r.NewLink != "[[sub/B]]" {
				t.Errorf("rewrite NewLink = %q, want [[sub/B]]", r.NewLink)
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
		t.Fatal(err)
	}
	got := string(content)
	if !strings.Contains(got, `related: "[[sub/B]]"`) {
		t.Errorf("A.md should contain quoted form, got:\n%s", got)
	}
	if !strings.Contains(got, `parent: [[B]]`) {
		t.Errorf("bare parent line must remain untouched, got:\n%s", got)
	}

	// DB edges must reflect the rewritten rawLinks (not stale).
	edges := queryEdges(t, dbPath(vault), "A.md")
	var fmEdges int
	for _, e := range edges {
		if e.linkType != LinkTypeFrontmatterWikilink {
			continue
		}
		fmEdges++
		if e.rawLink != "[[sub/B]]" {
			t.Errorf("DB edge raw_link = %q, want [[sub/B]] (stale or unrewritten)", e.rawLink)
		}
	}
	if fmEdges != 1 {
		t.Errorf("frontmatter_wikilink edges in A.md = %d, want 1", fmEdges)
	}
}

func TestAddRejectsNonMarkdownBeforeMutation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		files   []string
		invalid string
	}{
		{"text", []string{"data.txt"}, "data.txt"},
		{"image", []string{"image.png"}, "image.png"},
		{"mixed batch", []string{"B.md", "data.txt"}, "data.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := copyVault(t, "vault_add_disambiguate")
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			// Adding B.md alone would rewrite the existing basename links in A.md.
			for _, path := range []string{"B.md", "data.txt", "image.png"} {
				if err := os.WriteFile(filepath.Join(vault, path), []byte("[[Unexpected]]\n#unexpected\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			snapshot := func() map[string]string {
				files := map[string]string{}
				if err := filepath.WalkDir(vault, func(path string, entry os.DirEntry, err error) error {
					if err != nil {
						return err
					}
					if entry.IsDir() {
						files[path] = "directory"
						return nil
					}
					content, err := os.ReadFile(path)
					files[path] = string(content)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				return files
			}
			beforeFiles := snapshot()
			beforeIndex := indexSnapshot(t, vault)
			beforeDB, err := os.ReadFile(dbPath(vault))
			if err != nil {
				t.Fatal(err)
			}
			result, err := Add(vault, AddOptions{Files: tc.files, AutoDisambiguate: true})
			if err == nil || !strings.Contains(err.Error(), "Markdown note (.md)") || !strings.Contains(err.Error(), tc.invalid) {
				t.Fatalf("result=%v error=%v, want Markdown rejection for %s", result, err, tc.invalid)
			}
			if after := snapshot(); !reflect.DeepEqual(beforeFiles, after) {
				t.Fatal("rejected add changed vault contents or left temporary files")
			}
			if after := indexSnapshot(t, vault); !reflect.DeepEqual(beforeIndex, after) {
				t.Fatalf("rejected add changed index: before=%v after=%v", beforeIndex, after)
			}
			afterDB, err := os.ReadFile(dbPath(vault))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(beforeDB, afterDB) {
				t.Fatal("rejected add changed DB bytes")
			}
		})
	}
}

func TestAddAcceptsCaseInsensitiveMarkdownExtension(t *testing.T) {
	for _, extension := range []string{".md", ".MD", ".mD"} {
		t.Run(extension, func(t *testing.T) {
			vault := copyVault(t, "vault_add")
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			path := "C" + extension
			if err := os.WriteFile(filepath.Join(vault, path), []byte("[[A]]\n#newtag\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			result, err := Add(vault, AddOptions{Files: []string{path}})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Added) != 1 || result.Added[0] != path {
				t.Fatalf("Added=%v, want [%s]", result.Added, path)
			}
			if edges := queryEdges(t, dbPath(vault), path); len(edges) != 2 {
				t.Fatalf("edges=%v, want link and tag", edges)
			}
			found := false
			for _, node := range queryNodes(t, dbPath(vault), "note") {
				if node.path == path {
					found = true
				}
			}
			if !found {
				t.Fatalf("%s not registered as note", path)
			}
		})
	}
}

func TestAddCaseInsensitiveEntryPreflight(t *testing.T) {
	for _, tc := range []struct {
		name       string
		registered string
		files      []string
		newEntry   bool
		diskPath   string
		lookupPath string
	}{
		{"basename", "Notes/A.md", []string{"Notes/a.md"}, false, "", ""},
		{"parent", "Notes/A.md", []string{"notes/A.md"}, false, "", ""},
		{"registered alternate spelling", "notes/a.md", []string{"Notes/A.md"}, false, "", ""},
		{"mixed batch", "Notes/A.md", []string{"New.md", "notes/a.md"}, false, "", ""},
		{"new entry batch", "", []string{"Notes/A.md", "notes/a.md"}, true, "", ""},
		{"Unicode registered entry", "Notes/ß.md", []string{"Notes/SS.md"}, false, "Notes/ß.md", "Notes/SS.md"},
		{"Unicode new entry batch", "", []string{"Notes/ß.md", "Notes/SS.md"}, true, "Notes/ß.md", "Notes/SS.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			diskPath, lookupPath := tc.diskPath, tc.lookupPath
			if diskPath == "" {
				diskPath = "Notes/A.md"
			}
			if lookupPath == "" {
				lookupPath = "notes/a.md"
			}
			ref := "[[" + strings.TrimSuffix(diskPath, ".md") + "]]\n"
			write := func(path, content string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(filepath.Join(vault, path)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			write(diskPath, "# A\n")
			if _, err := os.Stat(filepath.Join(vault, lookupPath)); os.IsNotExist(err) {
				t.Skip("filesystem distinguishes this case spelling")
			} else if err != nil {
				t.Fatal(err)
			}
			if tc.newEntry || tc.registered == "notes/a.md" {
				if err := os.Remove(filepath.Join(vault, diskPath)); err != nil {
					t.Fatal(err)
				}
			}
			write("Ref.md", ref)
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			// Store an alternate spelling through the public API too.
			if tc.registered == "notes/a.md" {
				write(diskPath, "# A\n")
				if _, err := Add(vault, AddOptions{Files: []string{tc.registered}}); err != nil {
					t.Fatal(err)
				}
			}
			write("New.md", "# New\n")
			if tc.newEntry {
				write(diskPath, "# A\n")
			}
			db := openTestDB(t, dbPath(vault))
			beforeIDs := queryExistingPathNodeIDs(t, db)
			db.Close()
			beforeNodes := queryNodes(t, dbPath(vault), NodeTypeNote)
			beforeEdges := queryEdges(t, dbPath(vault), "Ref.md")
			_, err := Add(vault, AddOptions{Files: tc.files, AutoDisambiguate: true})
			if !errors.Is(err, ErrFileAlreadyRegistered) {
				t.Fatalf("Add error = %v, want %v", err, ErrFileAlreadyRegistered)
			}
			db = openTestDB(t, dbPath(vault))
			afterIDs := queryExistingPathNodeIDs(t, db)
			db.Close()
			if !reflect.DeepEqual(beforeIDs, afterIDs) {
				t.Fatalf("node IDs changed: %v -> %v", beforeIDs, afterIDs)
			}
			if got := queryNodes(t, dbPath(vault), NodeTypeNote); !reflect.DeepEqual(beforeNodes, got) {
				t.Fatalf("notes changed: %v -> %v", beforeNodes, got)
			}
			if got := queryEdges(t, dbPath(vault), "Ref.md"); !reflect.DeepEqual(beforeEdges, got) {
				t.Fatalf("edges changed: %v -> %v", beforeEdges, got)
			}
			for path, want := range map[string]string{"Ref.md": ref, diskPath: "# A\n", "New.md": "# New\n"} {
				got, err := os.ReadFile(filepath.Join(vault, path))
				if err != nil || string(got) != want {
					t.Fatalf("%s content = %q, error = %v", path, got, err)
				}
			}
		})
	}
}

func TestAddCaseSensitiveEntries(t *testing.T) {
	vault := t.TempDir()
	if err := os.Mkdir(filepath.Join(vault, "Notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Notes/A.md"), []byte("# A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(vault, "Notes/a.md")); err == nil {
		t.Skip("filesystem does not distinguish case; exercised by TestAddCaseInsensitiveEntryPreflight")
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	if _, err := Add(vault, AddOptions{Files: []string{"Notes/a.md"}}); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("Add missing spelling = %v, want %v", err, ErrFileNotFound)
	}
	// No links: basename ambiguity/root collision rules are independent of entry identity.
	if err := os.WriteFile(filepath.Join(vault, "Notes/a.md"), []byte("# a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Add(vault, AddOptions{Files: []string{"Notes/a.md"}}); err != nil {
		t.Fatal(err)
	}
	if got := countNotes(t, dbPath(vault)); got != 2 {
		t.Fatalf("note count = %d, want 2", got)
	}
	if err := os.Mkdir(filepath.Join(vault, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "notes/A.md"), []byte("# another A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Add(vault, AddOptions{Files: []string{"notes/A.md"}}); err != nil {
		t.Fatal(err)
	}
	if got := countNotes(t, dbPath(vault)); got != 3 {
		t.Fatalf("note count = %d, want 3", got)
	}
}

func TestAddDistinctLinkAliases(t *testing.T) {
	for _, kind := range []string{"hardlink", "symlink", "directory symlink"} {
		t.Run(kind, func(t *testing.T) {
			vault := t.TempDir()
			if err := os.Mkdir(filepath.Join(vault, "Notes"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(vault, "Notes/A.md"), []byte("# A\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			alias := "Alias.md"
			var err error
			switch kind {
			case "hardlink":
				err = os.Link(filepath.Join(vault, "Notes/A.md"), filepath.Join(vault, alias))
			case "symlink":
				err = os.Symlink("Notes/A.md", filepath.Join(vault, alias))
			case "directory symlink":
				alias = "Alias/A.md"
				err = os.Symlink("Notes", filepath.Join(vault, "Alias"))
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Add(vault, AddOptions{Files: []string{alias}}); err != nil {
				t.Fatalf("Add %s = %v", kind, err)
			}
			if got := countNotes(t, dbPath(vault)); got != 2 {
				t.Fatalf("note count = %d, want 2", got)
			}
		})
	}
}

func TestAddUnicodeCaseWithDistinctHardlink(t *testing.T) {
	vault := t.TempDir()
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "ß.md"), []byte("# note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	original, err := os.Lstat(filepath.Join(vault, "ß.md"))
	if err != nil {
		t.Fatal(err)
	}
	alias, err := os.Lstat(filepath.Join(vault, "SS.md"))
	if os.IsNotExist(err) {
		t.Skip("filesystem distinguishes ß.md and SS.md")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(original, alias) {
		t.Skip("filesystem does not resolve ß.md and SS.md to the same entry")
	}
	if err := os.Link(filepath.Join(vault, "ß.md"), filepath.Join(vault, "Alias.md")); err != nil {
		t.Fatal(err)
	}
	// Register the other hardlink first. The Unicode case alias must still
	// select ß.md rather than whichever matching inode ReadDir lists first.
	if _, err := Add(vault, AddOptions{Files: []string{"Alias.md"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Add(vault, AddOptions{Files: []string{"SS.md"}}); err != nil {
		t.Fatalf("distinct entry case alias: %v", err)
	}
	if got := countNotes(t, dbPath(vault)); got != 2 {
		t.Fatalf("notes = %d, want 2", got)
	}
	db := openTestDB(t, dbPath(vault))
	before := queryExistingPathNodeIDs(t, db)
	db.Close()
	if _, err := Add(vault, AddOptions{Files: []string{"ß.md"}}); !errors.Is(err, ErrFileAlreadyRegistered) {
		t.Fatalf("duplicate entry error = %v", err)
	}
	db = openTestDB(t, dbPath(vault))
	after := queryExistingPathNodeIDs(t, db)
	db.Close()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("IDs changed: %v -> %v", before, after)
	}
}

func TestAddAutoDisambiguateRemovesPhantomOrphanedByLinkKeysChange(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "mdhop.toml", "[meta]\nlink_keys = [\"rel\"]\n")
	writeVaultFile(t, vault, "X.md", "---\nrel: missing/P.md\n---\n[[A]]\n")
	writeVaultFile(t, vault, "sub/A.md", "# A\n")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if got := queryNodes(t, dbPath(vault), NodeTypePhantom); len(got) != 1 {
		t.Fatalf("phantoms after build = %v, want 1", got)
	}

	if err := os.Remove(filepath.Join(vault, "mdhop.toml")); err != nil {
		t.Fatal(err)
	}
	writeVaultFile(t, vault, "other/A.md", "# A other\n")
	if _, err := Add(vault, AddOptions{Files: []string{"other/A.md"}, AutoDisambiguate: true}); err != nil {
		t.Fatalf("add: %v", err)
	}

	if content := readVaultFile(t, vault, "X.md"); !strings.Contains(content, "[[sub/A]]") {
		t.Fatalf("X.md was not rewritten to [[sub/A]]:\n%s", content)
	}
	if got := queryNodes(t, dbPath(vault), NodeTypePhantom); len(got) != 0 {
		t.Errorf("phantoms after add = %v, want none", got)
	}
}
