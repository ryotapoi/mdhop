package core

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// MoveDir tests
// ===============================================

func setMoveDirTestMtime(t *testing.T, path string) int64 {
	t.Helper()
	mtime := time.Unix(946684800, 0)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatalf("set mtime for %s: %v", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s after setting mtime: %v", path, err)
	}
	if got := info.ModTime().Unix(); got != mtime.Unix() {
		t.Fatalf("mtime for %s = %d, want %d", path, got, mtime.Unix())
	}
	return mtime.Unix()
}

func assertMoveDirNodeMtimeMatchesDisk(t *testing.T, vault, path string) int64 {
	t.Helper()
	info, err := os.Stat(filepath.Join(vault, path))
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	var dbMtime int64
	if err := db.QueryRow("SELECT mtime FROM nodes WHERE path = ?", path).Scan(&dbMtime); err != nil {
		t.Fatalf("query mtime for %s: %v", path, err)
	}
	if dbMtime != info.ModTime().Unix() {
		t.Errorf("mtime for %s = %d, want disk mtime %d", path, dbMtime, info.ModTime().Unix())
	}
	return info.ModTime().Unix()
}

func TestMoveDir_Basic(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}

	if len(result.Moved) != 3 {
		t.Fatalf("expected 3 moved files, got %d", len(result.Moved))
	}

	for _, m := range result.Moved {
		if fileExists(filepath.Join(vault, m.From)) {
			t.Errorf("%s should not exist on disk", m.From)
		}
		if !fileExists(filepath.Join(vault, m.To)) {
			t.Errorf("%s should exist on disk", m.To)
		}
	}

	// Verify DB.
	notes := queryNodes(t, dbPath(vault), "note")
	for _, n := range notes {
		if strings.HasPrefix(n.path, "sub/") {
			t.Errorf("DB still has old path: %s", n.path)
		}
	}
	var foundA, foundB, foundX bool
	for _, n := range notes {
		switch n.path {
		case "newdir/A.md":
			foundA = true
		case "newdir/B.md":
			foundB = true
		case "newdir/inner/X.md":
			foundX = true
		}
	}
	if !foundA || !foundB || !foundX {
		t.Errorf("DB missing new paths: A=%v B=%v X=%v", foundA, foundB, foundX)
	}
}

func TestMoveDir_NoFiles(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := MoveDir(vault, MoveDirOptions{FromDir: "nonexist", ToDir: "newdir"})
	if err == nil || !strings.Contains(err.Error(), "no files registered under directory") {
		t.Errorf("expected 'no files' error, got: %v", err)
	}
}

func TestMoveDir_DestConflict(t *testing.T) {
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "src", "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Create destination with same name already registered.
	if err := os.MkdirAll(filepath.Join(vault, "dst"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "dst", "A.md"), []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := MoveDir(vault, MoveDirOptions{FromDir: "src", ToDir: "dst"})
	if err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Errorf("expected 'already registered' error, got: %v", err)
	}
}

func TestMoveDir_IncomingRewrite(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}

	// Other.md has [[sub/B]] → should be rewritten to [[newdir/B]].
	var found bool
	for _, rw := range result.Rewritten {
		if rw.File == "Other.md" && rw.OldLink == "[[sub/B]]" {
			found = true
			if rw.NewLink != "[[newdir/B]]" {
				t.Errorf("expected [[newdir/B]], got %s", rw.NewLink)
			}
		}
	}
	if !found {
		t.Error("Other.md [[sub/B]] should be rewritten")
	}

	otherContent, err := os.ReadFile(filepath.Join(vault, "Other.md"))
	if err != nil {
		t.Fatalf("read Other.md: %v", err)
	}
	if !strings.Contains(string(otherContent), "[[newdir/B]]") {
		t.Errorf("Other.md should contain [[newdir/B]], got: %s", string(otherContent))
	}
}

func TestMoveDir_IncomingMultiplePathLinks(t *testing.T) {
	// External file has multiple path links to different files in the moved directory.
	// Both should be rewritten.
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub", "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub", "B.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Ext.md"), []byte("[[sub/A]]\n[[sub/B]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}

	// Both path links in Ext.md should be rewritten.
	rewrittenLinks := make(map[string]string)
	for _, rw := range result.Rewritten {
		if rw.File == "Ext.md" {
			rewrittenLinks[rw.OldLink] = rw.NewLink
		}
	}
	if len(rewrittenLinks) != 2 {
		t.Errorf("expected 2 rewrites in Ext.md, got %d: %v", len(rewrittenLinks), rewrittenLinks)
	}
	if rw, ok := rewrittenLinks["[[sub/A]]"]; !ok || rw != "[[newdir/A]]" {
		t.Errorf("expected [[sub/A]] → [[newdir/A]], got %v", rewrittenLinks)
	}
	if rw, ok := rewrittenLinks["[[sub/B]]"]; !ok || rw != "[[newdir/B]]" {
		t.Errorf("expected [[sub/B]] → [[newdir/B]], got %v", rewrittenLinks)
	}

	extContent, err := os.ReadFile(filepath.Join(vault, "Ext.md"))
	if err != nil {
		t.Fatalf("read Ext.md: %v", err)
	}
	if !strings.Contains(string(extContent), "[[newdir/A]]") || !strings.Contains(string(extContent), "[[newdir/B]]") {
		t.Errorf("Ext.md should contain both [[newdir/A]] and [[newdir/B]], got: %s", string(extContent))
	}
}

