package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/testutil"
)

func copyVaultForQuery(t *testing.T, name string) string {
	t.Helper()
	root := filepath.Join("..", "..", "testdata", name)
	dst := filepath.Join(t.TempDir(), "vault")
	if err := testutil.CopyDir(root, dst); err != nil {
		t.Fatalf("copy vault: %v", err)
	}
	return dst
}

func buildForQuery(t *testing.T, vaultPath string) {
	t.Helper()
	if _, err := Build(vaultPath); err != nil {
		t.Fatalf("build: %v", err)
	}
}

func setupFullVault(t *testing.T) string {
	t.Helper()
	vault := copyVaultForQuery(t, "vault_build_full")
	buildForQuery(t, vault)
	return vault
}

func TestQueryEntryResolution(t *testing.T) {
	vault := setupFullVault(t)
	for _, tt := range []struct {
		name      string
		spec      EntrySpec
		typ       linkmodel.NodeType
		entryName string
		path      string
		backlinks []string // nil skips the backlink check
	}{
		// Design.md is linked from Index.md and sub/Impl.md.
		{"file", EntrySpec{File: "Design.md"}, linkmodel.NodeTypeNote, "Design", "Design.md", []string{"Impl", "Index"}},
		{"name note", EntrySpec{Name: "Design"}, linkmodel.NodeTypeNote, "Design", "Design.md", nil},
		{"tag", EntrySpec{Tag: "overview"}, linkmodel.NodeTypeTag, "#overview", "", []string{"Design", "Index"}},
		{"tag with hash", EntrySpec{Tag: "#overview"}, linkmodel.NodeTypeTag, "#overview", "", nil},
		{"name tag", EntrySpec{Name: "#overview"}, linkmodel.NodeTypeTag, "#overview", "", nil},
		{"phantom", EntrySpec{Phantom: "Missing"}, linkmodel.NodeTypePhantom, "Missing", "", []string{"Index"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, err := Query(vault, tt.spec, QueryOptions{Relations: []string{"backlinks"}})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.Entry.Type != tt.typ || res.Entry.Name != tt.entryName || res.Entry.Path != tt.path {
				t.Errorf("entry = %+v, want %s %q %q", res.Entry, tt.typ, tt.entryName, tt.path)
			}
			if tt.backlinks == nil {
				return
			}
			if got := sortedQueryNames(res.Backlinks.Value()); !slices.Equal(got, tt.backlinks) {
				t.Errorf("backlinks = %v, want %v", got, tt.backlinks)
			}
			for _, bl := range res.Backlinks.Value() {
				if bl.Type != linkmodel.NodeTypeNote {
					t.Errorf("backlink %s: type = %q, want %q", bl.Name, bl.Type, "note")
				}
			}
		})
	}
}

func TestQueryEntryErrors(t *testing.T) {
	vault := setupFullVault(t)
	tests := []struct {
		name    string
		vault   string
		spec    EntrySpec
		is      error
		context string
	}{
		{name: "missing tag", spec: EntrySpec{Tag: "missing"}, is: ErrEntryNotFound, context: "tag not in index: #missing"},
		{name: "missing phantom", spec: EntrySpec{Phantom: "UnindexedPhantom"}, is: ErrEntryNotFound, context: "phantom not in index: UnindexedPhantom"},
		{name: "missing name", spec: EntrySpec{Name: "UnindexedName"}, is: ErrEntryNotFound, context: "name not found: UnindexedName"},
		{name: "missing file", spec: EntrySpec{File: "X.md"}, is: ErrFileNotRegistered},
		{name: "multiple entries", spec: EntrySpec{File: "Index.md", Tag: "overview"}, context: "multiple entry"},
		{name: "no entry", spec: EntrySpec{}, context: "no entry"},
		{name: "no index", vault: t.TempDir(), spec: EntrySpec{File: "Index.md"}, context: "index not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := vault
			if tt.vault != "" {
				target = tt.vault
			}
			_, err := Query(target, tt.spec, QueryOptions{})
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if tt.is != nil && !errors.Is(err, tt.is) {
				t.Errorf("error = %v, want %v", err, tt.is)
			}
			if !strings.Contains(err.Error(), tt.context) {
				t.Errorf("error = %q, want containing %q", err.Error(), tt.context)
			}
		})
	}
}

