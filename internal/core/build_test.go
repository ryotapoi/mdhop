package core

import (
	"database/sql"
	"fmt"
	"github.com/ryotapoi/mdhop/internal/disk"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

// --- Test helpers ---

type edgeRow struct {
	sourcePath string
	targetKey  string
	targetType NodeType
	targetName string
	linkType   LinkType
	rawLink    string
	subpath    string
	lineStart  int
	lineEnd    int
}

type nodeRow struct {
	nodeKey    string
	nodeType   NodeType
	name       string
	path       string
	existsFlag int
}

type nodeIDRow struct {
	id       int64
	nodeType NodeType
	path     string
}

func copyVault(t *testing.T, name string) string {
	t.Helper()
	root := filepath.Join("..", "..", "testdata", name)
	dst := filepath.Join(t.TempDir(), "vault")
	if err := testutil.CopyDir(root, dst); err != nil {
		t.Fatalf("copy vault: %v", err)
	}
	return dst
}

func writeStaleTestFile(t *testing.T, path string, content []byte) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	staleMtime := time.Unix(info.ModTime().Unix()+1, 0)
	if err := os.Chtimes(path, staleMtime, staleMtime); err != nil {
		t.Fatalf("set stale mtime for %s: %v", path, err)
	}
	updatedInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s after setting stale mtime: %v", path, err)
	}
	if got := updatedInfo.ModTime().Unix(); got != staleMtime.Unix() {
		t.Fatalf("mtime for %s = %d, want %d", path, got, staleMtime.Unix())
	}
}

func openTestDB(t *testing.T, dbp string) *sql.DB {
	t.Helper()
	db, err := openDBAt(disk.Path(dbp))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	return db
}

func countNotes(t *testing.T, dbp string) int {
	t.Helper()
	db := openTestDB(t, dbp)
	defer db.Close()
	row := db.QueryRow("SELECT COUNT(*) FROM nodes WHERE type='note'")
	var count int
	if err := row.Scan(&count); err != nil {
		t.Fatalf("scan count: %v", err)
	}
	return count
}

func queryEdges(t *testing.T, dbp, sourcePath string) []edgeRow {
	t.Helper()
	db := openTestDB(t, dbp)
	defer db.Close()
	rows, err := db.Query(`
		SELECT sn.path, tn.node_key, tn.type, tn.name, e.link_type, e.raw_link, COALESCE(e.subpath,''), e.line_start, e.line_end
		FROM edges e
		JOIN nodes sn ON sn.id = e.source_id
		JOIN nodes tn ON tn.id = e.target_id
		WHERE sn.path = ?
		ORDER BY e.line_start, e.id`, sourcePath)
	if err != nil {
		t.Fatalf("query edges: %v", err)
	}
	defer rows.Close()
	var out []edgeRow
	for rows.Next() {
		var e edgeRow
		if err := rows.Scan(&e.sourcePath, &e.targetKey, &e.targetType, &e.targetName, &e.linkType, &e.rawLink, &e.subpath, &e.lineStart, &e.lineEnd); err != nil {
			t.Fatalf("scan edge: %v", err)
		}
		out = append(out, e)
	}
	return out
}

func queryNodes(t *testing.T, dbp string, nodeType NodeType) []nodeRow {
	t.Helper()
	db := openTestDB(t, dbp)
	defer db.Close()
	rows, err := db.Query(`SELECT node_key, type, name, COALESCE(path,''), exists_flag FROM nodes WHERE type = ? ORDER BY node_key`, nodeType)
	if err != nil {
		t.Fatalf("query nodes: %v", err)
	}
	defer rows.Close()
	var out []nodeRow
	for rows.Next() {
		var n nodeRow
		if err := rows.Scan(&n.nodeKey, &n.nodeType, &n.name, &n.path, &n.existsFlag); err != nil {
			t.Fatalf("scan node: %v", err)
		}
		out = append(out, n)
	}
	return out
}