func TestMoveDir_CollateralRewrite(t *testing.T) {
	// Directory move preserves basenames, so collateral rewrite (basename
	// ambiguity caused by the move) cannot occur. Instead, verify that
	// a basename link to a moved file is correctly rewritten to a path link
	// when the basename was already ambiguous before the move.
	//
	// Setup: sub1/A.md (unique basename "A"), B.md has [[A]] (→ sub1/A.md).
	// Move sub1 → sub2. Basename "A" count stays 1. [[A]] still resolves → no rewrite needed.
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "sub1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub1", "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("[[A]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub1", ToDir: "sub2"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}

	// [[A]] should still resolve to sub2/A.md via basename. No rewrite needed.
	for _, rw := range result.Rewritten {
		if rw.File == "B.md" {
			t.Errorf("B.md should NOT be rewritten (basename A is still unique), got: %+v", rw)
		}
	}

	bContent, err := os.ReadFile(filepath.Join(vault, "B.md"))
	if err != nil {
		t.Fatalf("read B.md: %v", err)
	}
	if !strings.Contains(string(bContent), "[[A]]") {
		t.Errorf("B.md should still contain [[A]], got: %s", string(bContent))
	}
}

func TestMoveDir_CollateralMultipleBasenames(t *testing.T) {
	// sub1/A.md, sub1/B.md exist. X.md has [[A]], Y.md has [[B]].
	// Create src/A.md and src/B.md.
	// Move src → sub2 → both "A" and "B" become ambiguous.
	vault := t.TempDir()
	for _, d := range []string{"sub1", "src", "sub2"} {
		if err := os.MkdirAll(filepath.Join(vault, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(vault, "sub1", "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub1", "B.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "X.md"), []byte("[[A]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Y.md"), []byte("[[B]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "src", "C.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "src", "D.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Move src → sub2, renaming: C→A, D→B would need different dir names.
	// Actually, for dir move basename doesn't change. Let's test differently.
	// Move sub1 → sub2. Basenames A and B stay the same. No ambiguity created.
	// This test verifies that when basename count stays 1, no rewrite happens.
	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub1", ToDir: "sub2"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}

	// X.md's [[A]] and Y.md's [[B]] should NOT be rewritten (basename unique, unchanged).
	for _, rw := range result.Rewritten {
		if rw.File == "X.md" && rw.OldLink == "[[A]]" {
			t.Errorf("X.md [[A]] should NOT be rewritten, got %s", rw.NewLink)
		}
		if rw.File == "Y.md" && rw.OldLink == "[[B]]" {
			t.Errorf("Y.md [[B]] should NOT be rewritten, got %s", rw.NewLink)
		}
	}
}

func TestMoveDir_BatchMultipleCollateralCollisions(t *testing.T) {
	// Rename distinct files in one batch so both note and asset basenames collide.
	// Case and decomposed Unicode links must retain their pre-move targets.
	const original = "[[readme]] [[e\u0301]] [[readme]] ![[icon.png]] ![[re\u0301sume\u0301.pdf]] [[C]] [[old/readme]] [[Stay]] ![[stay.svg]]\n"
	const wantRef = "[[old/readme]] [[old/é]] [[old/readme]] ![[old/icon.png]] ![[old/résumé.pdf]] [[dst/README]] [[old/readme]] [[Stay]] ![[stay.svg]]\n"
	vault := newMoveVault(t, map[string]string{
		"old/readme.md": "old\n", "old/é.md": "old\n",
		"old/icon.png": "old", "old/résumé.pdf": "old",
		"Stay.md": "root\n", "stay.svg": "root",
		"src/C.md": "[[readme]] ![[old/icon.png]] [[D]]\n", "src/D.md": "moved\n",
		"src/one.png": "moved", "src/two.pdf": "moved",
		"src/Stay.md": "moved\n", "src/stay.svg": "moved",
		"ref.md": original,
	})
	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	moves, err := loadMovesFromDB(db, "src", "dst")
	if err != nil {
		t.Fatal(err)
	}
	destinations := map[string]string{
		"src/C.md": "dst/README.md", "src/D.md": "dst/É.md",
		"src/one.png": "dst/ICON.PNG", "src/two.pdf": "dst/RÉSUMÉ.PDF",
	}
	for i := range moves {
		if to, ok := destinations[moves[i].from]; ok {
			moves[i].to = to
		}
	}
	needDiskMove, err := classifyDiskState(vault, moves)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(vault)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := executeMoves(vault, db, cfg, moves, nil, needDiskMove, newIndexFileMatcher(dbPath(vault), true), MoveDirOptions{FromDir: "src", ToDir: "dst"}); err != nil {
		t.Fatalf("execute batch: %v", err)
	}
	assertResult := func() {
		t.Helper()
		if got := readVaultFile(t, vault, "ref.md"); got != wantRef {
			t.Errorf("ref.md = %q, want %q", got, wantRef)
		}
		if got := readVaultFile(t, vault, "dst/README.md"); got != "[[old/readme]] ![[old/icon.png]] [[dst/É]]\n" {
			t.Errorf("moved source = %q", got)
		}
		want := map[string]string{
			"[[old/readme]]": "note:path:old/readme.md", "[[old/é]]": "note:path:old/é.md",
			"[[old/icon.png]]": "asset:path:old/icon.png", "[[old/résumé.pdf]]": "asset:path:old/résumé.pdf",
			"[[dst/README]]": "note:path:dst/README.md", "[[Stay]]": "note:path:Stay.md", "[[stay.svg]]": "asset:path:stay.svg",
		}
		edges := queryEdges(t, dbPath(vault), "ref.md")
		if len(edges) != 9 {
			t.Fatalf("ref edges = %+v, want nine occurrences", edges)
		}
		counts := make(map[string]int)
		for _, edge := range edges {
			if target, ok := want[edge.rawLink]; !ok || edge.targetKey != target {
				t.Errorf("unexpected ref edge: %+v", edge)
			}
			counts[edge.rawLink]++
		}
		for raw := range want {
			count := 1
			if raw == "[[old/readme]]" {
				count = 3
			}
			if counts[raw] != count {
				t.Errorf("%s count = %d, want %d", raw, counts[raw], count)
			}
		}
		movedEdges := queryEdges(t, dbPath(vault), "dst/README.md")
		wantMoved := map[string]string{
			"[[old/readme]]": "note:path:old/readme.md", "[[old/icon.png]]": "asset:path:old/icon.png", "[[dst/É]]": "note:path:dst/É.md",
		}
		if len(movedEdges) != len(wantMoved) {
			t.Fatalf("moved edges = %+v", movedEdges)
		}
		for _, edge := range movedEdges {
			if target, ok := wantMoved[edge.rawLink]; !ok || edge.targetKey != target {
				t.Errorf("unexpected moved edge: %+v", edge)
			}
		}
	}
	assertResult()
	if _, err := BuildFull(vault); err != nil {
		t.Fatalf("full rebuild: %v", err)
	}
	assertResult()
}

func TestMoveDir_CollateralRootPriority(t *testing.T) {
	// A.md(root) + sub/A.md. B.md has [[A]].
	// Move sub → newdir → basename "A" still has root A.md → no collateral.
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub", "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("[[A]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}

	// B.md's [[A]] should NOT be rewritten (root priority).
	for _, rw := range result.Rewritten {
		if rw.File == "B.md" && rw.OldLink == "[[A]]" {
			t.Errorf("B.md [[A]] should NOT be rewritten (root priority), got %s", rw.NewLink)
		}
	}
}

func TestMoveDir_OutgoingBasenameToMoved(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}

	// sub/A.md has [[B]] → target sub/B.md also moves to newdir/B.md.
	// Basename "B" stays unique → no rewrite needed.
	for _, rw := range result.Rewritten {
		if rw.File == "newdir/A.md" && rw.OldLink == "[[B]]" {
			t.Errorf("newdir/A.md [[B]] should NOT be rewritten, got %s", rw.NewLink)
		}
	}
}

func TestMoveDir_RelativeBetweenMoved(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}

	// sub/A.md has [link to B](./B.md) — both A and B move to newdir/.
	// The relative path should remain ./B.md (unchanged).
	for _, rw := range result.Rewritten {
		if rw.File == "newdir/A.md" && rw.OldLink == "[link to B](./B.md)" {
			t.Errorf("newdir/A.md relative link should NOT change, but was rewritten to %s", rw.NewLink)
		}
	}

	content, err := os.ReadFile(filepath.Join(vault, "newdir", "A.md"))
	if err != nil {
		t.Fatalf("read newdir/A.md: %v", err)
	}
	if !strings.Contains(string(content), "[link to B](./B.md)") {
		t.Errorf("newdir/A.md should preserve relative link, got: %s", string(content))
	}
}

func TestMoveDir_OneFileRelativeSelfLinksKeepPointingToMovedNote(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "wikilink",
			content: "[[./a]]\n",
			want:    "[[./a]]\n",
		},
		{
			name:    "markdown",
			content: "[self](./a.md)\n",
			want:    "[self](./a.md)\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vault := newMoveVault(t, map[string]string{
				"old/a.md": tt.content,
			})

			result, err := MoveDir(vault, MoveDirOptions{FromDir: "old", ToDir: "sub"})
			if err != nil {
				t.Fatalf("MoveDir: %v", err)
			}

			got := readVaultFile(t, vault, "sub/a.md")
			if got != tt.want {
				t.Fatalf("moved note content = %q, want %q; rewrites: %+v", got, tt.want, result.Rewritten)
			}
			assertEdgeRawLinks(t, vault, "sub/a.md", []string{strings.TrimSpace(tt.want)})
		})
	}
}

func TestMoveDir_MutualRelativeLinksMoveTogether(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"old/a.md": "[[./b]]\n[b](./b.md)\n",
		"old/b.md": "[[./a]]\n[a](./a.md)\n",
	})

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "old", ToDir: "new"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}
	for _, rw := range result.Rewritten {
		if rw.File == "new/a.md" || rw.File == "new/b.md" {
			t.Fatalf("relative links between moved files should not be rewritten, got: %+v", result.Rewritten)
		}
	}

	if got := readVaultFile(t, vault, "new/a.md"); got != "[[./b]]\n[b](./b.md)\n" {
		t.Fatalf("new/a.md = %q", got)
	}
	if got := readVaultFile(t, vault, "new/b.md"); got != "[[./a]]\n[a](./a.md)\n" {
		t.Fatalf("new/b.md = %q", got)
	}
	assertEdgeRawLinks(t, vault, "new/a.md", []string{"[[./b]]", "[b](./b.md)"})
	assertEdgeRawLinks(t, vault, "new/b.md", []string{"[[./a]]", "[a](./a.md)"})
}

