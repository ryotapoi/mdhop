package core

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/linkparse"
	"github.com/ryotapoi/mdhop/internal/testutil"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type edgeRow struct {
	sourcePath  string
	targetLabel string
	targetType  linkmodel.NodeType
	targetName  string
	linkType    linkmodel.LinkType
	rawLink     string
	subpath     string
	lineStart   int
	lineEnd     int
}

type nodeRow struct {
	nodeType   linkmodel.NodeType
	name       string
	path       string
	existsFlag int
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
	db, err := openSQLiteFixture(indexfs.FromLocation(disk.FromOS(dbp)))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	return db
}

func countNotes(t *testing.T, vault string, locations ...Locations) int {
	t.Helper()
	return readIndexStats(t, vault, FieldStatsNotesTotal, locations...).NotesTotal
}

func readIndexStats(t *testing.T, vault, field string, locations ...Locations) *StatsResult {
	t.Helper()
	stats, err := Stats(vault, StatsOptions{Fields: []string{field}}, locations...)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	return stats
}

func indexedOutgoingCount(t *testing.T, vault, source string, locations ...Locations) int {
	t.Helper()
	result, err := Search(vault, SearchOptions{Fields: []string{FieldOutgoingCount}}, locations...)
	if err != nil {
		t.Fatalf("search outgoing counts: %v", err)
	}
	for _, item := range result.Items {
		if item.Node.Path == source {
			return item.OutgoingCount
		}
	}
	for _, edge := range graphOutgoing(t, vault, source, locations...) {
		t.Errorf("unexpected outgoing link from unregistered note or asset %q to %+v", source, edge.target)
	}
	return 0
}

type indexedGraphEdge struct {
	target GraphNode
	kind   linkmodel.LinkType
}

func graphOutgoing(t *testing.T, vault, source string, locations ...Locations) []indexedGraphEdge {
	t.Helper()
	graph := readIndexGraph(t, vault, locations...)
	nodes := make(map[int64]GraphNode, len(graph.Nodes))
	for _, node := range graph.Nodes {
		nodes[node.ID] = node
	}
	var out []indexedGraphEdge
	for _, edge := range graph.Edges {
		if nodes[edge.Source].Path == source {
			target := nodes[edge.Target]
			target.ID = 0
			out = append(out, indexedGraphEdge{target, edge.LinkType})
		}
	}
	return out
}

func queryEdges(t *testing.T, vault, sourcePath string, locations ...Locations) []edgeRow {
	t.Helper()
	wantCount := indexedOutgoingCount(t, vault, sourcePath, locations...)
	if wantCount == 0 {
		return nil
	}
	content, err := readCurrentQueryNote(newVaultDiskPathResolver(vault), sourcePath)
	if err != nil {
		t.Fatalf("read occurrence candidates in %s: %v", sourcePath, err)
	}
	return resolveIndexedOccurrences(t, vault, sourcePath, string(content), wantCount, locations...)
}

func resolveIndexedOccurrences(t *testing.T, vault, sourcePath, content string, wantCount int, locations ...Locations) []edgeRow {
	t.Helper()
	cfg, err := LoadConfig(vault, locations...)
	if err != nil {
		t.Fatalf("load link keys: %v", err)
	}
	mode := readIndexStats(t, vault, FieldStatsWikilinkMode, locations...).WikilinkMode
	graph := graphOutgoing(t, vault, sourcePath, locations...)
	var out []edgeRow
	for _, occurrence := range linkparse.Parse(content, cfg.Meta.LinkKeys, mode).Links {
		target, err := ResolveAtLine(vault, sourcePath, occurrence.RawLink(), occurrence.LineStart(), locations...)
		if errors.Is(err, ErrLinkNotFound) {
			continue
		}
		if err != nil {
			t.Fatalf("resolve %s:%d %q: %v", sourcePath, occurrence.LineStart(), occurrence.RawLink(), err)
		}
		if target.Type != linkmodel.NodeTypeTag {
			index := slices.IndexFunc(graph, func(edge indexedGraphEdge) bool {
				return edge.target.Type == target.Type && edge.target.Path == target.Path && edge.target.Name == target.Name && edge.kind.String() == occurrence.LinkType().String()
			})
			if index < 0 {
				t.Fatalf("occurrence %s:%d %q has no matching graph edge: %+v", sourcePath, occurrence.LineStart(), occurrence.RawLink(), target)
			}
			graph = slices.Delete(graph, index, index+1)
		}
		label := indexedTargetLabel(target.Path, target.Name)
		out = append(out, edgeRow{
			sourcePath: sourcePath, targetLabel: label, targetType: target.Type, targetName: target.Name,
			linkType: occurrence.LinkType(), rawLink: occurrence.RawLink(), subpath: target.Subpath,
			lineStart: occurrence.LineStart(), lineEnd: occurrence.LineEnd(),
		})
	}
	if len(out) != wantCount || len(graph) != 0 {
		t.Fatalf("%s: matched %d occurrences of %d indexed edges, remaining graph edges %+v", sourcePath, len(out), wantCount, graph)
	}
	return out
}