func queryExistingPathNodeIDs(t *testing.T, db *sql.DB) []nodeIDRow {
	t.Helper()
	rows, err := db.Query(`SELECT id, type, path FROM nodes WHERE exists_flag=1 AND path IS NOT NULL ORDER BY type, path`)
	if err != nil {
		t.Fatalf("query node ids: %v", err)
	}
	defer rows.Close()

	var out []nodeIDRow
	for rows.Next() {
		var n nodeIDRow
		if err := rows.Scan(&n.id, &n.nodeType, &n.path); err != nil {
			t.Fatalf("scan node id: %v", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate node ids: %v", err)
	}
	return out
}

func countEdges(t *testing.T, dbp string) int {
	t.Helper()
	db := openTestDB(t, dbp)
	defer db.Close()
	row := db.QueryRow("SELECT COUNT(*) FROM edges")
	var count int
	if err := row.Scan(&count); err != nil {
		t.Fatalf("scan edge count: %v", err)
	}
	return count
}

// --- Existing tests ---

func TestBuildNormalizesUnicodePathsToNFC(t *testing.T) {
	vault := t.TempDir()
	// Disk path uses NFD: "Cafe" + combining acute accent.
	nfdPath := "Cafe\u0301.md"
	// Link text and expected DB path use NFC: precomposed "é".
	nfcPath := "Caf\u00e9.md"
	if err := os.WriteFile(filepath.Join(vault, nfdPath), []byte("# Cafe\n"), 0o644); err != nil {
		t.Fatalf("write NFD note: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Ref.md"), []byte("[[Caf\u00e9]]\n"), 0o644); err != nil {
		t.Fatalf("write ref: %v", err)
	}

	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	notes := queryNodes(t, dbPath(vault), NodeTypeNote)
	var found bool
	for _, n := range notes {
		if n.path == nfcPath {
			found = true
		}
		if n.path == nfdPath {
			t.Fatalf("stored NFD path %q, want NFC", n.path)
		}
	}
	if !found {
		t.Fatalf("NFC path %q not stored; notes=%+v", nfcPath, notes)
	}

	edges := queryEdges(t, dbPath(vault), "Ref.md")
	if len(edges) != 1 {
		t.Fatalf("Ref.md edges = %+v, want one edge", edges)
	}
	if edges[0].targetType != NodeTypeNote || edges[0].targetKey != noteKey(nfcPath) {
		t.Fatalf("edge target = %s/%s, want note %s", edges[0].targetType, edges[0].targetKey, noteKey(nfcPath))
	}
}

func TestBuildEmptyVaultCreatesDB(t *testing.T) {
	vault := copyVault(t, "vault_build_empty")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if _, err := os.Stat(dbPath(vault)); err != nil {
		t.Fatalf("db not created: %v", err)
	}
	if count := countNotes(t, dbPath(vault)); count != 0 {
		t.Fatalf("expected 0 notes, got %d", count)
	}
}

func TestBuildResolveMapsRegisterAllBuiltNodes(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("# A\n\n[[sub/B]]\n![[image.png]]\n"), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "sub", "B.md"), []byte("# B\n"), 0o644); err != nil {
		t.Fatalf("write sub/B.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "image.png"), []byte("png"), 0o644); err != nil {
		t.Fatalf("write image.png: %v", err)
	}

	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	rm, err := buildMapsFromDB(db)
	if err != nil {
		t.Fatalf("build maps from db: %v", err)
	}

	for _, node := range queryExistingPathNodeIDs(t, db) {
		switch node.nodeType {
		case NodeTypeNote:
			if got, ok := rm.pathToID[logicalPathOf(node.path)]; !ok || got != node.id {
				t.Fatalf("note pathToID[%s] = %d, ok=%v; want %d", node.path, got, ok, node.id)
			}
		case NodeTypeAsset:
			if got, ok := rm.assetPathToID[logicalPathOf(node.path)]; !ok || got != node.id {
				t.Fatalf("assetPathToID[%s] = %d, ok=%v; want %d", node.path, got, ok, node.id)
			}
		}
	}
}

// vault_build_conflict contains a note with [[A]] (an ambiguous basename link
// to sub1/A.md and sub2/A.md), so Build intentionally fails here.
func TestBuildFailsOnAmbiguousLink(t *testing.T) {
	vault := copyVault(t, "vault_build_conflict")
	_, err := Build(vault)
	if err == nil {
		t.Fatalf("expected build error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "ambiguous link: A") || !strings.Contains(msg, "(candidates: sub1/A.md, sub2/A.md)") {
		t.Errorf("expected ambiguous link with candidates, got: %s", msg)
	}
	if strings.Contains(msg, "errors total") {
		t.Errorf("single error should not have summary line, got: %s", msg)
	}
	if !strings.Contains(msg, "hint: run 'mdhop disambiguate") {
		t.Errorf("expected disambiguate hint, got: %s", msg)
	}
	if _, err := os.Stat(dbPath(vault)); err == nil {
		t.Fatalf("db should not be created on failure")
	}
	assertNoBuildTemps(t, vault)
}

func TestBuildInvalidInputDoesNotTouchTempDB(t *testing.T) {
	vault := copyVault(t, "vault_build_conflict")
	if _, err := ensureDataDir(vault); err != nil {
		t.Fatalf("create data dir: %v", err)
	}
	tmpPath := dbPath(vault) + ".tmp"
	const sentinel = "preserve temp database sentinel"
	if err := os.WriteFile(tmpPath, []byte(sentinel), 0o644); err != nil {
		t.Fatalf("write temp sentinel: %v", err)
	}

	_, err := Build(vault)
	if err == nil || !strings.Contains(err.Error(), "ambiguous link:") {
		t.Fatalf("build error = %v, want ambiguous link error", err)
	}
	got, err := os.ReadFile(tmpPath)
	if err != nil {
		t.Fatalf("read temp sentinel: %v", err)
	}
	if string(got) != sentinel {
		t.Fatalf("temp sentinel = %q, want %q", got, sentinel)
	}
}

func TestBuildPreservesForeignTempResources(t *testing.T) {
	for _, directory := range []bool{false, true} {
		t.Run(fmt.Sprintf("directory=%v", directory), func(t *testing.T) {
			vault := copyVault(t, "vault_build_existing_db")
			if _, err := ensureDataDir(vault); err != nil {
				t.Fatal(err)
			}
			foreignPath := dbPath(vault) + ".tmp"
			if directory {
				if err := os.Mkdir(foreignPath, 0o755); err != nil {
					t.Fatal(err)
				}
				foreignPath = filepath.Join(foreignPath, "remaining")
			}
			if err := os.WriteFile(foreignPath, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Build(vault); err != nil {
				t.Fatalf("build with foreign temp resource: %v", err)
			}
			if got, err := os.ReadFile(foreignPath); err != nil || string(got) != "keep" {
				t.Fatalf("foreign resource = %q, error %v", got, err)
			}
			if got := countNotes(t, dbPath(vault)); got == 0 {
				t.Fatal("published DB has no notes")
			}
			assertNoBuildTemps(t, vault)
		})
	}
}

func TestBuildCaseAmbiguous(t *testing.T) {
	vault := copyVault(t, "vault_build_case_ambiguous")
	_, err := Build(vault)
	if err == nil || !strings.Contains(err.Error(), "(candidates: sub1/Note.md, sub2/note.md)") {
		t.Fatalf("expected case-insensitive basename ambiguity, got: %v", err)
	}
}

func TestBuildMtime(t *testing.T) {
	vault := copyVault(t, "vault_build_basic")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	db := openTestDB(t, dbPath(vault))
	defer db.Close()

	rows, err := db.Query("SELECT path, mtime FROM nodes WHERE type='note'")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		var mtime int64
		if err := rows.Scan(&path, &mtime); err != nil {
			t.Fatalf("scan: %v", err)
		}
		info, err := os.Stat(filepath.Join(vault, path))
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		expected := info.ModTime().Unix()
		if mtime != expected {
			t.Errorf("mtime for %s = %d, want %d", path, mtime, expected)
		}
	}
}

func TestBuildVaultEscapeLinks(t *testing.T) {
	tests := []struct {
		name, source, content string
		escapes               bool
	}{
		{"relative parent", "Escape.md", "[up](../Outside.md)\n", true},
		{"nested relative parent", "sub/Escape.md", "[up](../../X.md)\n", true},
		{"non-relative dot-dot", "Escape.md", "[link](sub/../../Outside.md)\n", true},
		{"absolute prefix dot-dot", "Escape.md", "[link](/sub/../../Outside.md)\n", true},
		{"dot-dot inside vault", "sub/Escape.md", "[link](sub/../A.md)\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vault := copyVault(t, "vault_build_basic")
			if err := os.WriteFile(filepath.Join(vault, filepath.FromSlash(tt.source)), []byte(tt.content), 0o644); err != nil {
				t.Fatalf("write: %v", err)
			}
			_, err := Build(vault)
			if !tt.escapes {
				if err != nil {
					t.Fatalf("expected success for non-escaping dot-dot path, got: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "escapes vault") {
				t.Fatalf("expected vault escape error, got: %v", err)
			}
			if strings.Contains(err.Error(), "hint:") {
				t.Errorf("vault escape only error should not have hint, got: %s", err)
			}
			if _, err := os.Stat(dbPath(vault)); err == nil {
				t.Fatalf("db should not be created on failure")
			}
			assertNoBuildTemps(t, vault)
		})
	}
}

// --- Edge tests ---

func TestBuildEdges(t *testing.T) {
	vault := copyVault(t, "vault_build_edges")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	want := []edgeRow{
		{"A.md", noteKey("sub/B.md"), NodeTypeNote, "B", LinkTypeWikilink, "[[B]]", "", 3, 3},
		{"A.md", noteKey("sub/C.md"), NodeTypeNote, "C", LinkTypeMarkdown, "[C](sub/C.md)", "", 4, 4},
		{"A.md", phantomKey("D"), NodeTypePhantom, "D", LinkTypeWikilink, "[[D]]", "", 5, 5},
		{"A.md", noteKey("A.md"), NodeTypeNote, "A", LinkTypeWikilink, "[[#Heading]]", "#Heading", 6, 6},
		{"A.md", noteKey("sub/B.md"), NodeTypeNote, "B", LinkTypeMarkdown, "[link](/sub/B.md)", "", 7, 7},
	}
	if got := queryEdges(t, dbPath(vault), "A.md"); !reflect.DeepEqual(got, want) {
		t.Errorf("A.md edges = %+v, want %+v", got, want)
	}
}

func TestBuildPhantoms(t *testing.T) {
	vault := copyVault(t, "vault_build_phantom")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	wantNodes := []nodeRow{
		{phantomKey("Missing"), NodeTypePhantom, "Missing", "", 0},
		{phantomKey("NonExistent"), NodeTypePhantom, "NonExistent", "", 0},
	}
	if got := queryNodes(t, dbPath(vault), NodeTypePhantom); !reflect.DeepEqual(got, wantNodes) {
		t.Errorf("phantom nodes = %+v, want %+v", got, wantNodes)
	}
	targets := map[string]string{}
	for _, e := range queryEdges(t, dbPath(vault), "A.md") {
		targets[e.rawLink] = e.targetKey
	}
	for raw, key := range map[string]string{"[[NonExistent]]": phantomKey("NonExistent"), "[[Missing|alias]]": phantomKey("Missing")} {
		if targets[raw] != key {
			t.Errorf("%s target = %q, want %q", raw, targets[raw], key)
		}
	}
}

// --- Tag tests ---

func TestBuildTags(t *testing.T) {
	vault := copyVault(t, "vault_build_tags")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	var names []string
	for _, tag := range queryNodes(t, dbPath(vault), NodeTypeTag) {
		names = append(names, tag.name)
	}
	wantNames := []string{"#fm_tag", "#nested", "#nested/deep", "#nested/deep/tag", "#parent", "#parent/child", "#simple"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Errorf("tag nodes = %v, want %v", names, wantNames)
	}

	frontmatterLines := map[string]int{}
	for _, e := range queryEdges(t, dbPath(vault), "A.md") {
		if e.linkType == LinkTypeFrontmatter {
			frontmatterLines[e.targetName] = e.lineStart
		}
	}
	if want := map[string]int{"#fm_tag": 3, "#nested": 4, "#nested/deep": 4, "#nested/deep/tag": 4}; !reflect.DeepEqual(frontmatterLines, want) {
		t.Errorf("frontmatter tag edges = %v, want %v", frontmatterLines, want)
	}

	// A tag used by several notes is one node; each edge must reference it.
	for _, source := range []string{"A.md", "B.md"} {
		var found bool
		for _, e := range queryEdges(t, dbPath(vault), source) {
			if e.linkType == LinkTypeTag && e.targetName == "#simple" {
				found = true
				if e.targetKey != tagKey("#simple") {
					t.Errorf("%s #simple target = %q, want %q", source, e.targetKey, tagKey("#simple"))
				}
			}
		}
		if !found {
			t.Errorf("%s has no #simple tag edge", source)
		}
	}
}

// --- Frontmatter wikilink tests ---

func TestBuildFrontmatterWikilinkEdges(t *testing.T) {
	vault := copyVault(t, "vault_build_frontmatter_wikilink")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	edges := queryEdges(t, dbPath(vault), "A.md")

	type want struct {
		targetName string
		rawLink    string
		subpath    string
	}
	wants := []want{
		{"B", "[[B]]", ""},                 // related: "[[B]]"
		{"C", "[[Sub/C]]", ""},             // seealso[0]
		{"D", "[[Sub/D|Display]]", ""},     // seealso[1]
		{"B", "[[B#Heading]]", "#Heading"}, // heading_ref
		{"Ghost", "[[Ghost]]", ""},         // phantom_ref
	}

	if len(edges) != len(wants) {
		t.Fatalf("expected %d edges, got %d: %+v", len(wants), len(edges), edges)
	}

	expectedLines := map[string]int{
		"[[Sub/C]]":         5,
		"[[Sub/D|Display]]": 6,
		"[[B#Heading]]":     7,
		"[[Ghost]]":         8,
	}

	for i, e := range edges {
		if e.linkType != LinkTypeFrontmatterWikilink {
			t.Errorf("edge[%d] linkType = %q, want frontmatter_wikilink", i, e.linkType)
		}
		if want, ok := expectedLines[e.rawLink]; ok && e.lineStart != want {
			t.Errorf("edge %s lineStart = %d, want %d", e.rawLink, e.lineStart, want)
		}
		if e.targetName == "Ghost" && e.targetType != NodeTypePhantom {
			t.Errorf("Ghost target type = %s, want phantom", e.targetType)
		}
	}

	gotKeys := make(map[string]int)
	for _, e := range edges {
		key := e.targetName + "|" + e.rawLink + "|" + e.subpath
		gotKeys[key]++
	}
	for _, w := range wants {
		key := w.targetName + "|" + w.rawLink + "|" + w.subpath
		if gotKeys[key] == 0 {
			t.Errorf("expected edge %+v not found", w)
			continue
		}
		gotKeys[key]--
	}
}

func TestBuildFrontmatterBlockScalarWithIndentedDelimiter(t *testing.T) {
	vault := t.TempDir()
	source := " ---\r\nnote: |\r\n  ---\r\n  See [[Example]].\r\nrelated: \"[[Target]]\"\r\nstatus: open\r\n--- \t\r\n[[Body]]\r\n"
	for name, content := range map[string]string{"A.md": source, "Target.md": "", "Body.md": ""} {
		if err := os.WriteFile(filepath.Join(vault, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	dbp := dbPath(vault)
	note := "---\nSee [[Example]].\n"
	wantMeta := []MetaRow{
		{Key: "note", Value: note, SortValue: note, ValueType: "string"},
		{Key: "related", Value: "[[Target]]", SortValue: "[[Target]]", ValueType: "string"},
		{Key: "status", Value: "open", SortValue: "open", ValueType: "string"},
	}
	if got := queryMetaForPath(t, dbp, "A.md"); !reflect.DeepEqual(got, wantMeta) {
		t.Errorf("metadata = %+v, want %+v", got, wantMeta)
	}
	wantEdges := []struct {
		targetName string
		linkType   LinkType
	}{
		{targetName: "Target", linkType: LinkTypeFrontmatterWikilink},
		{targetName: "Body", linkType: LinkTypeWikilink},
	}
	edges := queryEdges(t, dbp, "A.md")
	if len(edges) != len(wantEdges) {
		t.Fatalf("edges = %+v, want %d", edges, len(wantEdges))
	}
	for i, want := range wantEdges {
		if got := edges[i]; got.targetName != want.targetName || got.linkType != want.linkType || got.targetType != NodeTypeNote {
			t.Errorf("edge[%d] = %+v, want a %s to note %s", i, got, want.linkType, want.targetName)
		}
	}
}

func TestBuildRootPriority(t *testing.T) {
	// A.md at root + sub/A.md → basename "A" collides.
	// B.md has [[A]] → root priority resolves to root A.md → build succeeds.
	vault := copyVault(t, "vault_build_root_priority")
	if _, err := Build(vault); err != nil {
		t.Fatalf("expected build success (root priority), got: %v", err)
	}
	edges := queryEdges(t, dbPath(vault), "B.md")
	if len(edges) != 1 || edges[0].rawLink != "[[A]]" || edges[0].targetKey != noteKey("A.md") {
		t.Errorf("B.md edges = %+v, want [[A]] to root A.md", edges)
	}
}

func TestBuildExcludesMdhopDir(t *testing.T) {
	vault := copyVault(t, "vault_build_basic")
	// Create a .md file inside .mdhop dir — it should be excluded from the index.
	mdhopDir := filepath.Join(vault, ".mdhop")
	if err := os.MkdirAll(mdhopDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(mdhopDir, "test.md"), []byte("# Hidden\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	notes := queryNodes(t, dbPath(vault), "note")
	for _, n := range notes {
		if strings.Contains(n.path, ".mdhop") {
			t.Errorf("file inside .mdhop should be excluded: %s", n.path)
		}
	}
}

func TestBuildCollectsMultipleErrors(t *testing.T) {
	vault := copyVault(t, "vault_build_multi_error")
	_, err := Build(vault)
	if err == nil {
		t.Fatal("expected build error")
	}
	msg := err.Error()
	// Should contain all 3 errors: 2 ambiguous + 1 escape.
	if !strings.Contains(msg, "ambiguous link: A") {
		t.Errorf("missing ambiguous A error: %s", msg)
	}
	if !strings.Contains(msg, "(candidates: sub1/A.md, sub2/A.md)") {
		t.Errorf("missing candidates for A: %s", msg)
	}
	if !strings.Contains(msg, "ambiguous link: B") {
		t.Errorf("missing ambiguous B error: %s", msg)
	}
	if !strings.Contains(msg, "(candidates: sub1/B.md, sub2/B.md)") {
		t.Errorf("missing candidates for B: %s", msg)
	}
	if !strings.Contains(msg, "escapes vault") {
		t.Errorf("missing vault escape error: %s", msg)
	}
	if !strings.Contains(msg, "3 errors total") {
		t.Errorf("missing summary line: %s", msg)
	}
	if !strings.Contains(msg, "hint: run 'mdhop disambiguate") {
		t.Errorf("expected disambiguate hint, got: %s", msg)
	}
	// DB should not be created.
	if _, err := os.Stat(dbPath(vault)); err == nil {
		t.Error("DB should not exist after build failure")
	}
}

func TestBuildErrorCapAtMax(t *testing.T) {
	vault := t.TempDir()
	// Create 7 ambiguous basenames (each in sub1/ and sub2/, no root).
	for _, dir := range []string{"sub1", "sub2"} {
		if err := os.MkdirAll(filepath.Join(vault, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	names := []string{"A", "B", "C", "D", "E", "F", "G"}
	for _, name := range names {
		for _, dir := range []string{"sub1", "sub2"} {
			path := filepath.Join(vault, dir, name+".md")
			if err := os.WriteFile(path, []byte("# "+name+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		refPath := filepath.Join(vault, "Ref_"+name+".md")
		if err := os.WriteFile(refPath, []byte("[["+name+"]]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, err := Build(vault)
	if err == nil {
		t.Fatal("expected build error")
	}
	msg := err.Error()
	lines := strings.Split(strings.TrimSpace(msg), "\n")
	// 5 error lines + 1 summary line + 1 hint line = 7 lines.
	if len(lines) != 7 {
		t.Errorf("expected 7 lines (5 errors + summary + hint), got %d:\n%s", len(lines), msg)
	}
	if !strings.Contains(msg, "too many errors (first 5 shown)") {
		t.Errorf("missing cap summary: %s", msg)
	}
	if !strings.Contains(msg, "hint: run 'mdhop disambiguate") {
		t.Errorf("expected disambiguate hint, got: %s", msg)
	}
}

// --- Build exclude tests ---

func TestBuildExclude_FiltersFiles(t *testing.T) {
	vault := copyVault(t, "vault_build_exclude")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	var paths []string
	for _, n := range queryNodes(t, dbPath(vault), NodeTypeNote) {
		paths = append(paths, n.path)
	}
	if want := []string{"A.md", "B.md"}; !reflect.DeepEqual(paths, want) {
		t.Errorf("notes = %v, want %v", paths, want)
	}

	// Links to excluded notes become phantoms, by path and by basename.
	targets := map[string]NodeType{}
	for _, e := range queryEdges(t, dbPath(vault), "A.md") {
		targets[e.rawLink] = e.targetType
	}
	for _, raw := range []string{"[link](daily/D.md)", "[[D]]"} {
		if targets[raw] != NodeTypePhantom {
			t.Errorf("%s target type = %q, want phantom", raw, targets[raw])
		}
	}

	// Tags of excluded notes are not indexed.
	var tags []string
	for _, tag := range queryNodes(t, dbPath(vault), NodeTypeTag) {
		tags = append(tags, tag.name)
	}
	if want := []string{"#project"}; !reflect.DeepEqual(tags, want) {
		t.Errorf("tags = %v, want %v", tags, want)
	}
}

func TestBuildExclude_RemovesAmbiguity(t *testing.T) {
	vault := copyVault(t, "vault_build_exclude_ambiguity")
	// E.md at root + sub/E.md → normally ambiguous. But sub/* is excluded → E is unique.
	if _, err := Build(vault); err != nil {
		t.Fatalf("build should succeed (exclude resolves ambiguity): %v", err)
	}
	edges := queryEdges(t, dbPath(vault), "X.md")
	var found bool
	for _, e := range edges {
		if e.rawLink == "[[E]]" {
			found = true
			if e.targetType != NodeTypeNote {
				t.Errorf("[[E]] should resolve to note, got %s", e.targetType)
			}
		}
	}
	if !found {
		t.Error("edge for [[E]] not found")
	}
}

func TestBuildExclude_EmptyPatterns(t *testing.T) {
	vault := copyVault(t, "vault_build_exclude")
	// Overwrite mdhop.toml with empty patterns.
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte("[build]\nexclude_paths = []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build with empty patterns: %v", err)
	}
	// All 4 files should be indexed.
	notes := queryNodes(t, dbPath(vault), "note")
	if len(notes) != 4 {
		t.Errorf("expected 4 notes, got %d", len(notes))
	}
}

func TestBuildExclude_InvalidPattern(t *testing.T) {
	vault := copyVault(t, "vault_build_exclude")
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte("[build]\nexclude_paths = ['[abc]/*']\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Build(vault)
	if err == nil {
		t.Fatal("expected error for bracket pattern")
	}
	if !strings.Contains(err.Error(), "unsupported glob pattern") {
		t.Errorf("unexpected error: %v", err)
	}
}

// --- Meta test helpers ---

func queryMetaForPath(t *testing.T, dbp, path string) []MetaRow {
	t.Helper()
	db := openTestDB(t, dbp)
	defer db.Close()
	var nodeID int64
	err := db.QueryRow("SELECT id FROM nodes WHERE path = ?", path).Scan(&nodeID)
	if err != nil {
		t.Fatalf("query node id for %s: %v", path, err)
	}
	rows, err := queryMetaByNode(db, nodeID)
	if err != nil {
		t.Fatalf("query meta for %s: %v", path, err)
	}
	return rows
}

func countMeta(t *testing.T, dbp string) int {
	t.Helper()
	db := openTestDB(t, dbp)
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM meta").Scan(&count); err != nil {
		t.Fatalf("count meta: %v", err)
	}
	return count
}

// --- Meta tests ---

func TestBuildMeta_ConfiguredTypes(t *testing.T) {
	vault := copyVault(t, "vault_build_meta")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	meta := queryMetaForPath(t, dbPath(vault), "A.md")
	// A.md has 5 entries: date, priority, severity, title, version (sorted by key, value)
	if len(meta) != 5 {
		t.Fatalf("expected 5 meta rows for A.md, got %d: %+v", len(meta), meta)
	}

	// Check individual entries (queryMetaByNode returns ORDER BY key, value)
	expected := []MetaRow{
		{Key: "date", Value: "2024-03-15", SortValue: "2024-03-15", ValueType: "date"},
		{Key: "priority", Value: "42", SortValue: "100000000000000000042.00000000", ValueType: "number"},
		{Key: "severity", Value: "high", SortValue: "00002", ValueType: "ordered"},
		{Key: "title", Value: "My Note", SortValue: "My Note", ValueType: "string"},
		{Key: "version", Value: "1.2.3", SortValue: "1.2.3", ValueType: "semver"},
	}
	for i, exp := range expected {
		if meta[i] != exp {
			t.Errorf("meta[%d] = %+v, want %+v", i, meta[i], exp)
		}
	}
}

func TestBuildMeta_ListValues(t *testing.T) {
	vault := copyVault(t, "vault_build_meta")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	meta := queryMetaForPath(t, dbPath(vault), "B.md")

	// B.md has: tags (go, cli), aliases (foo, bar), author (Alice) → 5 entries
	if len(meta) != 5 {
		t.Fatalf("expected 5 meta rows for B.md, got %d: %+v", len(meta), meta)
	}

	// Check individual values (sorted by key, value)
	expected := []MetaRow{
		{Key: "aliases", Value: "bar", SortValue: "bar", ValueType: "string"},
		{Key: "aliases", Value: "foo", SortValue: "foo", ValueType: "string"},
		{Key: "author", Value: "Alice", SortValue: "Alice", ValueType: "string"},
		{Key: "tags", Value: "cli", SortValue: "cli", ValueType: "string"},
		{Key: "tags", Value: "go", SortValue: "go", ValueType: "string"},
	}
	for i, exp := range expected {
		if meta[i] != exp {
			t.Errorf("meta[%d] = %+v, want %+v", i, meta[i], exp)
		}
	}
}

func TestBuildMeta_NormalizationWarnings(t *testing.T) {
	vault := copyVault(t, "vault_build_meta")
	result, err := Build(vault)
	if err != nil {
		t.Fatalf("build should succeed with invalid meta values: %v", err)
	}
	// C.md has 4 invalid values → 4 warnings
	if len(result.Warnings) != 4 {
		t.Errorf("expected 4 warnings, got %d: %v", len(result.Warnings), result.Warnings)
	}

	// sort_value should be the original value (string fallback)
	meta := queryMetaForPath(t, dbPath(vault), "C.md")
	for _, m := range meta {
		switch m.Key {
		case "date":
			if m.SortValue != "not-a-date" {
				t.Errorf("date sort_value = %q, want %q", m.SortValue, "not-a-date")
			}
			if m.ValueType != "string" {
				t.Errorf("date value_type = %q, want %q", m.ValueType, "string")
			}
		case "priority":
			if m.SortValue != "abc" {
				t.Errorf("priority sort_value = %q, want %q", m.SortValue, "abc")
			}
			if m.ValueType != "string" {
				t.Errorf("priority value_type = %q, want %q", m.ValueType, "string")
			}
		case "version":
			if m.SortValue != "not-semver" {
				t.Errorf("version sort_value = %q, want %q", m.SortValue, "not-semver")
			}
			if m.ValueType != "string" {
				t.Errorf("version value_type = %q, want %q", m.ValueType, "string")
			}
		case "severity":
			if m.SortValue != "unknown" {
				t.Errorf("severity sort_value = %q, want %q", m.SortValue, "unknown")
			}
			if m.ValueType != "string" {
				t.Errorf("severity value_type = %q, want %q", m.ValueType, "string")
			}
		}
	}
}

func TestBuildMeta_NoConfig(t *testing.T) {
	// Use vault_build_meta but remove mdhop.toml → all keys should default to string
	vault := copyVault(t, "vault_build_meta")
	if err := os.Remove(filepath.Join(vault, "mdhop.toml")); err != nil {
		t.Fatalf("remove config: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	// A.md has frontmatter → meta rows should exist with string type
	meta := queryMetaForPath(t, dbPath(vault), "A.md")
	if len(meta) == 0 {
		t.Fatal("expected meta rows for A.md without config")
	}
	for _, m := range meta {
		if m.ValueType != "string" {
			t.Errorf("key %q: value_type = %q, want %q (no config → default string)", m.Key, m.ValueType, "string")
		}
		if m.SortValue != m.Value {
			t.Errorf("key %q: sort_value = %q, want %q (string type → passthrough)", m.Key, m.SortValue, m.Value)
		}
	}
}

func TestBuildRelativeVaultPathCollectsAssets(t *testing.T) {
	vault := copyVault(t, "vault_graph")

	// Regression: with vaultPath "." the asset walk used to skip the root
	// itself as a hidden directory and index zero assets.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(vault); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(wd); err != nil {
			t.Fatalf("chdir back: %v", err)
		}
	})

	if _, err := Build("."); err != nil {
		t.Fatalf("build: %v", err)
	}

	db := openTestDB(t, dbPath("."))
	defer db.Close()
	rows, err := db.Query("SELECT path FROM nodes WHERE type='asset' ORDER BY path")
	if err != nil {
		t.Fatalf("query assets: %v", err)
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatalf("scan: %v", err)
		}
		paths = append(paths, p)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	want := []string{"img/pic.png", "mdhop.toml"}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("asset paths = %v, want %v", paths, want)
	}
}
