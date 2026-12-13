package core

import (
	"cmp"
	"reflect"
	"slices"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func buildGraphVault(t *testing.T) string {
	t.Helper()
	vault := copyVault(t, "vault_graph")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	return vault
}

// graphNodeLabels returns "type:path" (or "type:name" for phantoms) in result
// order, so tests assert content and sort order together.
func graphNodeLabels(r *GraphResult) []string {
	labels := make([]string, len(r.Nodes))
	for i, n := range r.Nodes {
		if n.Type == linkmodel.NodeTypePhantom {
			labels[i] = string(n.Type) + ":" + n.Name
		} else {
			labels[i] = string(n.Type) + ":" + n.Path
		}
	}
	return labels
}

// graphEdgeLabels returns "source -> target (link_type)" in result order,
// using DotLabel so phantom targets are readable.
func graphEdgeLabels(r *GraphResult) []string {
	byID := make(map[int64]GraphNode)
	for _, n := range r.Nodes {
		byID[n.ID] = n
	}
	labels := make([]string, len(r.Edges))
	for i, e := range r.Edges {
		labels[i] = byID[e.Source].DotLabel() + " -> " + byID[e.Target].DotLabel() + " (" + e.LinkType.String() + ")"
	}
	return labels
}

func TestGraphBasic(t *testing.T) {
	vault := copyVault(t, "vault_graph")
	const source = "docs/a.md"
	writeVaultFile(t, vault, source, readVaultFile(t, vault, source)+"\n[[b]] [B](b.md)\n")
	writeVaultFile(t, vault, "docs/b.md", "[[a]]\n")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	res, err := Graph(vault, GraphOptions{})
	if err != nil {
		t.Fatalf("graph: %v", err)
	}
	// Assets sort before notes (mdhop.toml is indexed as an asset like any
	// non-md file); no tag node for #t1, no phantom for Ghost.
	wantNodes := []string{
		"asset:img/pic.png",
		"asset:mdhop.toml",
		"note:docs/a.md",
		"note:docs/b.md",
		"note:docs/c.md",
		"note:other/x.md",
	}
	assertOutputOrder(t, "graph nodes", graphNodeLabels(res), wantNodes)

	ids := make(map[string]int64)
	for _, node := range res.Nodes {
		ids[node.Path] = node.ID
	}
	wantEdges := []GraphEdge{
		{ids[source], ids["img/pic.png"], linkmodel.Markdown},
		{ids[source], ids["docs/b.md"], linkmodel.Wikilink},
		{ids[source], ids["docs/b.md"], linkmodel.Wikilink},
		{ids[source], ids["docs/b.md"], linkmodel.Markdown},
		{ids[source], ids["docs/c.md"], linkmodel.FrontmatterPath},
		{ids[source], ids["other/x.md"], linkmodel.Markdown},
		{ids["docs/b.md"], ids[source], linkmodel.Wikilink},
	}
	slices.SortFunc(wantEdges, func(a, b GraphEdge) int {
		return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Target, b.Target),
			cmp.Compare(a.LinkType.String(), b.LinkType.String()))
	})
	assertOutputOrder(t, "graph edges", res.Edges, wantEdges)
}

func TestGraphIncludePhantoms(t *testing.T) {
	vault := copyVault(t, "vault_graph")
	writeVaultFile(t, vault, "other/x.md", "[[Zulu]] [[Able]]\n")
	buildForQuery(t, vault)
	res, err := Graph(vault, GraphOptions{IncludePhantoms: true})
	if err != nil {
		t.Fatalf("graph: %v", err)
	}
	wantNodes := []string{
		"asset:img/pic.png",
		"asset:mdhop.toml",
		"note:docs/a.md",
		"note:docs/b.md",
		"note:docs/c.md",
		"note:other/x.md",
		"phantom:Able",
		"phantom:Ghost",
		"phantom:Zulu",
	}
	assertOutputOrder(t, "graph nodes including phantoms", graphNodeLabels(res), wantNodes)
	found := false
	for _, l := range graphEdgeLabels(res) {
		if l == "docs/a.md -> (phantom) Ghost (wikilink)" {
			found = true
		}
	}
	if !found {
		t.Errorf("edges = %v, want a → Ghost wikilink edge", graphEdgeLabels(res))
	}
}

func TestGraphPathFilterInduced(t *testing.T) {
	vault := buildGraphVault(t)
	res, err := Graph(vault, GraphOptions{Path: []string{"docs/*"}})
	if err != nil {
		t.Fatalf("graph: %v", err)
	}
	wantNodes := []string{"note:docs/a.md", "note:docs/b.md", "note:docs/c.md"}
	if got := graphNodeLabels(res); !reflect.DeepEqual(got, wantNodes) {
		t.Errorf("nodes = %v, want %v", got, wantNodes)
	}
	wantEdges := []string{
		"docs/a.md -> docs/b.md (wikilink)",
		"docs/a.md -> docs/c.md (frontmatter_path)",
	}
	got := graphEdgeLabels(res)
	gotSet := make(map[string]bool)
	for _, l := range got {
		gotSet[l] = true
	}
	if len(got) != len(wantEdges) {
		t.Fatalf("edges = %v, want %v", got, wantEdges)
	}
	for _, w := range wantEdges {
		if !gotSet[w] {
			t.Errorf("missing edge %q in %v", w, got)
		}
	}
}

func TestGraphExclude(t *testing.T) {
	vault := buildGraphVault(t)
	res, err := Graph(vault, GraphOptions{Path: []string{"docs/*"}, Exclude: []string{"docs/c.md"}})
	if err != nil {
		t.Fatalf("graph: %v", err)
	}
	wantNodes := []string{"note:docs/a.md", "note:docs/b.md"}
	if got := graphNodeLabels(res); !reflect.DeepEqual(got, wantNodes) {
		t.Errorf("nodes = %v, want %v", got, wantNodes)
	}
	for _, l := range graphEdgeLabels(res) {
		if l == "docs/a.md -> docs/c.md (frontmatter_path)" {
			t.Errorf("excluded target must drop its edge: %v", graphEdgeLabels(res))
		}
	}
}

func TestGraphInvalidGlob(t *testing.T) {
	vault := buildGraphVault(t)
	if _, err := Graph(vault, GraphOptions{Path: []string{"docs/[ab]*"}}); err == nil {
		t.Errorf("error = nil, want invalid glob error for Path")
	}
	if _, err := Graph(vault, GraphOptions{Exclude: []string{"docs/[ab]*"}}); err == nil {
		t.Errorf("error = nil, want invalid glob error for Exclude")
	}
}