func readIndexedMutationLinks(t *testing.T, vault string, locations ...Locations) map[mutationLinkSlot]mutationLink {
	t.Helper()
	links := make(map[mutationLinkSlot]mutationLink)
	for _, node := range queryNodes(t, vault, linkmodel.NodeTypeNote, locations...) {
		ordinals := make(map[int]int)
		for _, edge := range queryEdges(t, vault, node.path, locations...) {
			slot := mutationLinkSlot{source: node.path, line: edge.lineStart, ordinal: ordinals[edge.lineStart]}
			ordinals[edge.lineStart]++
			links[slot] = mutationLink{
				target: edge.targetLabel, targetType: edge.targetType, kind: edge.linkType, subpath: edge.subpath, raw: edge.rawLink,
			}
		}
	}
	return links
}

func queryNodes(t *testing.T, vault string, nodeType linkmodel.NodeType, locations ...Locations) []nodeRow {
	t.Helper()
	graph := readIndexGraph(t, vault, locations...)
	var out []nodeRow
	for _, node := range graph.Nodes {
		if node.Type == nodeType {
			out = append(out, nodeRowFromInfo(NodeInfo{Type: node.Type, Name: node.Name, Path: node.Path, Exists: node.Path != ""}))
		}
	}
	if nodeType == linkmodel.NodeTypeTag {
		seen := make(map[NodeInfo]bool)
		for _, node := range graph.Nodes {
			if node.Type != linkmodel.NodeTypeNote {
				continue
			}
			result, err := Query(vault, EntrySpec{File: node.Path}, QueryOptions{Relations: []string{FieldQueryOutgoing}}, locations...)
			if err != nil {
				t.Fatalf("query indexed tags of %q: %v", node.Path, err)
			}
			for _, target := range result.Outgoing.Value() {
				if target.Type == nodeType && !seen[target.NodeInfo] {
					out = append(out, nodeRowFromInfo(target.NodeInfo))
					seen[target.NodeInfo] = true
				}
			}
		}
	}
	switch nodeType {
	case linkmodel.NodeTypeTag:
		if total := readIndexStats(t, vault, FieldStatsTagsTotal, locations...).TagsTotal; len(out) != total {
			t.Fatalf("found %d linked tags, index contains %d tags", len(out), total)
		}
	case linkmodel.NodeTypePhantom:
		if total := readIndexStats(t, vault, FieldStatsPhantomsTotal, locations...).PhantomsTotal; len(out) != total {
			t.Fatalf("found %d linked phantoms, index contains %d phantoms", len(out), total)
		}
	}
	slices.SortFunc(out, func(a, b nodeRow) int {
		return cmp.Compare(indexedTargetLabel(a.path, a.name), indexedTargetLabel(b.path, b.name))
	})
	return out
}

func readIndexGraph(t *testing.T, vault string, locations ...Locations) *GraphResult {
	t.Helper()
	graph, err := Graph(vault, GraphOptions{IncludePhantoms: true}, locations...)
	if err != nil {
		t.Fatalf("graph: %v", err)
	}
	return graph
}

func nodeRowFromInfo(node NodeInfo) nodeRow {
	row := nodeRow{nodeType: node.Type, name: node.Name, path: node.Path}
	if node.Exists {
		row.existsFlag = 1
	}
	return row
}