func TestMoveDir_RelativeToExternal(t *testing.T) {
	// sub/A.md has [ext](../Root.md). Move sub → newdir.
	// newdir/A.md → Root.md should become ../Root.md (still valid if newdir is 1 level deep).
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub", "A.md"), []byte("[ext](../Root.md)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Root.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}

	// ../Root.md from sub/ = Root.md. From newdir/, it should still be ../Root.md.
	// Since both are 1-level deep, relative path stays the same.
	for _, rw := range result.Rewritten {
		if rw.File == "newdir/A.md" && rw.OldLink == "[ext](../Root.md)" {
			t.Errorf("relative link to external should not change, but was rewritten to %s", rw.NewLink)
		}
	}
}

func TestMoveDir_OutgoingPathToExternal(t *testing.T) {
	// sub/A.md has [[Root]] (basename link to external Root.md).
	// Move sub → newdir. [[Root]] stays as basename link, no rewrite needed.
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub", "A.md"), []byte("[[Root]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Root.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}

	for _, rw := range result.Rewritten {
		if rw.File == "newdir/A.md" && rw.OldLink == "[[Root]]" {
			t.Errorf("[[Root]] should NOT be rewritten, got %s", rw.NewLink)
		}
	}
}

func TestMoveDir_ExternalRewriteWithStaleFile(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	writeStaleTestFile(t, filepath.Join(vault, "Other.md"), []byte("[[A]]\n[[sub/B]]\nmodified\n"))

	_, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("expected success despite stale Other.md, got: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(vault, "Other.md"))
	if err != nil {
		t.Fatalf("read Other.md: %v", err)
	}
	if !strings.Contains(string(content), "newdir") {
		t.Error("Other.md should have links rewritten to newdir/")
	}
}

func TestMoveDir_AlreadyMoved(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Simulate user already moved the directory.
	if err := os.MkdirAll(filepath.Join(vault, "newdir", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"A.md", "B.md"} {
		if err := os.Rename(
			filepath.Join(vault, "sub", name),
			filepath.Join(vault, "newdir", name),
		); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(
		filepath.Join(vault, "sub", "inner", "X.md"),
		filepath.Join(vault, "newdir", "inner", "X.md"),
	); err != nil {
		t.Fatal(err)
	}

	// Residual disk-only files are not moved in already-moved mode, even
	// when their corresponding destination already exists.
	for path, content := range map[string]string{
		"sub/image.png":    "residual source",
		"newdir/image.png": "existing destination",
	} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir (already moved): %v", err)
	}

	if len(result.Moved) != 4 {
		t.Errorf("expected 4 reported files, got %d", len(result.Moved))
	}

	for path, want := range map[string]string{
		"sub/image.png":    "residual source",
		"newdir/image.png": "existing destination",
	} {
		content, err := os.ReadFile(filepath.Join(vault, path))
		if err != nil || string(content) != want {
			t.Errorf("residual asset %s = %q, %v; want %q", path, content, err, want)
		}
	}

	notes := queryNodes(t, dbPath(vault), "note")
	var found bool
	for _, n := range notes {
		if n.path == "newdir/A.md" {
			found = true
		}
	}
	if !found {
		t.Error("DB should contain newdir/A.md")
	}
}

func TestMoveDir_Stale(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	writeStaleTestFile(t, filepath.Join(vault, "sub", "A.md"), []byte("modified\n"))

	_, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err == nil {
		t.Fatal("expected stale error")
	}
	if !strings.Contains(err.Error(), "stale") {
		t.Errorf("expected stale error, got: %v", err)
	}
}

func TestMoveDir_Overlap(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "sub/inner"})
	if err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Errorf("expected overlap error, got: %v", err)
	}
}

