package core

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func previewVault(t *testing.T) string {
	t.Helper()
	vault := t.TempDir()
	for path, content := range map[string]string{
		"Plan.md":   "---\ntags: topic/sub\nrelated: \"[[Via]]\"\n---\n\n# Plan\n[[Via]] [[Via]]\n[[Empty]] [[image.png]] [[Ghost]]\n",
		"Guide.md":  "---\ntags: topic/sub\nrelated: \"[[Via]]\"\nstatus: active\n---\n\n# Guide\n[[Plan]] [[Via]] [[Via]] [[image.png]] [[Ghost]]\nlast\n",
		"Other.md":  "[[Plan]]\n[[Via]]\n",
		"Via.md":    "---\nstatus: active\n---\n# Via\n",
		"Empty.md":  "",
		"image.png": "image",
	} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	buildForQuery(t, vault)
	return vault
}
func previewInt(n int) *int { return &n }
func previewNode(t *testing.T, nodes []QueryNode, path string) QueryNode {
	t.Helper()
	for _, node := range nodes {
		if node.Path == path {
			return node
		}
	}
	t.Fatalf("missing %s in %+v", path, nodes)
	return QueryNode{}
}

func TestQueryFrontmatterPathSnippet(t *testing.T) {
	for _, tc := range []struct {
		name, target, source, raw string
		start                     int
		lines                     []string
	}{
		{
			name: "folded", target: "Target", raw: "Target",
			source: "---\nrelated: >-\n  Target\nstatus: active\n---\n",
			start:  2, lines: []string{"related: >-", "  Target"},
		},
		{
			name: "NEL before header", target: "Target", raw: "Target",
			source: "---\nstatus: active\u0085kind: note\nrelated: |-\n  Target\nafter: wrong\n---\n",
			start:  3, lines: []string{"related: |-", "  Target"},
		},
		{
			name: "LS before header", target: "Target", raw: "Target",
			source: "---\nstatus: active\u2028kind: note\nrelated: |-\n  Target\nafter: wrong\n---\n",
			start:  3, lines: []string{"related: |-", "  Target"},
		},
		{
			name: "PS before header", target: "Target", raw: "Target",
			source: "---\nstatus: active\u2029kind: note\nrelated: |-\n  Target\nafter: wrong\n---\n",
			start:  3, lines: []string{"related: |-", "  Target"},
		},
		{
			name: "several YAML breaks before header with CRLF", target: "Target", raw: "Target",
			source: "---\r\nstatus: active\u0085kind: note\u2028\u2029\r\nrelated: |-\r\n  Target\r\nafter: wrong\r\n---\r\n",
			start:  3, lines: []string{"related: |-", "  Target"},
		},
		{
			name: "literal with bare CR on the header line", target: "Target", raw: "Target",
			source: "---\nrelated: |- \r  Target\nstatus: active\n---\n",
			start:  2, lines: []string{"related: |- \r  Target"},
		},
		{
			name: "folded with NEL on the header line", target: "Target Page", raw: "Target Page",
			source: "---\nrelated: >- \u0085  Target\n  Page\nstatus: active\n---\n",
			start:  2, lines: []string{"related: >- \u0085  Target", "  Page"},
		},
		{
			name: "literal with LS and PS before trailing spaces", target: "Target", raw: "Target\u2028\u2029  ",
			source: "---\nrelated: |2-\n  Target\u2028\u2029    \n\nstatus: active\n---\n",
			start:  2, lines: []string{"related: |2-", "  Target\u2028\u2029    "},
		},
		{
			name: "one line", target: "Target", raw: "Target",
			source: "---\nrelated: Target\nstatus: active\n---\n",
			start:  2, lines: []string{"related: Target"},
		},
		{
			name: "folded over multiple lines", target: "Target Page", raw: "Target Page",
			source: "---\nrelated: >-\n  Target\n  Page\n\nstatus: active\n---\n",
			start:  2, lines: []string{"related: >-", "  Target", "  Page"},
		},
		{
			name: "literal with explicit indent", target: "Target", raw: "\nTarget\n",
			source: "---\nrelated: |4\n\n    Target\n  # outside the block\nstatus: active\n---\n",
			start:  2, lines: []string{"related: |4", "", "    Target"},
		},
		{
			name: "literal trailing spaces", target: "Target", raw: "Target\n  ",
			source: "---\nrelated: |2-\n  Target\n    \n\n # outside the block\nstatus: active\n---\n",
			start:  2, lines: []string{"related: |2-", "  Target", "    "},
		},
		{
			name: "folded trailing spaces after a blank with CRLF", target: "Target", raw: "Target\n\n  \n\n",
			source: "---\r\nrelated: >2+\r\n  Target\r\n\r\n    \r\n\r\nstatus: active\r\n---\r\n",
			start:  2, lines: []string{"related: >2+", "  Target", "", "    "},
		},
		{
			name: "folded trailing nonbreaking space", target: "Target", raw: "Target \u00a0",
			source: "---\nrelated: >-\n  Target\n  \u00a0\n\nstatus: active\n---\n",
			start:  2, lines: []string{"related: >-", "  Target", "  \u00a0"},
		},
		{
			name: "literal trailing tab", target: "Target", raw: "Target\n\t",
			source: "---\nrelated: |2-\n  Target\n  \t\n---\n",
			start:  2, lines: []string{"related: |2-", "  Target", "  \t"},
		},
		{
			name: "sequence item", target: "Target", raw: "Target",
			source: "---\nrelated:\n- |-\n  Target\n- >-\n  Other\n---\n",
			start:  3, lines: []string{"- |-", "  Target"},
		},
		{
			name: "sequence item with PS before the value", target: "Target", raw: "Target",
			source: "---\nrelated:\n- |- \u2029  Target\n- Other\n---\n",
			start:  3, lines: []string{"- |- \u2029  Target"},
		},
		{
			name: "anchor and tag above content", target: "Target", raw: "Target",
			source: "---\nrelated: &target\n  # before the header\n    !!str >-\n  Target\n---\n",
			start:  2, lines: []string{"related: &target", "  # before the header", "    !!str >-", "  Target"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			writeVaultFile(t, vault, tc.target+".md", "# Target\n")
			writeVaultFile(t, vault, "Source.md", tc.source)
			writeVaultFile(t, vault, "mdhop.toml", "[meta]\nlink_keys = [\"related\"]\n")
			buildForQuery(t, vault)

			result, err := Query(vault, EntrySpec{File: tc.target + ".md"}, QueryOptions{
				Relations: []string{"backlinks"}, IncludeSnippet: previewInt(0), IncludeLocation: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			backlink := previewNode(t, result.Backlinks.Value(), "Source.md")
			want := []SnippetEntry{{SourcePath: "Source.md", LineStart: tc.start, LineEnd: tc.start + len(tc.lines) - 1, Lines: tc.lines}}
			if !reflect.DeepEqual(backlink.Snippet.Value(), want) {
				t.Errorf("snippet = %+v, want %+v", backlink.Snippet.Value(), want)
			}
			if backlink.RawLink != tc.raw || backlink.Location != nil {
				t.Errorf("raw link = %q, location = %+v, want %q and no location", backlink.RawLink, backlink.Location, tc.raw)
			}
		})
	}
}

func TestQueryPreviewsRelationOwnership(t *testing.T) {
	vault := previewVault(t)
	r, err := Query(vault, EntrySpec{File: "Plan.md"}, QueryOptions{IncludeTitle: true, IncludeHeadLines: previewInt(1), IncludeSnippet: previewInt(0)})
	if err != nil {
		t.Fatal(err)
	}
	guide := previewNode(t, r.Backlinks.Value(), "Guide.md")
	if !reflect.DeepEqual(guide.Title, new("Guide")) || !reflect.DeepEqual(guide.Head, new("Plan Via Via image.png Ghost")) || len(guide.Snippet.Value()) != 1 || guide.Snippet.Value()[0].SourcePath != "Guide.md" || guide.Snippet.Value()[0].LineStart != 8 {
		t.Fatalf("backlink=%+v", guide)
	}
	via := previewNode(t, r.Outgoing.Value(), "Via.md")
	if !reflect.DeepEqual(via.Title, new("Via")) || len(via.Snippet.Value()) != 3 || via.Snippet.Value()[0].LineStart != 3 || via.Snippet.Value()[1].LineStart != 7 || via.Snippet.Value()[2].LineStart != 7 {
		t.Fatalf("outgoing=%+v", via)
	}
	if got := previewNode(t, r.Outgoing.Value(), "Empty.md").Head; got == nil || *got != "" {
		t.Fatalf("empty head=%#v", got)
	}
	for _, node := range r.Outgoing.Value() {
		if node.Type != linkmodel.NodeTypeNote && (node.Title != nil || node.Head != nil || len(node.Snippet.Value()) == 0 || node.Snippet.Value()[0].SourcePath != "Plan.md") {
			t.Fatalf("non-note=%+v", node)
		}
	}
	for _, target := range r.TwoHop.Value() {
		if target.Path == "Guide.md" {
			if !reflect.DeepEqual(target.Title, new("Guide")) {
				t.Fatalf("two-hop title = %v", target.Title)
			}
			types := map[linkmodel.NodeType]bool{}
			for _, via := range target.Relation {
				types[via.Type] = true
				if via.Title != nil || via.Head != nil || len(via.Snippet.Value()) == 0 || via.Snippet.Value()[0].SourcePath != "Guide.md" {
					t.Fatalf("via preview=%+v", via)
				}
			}
			for _, typ := range []linkmodel.NodeType{linkmodel.NodeTypeNote, linkmodel.NodeTypeTag, linkmodel.NodeTypeAsset, linkmodel.NodeTypePhantom} {
				if !types[typ] {
					t.Fatalf("missing via type %s", typ)
				}
			}
			v := previewNode(t, target.Relation, "Via.md")
			if v.Head != nil || len(v.Snippet.Value()) != 3 || v.Snippet.Value()[0].SourcePath != "Guide.md" {
				t.Fatalf("twohop=%+v", v)
			}
			for _, s := range v.Snippet.Value() {
				if s.LineStart != 3 && s.LineStart != 8 {
					t.Fatalf("wrong edge=%+v", s)
				}
			}
		}
	}
	// Direct link-key selection is occurrence based, while twohop remains independent.
	r, err = Query(vault, EntrySpec{File: "Plan.md"}, QueryOptions{LinkKey: "related", IncludeSnippet: previewInt(1)})
	if err != nil {
		t.Fatal(err)
	}
	v := previewNode(t, r.Outgoing.Value(), "Via.md")
	if len(v.Snippet.Value()) != 1 || !reflect.DeepEqual(v.Snippet.Value()[0].Lines, []string{"tags: topic/sub", "related: \"[[Via]]\"", "---"}) {
		t.Fatalf("raw frontmatter=%+v", v)
	}
	for _, target := range r.TwoHop.Value() {
		if target.Path == "Guide.md" {
			v := previewNode(t, target.Relation, "Via.md")
			if len(v.Snippet.Value()) != 3 || v.Snippet.Value()[1].LineStart != 7 || v.Snippet.Value()[1].LineEnd != 9 {
				t.Fatalf("overlapping contexts=%+v", v)
			}
		}
	}
	// Filters select targets, not the outgoing source.
	where, err := ParseWhere([]string{"status=active"}, MetaConfig{})
	if err != nil {
		t.Fatal(err)
	}
	r, err = Query(vault, EntrySpec{File: "Via.md"}, QueryOptions{Relations: []string{"backlinks"}, Path: []string{"Guide.md"}, Where: where, IncludeSnippet: previewInt(0)})
	if err != nil || len(r.Backlinks.Value()) != 1 || len(r.Backlinks.Value()[0].Snippet.Value()) != 3 {
		t.Fatalf("filtered backlinks=%+v error=%v", r, err)
	}
	r, err = Query(vault, EntrySpec{File: "Plan.md"}, QueryOptions{Relations: []string{"outgoing"}, Path: []string{"Via.md"}, Where: where, IncludeSnippet: previewInt(0)})
	if err != nil || previewNode(t, r.Outgoing.Value(), "Via.md").Snippet.Value()[0].SourcePath != "Plan.md" {
		t.Fatalf("filtered outgoing=%+v error=%v", r, err)
	}
	// Typed non-note entries retrieve the actual referring source, including parent tags.
	for _, entry := range []EntrySpec{{Tag: "topic"}, {File: "image.png"}, {Phantom: "Ghost"}} {
		r, err := Query(vault, entry, QueryOptions{Relations: []string{"backlinks"}, IncludeSnippet: previewInt(0)})
		if err != nil || len(r.Backlinks.Value()) == 0 {
			t.Fatalf("entry=%+v result=%+v err=%v", entry, r, err)
		}
		for _, n := range r.Backlinks.Value() {
			if len(n.Snippet.Value()) == 0 || n.Snippet.Value()[0].SourcePath != n.Path {
				t.Fatalf("typed backlink=%+v", n)
			}
		}
	}
}

func TestQueryPreviewReadBoundaries(t *testing.T) {
	for _, mutation := range []string{"missing", "stale"} {
		t.Run(mutation, func(t *testing.T) {
			vault := previewVault(t)
			mutate := func(path string) {
				t.Helper()
				full := filepath.Join(vault, path)
				if mutation == "missing" {
					if err := os.Remove(full); err != nil {
						t.Fatal(err)
					}
				} else {
					later := time.Now().Add(10 * time.Second)
					if err := os.Chtimes(full, later, later); err != nil {
						t.Fatal(err)
					}
				}
			}
			// The entry, via body, next page, and hidden target are unnecessary for this page.
			mutate("Plan.md")
			mutate("Via.md")
			mutate("Other.md")
			opts := QueryOptions{Relations: []string{"twohop"}, IncludeTitle: true, IncludeSnippet: previewInt(0), IncludeHeadLines: previewInt(1), IncludeLocation: true, Limit: previewInt(1)}
			r, err := Query(vault, EntrySpec{File: "Plan.md"}, opts)
			if err != nil || len(r.TwoHop.Value()) != 1 || r.TwoHop.Value()[0].Path != "Guide.md" || r.Page.NextOffset == nil {
				t.Fatalf("page=%+v err=%v", r, err)
			}
			filter, err := NewQueryFilter(Config{}, QueryFilterOptions{Via: []string{"note:Via.md"}, Hide: ExcludeConfig{Paths: []string{"Other.md", "Via.md", "Empty.md", "image.png"}, Tags: []string{"topic", "topic/sub"}}})
			if err != nil {
				t.Fatal(err)
			}
			where, err := ParseWhere([]string{"status=active"}, MetaConfig{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Query(vault, EntrySpec{File: "Plan.md"}, QueryOptions{Relations: []string{"backlinks"}, Path: []string{"Guide.md"}, Where: where, IncludeTitle: true, IncludeHeadLines: previewInt(1), IncludeSnippet: previewInt(0)}); err != nil {
				t.Fatalf("filtered target read: %v", err)
			}
			opts.Filter = filter
			opts.Limit = nil
			if _, err := Query(vault, EntrySpec{File: "Plan.md"}, opts); err != nil {
				t.Fatalf("hidden: %v", err)
			}
			mutate("Guide.md")
			opts.IncludeTitle = false
			opts.IncludeHeadLines = nil
			r, err = Query(vault, EntrySpec{File: "Plan.md"}, opts)
			if err != nil || !r.TwoHop.Value()[0].HiddenRelation || len(r.TwoHop.Value()[0].Relation) != 0 {
				t.Fatalf("hidden-only=%+v err=%v", r, err)
			}
			expected := ErrFileNotFound
			if mutation == "stale" {
				expected = ErrSourceStale
			}
			opts.IncludeHeadLines = previewInt(1)
			r, err = Query(vault, EntrySpec{File: "Plan.md"}, opts)
			if mutation == "missing" {
				if !errors.Is(err, ErrFileNotFound) {
					t.Fatalf("required head error=%v", err)
				}
			} else if err != nil || !reflect.DeepEqual(r.TwoHop.Value()[0].Head, new("Plan Via Via image.png Ghost")) {
				t.Fatalf("head from edited file: result=%+v err=%v", r, err)
			}
			opts.IncludeHeadLines = nil
			opts.Filter = nil
			if _, err := Query(vault, EntrySpec{File: "Plan.md"}, opts); !errors.Is(err, expected) {
				t.Fatalf("required snippet error=%v", err)
			}
			if _, err := Query(vault, EntrySpec{File: "Plan.md"}, QueryOptions{}); err != nil {
				t.Fatalf("no preview: %v", err)
			}
			// An outgoing non-note still requires the entry source when snippet is requested.
			opts = QueryOptions{Relations: []string{"outgoing"}, Path: []string{"image.png"}, IncludeHeadLines: previewInt(1)}
			if _, err := Query(vault, EntrySpec{File: "Plan.md"}, opts); err != nil {
				t.Fatalf("asset head: %v", err)
			}
			opts.IncludeSnippet = previewInt(0)
			if _, err := Query(vault, EntrySpec{File: "Plan.md"}, opts); !errors.Is(err, expected) {
				t.Fatalf("entry source error=%v", err)
			}
		})
	}
}
func TestQueryPreviewValidationAndMaximumContext(t *testing.T) {
	for _, opts := range []QueryOptions{{IncludeHeadLines: previewInt(0)}, {IncludeHeadLines: previewInt(-1)}, {IncludeHeadChars: previewInt(0)}, {IncludeHeadChars: previewInt(-1)}, {IncludeHeadLines: previewInt(1), IncludeHeadChars: previewInt(1)}, {IncludeSnippet: previewInt(-1)}} {
		if _, err := Query(t.TempDir(), EntrySpec{}, opts); err == nil {
			t.Fatalf("accepted %+v", opts)
		}
	}
	vault := previewVault(t)
	r, err := Query(vault, EntrySpec{File: "Plan.md"}, QueryOptions{Relations: []string{"backlinks"}, Path: []string{"Guide.md"}, IncludeSnippet: previewInt(int(^uint(0) >> 1))})
	if err != nil {
		t.Fatal(err)
	}
	s := r.Backlinks.Value()[0].Snippet.Value()[0]
	if s.LineStart != 1 || s.LineEnd != 9 || len(s.Lines) != 9 {
		t.Fatalf("maximum context=%+v", s)
	}
}

func TestQueryCombinedPreviewsWithCRLF(t *testing.T) {
	vault := locationVault(t, map[string]string{
		"Entry.md": "[[A]] [[V]] [[W]]\r\n",
		"A.md":     "---\r\ntitle: alpha\r\n---\r\n\r\nlead\r\n\r\n日本 [entry\r\nlabel](Entry.md)\r\n\r\n日本 [first](V.md) [[V]]\r\n[[W]]\r",
		"V.md":     "# V\r\n",
		"W.md":     "# W\r\n",
	})
	r, err := Query(vault, EntrySpec{File: "Entry.md"}, QueryOptions{
		IncludeHeadLines: previewInt(20), IncludeSnippet: previewInt(0), IncludeLocation: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	backlink := previewNode(t, r.Backlinks.Value(), "A.md")
	outgoing := previewNode(t, r.Outgoing.Value(), "A.md")
	if len(r.TwoHop.Value()) != 1 || r.TwoHop.Value()[0].Path != "A.md" {
		t.Fatalf("twohop=%+v", r.TwoHop.Value())
	}
	twohop := r.TwoHop.Value()[0]
	head := new("lead\n\n日本 entry\nlabel\n\n日本 first V\nW")
	for _, node := range []QueryNode{backlink, outgoing, twohop.QueryNode} {
		if !reflect.DeepEqual(node.Head, head) {
			t.Errorf("%s head = %#v, want %#v", node.Path, node.Head, head)
		}
	}
	assertLocation(t, backlink, "[entry\r\nlabel](Entry.md)", loc(7, 4, 8, 17))
	if want := []SnippetEntry{{SourcePath: "A.md", LineStart: 7, LineEnd: 8, Lines: []string{"日本 [entry", "label](Entry.md)"}}}; !reflect.DeepEqual(backlink.Snippet.Value(), want) {
		t.Errorf("backlink snippet = %#v, want %#v", backlink.Snippet.Value(), want)
	}
	if want := []SnippetEntry{{SourcePath: "Entry.md", LineStart: 1, LineEnd: 1, Lines: []string{"[[A]] [[V]] [[W]]"}}}; !reflect.DeepEqual(outgoing.Snippet.Value(), want) {
		t.Errorf("outgoing snippet = %#v, want %#v", outgoing.Snippet.Value(), want)
	}
	assertLocation(t, outgoing, "", nil)

	v := previewNode(t, twohop.Relation, "V.md")
	assertLocation(t, v, "[first](V.md)", loc(10, 4, 10, 17))
	if len(v.Snippet.Value()) != 2 {
		t.Errorf("via should have snippets for both links on the first line: %+v", v.Snippet.Value())
	}
	w := previewNode(t, twohop.Relation, "W.md")
	assertLocation(t, w, "[[W]]", loc(11, 1, 11, 6))
	if want := []SnippetEntry{{SourcePath: "A.md", LineStart: 11, LineEnd: 11, Lines: []string{"[[W]]"}}}; !reflect.DeepEqual(w.Snippet.Value(), want) {
		t.Errorf("via snippet = %#v, want %#v", w.Snippet.Value(), want)
	}
}

func TestQueryPreviewsWithOversizedLines(t *testing.T) {
	longPrefix := strings.Repeat("x", 65537) + " "
	vault := locationVault(t, map[string]string{
		"E.md": "# Entry\n",
		"A.md": "[[E]]\n\n" + longPrefix + "[[E]]\n[[E]]\n",
		"B.md": longPrefix + "[[E]]\r\n",
	})
	entry := EntrySpec{File: "E.md"}
	r, err := Query(vault, entry, QueryOptions{
		IncludeLocation: true, IncludeHeadLines: previewInt(1), IncludeSnippet: previewInt(0),
	})
	if err != nil {
		t.Fatal(err)
	}

	a := previewNode(t, r.Backlinks.Value(), "A.md")
	assertLocation(t, a, "[[E]]", loc(1, 1, 1, 6))
	if !reflect.DeepEqual(a.Head, new("E")) {
		t.Errorf("A head = %#v", a.Head)
	}
	want := []SnippetEntry{
		{SourcePath: "A.md", LineStart: 1, LineEnd: 1, Lines: []string{"[[E]]"}},
		{SourcePath: "A.md", LineStart: 3, LineEnd: 3, Lines: []string{"[line omitted]"}},
		{SourcePath: "A.md", LineStart: 4, LineEnd: 4, Lines: []string{"[[E]]"}},
	}
	if !reflect.DeepEqual(a.Snippet.Value(), want) {
		t.Errorf("A snippet = %#v, want %#v", a.Snippet.Value(), want)
	}
	b := previewNode(t, r.Backlinks.Value(), "B.md")
	assertLocation(t, b, "[[E]]", loc(1, len(longPrefix)+1, 1, len(longPrefix)+6))
	if !reflect.DeepEqual(b.Head, new(longPrefix+"E")) {
		t.Errorf("B head = %#v", b.Head)
	}
	want = []SnippetEntry{{SourcePath: "B.md", LineStart: 1, LineEnd: 1, Lines: []string{"[line omitted]"}}}
	if !reflect.DeepEqual(b.Snippet.Value(), want) {
		t.Errorf("B snippet = %#v, want %#v", b.Snippet.Value(), want)
	}
}

func TestQueryHeadRequiresRegularNote(t *testing.T) {
	vault := locationVault(t, map[string]string{"Entry.md": "[[Target]]", "Target.md": "body"})
	target := filepath.Join(vault, "Target.md")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Query(vault, EntrySpec{File: "Entry.md"}, QueryOptions{IncludeHeadLines: new(1)})
	if err == nil || !strings.Contains(err.Error(), "Target.md is not a regular file") {
		t.Fatalf("head error = %v", err)
	}
}