func indexedTargetLabel(path, name string) string {
	if path != "" {
		return path
	}
	return name
}

func countEdges(t *testing.T, vault string, locations ...Locations) int {
	t.Helper()
	return readIndexStats(t, vault, FieldStatsEdgesTotal, locations...).EdgesTotal
}

func TestBuildNormalizesUnicodePathsToNFC(t *testing.T) {
	vault := t.TempDir()
	nfdPath := "Cafe\u0301.md"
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

	notes := queryNodes(t, vault, linkmodel.NodeTypeNote)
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

	edges := queryEdges(t, vault, "Ref.md")
	if len(edges) != 1 {
		t.Fatalf("Ref.md edges = %+v, want one edge", edges)
	}
	if edges[0].targetType != linkmodel.NodeTypeNote || edges[0].targetLabel != nfcPath {
		t.Fatalf("edge target = %s/%s, want note %s", edges[0].targetType, edges[0].targetLabel, nfcPath)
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
	if count := countNotes(t, vault); count != 0 {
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

	for _, node := range readIndexGraph(t, vault).Nodes {
		switch node.Type {
		case linkmodel.NodeTypeNote:
			if got, ok := rm.pathToID[vaultpath.Normalize(node.Path)]; !ok || got != node.ID {
				t.Fatalf("note pathToID[%s] = %d, ok=%v; want %d", node.Path, got, ok, node.ID)
			}
		case linkmodel.NodeTypeAsset:
			if got, ok := rm.assetPathToID[vaultpath.Normalize(node.Path)]; !ok || got != node.ID {
				t.Fatalf("assetPathToID[%s] = %d, ok=%v; want %d", node.Path, got, ok, node.ID)
			}
		}
	}
}

func TestBuildFailsOnAmbiguousLink(t *testing.T) {
	vault := copyVault(t, "vault_build_conflict")
	_, err := buildStrict(vault)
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

	_, err := buildStrict(vault)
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
			if got := countNotes(t, vault); got == 0 {
				t.Fatal("published DB has no notes")
			}
			assertNoBuildTemps(t, vault)
		})
	}
}

func TestBuildCaseAmbiguous(t *testing.T) {
	vault := copyVault(t, "vault_build_case_ambiguous")
	_, err := buildStrict(vault)
	if err == nil || !strings.Contains(err.Error(), "(candidates: sub1/Note.md, sub2/note.md)") {
		t.Fatalf("expected case-insensitive basename ambiguity, got: %v", err)
	}
}

func assertIndexCurrent(t *testing.T, vault, path string, locations ...Locations) {
	t.Helper()
	status, err := Status(vault, locations...)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if slices.Contains(status.Modified, path) || slices.Contains(status.Untracked, path) || slices.Contains(status.Deleted, path) {
		t.Errorf("%s is not current in the index: %+v", path, status)
	}
}

func TestBuildMtime(t *testing.T) {
	vault := copyVault(t, "vault_build_basic")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	status, err := Status(vault)
	if err != nil || len(status.Modified)+len(status.Untracked)+len(status.Deleted) != 0 {
		t.Fatalf("status after build = %+v, error %v, want clean index", status, err)
	}
}

func TestBuildEdges(t *testing.T) {
	vault := copyVault(t, "vault_build_edges")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	want := []edgeRow{
		{"A.md", "sub/B.md", linkmodel.NodeTypeNote, "B", linkmodel.Wikilink, "[[B]]", "", 3, 3},
		{"A.md", "sub/C.md", linkmodel.NodeTypeNote, "C", linkmodel.Markdown, "[C](sub/C.md)", "", 4, 4},
		{"A.md", "D", linkmodel.NodeTypePhantom, "D", linkmodel.Wikilink, "[[D]]", "", 5, 5},
		{"A.md", "A.md", linkmodel.NodeTypeNote, "A", linkmodel.Wikilink, "[[#Heading]]", "#Heading", 6, 6},
		{"A.md", "sub/B.md", linkmodel.NodeTypeNote, "B", linkmodel.Markdown, "[link](/sub/B.md)", "", 7, 7},
	}
	if got := queryEdges(t, vault, "A.md"); !reflect.DeepEqual(got, want) {
		t.Errorf("A.md edges = %+v, want %+v", got, want)
	}
}