func TestMoveDir_VaultEscape(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	_, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "../outside"})
	if err == nil || !strings.Contains(err.Error(), "escapes vault") {
		t.Errorf("expected vault escape error, got: %v", err)
	}

	// Absolute paths should also be rejected.
	_, err = MoveDir(vault, MoveDirOptions{FromDir: "/abs/path", ToDir: "newdir"})
	if err == nil || !strings.Contains(err.Error(), "vault-relative") {
		t.Errorf("expected absolute path error for from, got: %v", err)
	}
	_, err = MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "/abs/path"})
	if err == nil || !strings.Contains(err.Error(), "vault-relative") {
		t.Errorf("expected absolute path error for to, got: %v", err)
	}
}

func TestMoveDir_DestExistsOnDisk(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Create an unregistered file at the destination.
	if err := os.MkdirAll(filepath.Join(vault, "newdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "newdir", "A.md"), []byte("conflict\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err == nil || !strings.Contains(err.Error(), "already exists on disk") {
		t.Errorf("expected 'already exists on disk' error, got: %v", err)
	}
}

func TestMoveDir_PhantomPromotion(t *testing.T) {
	// A missing path link leaves a phantom even though a same-basename note
	// exists elsewhere. Moving the note onto that path should promote it.
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Root.md"), []byte("[X](newdir/X.md)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub", "X.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if phantoms := queryNodes(t, dbPath(vault), NodeTypePhantom); len(phantoms) != 1 || phantoms[0].name != "X" {
		t.Fatalf("phantoms before move = %+v, want phantom X", phantoms)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}
	if len(result.Moved) != 1 || result.Moved[0] != (MovedFile{From: "sub/X.md", To: "newdir/X.md"}) {
		t.Fatalf("Moved = %+v, want sub/X.md → newdir/X.md", result.Moved)
	}
	if _, err := os.Stat(filepath.Join(vault, "newdir", "X.md")); err != nil {
		t.Fatalf("moved note missing: %v", err)
	}
	var foundNote bool
	for _, note := range queryNodes(t, dbPath(vault), NodeTypeNote) {
		foundNote = foundNote || note.path == "newdir/X.md"
	}
	if !foundNote {
		t.Fatal("DB does not contain moved note newdir/X.md")
	}
	for _, phantom := range queryNodes(t, dbPath(vault), NodeTypePhantom) {
		if phantom.name == "X" {
			t.Fatal("phantom X should be removed after promotion")
		}
	}
	edges := queryEdges(t, dbPath(vault), "Root.md")
	if len(edges) != 1 || edges[0].targetType != NodeTypeNote || edges[0].targetKey != noteKey("newdir/X.md") {
		t.Fatalf("Root.md edge = %+v, want edge to moved note", edges)
	}
}

func TestMoveDir_NonMDFileMovedAlong(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	if err := os.WriteFile(filepath.Join(vault, "sub", "image.png"), []byte("png data"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir should succeed with non-.md files: %v", err)
	}

	if _, err := os.Stat(filepath.Join(vault, "newdir", "image.png")); err != nil {
		t.Error("newdir/image.png should exist after move")
	}

	if len(result.Moved) == 0 {
		t.Error("expected files to be moved")
	}
}

func TestMoveDir_DiskOnlyDestinationCollision(t *testing.T) {
	for _, destination := range []string{"file", "dangling symlink"} {
		t.Run(destination, func(t *testing.T) {
			vault := t.TempDir()
			for _, dir := range []string{"src", "dst"} {
				if err := os.MkdirAll(filepath.Join(vault, dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			files := map[string]string{
				"src/Note.md": "[outside](../Outside.md)\n",
				"Outside.md":  "[[src/Note]]\n",
			}
			for path, content := range files {
				if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			// Add the asset after indexing so it is disk-only.
			if err := os.WriteFile(filepath.Join(vault, "src/image.png"), []byte("source image"), 0o644); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(vault, "dst/image.png")
			if destination == "file" {
				if err := os.WriteFile(target, []byte("destination image"), 0o644); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink("missing.png", target); err != nil {
				t.Fatal(err)
			}

			// Snapshot the whole vault, including the DB and directory entries,
			// to detect rewrites, partial moves, or temporary files on rejection.
			snapshot := func() map[string]string {
				t.Helper()
				entries := make(map[string]string)
				err := filepath.WalkDir(vault, func(path string, d os.DirEntry, err error) error {
					if err != nil {
						return err
					}
					rel, err := filepath.Rel(vault, path)
					if err != nil {
						return err
					}
					switch {
					case d.IsDir():
						entries[rel] = "directory"
					case d.Type()&os.ModeSymlink != 0:
						target, err := os.Readlink(path)
						if err != nil {
							return err
						}
						entries[rel] = "symlink:" + target
					default:
						content, err := os.ReadFile(path)
						if err != nil {
							return err
						}
						entries[rel] = "file:" + string(content)
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				return entries
			}
			before := snapshot()
			_, err := MoveDir(vault, MoveDirOptions{FromDir: "src", ToDir: "dst"})
			if !errors.Is(err, ErrAlreadyExistsOnDisk) {
				t.Errorf("MoveDir error = %v, want ErrAlreadyExistsOnDisk", err)
			} else if !strings.Contains(err.Error(), "dst/image.png") {
				t.Errorf("error should identify destination: %v", err)
			}
			if after := snapshot(); !reflect.DeepEqual(after, before) {
				for path, content := range before {
					if after[path] != content {
						t.Errorf("vault entry changed: %s", path)
					}
				}
				for path := range after {
					if _, ok := before[path]; !ok {
						t.Errorf("unexpected vault entry: %s", path)
					}
				}
			}
		})
	}
}

func TestMoveDir_HiddenFilesIgnored(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	// Add a hidden file — should be ignored by the non-.md check.
	if err := os.WriteFile(filepath.Join(vault, "sub", ".DS_Store"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err != nil {
		t.Fatalf("MoveDir should succeed with hidden files: %v", err)
	}
	if len(result.Moved) == 0 {
		t.Error("expected files to be moved")
	}
	if _, err := os.Stat(filepath.Join(vault, "sub", ".DS_Store")); err != nil {
		t.Errorf("hidden file should remain at source: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vault, "newdir", ".DS_Store")); !os.IsNotExist(err) {
		t.Errorf("hidden file should not be moved to destination, got %v", err)
	}
}

// --- Consecutive directory moves: the second move must not fail with stale ---
// Scenario: dirA/ and dirB/ both have files. notes/Linker.md links to files
// in both dirs via path links. After moving dirA/ into notes/, Linker.md is
// rewritten (link targets changed). The second move (dirB/ into notes/) should
// succeed because the first move must have updated Linker.md's mtime in the DB.
func TestMoveDir_ConsecutiveMovesNoStale(t *testing.T) {
	vault := t.TempDir()

	for _, d := range []string{"dirA", "dirB", "notes"} {
		if err := os.MkdirAll(filepath.Join(vault, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	files := map[string]string{
		"dirA/Alpha.md":   "alpha content\n",
		"dirB/Beta.md":    "beta content\n",
		"notes/Linker.md": "[[dirA/Alpha]]\n[[dirB/Beta]]\n",
	}
	for path, content := range files {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	linkerMtime := setMoveDirTestMtime(t, filepath.Join(vault, "notes", "Linker.md"))

	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// First move: dirA/ → notes/
	result1, err := MoveDir(vault, MoveDirOptions{FromDir: "dirA", ToDir: "notes/dirA"})
	if err != nil {
		t.Fatalf("first MoveDir: %v", err)
	}

	var linkerRewritten bool
	for _, rw := range result1.Rewritten {
		if rw.File == "notes/Linker.md" {
			linkerRewritten = true
		}
	}
	if !linkerRewritten {
		t.Fatal("expected notes/Linker.md to have links rewritten after first move")
	}
	if got := assertMoveDirNodeMtimeMatchesDisk(t, vault, "notes/Linker.md"); got == linkerMtime {
		t.Fatal("notes/Linker.md mtime should change after rewrite")
	}

	// Second move: dirB/ → notes/ — this must succeed.
	_, err = MoveDir(vault, MoveDirOptions{FromDir: "dirB", ToDir: "notes/dirB"})
	if err != nil {
		t.Fatalf("second MoveDir should succeed but got: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(vault, "notes", "Linker.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(content)
	if !strings.Contains(s, "[[notes/dirA/Alpha]]") {
		t.Errorf("Linker.md should contain [[notes/dirA/Alpha]], got: %s", s)
	}
	if !strings.Contains(s, "[[notes/dirB/Beta]]") {
		t.Errorf("Linker.md should contain [[notes/dirB/Beta]], got: %s", s)
	}
}

// Merge into existing directory: move --from dirA --to notes (notes/ already has files).
// This matches the real-world scenario: mdhop move --from 04-Resources/ --to 03-Notes/
// followed by mdhop move --from 05-Thoughts/ --to 03-Notes/.
func TestMoveDir_ConsecutiveMergeNoStale(t *testing.T) {
	vault := t.TempDir()

	for _, d := range []string{"resources", "thoughts", "notes"} {
		if err := os.MkdirAll(filepath.Join(vault, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	files := map[string]string{
		"resources/ResA.md": "resource A\n",
		"thoughts/ThoB.md":  "thought B\n",
		"notes/Hub.md":      "[[resources/ResA]]\n[[thoughts/ThoB]]\n",
	}
	for path, content := range files {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hubMtime := setMoveDirTestMtime(t, filepath.Join(vault, "notes", "Hub.md"))

	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// First: move resources/ → notes/ (merges into existing dir).
	result1, err := MoveDir(vault, MoveDirOptions{FromDir: "resources", ToDir: "notes"})
	if err != nil {
		t.Fatalf("first MoveDir (resources → notes): %v", err)
	}

	var hubRewritten bool
	for _, rw := range result1.Rewritten {
		if rw.File == "notes/Hub.md" {
			hubRewritten = true
		}
	}
	if !hubRewritten {
		t.Fatal("expected notes/Hub.md to be rewritten after first move")
	}
	if got := assertMoveDirNodeMtimeMatchesDisk(t, vault, "notes/Hub.md"); got == hubMtime {
		t.Fatal("notes/Hub.md mtime should change after rewrite")
	}

	// Second: move thoughts/ → notes/ (merges into same dir).
	_, err = MoveDir(vault, MoveDirOptions{FromDir: "thoughts", ToDir: "notes"})
	if err != nil {
		t.Fatalf("second MoveDir (thoughts → notes) should succeed but got: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(vault, "notes", "Hub.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(content)
	if !strings.Contains(s, "[[notes/ResA]]") && !strings.Contains(s, "[[ResA]]") {
		t.Errorf("Hub.md should reference ResA, got: %s", s)
	}
	if !strings.Contains(s, "[[notes/ThoB]]") && !strings.Contains(s, "[[ThoB]]") {
		t.Errorf("Hub.md should reference ThoB, got: %s", s)
	}
}

// Cross-links exercise both mtime storage paths: an external rewrite target and
// a moved node whose mtime is recorded at its destination.
func TestMoveDir_ConsecutiveWithCrossLinks(t *testing.T) {
	vault := t.TempDir()

	for _, d := range []string{"resources", "thoughts", "notes"} {
		if err := os.MkdirAll(filepath.Join(vault, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	files := map[string]string{
		// Resource file has outgoing link to a thought file (path link).
		"resources/ResA.md": "# Resource A\n\nSee also: [[thoughts/ThoB]]\n",
		"thoughts/ThoB.md":  "# Thought B\n\nRelated: [[resources/ResA]]\n",
		"notes/Hub.md":      "[[resources/ResA]]\n[[thoughts/ThoB]]\n",
	}
	for path, content := range files {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	resAMtime := setMoveDirTestMtime(t, filepath.Join(vault, "resources", "ResA.md"))
	thoBMtime := setMoveDirTestMtime(t, filepath.Join(vault, "thoughts", "ThoB.md"))

	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// First move: resources/ → notes/
	// ResA.md has [[thoughts/ThoB]] which doesn't change (thoughts/ isn't moving).
	// But ThoB.md has [[resources/ResA]] which becomes an incoming rewrite.
	// Hub.md has [[resources/ResA]] which is also an incoming rewrite.
	result1, err := MoveDir(vault, MoveDirOptions{FromDir: "resources", ToDir: "notes"})
	if err != nil {
		t.Fatalf("first MoveDir: %v", err)
	}
	_ = result1
	if got := assertMoveDirNodeMtimeMatchesDisk(t, vault, "thoughts/ThoB.md"); got == thoBMtime {
		t.Fatal("thoughts/ThoB.md mtime should change after rewrite")
	}
	if got := assertMoveDirNodeMtimeMatchesDisk(t, vault, "notes/ResA.md"); got != resAMtime {
		t.Fatalf("notes/ResA.md mtime = %d, want %d", got, resAMtime)
	}

	// Second move: thoughts/ → notes/
	_, err = MoveDir(vault, MoveDirOptions{FromDir: "thoughts", ToDir: "notes"})
	if err != nil {
		t.Fatalf("second MoveDir should succeed but got: %v", err)
	}

	resA, err := os.ReadFile(filepath.Join(vault, "notes", "ResA.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(resA)
	// ResA should now link to notes/ThoB (moved in second step).
	if !strings.Contains(s, "[[notes/ThoB]]") && !strings.Contains(s, "[[ThoB]]") {
		t.Errorf("ResA.md should reference ThoB after second move, got: %s", s)
	}
}

// --- MoveDir: Phase 2.5 collateral coverage ---

func TestMoveDir_CollateralSkipsPathLink(t *testing.T) {
	// queryCollateralRewrites skips non-basename links via isBasenameRawLink filter.
	// X.md has [[other/A]] (path link) → should NOT be rewritten.
	vault := t.TempDir()
	for _, d := range []string{"sub1", "other"} {
		if err := os.MkdirAll(filepath.Join(vault, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(vault, "sub1", "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "other", "A.md"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "X.md"), []byte("[[other/A]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "sub1", ToDir: "sub2"})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}

	if len(result.Rewritten) != 0 {
		t.Errorf("expected no rewrites, got: %+v", result.Rewritten)
	}

	xContent, err := os.ReadFile(filepath.Join(vault, "X.md"))
	if err != nil {
		t.Fatalf("read X.md: %v", err)
	}
	if !strings.Contains(string(xContent), "[[other/A]]") {
		t.Errorf("X.md should still contain [[other/A]], got: %s", string(xContent))
	}
}

// --- MoveDir: rollback paths ---

// TestMoveDir_Rollback_RenameFails verifies that a Phase 4.3 rename failure
// after one completed rename restores completed moves, external rewrites, and
// the unchanged DB state.
func TestMoveDir_Rollback_RenameFails(t *testing.T) {
	vault := copyVault(t, "vault_move_dir")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Snapshot Other.md content for post-rollback comparison.
	otherPath := filepath.Join(vault, "Other.md")
	originalOther, err := os.ReadFile(otherPath)
	if err != nil {
		t.Fatalf("read Other.md: %v", err)
	}

	primaryRenameFailure := errors.New("injected primary rename failure")
	oldRename := moveRename
	primaryMoves := 0
	successfulPrimaryMoves := 0
	moveRename = func(from, to string) error {
		fromRel, fromErr := filepath.Rel(vault, from)
		toRel, toErr := filepath.Rel(vault, to)
		if fromErr == nil && toErr == nil &&
			strings.HasPrefix(filepath.ToSlash(fromRel), "sub/") &&
			strings.HasPrefix(filepath.ToSlash(toRel), "newdir/") {
			primaryMoves++
			if primaryMoves == 2 {
				return primaryRenameFailure
			}
			err := oldRename(from, to)
			if err == nil {
				successfulPrimaryMoves++
			}
			return err
		}
		return oldRename(from, to)
	}
	t.Cleanup(func() { moveRename = oldRename })

	if _, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"}); !errors.Is(err, primaryRenameFailure) {
		t.Fatalf("expected injected rename failure, got: %v", err)
	}
	if successfulPrimaryMoves != 1 {
		t.Fatalf("successful primary renames = %d, want 1", successfulPrimaryMoves)
	}

	// Disk: every from-path must still exist; no to-paths created.
	for _, from := range []string{"sub/A.md", "sub/B.md", "sub/inner/X.md"} {
		if !fileExists(filepath.Join(vault, from)) {
			t.Errorf("after rollback: %s should still exist", from)
		}
	}
	for _, to := range []string{"newdir/A.md", "newdir/B.md", "newdir/inner/X.md"} {
		if fileExists(filepath.Join(vault, to)) {
			t.Errorf("after rollback: %s should not exist", to)
		}
	}

	// External file content must be restored.
	restoredOther, err := os.ReadFile(otherPath)
	if err != nil {
		t.Fatalf("read Other.md after rollback: %v", err)
	}
	if string(restoredOther) != string(originalOther) {
		t.Errorf("Other.md not restored after rollback:\nwant: %q\ngot:  %q", originalOther, restoredOther)
	}

	// DB must be untouched: paths still under sub/, edges still point to sub/B.
	notes := queryNodes(t, dbPath(vault), "note")
	for _, n := range notes {
		if strings.HasPrefix(n.path, "newdir/") {
			t.Errorf("DB should not contain newdir/ paths after rollback, got: %s", n.path)
		}
	}
	edges := queryEdges(t, dbPath(vault), "Other.md")
	var sawSubB bool
	for _, e := range edges {
		if e.rawLink == "[[sub/B]]" {
			sawSubB = true
		}
		if e.rawLink == "[[newdir/B]]" {
			t.Errorf("edge raw_link should be rolled back, but found %s", e.rawLink)
		}
	}
	if !sawSubB {
		t.Error("Other.md edge to sub/B.md missing after rollback")
	}
}

// TestMoveDir_Rollback_MovedFileRestore verifies that, after Phase 4.2
// rewrites moved-file links and a later Phase 4.3 rename fails, the original
// moved-file bytes are restored.
func TestMoveDir_Rollback_MovedFileRestore(t *testing.T) {
	// Each moved file owns a relative `../external.md` link. MoveDir(sub →
	// newdir/inner) shifts every sub/*.md from depth 1 to depth 2, so the
	// link must become `../../external.md` — that is what makes Phase 3
	// schedule an outgoing rewrite, which is what populates movedFileBackups.
	vault := t.TempDir()
	mustWrite := func(rel, body string) {
		full := filepath.Join(vault, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	mustWrite("external.md", "[[sub/A]]\n")
	mustWrite("sub/A.md", "[link](../external.md)\n")
	mustWrite("sub/B.md", "[link](../external.md)\n")

	originals := make(map[string][]byte)
	infos := make(map[string]os.FileInfo)
	for _, rel := range []string{"sub/A.md", "sub/B.md", "external.md"} {
		full := filepath.Join(vault, rel)
		if err := os.Chmod(full, 0o600); err != nil {
			t.Fatal(err)
		}
		setRollbackTestMtime(t, full)
		originals[rel] = mustReadFile(t, full)
		info, err := os.Stat(full)
		if err != nil {
			t.Fatal(err)
		}
		infos[rel] = info
	}

	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	primaryRenameFailure := errors.New("injected primary rename failure")
	oldRename := moveRename
	primaryMoves := 0
	successfulPrimaryMoves := 0
	moveRename = func(from, to string) error {
		fromRel, fromErr := filepath.Rel(vault, from)
		toRel, toErr := filepath.Rel(vault, to)
		if fromErr == nil && toErr == nil &&
			strings.HasPrefix(filepath.ToSlash(fromRel), "sub/") &&
			strings.HasPrefix(filepath.ToSlash(toRel), "newdir/inner/") {
			primaryMoves++
			if primaryMoves == 2 {
				return primaryRenameFailure
			}
			err := oldRename(from, to)
			if err == nil {
				successfulPrimaryMoves++
			}
			return err
		}
		return oldRename(from, to)
	}
	t.Cleanup(func() { moveRename = oldRename })

	if _, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir/inner"}); !errors.Is(err, primaryRenameFailure) {
		t.Fatalf("expected injected rename failure, got: %v", err)
	}
	if successfulPrimaryMoves != 1 {
		t.Fatalf("successful primary renames = %d, want 1", successfulPrimaryMoves)
	}

	// Disk: from-paths intact, to-paths absent.
	for _, from := range []string{"sub/A.md", "sub/B.md"} {
		if !fileExists(filepath.Join(vault, from)) {
			t.Errorf("after rollback: %s should still exist", from)
		}
	}
	for _, to := range []string{"newdir/inner/A.md", "newdir/inner/B.md"} {
		if fileExists(filepath.Join(vault, to)) {
			t.Errorf("after rollback: %s should not exist", to)
		}
	}

	// DB must be untouched.
	notes := queryNodes(t, dbPath(vault), "note")
	for _, n := range notes {
		if strings.HasPrefix(n.path, "newdir/") {
			t.Errorf("DB should not contain newdir/ paths after rollback, got: %s", n.path)
		}
	}
	for rel, original := range originals {
		full := filepath.Join(vault, rel)
		if got := mustReadFile(t, full); string(got) != string(original) {
			t.Errorf("%s content not restored", rel)
		}
		info, err := os.Stat(full)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != infos[rel].Mode().Perm() || !info.ModTime().Equal(infos[rel].ModTime()) {
			t.Errorf("%s attributes not restored: %v", rel, info)
		}
	}
	moveRename = oldRename
	if _, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir/inner"}); err != nil {
		t.Fatalf("retry without rebuild: %v", err)
	}
}

func TestMoveDir_RollbackRenameFailureIsReturned(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"sub/A.md": "A\n",
		"sub/B.md": "B\n",
	})

	oldRename := moveRename
	var primaryMoves int
	moveRename = func(from, to string) error {
		fromRel, fromErr := filepath.Rel(vault, from)
		toRel, toErr := filepath.Rel(vault, to)
		if fromErr != nil || toErr != nil {
			return oldRename(from, to)
		}
		fromRel = filepath.ToSlash(fromRel)
		toRel = filepath.ToSlash(toRel)

		if strings.HasPrefix(fromRel, "sub/") && strings.HasPrefix(toRel, "newdir/") {
			primaryMoves++
			if primaryMoves == 1 {
				return oldRename(from, to)
			}
			return errors.New("primary rename blocked")
		}
		if strings.HasPrefix(fromRel, "newdir/") && strings.HasPrefix(toRel, "sub/") {
			return errors.New("rollback rename blocked")
		}
		return oldRename(from, to)
	}
	t.Cleanup(func() { moveRename = oldRename })

	_, err := MoveDir(vault, MoveDirOptions{FromDir: "sub", ToDir: "newdir"})
	if err == nil {
		t.Fatal("expected move dir to fail")
	}
	msg := err.Error()
	for _, want := range []string{
		"primary rename blocked",
		"rollback failed",
		"could not move back newdir/",
		" -> sub/",
		"rollback rename blocked",
		"mdhop build",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error missing %q:\n%s", want, msg)
		}
	}
}

func TestMoveRollbackRestoresSingleFileDiskPaths(t *testing.T) {
	for _, alreadyMoved := range []bool{false, true} {
		name := "normal"
		if alreadyMoved {
			name = "already-moved"
		}
		t.Run(name, func(t *testing.T) {
			vault := t.TempDir()
			if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			originals := map[string]string{"sub/A.md": "[link](../external.md)\n", "external.md": "[[sub/A]]\n"}
			mtimes := make(map[string]time.Time)
			for rel, body := range originals {
				full := filepath.Join(vault, rel)
				if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
				mtimes[rel] = setRollbackTestMtime(t, full)
			}
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			const destination = "deep/sub/A.md"
			if alreadyMoved {
				if err := os.MkdirAll(filepath.Join(vault, "deep/sub"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(vault, "sub/A.md"), filepath.Join(vault, destination)); err != nil {
					t.Fatal(err)
				}
			}
			primary := errors.New("external edge update blocked")
			oldExec := rewriteTxExec
			rewriteTxExec = func(dbExecer, string, ...any) (sql.Result, error) { return nil, primary }
			t.Cleanup(func() { rewriteTxExec = oldExec })
			opts := MoveOptions{From: "sub/A.md", To: destination}
			if _, err := Move(vault, opts); !errors.Is(err, primary) {
				t.Fatalf("move error: %v", err)
			}
			for rel, body := range originals {
				diskRel := rel
				if alreadyMoved && rel == "sub/A.md" {
					diskRel = destination
				}
				full := filepath.Join(vault, diskRel)
				if got := mustReadFile(t, full); string(got) != body {
					t.Fatalf("%s content = %q, want %q", diskRel, got, body)
				}
				info, err := os.Stat(full)
				if err != nil {
					t.Fatal(err)
				}
				if info.Mode().Perm() != 0o600 || !info.ModTime().Equal(mtimes[rel]) {
					t.Fatalf("%s attributes not restored: %v", diskRel, info)
				}
			}
			for _, node := range queryNodes(t, dbPath(vault), "note") {
				if node.path == destination {
					t.Fatal("DB move survived rollback")
				}
			}
			assertPathAbsent(t, dbPath(vault)+mutationRecordSuffix)
			if !alreadyMoved {
				assertPathAbsent(t, filepath.Join(vault, "deep"))
			}
			rewriteTxExec = oldExec
			if _, err := Move(vault, opts); err != nil {
				t.Fatalf("retry without rebuild: %v", err)
			}
			assertPathAbsent(t, dbPath(vault)+mutationRecordSuffix)
		})
	}
}

func TestMoveDir_ToRootNormalizesDestinations(t *testing.T) {
	vault := t.TempDir()
	for path, content := range map[string]string{
		"src/A.md":      "root destination\n",
		"src/image.png": "image",
		"notes/A.md":    "local namesake\n",
		"notes/Ref.md":  "[[src/A]]\n![[src/image.png]]\n",
	} {
		full := filepath.Join(vault, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	// This file is intentionally absent from the index.
	if err := os.WriteFile(filepath.Join(vault, "src", "extra.txt"), []byte("extra"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := MoveDir(vault, MoveDirOptions{FromDir: "src", ToDir: "."})
	if err != nil {
		t.Fatalf("MoveDir: %v", err)
	}
	wantMoves := map[string]string{"src/A.md": "A.md", "src/image.png": "image.png", "src/extra.txt": "extra.txt"}
	if len(result.Moved) != len(wantMoves) {
		t.Fatalf("moved %d files, want %d", len(result.Moved), len(wantMoves))
	}
	for _, moved := range result.Moved {
		if want, ok := wantMoves[moved.From]; !ok || moved.To != want {
			t.Errorf("move %s -> %s, want %s", moved.From, moved.To, want)
		}
	}
	for from, to := range wantMoves {
		if fileExists(filepath.Join(vault, from)) || !fileExists(filepath.Join(vault, to)) {
			t.Errorf("disk move %s -> %s incomplete", from, to)
		}
	}

	db := openTestDB(t, dbPath(vault))
	for path, key := range map[string]string{"A.md": "note:path:A.md", "image.png": "asset:path:image.png"} {
		var got string
		if err := db.QueryRow("SELECT node_key FROM nodes WHERE path = ?", path).Scan(&got); err != nil || got != key {
			t.Errorf("node %s key = %q, %v; want %q", path, got, err, key)
		}
	}
	var noncanonical int
	if err := db.QueryRow("SELECT COUNT(*) FROM nodes WHERE path LIKE './%' OR path LIKE 'src/%'").Scan(&noncanonical); err != nil || noncanonical != 0 {
		t.Errorf("noncanonical nodes = %d, %v", noncanonical, err)
	}
	db.Close()

	content, err := os.ReadFile(filepath.Join(vault, "notes", "Ref.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "[[A]]\n![[image.png]]\n" {
		t.Errorf("rewritten reference = %q", content)
	}
	for link, want := range map[string]string{"[[A]]": "A.md", "[[image.png]]": "image.png"} {
		resolved, err := Resolve(vault, "notes/Ref.md", link)
		if err != nil {
			t.Errorf("resolve %s: %v", link, err)
		} else if resolved.Path != want || !resolved.Exists {
			t.Errorf("resolve %s = %+v, want %s", link, resolved, want)
		}
	}
	for _, opts := range []MoveOptions{{From: "A.md", To: "Renamed.md"}, {From: "image.png", To: "renamed.png"}} {
		if _, err := Move(vault, opts); err != nil {
			t.Errorf("follow-up Move(%+v): %v", opts, err)
		}
	}
	// Rebuild to verify the rewritten text still resolves to the moved root targets.
	if _, err := Build(vault); err != nil {
		t.Fatalf("rebuild after follow-up moves: %v", err)
	}
	for link, want := range map[string]string{"[[Renamed]]": "Renamed.md", "[[renamed.png]]": "renamed.png"} {
		resolved, err := Resolve(vault, "notes/Ref.md", link)
		if err != nil {
			t.Errorf("resolve after rebuild %s: %v", link, err)
		} else if resolved.Path != want || !resolved.Exists {
			t.Errorf("resolve after rebuild %s = %+v, want %s", link, resolved, want)
		}
	}
}
