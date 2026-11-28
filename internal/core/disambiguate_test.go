package core

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDisambiguateReportsRewriteRollbackFailure(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if err := os.WriteFile(filepath.Join(vault, "D.md"), []byte("[[A]]\n"), 0o644); err != nil {
		t.Fatalf("write D.md: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	oldRewriteWriteFile := rewriteWriteFile
	writeCalls := 0
	rewriteWriteFile = func(path string, data []byte, perm os.FileMode) error {
		writeCalls++
		if writeCalls == 2 {
			if err := oldRewriteWriteFile(path, data, perm); err != nil {
				return err
			}
			return errors.New("primary rewrite blocked")
		}
		return oldRewriteWriteFile(path, data, perm)
	}
	t.Cleanup(func() { rewriteWriteFile = oldRewriteWriteFile })

	oldRollbackWriteFile := rollbackWriteFile
	rollbackWriteFile = func(string, []byte, os.FileMode) error {
		return errors.New("restore blocked")
	}
	t.Cleanup(func() { rollbackWriteFile = oldRollbackWriteFile })

	_, err := Disambiguate(vault, DisambiguateOptions{Name: "A"})
	assertRollbackFailureReported(t, err, "primary rewrite blocked", "restore blocked")
}

func TestDisambiguateReportsRestoreFailureAfterTransactionError(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	primaryErr := errors.New("transaction update blocked")
	oldRewriteWriteFile := rewriteWriteFile
	applySucceeded := false
	rewriteWriteFile = func(path string, data []byte, perm os.FileMode) error {
		err := oldRewriteWriteFile(path, data, perm)
		if err == nil && filepath.Base(path) == "B.md" && strings.Contains(string(data), "[[sub/A]]") {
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
	rollbackWriteFile = func(string, []byte, os.FileMode) error {
		restoreAttempted = true
		return errors.New("restore blocked")
	}
	t.Cleanup(func() { rollbackWriteFile = oldRollbackWriteFile })

	_, err := Disambiguate(vault, DisambiguateOptions{Name: "A"})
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

	result, err := Disambiguate(vault, DisambiguateOptions{Name: "A"})
	if err != nil {
		t.Fatalf("disambiguate: %v", err)
	}

	// B.md has 3 basename wikilinks; unresolved Markdown paths stay unchanged.
	if len(result.Rewritten) != 3 {
		t.Errorf("Rewritten count = %d, want 3", len(result.Rewritten))
		for _, r := range result.Rewritten {
			t.Logf("  %s: %s → %s", r.File, r.OldLink, r.NewLink)
		}
	}

	// Verify disk content of B.md.
	content, err := os.ReadFile(filepath.Join(vault, "B.md"))
	if err != nil {
		t.Fatalf("read B.md: %v", err)
	}
	got := string(content)

	// B.md is in root, sub/A.md has subdirectory → vault-relative path.
	wantLines := []string{
		"[[sub/A]]",
		"[[sub/A|alias]]",
		"[[sub/A#Heading]]",
		"[link](A.md)",
		"[link2](A.md#frag)",
	}
	for _, want := range wantLines {
		if !strings.Contains(got, want) {
			t.Errorf("B.md should contain %q, got:\n%s", want, got)
		}
	}
}

func TestDisambiguatePathLinkNotRewritten(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	origContent, err := os.ReadFile(filepath.Join(vault, "C.md"))
	if err != nil {
		t.Fatalf("read C.md: %v", err)
	}

	result, err := Disambiguate(vault, DisambiguateOptions{Name: "A"})
	if err != nil {
		t.Fatalf("disambiguate: %v", err)
	}

	// C.md has [[sub/A]] which is a path link, not a basename link → not rewritten.
	for _, r := range result.Rewritten {
		if r.File == "C.md" {
			t.Errorf("C.md should not be rewritten, got: %s → %s", r.OldLink, r.NewLink)
		}
	}

	// Verify C.md content unchanged.
	newContent, err := os.ReadFile(filepath.Join(vault, "C.md"))
	if err != nil {
		t.Fatalf("read C.md: %v", err)
	}
	if string(newContent) != string(origContent) {
		t.Errorf("C.md content changed:\n  before: %q\n  after:  %q", origContent, newContent)
	}
}

func TestDisambiguateMultipleCandidatesNoTarget(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")

	// Overwrite B.md to use path links only (avoid ambiguous link error on build).
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("[[sub/A]]\n"), 0o644); err != nil {
		t.Fatalf("write B.md: %v", err)
	}
	// Create another A.md in root (path link only so build doesn't fail with ambiguity).
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[sub/A]]\n"), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}
	// Build with path links only → succeeds despite basename collision.
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := Disambiguate(vault, DisambiguateOptions{Name: "A"})
	if err == nil {
		t.Fatal("expected error for multiple candidates without --target")
	}
	if !strings.Contains(err.Error(), "--target is required") {
		t.Errorf("error = %q, want containing '--target is required'", err.Error())
	}
}

func TestDisambiguateTargetNotFound(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := Disambiguate(vault, DisambiguateOptions{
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

func TestDisambiguateNameNotFound(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := Disambiguate(vault, DisambiguateOptions{Name: "nonexistent"})
	if err == nil {
		t.Fatal("expected error for name not found")
	}
	if !strings.Contains(err.Error(), "no note found with basename") {
		t.Errorf("error = %q, want containing 'no note found with basename'", err.Error())
	}
}

func TestDisambiguateFileScope(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate_file_scope")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := Disambiguate(vault, DisambiguateOptions{
		Name:  "A",
		Files: []string{"B.md"},
	})
	if err != nil {
		t.Fatalf("disambiguate: %v", err)
	}

	// Only B.md should be rewritten.
	for _, r := range result.Rewritten {
		if r.File != "B.md" {
			t.Errorf("unexpected rewrite in %s", r.File)
		}
	}
	if len(result.Rewritten) != 1 {
		t.Errorf("Rewritten count = %d, want 1", len(result.Rewritten))
	}

	// D.md should remain unchanged.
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

	_, err := Disambiguate(vault, DisambiguateOptions{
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

	_, err := Disambiguate(vault, DisambiguateOptions{Name: "A"})
	if err == nil {
		t.Fatal("expected error for no DB")
	}
	if !strings.Contains(err.Error(), "index not found") {
		t.Errorf("error = %q, want containing 'index not found'", err.Error())
	}
}

func TestDisambiguateStaleSource(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Modify B.md after build to make it stale.
	bPath := filepath.Join(vault, "B.md")
	writeStaleTestFile(t, bPath, []byte("[[A]]\nmodified\n"))

	_, err := Disambiguate(vault, DisambiguateOptions{Name: "A"})
	if err == nil {
		t.Fatal("expected error for stale source")
	}
	if !strings.Contains(err.Error(), "source file is stale") {
		t.Errorf("error = %q, want containing 'source file is stale'", err.Error())
	}

	// Verify B.md was not changed by disambiguate (still has the modified content).
	content, err := os.ReadFile(bPath)
	if err != nil {
		t.Fatalf("read B.md: %v", err)
	}
	if !strings.Contains(string(content), "modified") {
		t.Error("B.md should not have been rewritten after stale error")
	}
}

func TestDisambiguateNoRewritesNeeded(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// C is not a basename with links, try disambiguating it.
	// C.md only has path links to sub/A → no basename links for "C" either.
	result, err := Disambiguate(vault, DisambiguateOptions{Name: "C"})
	if err != nil {
		t.Fatalf("disambiguate: %v", err)
	}
	if len(result.Rewritten) != 0 {
		t.Errorf("Rewritten count = %d, want 0", len(result.Rewritten))
	}
}

func TestDisambiguateDBUpdated(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := Disambiguate(vault, DisambiguateOptions{Name: "A"})
	if err != nil {
		t.Fatalf("disambiguate: %v", err)
	}

	// Verify edge raw_link values are updated in DB.
	db := openTestDB(t, dbPath(vault))
	defer db.Close()

	var targetID int64
	err = db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", noteKey("sub/A.md")).Scan(&targetID)
	if err != nil {
		t.Fatalf("query target: %v", err)
	}

	var sourceID int64
	err = db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", noteKey("B.md")).Scan(&sourceID)
	if err != nil {
		t.Fatalf("query source: %v", err)
	}

	rows, err := db.Query(
		"SELECT raw_link FROM edges WHERE source_id = ? AND target_id = ? ORDER BY line_start",
		sourceID, targetID)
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

	// All should now be path-based links.
	for _, rl := range rawLinks {
		if rl == "[[A]]" || rl == "[[A|alias]]" || rl == "[[A#Heading]]" ||
			rl == "[link](A.md)" || rl == "[link2](A.md#frag)" {
			t.Errorf("edge raw_link still basename: %s", rl)
		}
	}

	// Check B.md's mtime was updated.
	var dbMtime int64
	err = db.QueryRow("SELECT mtime FROM nodes WHERE id = ?", sourceID).Scan(&dbMtime)
	if err != nil {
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

func TestDisambiguateInlineCodeIgnored(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")

	bPath := filepath.Join(vault, "B.md")
	if err := os.WriteFile(bPath, []byte("[[A]]\n`[[A]]` should not change\n"), 0o644); err != nil {
		t.Fatalf("write B.md: %v", err)
	}

	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := Disambiguate(vault, DisambiguateOptions{Name: "A"})
	if err != nil {
		t.Fatalf("disambiguate: %v", err)
	}

	content, err := os.ReadFile(bPath)
	if err != nil {
		t.Fatalf("read B.md: %v", err)
	}
	got := string(content)

	// The inline code [[A]] should remain.
	if !strings.Contains(got, "`[[A]]`") {
		t.Errorf("inline code [[A]] was incorrectly rewritten, got:\n%s", got)
	}
	// The regular link should be rewritten.
	if !strings.Contains(got, "[[sub/A]]") {
		t.Errorf("regular [[A]] was not rewritten, got:\n%s", got)
	}
}

func TestDisambiguateCaseInsensitive(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Use lowercase "a" for --name (should match "A.md").
	result, err := Disambiguate(vault, DisambiguateOptions{Name: "a"})
	if err != nil {
		t.Fatalf("disambiguate: %v", err)
	}
	if len(result.Rewritten) != 3 {
		t.Errorf("Rewritten count = %d, want 3", len(result.Rewritten))
	}
}

// --- DisambiguateScan tests ---

func TestDisambiguateScanBasic(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")

	// No build — scan works without DB.
	result, err := DisambiguateScan(vault, DisambiguateOptions{Name: "A"})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}

	if len(result.Rewritten) != 3 {
		t.Errorf("Rewritten count = %d, want 3", len(result.Rewritten))
		for _, r := range result.Rewritten {
			t.Logf("  %s: %s → %s", r.File, r.OldLink, r.NewLink)
		}
	}

	// Verify disk content of B.md.
	content, err := os.ReadFile(filepath.Join(vault, "B.md"))
	if err != nil {
		t.Fatalf("read B.md: %v", err)
	}
	got := string(content)

	wantLines := []string{
		"[[sub/A]]",
		"[[sub/A|alias]]",
		"[[sub/A#Heading]]",
		"[link](A.md)",
		"[link2](A.md#frag)",
	}
	for _, want := range wantLines {
		if !strings.Contains(got, want) {
			t.Errorf("B.md should contain %q, got:\n%s", want, got)
		}
	}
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

	// D.md should remain unchanged.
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

func TestDisambiguateScanInlineCodeIgnored(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")

	bPath := filepath.Join(vault, "B.md")
	if err := os.WriteFile(bPath, []byte("[[A]]\n`[[A]]` should not change\n"), 0o644); err != nil {
		t.Fatalf("write B.md: %v", err)
	}

	_, err := DisambiguateScan(vault, DisambiguateOptions{Name: "A"})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}

	content, err := os.ReadFile(bPath)
	if err != nil {
		t.Fatalf("read B.md: %v", err)
	}
	got := string(content)

	if !strings.Contains(got, "`[[A]]`") {
		t.Errorf("inline code [[A]] was incorrectly rewritten, got:\n%s", got)
	}
	if !strings.Contains(got, "[[sub/A]]") {
		t.Errorf("regular [[A]] was not rewritten, got:\n%s", got)
	}
}

func TestDisambiguateScanCaseInsensitive(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")

	result, err := DisambiguateScan(vault, DisambiguateOptions{Name: "a"})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(result.Rewritten) != 3 {
		t.Errorf("Rewritten count = %d, want 3", len(result.Rewritten))
	}
}

func TestDisambiguateScanPathLinkNotRewritten(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")

	origContent, err := os.ReadFile(filepath.Join(vault, "C.md"))
	if err != nil {
		t.Fatalf("read C.md: %v", err)
	}

	result, err := DisambiguateScan(vault, DisambiguateOptions{Name: "A"})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}

	for _, r := range result.Rewritten {
		if r.File == "C.md" {
			t.Errorf("C.md should not be rewritten, got: %s → %s", r.OldLink, r.NewLink)
		}
	}

	newContent, err := os.ReadFile(filepath.Join(vault, "C.md"))
	if err != nil {
		t.Fatalf("read C.md: %v", err)
	}
	if string(newContent) != string(origContent) {
		t.Errorf("C.md content changed:\n  before: %q\n  after:  %q", origContent, newContent)
	}
}

func TestDisambiguateScanRootTarget(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")
	// Add A.md at root. Target is root file → rewrite result is [[A]] (unchanged) → 0 rewrites.
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("# A at root\n"), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}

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

func TestDisambiguateScanTargetNotFound(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate")

	_, err := DisambiguateScan(vault, DisambiguateOptions{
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

func TestDisambiguateScan_RespectsExclude(t *testing.T) {
	vault := copyVault(t, "vault_build_exclude_ambiguity")
	// Vault has E.md (root) + sub/E.md. sub/* is excluded.
	// DisambiguateScan should only see E.md → single candidate → no --target needed.
	result, err := DisambiguateScan(vault, DisambiguateOptions{Name: "E"})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	// X.md has [[E]] which already resolves to the root file basename → rewrite to "E" (no change).
	// So 0 rewrites expected.
	if len(result.Rewritten) != 0 {
		t.Errorf("Rewritten count = %d, want 0", len(result.Rewritten))
		for _, r := range result.Rewritten {
			t.Logf("  %s: %s → %s", r.File, r.OldLink, r.NewLink)
		}
	}
}

func TestDisambiguatePhantomPathLink(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate_phantom")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	result, err := Disambiguate(vault, DisambiguateOptions{Name: "X", Target: "dir1/X.md"})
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
}

// Frontmatter wikilink basename rewrite via DisambiguateScan.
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

	// Only the quoted occurrence is a frontmatter_wikilink edge.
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

	// Disk: quoted style stays quoted; bare parent line is untouched.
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

func TestDisambiguatePhantomPathLinkScan(t *testing.T) {
	vault := copyVault(t, "vault_disambiguate_phantom")
	result, err := DisambiguateScan(vault, DisambiguateOptions{Name: "X", Target: "dir1/X.md"})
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
			if err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ? AND type = 'phantom'", phantomKey("a")).Scan(&phantomID); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ? AND exists_flag = 1", noteKey("sub/A.md")).Scan(&targetID); err != nil {
				t.Fatal(err)
			}
			assertEdge := func(raw string, wantID int64, wantType NodeType) {
				t.Helper()
				var id int64
				var nodeType NodeType
				if err := db.QueryRow(`SELECT tn.id, tn.type FROM edges e
					JOIN nodes sn ON sn.id = e.source_id JOIN nodes tn ON tn.id = e.target_id
					WHERE sn.path = 'source.md' AND e.raw_link = ?`, raw).Scan(&id, &nodeType); err != nil {
					t.Fatal(err)
				}
				if id != wantID || nodeType != wantType {
					t.Errorf("%s target = (%d, %s), want (%d, %s)", raw, id, nodeType, wantID, wantType)
				}
			}
			assertEdge("[[excluded/A]]", phantomID, NodeTypePhantom)
			assertEdge("[A](excluded/A.md)", phantomID, NodeTypePhantom)
			assertEdge("[[A]]", targetID, NodeTypeNote)

			var result *DisambiguateResult
			var err error
			if scan {
				result, err = DisambiguateScan(vault, DisambiguateOptions{Name: "A"})
			} else {
				result, err = Disambiguate(vault, DisambiguateOptions{Name: "A"})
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
				if err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", phantomKey("a")).Scan(&phantomID); err != nil {
					t.Fatal(err)
				}
				if err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", noteKey("sub/A.md")).Scan(&targetID); err != nil {
					t.Fatal(err)
				}
			}
			assertEdge("[[excluded/A]]", phantomID, NodeTypePhantom)
			assertEdge("[A](excluded/A.md)", phantomID, NodeTypePhantom)
			assertEdge("[[sub/A]]", targetID, NodeTypeNote)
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
						result, err = Disambiguate(vault, DisambiguateOptions{Name: tc.name})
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