func TestBuildOmitsWikilinkAcrossTableCells(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "Source.md", "| A | B |\n| --- | --- |\n"+`| [[X\\|shown]] |`+"\n")
	buildVault(t, vault)
	if count := indexedOutgoingCount(t, vault, "Source.md"); count != 0 {
		t.Errorf("outgoing links = %d, want none", count)
	}
	if phantoms := queryNodes(t, vault, linkmodel.NodeTypePhantom); len(phantoms) != 0 {
		t.Errorf("phantoms = %+v, want none", phantoms)
	}
}

func TestBuildPhantoms(t *testing.T) {
	vault := copyVault(t, "vault_build_phantom")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	wantNodes := []nodeRow{
		{linkmodel.NodeTypePhantom, "Missing", "", 0},
		{linkmodel.NodeTypePhantom, "NonExistent", "", 0},
	}
	if got := queryNodes(t, vault, linkmodel.NodeTypePhantom); !reflect.DeepEqual(got, wantNodes) {
		t.Errorf("phantom nodes = %+v, want %+v", got, wantNodes)
	}
	targets := map[string]string{}
	for _, e := range queryEdges(t, vault, "A.md") {
		targets[e.rawLink] = e.targetLabel
	}
	for raw, key := range map[string]string{"[[NonExistent]]": "NonExistent", "[[Missing|alias]]": "Missing"} {
		if targets[raw] != key {
			t.Errorf("%s target = %q, want %q", raw, targets[raw], key)
		}
	}
}