func TestQueryEntryNameAmbiguous(t *testing.T) {
	vault := copyVaultForQuery(t, "vault_query_ambiguous_name")
	buildForQuery(t, vault)

	_, err := Query(vault, EntrySpec{Name: "A"}, QueryOptions{})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("error = %q, want containing 'ambiguous'", err.Error())
	}
}

func TestQueryEntryNameRootPriority(t *testing.T) {
	vault := copyVaultForQuery(t, "vault_query_ambiguous_name")
	// Add A.md at root — root-priority resolves [[A]] to root file.
	if err := os.MkdirAll(vault, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("# A at root\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	buildStrictVault(t, vault)

	result, err := Query(vault, EntrySpec{Name: "A"}, QueryOptions{})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if result.Entry.Path != "A.md" {
		t.Errorf("Path = %q, want %q", result.Entry.Path, "A.md")
	}
}

func TestQueryBacklinksDistinct(t *testing.T) {
	vault := setupFullVault(t)
	// sub/Impl.md is linked from Index.md thrice (wikilink + markdown + relative wikilink).
	res, err := Query(vault, EntrySpec{File: "sub/Impl.md"}, QueryOptions{Relations: []string{"backlinks"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	count := 0
	for _, bl := range res.Backlinks.Value() {
		if bl.Name == "Index" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("Index appears %d times, want 1", count)
	}
}

func TestQueryOutgoing(t *testing.T) {
	vault := setupFullVault(t)
	res, err := Query(vault, EntrySpec{File: "Index.md"}, QueryOptions{Relations: []string{"outgoing"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Index.md → Design (×3 but distinct), sub/Impl (×3 but distinct), Missing (phantom). Including tags, no self-link.
	names := nodeNames(res.Outgoing.Value())
	expectContains(t, names, "Design")
	expectContains(t, names, "Impl")
	expectContains(t, names, "Missing")
	if len(res.Outgoing.Value()) != 7 {
		t.Errorf("outgoing count = %d, want 7, got %v", len(res.Outgoing.Value()), names)
	}
	wantTypes := map[string]linkmodel.NodeType{"Design": linkmodel.NodeTypeNote, "Impl": linkmodel.NodeTypeNote, "Missing": linkmodel.NodeTypePhantom}
	for _, o := range res.Outgoing.Value() {
		if wantType, ok := wantTypes[o.Name]; ok {
			if o.Type != wantType {
				t.Errorf("outgoing %s: type = %q, want %q", o.Name, o.Type, wantType)
			}
		}
	}
}

func TestQueryTwoHopNonNoteEmpty(t *testing.T) {
	vault := setupFullVault(t)
	for _, relation := range []string{FieldQueryTwoHop, FieldQueryOutgoing} {
		for _, opts := range []QueryOptions{{Relations: []string{relation}}, {Relations: []string{relation}, Limit: intPtr(1)}, {Relations: []string{relation}, Offset: intPtr(int(^uint(0) >> 1))}} {
			res, err := Query(vault, EntrySpec{Phantom: "Missing"}, opts)
			if err != nil {
				t.Fatal(err)
			}
			if relation == FieldQueryTwoHop && (!res.TwoHop.IsSelected() || len(res.TwoHop.Value()) != 0) {
				t.Fatalf("twohop = %+v, want selected empty relation", res.TwoHop.Value())
			}
			if relation == FieldQueryOutgoing && (!res.Outgoing.IsSelected() || len(res.Outgoing.Value()) != 0) {
				t.Fatalf("outgoing = %+v, want selected empty relation", res.Outgoing.Value())
			}
			if res.Page.NextOffset != nil {
				t.Fatalf("empty relation next offset = %d", *res.Page.NextOffset)
			}
		}
	}
}

func TestQueryRelationValidation(t *testing.T) {
	vault := setupFullVault(t)
	for _, opts := range []QueryOptions{
		{Relations: []string{}},
		{Relations: []string{"unknown"}},
		{Relations: []string{FieldQueryBacklinks, FieldQueryBacklinks}},
		{Limit: intPtr(1)},
		{Relations: []string{FieldQueryBacklinks, FieldQueryOutgoing}, Limit: intPtr(1)},
		{Relations: []string{FieldQueryBacklinks}, Limit: intPtr(0)},
		{Relations: []string{FieldQueryBacklinks}, Offset: intPtr(-1)},
	} {
		if _, err := Query(vault, EntrySpec{File: "Index.md"}, opts); err == nil {
			t.Errorf("accepted %+v", opts)
		}
	}
}

const (
	denseQueryTargets = 125
	denseQueryVias    = 16
)

func setupDenseQueryVault(t *testing.T) string {
	t.Helper()
	vault := t.TempDir()
	var links strings.Builder
	links.WriteString("[[Anchor]]\n")
	for i := range denseQueryVias - 1 {
		name := fmt.Sprintf("Via%02d", i)
		links.WriteString("[[" + name + "]]\n")
		if err := os.WriteFile(filepath.Join(vault, name+".md"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(vault, "Anchor.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "Entry.md"), []byte(links.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := range denseQueryTargets {
		name := fmt.Sprintf("Peer%03d.md", i)
		if err := os.WriteFile(filepath.Join(vault, name), []byte(links.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	buildForQuery(t, vault)
	return vault
}

func TestQueryRelationsBeyondFormerCaps(t *testing.T) {
	vault := setupDenseQueryVault(t)
	backlinks, err := Query(vault, EntrySpec{File: "Anchor.md"}, QueryOptions{Relations: []string{FieldQueryBacklinks}})
	if err != nil {
		t.Fatal(err)
	}
	if len(backlinks.Backlinks.Value()) != 126 {
		t.Fatalf("backlinks = %d, want 126", len(backlinks.Backlinks.Value()))
	}
	full, err := Query(vault, EntrySpec{File: "Entry.md"}, QueryOptions{Relations: []string{FieldQueryTwoHop}})
	if err != nil {
		t.Fatal(err)
	}
	if len(full.TwoHop.Value()) != 125 || full.Page.Limit != nil || full.Page.NextOffset != nil {
		t.Fatalf("twohop count/page = %d/%+v", len(full.TwoHop.Value()), full.Page)
	}
	for i, target := range full.TwoHop.Value() {
		want := fmt.Sprintf("Peer%03d.md", i)
		if target.Path != want {
			t.Fatalf("target %d = %s, want %s", i, target.Path, want)
		}
		if len(target.Relation) != 16 {
			t.Fatalf("%s relations = %d, want 16", target.Path, len(target.Relation))
		}
		if target.Relation[0].Path != "Anchor.md" || target.Relation[1].Path != "Via00.md" || target.Relation[15].Path != "Via14.md" {
			t.Fatalf("relation sort = %+v", target.Relation)
		}
	}
	page, err := Query(vault, EntrySpec{File: "Entry.md"}, QueryOptions{Relations: []string{FieldQueryTwoHop}, Limit: intPtr(100)})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.TwoHop.Value()) != 100 || page.Page.NextOffset == nil || *page.Page.NextOffset != 100 {
		t.Fatalf("first page = %d/%+v", len(page.TwoHop.Value()), page.Page)
	}
	last, err := Query(vault, EntrySpec{File: "Entry.md"}, QueryOptions{Relations: []string{FieldQueryTwoHop}, Limit: intPtr(100), Offset: page.Page.NextOffset})
	if err != nil {
		t.Fatal(err)
	}
	if len(last.TwoHop.Value()) != 25 || last.TwoHop.Value()[0].Path != "Peer100.md" || last.Page.NextOffset != nil {
		t.Fatalf("last page = %d/%+v", len(last.TwoHop.Value()), last.Page)
	}
	filter, err := NewQueryFilter(Config{}, QueryFilterOptions{Hide: ExcludeConfig{Paths: []string{"Peer000.md", "Via00.md"}}, ViaExclude: ExcludeConfig{Paths: []string{"Via01.md"}}})
	if err != nil {
		t.Fatal(err)
	}
	filtered, err := Query(vault, EntrySpec{File: "Entry.md"}, QueryOptions{Relations: []string{FieldQueryTwoHop}, Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered.TwoHop.Value()) != 124 || filtered.TwoHop.Value()[0].Path != "Peer001.md" {
		t.Fatalf("filtered targets = %d/%+v", len(filtered.TwoHop.Value()), filtered.TwoHop.Value()[0])
	}
	if len(filtered.TwoHop.Value()[0].Relation) != 14 || !filtered.TwoHop.Value()[0].HiddenRelation {
		t.Fatalf("filtered relations = %+v", filtered.TwoHop.Value()[0])
	}
}

func TestQueryTwoHopPageAllocations(t *testing.T) {
	const offset, limit = 5, 2
	vault := setupDenseQueryVault(t)
	entry := EntrySpec{File: "Entry.md"}
	fullOptions := QueryOptions{Relations: []string{FieldQueryTwoHop}}
	pageOptions := fullOptions
	pageOptions.Offset = intPtr(offset)
	pageOptions.Limit = intPtr(limit)
	query := func(opts QueryOptions) *QueryResult {
		result, err := Query(vault, entry, opts)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}

	full := query(fullOptions)
	if len(full.TwoHop.Value()) != denseQueryTargets || full.Page.NextOffset != nil {
		t.Fatalf("full query returned %d targets with page %+v", len(full.TwoHop.Value()), full.Page)
	}
	for i, target := range full.TwoHop.Value() {
		wantPath := fmt.Sprintf("Peer%03d.md", i)
		if target.Path != wantPath || target.HiddenRelation || len(target.Relation) != denseQueryVias {
			t.Fatalf("target %d = %+v, want %s with %d visible vias", i, target, wantPath, denseQueryVias)
		}
		for j, via := range target.Relation {
			wantVia := "Anchor.md"
			if j > 0 {
				wantVia = fmt.Sprintf("Via%02d.md", j-1)
			}
			if via.Path != wantVia {
				t.Fatalf("%s via %d = %s, want %s", target.Path, j, via.Path, wantVia)
			}
		}
	}
	page := query(pageOptions)
	if !reflect.DeepEqual(page.TwoHop.Value(), full.TwoHop.Value()[offset:offset+limit]) ||
		page.Page.NextOffset == nil || *page.Page.NextOffset != offset+limit {
		t.Fatalf("paged query returned %+v with page %+v", page.TwoHop.Value(), page.Page)
	}

	const runs = 10
	pageAllocs := testing.AllocsPerRun(runs, func() { query(pageOptions) })
	fullAllocs := testing.AllocsPerRun(runs, func() { query(fullOptions) })
	const maxPageRatio = 0.40
	ratio := pageAllocs / fullAllocs
	if ratio > maxPageRatio {
		t.Fatalf("two-hop page %.0f, full %.0f allocs/run, ratio %.6f exceeds limit %.2f",
			pageAllocs, fullAllocs, ratio, maxPageRatio)
	}
	t.Logf("page %.0f, full %.0f allocs/run, ratio %.6f; %d/%d targets, %d vias each",
		pageAllocs, fullAllocs, ratio, len(page.TwoHop.Value()), len(full.TwoHop.Value()), denseQueryVias)
}

func TestFilterLeafTags(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"empty", nil, nil},
		{"single", []string{"#a"}, []string{"#a"}},
		{"ancestor chain", []string{"#a", "#a/b", "#a/b/c"}, []string{"#a/b/c"}},
		{"no ancestors", []string{"#a", "#b", "#c"}, []string{"#a", "#b", "#c"}},
		{"confusing prefix", []string{"#status", "#status2", "#status/active"}, []string{"#status/active", "#status2"}},
		{"hyphen tag", []string{"#a", "#a-1", "#a/b"}, []string{"#a-1", "#a/b"}},
		{"mixed", []string{"#a", "#a/b", "#b", "#b/c"}, []string{"#a/b", "#b/c"}},
		{"case insensitive hierarchy", []string{"#Parent", "#parent/child"}, []string{"#parent/child"}},
		{"display spelling and order", []string{"#a/Child", "#Z", "#A", "#zebra"}, []string{"#Z", "#a/Child", "#zebra"}},
		{"case insensitive prefix boundary", []string{"#Status", "#status2"}, []string{"#Status", "#status2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := filterLeafTags(tt.in)
			if len(got) != len(tt.want) {
				t.Fatalf("filterLeafTags(%v) = %v, want %v", tt.in, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("filterLeafTags(%v)[%d] = %q, want %q", tt.in, i, got[i], tt.want[i])
				}
			}
		})
	}
}

func nodeNames(nodes []QueryNode) []string {
	var names []string
	for _, n := range nodes {
		names = append(names, n.Name)
	}
	return names
}

func expectContains(t *testing.T, list []string, want string) {
	t.Helper()
	for _, item := range list {
		if item == want {
			return
		}
	}
	t.Errorf("expected %q in %v", want, list)
}

// Pages must preserve the complete relation list for each selected target,
// and handle offsets and limits without overflow.
func TestQueryPagesMatchFullRelations(t *testing.T) {
	vault := setupFullVault(t)
	maxInt := int(^uint(0) >> 1)
	filter, err := NewQueryFilter(Config{}, QueryFilterOptions{Hide: ExcludeConfig{Paths: []string{"Design.md"}, Tags: []string{"project"}}, ViaExclude: ExcludeConfig{Tags: []string{"overview"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, relation := range []string{FieldQueryBacklinks, FieldQueryOutgoing, FieldQueryTwoHop} {
		for _, f := range []*QueryFilter{nil, filter} {
			opts := QueryOptions{Relations: []string{relation}, Filter: f}
			full, err := Query(vault, EntrySpec{File: "Index.md"}, opts)
			if err != nil {
				t.Fatal(err)
			}
			length := len(full.Outgoing.Value())
			if relation == FieldQueryBacklinks {
				length = len(full.Backlinks.Value())
			} else if relation == FieldQueryTwoHop {
				length = len(full.TwoHop.Value())
			}
			for _, offset := range []int{0, 1, length, length + 1, maxInt} {
				for _, limit := range []*int{nil, intPtr(1), intPtr(2), intPtr(maxInt)} {
					limitName := "none"
					if limit != nil {
						limitName = fmt.Sprint(*limit)
					}
					t.Run(fmt.Sprintf("%s/filter=%v/offset=%d/limit=%s", relation, f != nil, offset, limitName), func(t *testing.T) {
						opts.Offset = intPtr(offset)
						opts.Limit = limit
						page, err := Query(vault, EntrySpec{File: "Index.md"}, opts)
						if err != nil {
							t.Fatal(err)
						}
						start := min(offset, length)
						end := length
						if limit != nil && *limit < length-start {
							end = start + *limit
						}
						switch relation {
						case FieldQueryBacklinks:
							if !page.Backlinks.IsSelected() || !reflect.DeepEqual(page.Backlinks.Value(), full.Backlinks.Value()[start:end]) {
								t.Fatalf("backlinks page=%+v", page.Backlinks.Value())
							}
						case FieldQueryOutgoing:
							if !page.Outgoing.IsSelected() || !reflect.DeepEqual(page.Outgoing.Value(), full.Outgoing.Value()[start:end]) {
								t.Fatalf("outgoing page=%+v", page.Outgoing.Value())
							}
						case FieldQueryTwoHop:
							if !page.TwoHop.IsSelected() || !reflect.DeepEqual(page.TwoHop.Value(), full.TwoHop.Value()[start:end]) {
								t.Fatalf("twohop page=%+v", page.TwoHop.Value())
							}
						}
						selected := 0
						for _, present := range []bool{page.Backlinks.IsSelected(), page.Outgoing.IsSelected(), page.TwoHop.IsSelected()} {
							if present {
								selected++
							}
						}
						if selected != 1 {
							t.Fatalf("unselected relations returned: %+v", page)
						}
						if page.Page.Offset != offset || !reflect.DeepEqual(page.Page.Limit, limit) {
							t.Fatalf("page=%+v", page.Page)
						}
						if end < length {
							if page.Page.NextOffset == nil || *page.Page.NextOffset != end {
								t.Fatalf("next offset=%v want %d", page.Page.NextOffset, end)
							}
						} else if page.Page.NextOffset != nil {
							t.Fatalf("unexpected next offset=%d", *page.Page.NextOffset)
						}
					})
				}
			}
		}
	}
}

func TestQueryRelationOutputOrder(t *testing.T) {
	const shared = "[[ZuluGhost]] #zulu [[z/Able]] [asset](/m.png) [[a/Zed]] #alpha [[AlphaGhost]]"
	vault := locationVault(t, map[string]string{
		"Entry.md":   shared + "\n",
		"b/Zulu.md":  "[[Entry]]\n" + shared + "\n",
		"c/Mike.md":  "[[Entry]]\n" + shared + "\n",
		"d/Alpha.md": "[[Entry]]\n" + shared + "\n",
		"a/Zed.md":   "",
		"z/Able.md":  "",
		"m.png":      "",
	})
	labels := func(nodes []QueryNode) []string {
		result := make([]string, len(nodes))
		for i, node := range nodes {
			label := node.Path
			if label == "" {
				label = node.Name
			}
			result[i] = string(node.Type) + ":" + label
		}
		return result
	}
	wantSources := []string{"note:b/Zulu.md", "note:c/Mike.md", "note:d/Alpha.md"}
	wantDestinations := []string{
		"note:a/Zed.md", "asset:m.png", "note:z/Able.md",
		"phantom:AlphaGhost", "phantom:ZuluGhost", "tag:#alpha", "tag:#zulu",
	}

	for _, tc := range []struct {
		relation string
		want     []string
	}{
		{FieldQueryBacklinks, wantSources},
		{FieldQueryOutgoing, wantDestinations},
		{FieldQueryTwoHop, wantSources},
	} {
		t.Run(tc.relation, func(t *testing.T) {
			check := func(offset, limit *int, want []string) {
				t.Helper()
				result, err := Query(vault, EntrySpec{File: "Entry.md"}, QueryOptions{
					Relations: []string{tc.relation}, Offset: offset, Limit: limit,
				})
				if err != nil {
					t.Fatal(err)
				}
				nodes := result.Backlinks.Value()
				switch tc.relation {
				case FieldQueryOutgoing:
					nodes = result.Outgoing.Value()
				case FieldQueryTwoHop:
					nodes = make([]QueryNode, len(result.TwoHop.Value()))
					for i, target := range result.TwoHop.Value() {
						nodes[i] = target.QueryNode
						assertOutputOrder(t, "via nodes for "+target.Path, labels(target.Relation), wantDestinations)
					}
				}
				assertOutputOrder(t, tc.relation, labels(nodes), want)
			}
			check(nil, nil, tc.want)
			check(intPtr(1), intPtr(1), tc.want[1:2])
		})
	}
}