func TestBuildTags(t *testing.T) {
	vault := copyVault(t, "vault_build_tags")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	var names []string
	for _, tag := range queryNodes(t, vault, linkmodel.NodeTypeTag) {
		names = append(names, tag.name)
	}
	wantNames := []string{"#fm_tag", "#nested", "#nested/deep", "#nested/deep/tag", "#parent", "#parent/child", "#simple"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Errorf("tag nodes = %v, want %v", names, wantNames)
	}

	frontmatterLines := map[string]int{}
	for _, e := range queryEdges(t, vault, "A.md") {
		if e.linkType.String() == "frontmatter" {
			frontmatterLines[e.targetName] = e.lineStart
		}
	}
	if want := map[string]int{"#fm_tag": 3, "#nested": 4, "#nested/deep": 4, "#nested/deep/tag": 4}; !reflect.DeepEqual(frontmatterLines, want) {
		t.Errorf("frontmatter tag edges = %v, want %v", frontmatterLines, want)
	}

	for _, source := range []string{"A.md", "B.md"} {
		var found bool
		for _, e := range queryEdges(t, vault, source) {
			if e.linkType.String() == "tag" && e.targetName == "#simple" {
				found = true
				if e.targetType != linkmodel.NodeTypeTag {
					t.Errorf("%s #simple target is a %s, want tag", source, e.targetType)
				}
			}
		}
		if !found {
			t.Errorf("%s has no #simple tag edge", source)
		}
	}

	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	rows, err := db.Query(`SELECT source.path, tag.name, e.link_type
		FROM edges e JOIN nodes source ON source.id = e.source_id JOIN nodes tag ON tag.id = e.target_id
		WHERE tag.type = 'tag' ORDER BY source.path, tag.name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type tagKind struct {
		source, tag, kind string
	}
	var stored []tagKind
	for rows.Next() {
		var row tagKind
		if err := rows.Scan(&row.source, &row.tag, &row.kind); err != nil {
			t.Fatal(err)
		}
		stored = append(stored, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	wantKinds := []tagKind{
		{"A.md", "#fm_tag", "frontmatter"},
		{"A.md", "#nested", "frontmatter"},
		{"A.md", "#nested/deep", "frontmatter"},
		{"A.md", "#nested/deep/tag", "frontmatter"},
		{"A.md", "#parent", "tag"},
		{"A.md", "#parent/child", "tag"},
		{"A.md", "#simple", "tag"},
		{"B.md", "#simple", "tag"},
	}
	if !slices.Equal(stored, wantKinds) {
		t.Errorf("stored tag kinds = %+v, want %+v", stored, wantKinds)
	}
}

func TestBuildFrontmatterWikilinkEdges(t *testing.T) {
	vault := copyVault(t, "vault_build_frontmatter_wikilink")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	edges := queryEdges(t, vault, "A.md")

	type want struct {
		targetName string
		rawLink    string
		subpath    string
	}
	wants := []want{
		{"B", "[[B]]", ""},
		{"C", "[[Sub/C]]", ""},
		{"D", "[[Sub/D|Display]]", ""},
		{"B", "[[B#Heading]]", "#Heading"},
		{"Ghost", "[[Ghost]]", ""},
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
		if e.linkType.String() != "frontmatter_wikilink" {
			t.Errorf("edge[%d] linkType = %q, want frontmatter_wikilink", i, e.linkType)
		}
		if want, ok := expectedLines[e.rawLink]; ok && e.lineStart != want {
			t.Errorf("edge %s lineStart = %d, want %d", e.rawLink, e.lineStart, want)
		}
		if e.targetName == "Ghost" && e.targetType != linkmodel.NodeTypePhantom {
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

	note := "---\nSee [[Example]].\n"
	wantMeta := []MetaRow{
		{Key: "note", Value: note, SortValue: note, ValueType: "string"},
		{Key: "related", Value: "[[Target]]", SortValue: "[[Target]]", ValueType: "string"},
		{Key: "status", Value: "open", SortValue: "open", ValueType: "string"},
	}
	if got := queryMetaForPath(t, vault, "A.md"); !reflect.DeepEqual(got, wantMeta) {
		t.Errorf("metadata = %+v, want %+v", got, wantMeta)
	}
	wantEdges := []struct {
		targetName string
		linkType   linkmodel.LinkType
	}{
		{targetName: "Target", linkType: linkmodel.FrontmatterWikilink},
		{targetName: "Body", linkType: linkmodel.Wikilink},
	}
	edges := queryEdges(t, vault, "A.md")
	if len(edges) != len(wantEdges) {
		t.Fatalf("edges = %+v, want %d", edges, len(wantEdges))
	}
	for i, want := range wantEdges {
		if got := edges[i]; got.targetName != want.targetName || got.linkType.String() != want.linkType.String() || got.targetType != linkmodel.NodeTypeNote {
			t.Errorf("edge[%d] = %+v, want a %s to note %s", i, got, want.linkType, want.targetName)
		}
	}
}

func TestBuildRootPriority(t *testing.T) {
	vault := copyVault(t, "vault_build_root_priority")
	if _, err := buildStrict(vault); err != nil {
		t.Fatalf("expected build success (root priority), got: %v", err)
	}
	edges := queryEdges(t, vault, "B.md")
	if len(edges) != 1 || edges[0].rawLink != "[[A]]" || edges[0].targetLabel != "A.md" {
		t.Errorf("B.md edges = %+v, want [[A]] to root A.md", edges)
	}
}

func TestBuildExcludesMdhopDir(t *testing.T) {
	vault := copyVault(t, "vault_build_basic")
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
	notes := queryNodes(t, vault, "note")
	for _, n := range notes {
		if strings.Contains(n.path, ".mdhop") {
			t.Errorf("file inside .mdhop should be excluded: %s", n.path)
		}
	}
}

func TestBuildCollectsMultipleErrors(t *testing.T) {
	vault := copyVault(t, "vault_build_multi_error")
	_, err := buildStrict(vault)
	if err == nil {
		t.Fatal("expected build error")
	}
	msg := err.Error()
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
	if strings.Contains(msg, "escapes vault") {
		t.Errorf("external link was reported: %s", msg)
	}
	if !strings.Contains(msg, "2 errors total") {
		t.Errorf("missing summary line: %s", msg)
	}
	if !strings.Contains(msg, "hint: run 'mdhop disambiguate") {
		t.Errorf("expected disambiguate hint, got: %s", msg)
	}
	if _, err := os.Stat(dbPath(vault)); err == nil {
		t.Error("DB should not exist after build failure")
	}
}

func TestBuildErrorCapAtMax(t *testing.T) {
	vault := t.TempDir()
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
	_, err := buildStrict(vault)
	if err == nil {
		t.Fatal("expected build error")
	}
	msg := err.Error()
	lines := strings.Split(strings.TrimSpace(msg), "\n")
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

func TestBuildExclude_FiltersFiles(t *testing.T) {
	vault := copyVault(t, "vault_build_exclude")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	var paths []string
	for _, n := range queryNodes(t, vault, linkmodel.NodeTypeNote) {
		paths = append(paths, n.path)
	}
	if want := []string{"A.md", "B.md"}; !reflect.DeepEqual(paths, want) {
		t.Errorf("notes = %v, want %v", paths, want)
	}

	targets := map[string]linkmodel.NodeType{}
	for _, e := range queryEdges(t, vault, "A.md") {
		targets[e.rawLink] = e.targetType
	}
	for _, raw := range []string{"[link](daily/D.md)", "[[D]]"} {
		if targets[raw] != linkmodel.NodeTypePhantom {
			t.Errorf("%s target type = %q, want phantom", raw, targets[raw])
		}
	}

	var tags []string
	for _, tag := range queryNodes(t, vault, linkmodel.NodeTypeTag) {
		tags = append(tags, tag.name)
	}
	if want := []string{"#project"}; !reflect.DeepEqual(tags, want) {
		t.Errorf("tags = %v, want %v", tags, want)
	}
}

func TestBuildExclude_RemovesAmbiguity(t *testing.T) {
	vault := copyVault(t, "vault_build_exclude_ambiguity")
	if _, err := buildStrict(vault); err != nil {
		t.Fatalf("build should succeed (exclude resolves ambiguity): %v", err)
	}
	edges := queryEdges(t, vault, "X.md")
	var found bool
	for _, e := range edges {
		if e.rawLink == "[[E]]" {
			found = true
			if e.targetType != linkmodel.NodeTypeNote {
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
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte("[build]\nexclude_paths = []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build with empty patterns: %v", err)
	}
	notes := queryNodes(t, vault, "note")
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

func queryMetaForPath(t *testing.T, vault, path string, locations ...Locations) []MetaRow {
	t.Helper()
	for _, item := range indexedNoteMetadata(t, vault, locations...) {
		if item.Node.Path == path {
			return item.Meta
		}
	}
	t.Fatalf("missing indexed metadata source %s", path)
	return nil
}

func indexedNoteMetadata(t *testing.T, vault string, locations ...Locations) []SearchResultItem {
	t.Helper()
	result, err := Search(vault, SearchOptions{Fields: []string{"meta"}}, locations...)
	if err != nil {
		t.Fatalf("search metadata: %v", err)
	}
	return result.Items
}

func countMeta(t *testing.T, vault string, locations ...Locations) int {
	t.Helper()
	count := 0
	for _, item := range indexedNoteMetadata(t, vault, locations...) {
		count += len(item.Meta)
	}
	return count
}

func TestBuildMeta_ConfiguredTypes(t *testing.T) {
	vault := copyVault(t, "vault_build_meta")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	meta := queryMetaForPath(t, vault, "A.md")
	if len(meta) != 5 {
		t.Fatalf("expected 5 meta rows for A.md, got %d: %+v", len(meta), meta)
	}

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
	meta := queryMetaForPath(t, vault, "B.md")

	if len(meta) != 5 {
		t.Fatalf("expected 5 meta rows for B.md, got %d: %+v", len(meta), meta)
	}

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
	if len(result.Warnings) != 4 {
		t.Errorf("expected 4 warnings, got %d: %v", len(result.Warnings), result.Warnings)
	}

	meta := queryMetaForPath(t, vault, "C.md")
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
	vault := copyVault(t, "vault_build_meta")
	if err := os.Remove(filepath.Join(vault, "mdhop.toml")); err != nil {
		t.Fatalf("remove config: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	meta := queryMetaForPath(t, vault, "A.md")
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

func TestBuildDotVaultPathDoesNotTreatRootAsHidden(t *testing.T) {
	vault := copyVault(t, "vault_graph")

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

	var paths []string
	for _, asset := range queryNodes(t, ".", linkmodel.NodeTypeAsset) {
		paths = append(paths, asset.path)
	}
	want := []string{"img/pic.png", "mdhop.toml"}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("asset paths = %v, want %v", paths, want)
	}
}
