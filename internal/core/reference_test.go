package core

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func referenceVault(t *testing.T, files map[string]string) string {
	t.Helper()
	v := t.TempDir()
	for p, c := range files {
		full := filepath.Join(v, p)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Build(v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestReferenceSnapshotRelationsAndUpdate(t *testing.T) {
	v := referenceVault(t, map[string]string{"A.md": "[Read][guide] [guide][] [guide]\n[guide]: B.md#Heading\n[missing]\n[unused]: Never.md", "B.md": "", "C.md": "[also][id]\n[id]: B.md"})
	for _, raw := range []string{"[Read][guide]", "[guide][]", "[guide]"} {
		r, err := Resolve(v, "A.md", raw)
		if err != nil || r.Path != "B.md" || r.Subpath != "#Heading" {
			t.Fatalf("resolve %s: %+v %v", raw, r, err)
		}
	}
	if _, err := Resolve(v, "A.md", "[missing]"); !errors.Is(err, ErrLinkNotFound) {
		t.Fatalf("undefined: %v", err)
	}
	if _, err := Resolve(v, "A.md", "[Other][guide]"); !errors.Is(err, ErrLinkNotFound) {
		t.Fatalf("unindexed: %v", err)
	}
	q, err := Query(v, EntrySpec{File: "A.md"}, QueryOptions{Relations: []string{FieldQueryOutgoing, FieldQueryTwoHop}})
	if err != nil || len(q.Outgoing.Value()) != 1 || q.Outgoing.Value()[0].Path != "B.md" || len(q.TwoHop.Value()) != 1 || q.TwoHop.Value()[0].Path != "C.md" {
		t.Fatalf("relations: %+v %v", q, err)
	}
	b, err := Query(v, EntrySpec{File: "B.md"}, QueryOptions{Relations: []string{FieldQueryBacklinks}})
	if err != nil || len(b.Backlinks.Value()) != 2 {
		t.Fatalf("backlinks: %+v %v", b, err)
	}
	reachable, err := Reachable(v, ReachableOptions{From: "A.md"})
	if err != nil || !reflect.DeepEqual(reachable.Reachable, []string{"A.md", "B.md"}) {
		t.Fatalf("reachable: %+v %v", reachable, err)
	}
	for _, raw := range []string{"[Read][guide]", "[guide][]", "[guide]"} {
		got, err := ResolveAtLine(v, "A.md", raw, 1)
		if err != nil || got.Path != "B.md" || got.Subpath != "#Heading" {
			t.Fatalf("indexed reference %q on line 1: %+v, %v", raw, got, err)
		}
	}
	if got := graphOutgoing(t, v, "A.md"); len(got) != 3 {
		t.Fatalf("A.md reference count = %d, want 3", len(got))
	}
	db := openTestDB(t, dbPath(v))
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM edges WHERE link_type=? AND reference_target='B.md#Heading'", linkmodel.MarkdownReference).Scan(&count); err != nil || count != 3 {
		t.Fatalf("snapshot columns %d: %v", count, err)
	}
	db.Close()
	before, err := os.ReadFile(dbPath(v))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(v, "A.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(v, "A.md", "[guide]"); err != nil {
		t.Fatal(err)
	}
	if _, err := Query(v, EntrySpec{File: "A.md"}, QueryOptions{Relations: []string{FieldQueryOutgoing}}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(dbPath(v))
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("snapshot reads changed DB")
	}
	if err := os.WriteFile(filepath.Join(v, "A.md"), []byte("[guide]\n[guide]: New.md"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := runMutationUpdate(t, v, UpdateOptions{Files: []string{"A.md"}}); err != nil {
		t.Fatal(err)
	}
	r, err := Resolve(v, "A.md", "[guide]")
	if err != nil || r.Type != linkmodel.NodeTypePhantom || r.Name != "New" {
		t.Fatalf("changed definition: %+v %v", r, err)
	}
	writeStaleTestFile(t, filepath.Join(v, "A.md"), []byte("[guide]"))
	if _, err := runMutationUpdate(t, v, UpdateOptions{Files: []string{"A.md"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(v, "A.md", "[guide]"); !errors.Is(err, ErrLinkNotFound) {
		t.Fatalf("removed definition: %v", err)
	}
}

func TestReferenceMutationMeaningGuard(t *testing.T) {
	tests := []struct {
		name          string
		files         map[string]string
		from, to, add string
		wantError     bool
	}{
		{"source bare", map[string]string{"sub/A.md": "[g]\n[g]: B.md", "sub/B.md": ""}, "sub/A.md", "other/A.md", "", true},
		{"source with quoted title", map[string]string{"sub/A.md": "[g]\n[g]: ./B.md \"quoted\"", "sub/B.md": ""}, "sub/A.md", "other/A.md", "", true},
		{"source relative", map[string]string{"sub/A.md": "[g]\n[g]: ./B.md", "sub/B.md": ""}, "sub/A.md", "other/A.md", "", true},
		{"directory relative preserved", map[string]string{"sub/A.md": "[g]\n[g]: ./B.md", "sub/B.md": ""}, "sub", "other", "", false},
		{"directory vault path changes", map[string]string{"A.md": "[g]\n[g]: sub/B.md", "sub/B.md": ""}, "sub", "other", "", true},
		{"add root promotes exact path", map[string]string{"A.md": "[g]\n[g]: B.md", "sub/B.md": ""}, "", "", "B.md", false},
		{"add other directory does not affect path", map[string]string{"A.md": "[g]\n[g]: B.md", "sub/B.md": ""}, "", "", "other/B.md", false},
		{"add unrelated", map[string]string{"A.md": "[g]\n[g]: B.md", "B.md": ""}, "", "", "D.md", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := referenceVault(t, tt.files)
			if tt.add != "" {
				full := filepath.Join(v, tt.add)
				if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, nil, 0644); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(dbPath(v))
			if err != nil {
				t.Fatal(err)
			}
			if tt.add != "" {
				_, err = runMutationAdd(t, v, AddOptions{Files: []string{tt.add}, AutoDisambiguate: true})
			} else if tt.from == "sub" {
				_, err = runMutationMoveDir(t, v, MoveDirOptions{FromDir: tt.from, ToDir: tt.to})
			} else {
				_, err = runMutationMove(t, v, MoveOptions{From: tt.from, To: tt.to})
			}
			if (err != nil) != tt.wantError {
				t.Fatalf("error=%v wantError=%v", err, tt.wantError)
			}
			if tt.wantError {
				after, e := os.ReadFile(dbPath(v))
				if e != nil || !reflect.DeepEqual(before, after) {
					t.Fatal("guard changed DB")
				}
				for p, c := range tt.files {
					contents, e := os.ReadFile(filepath.Join(v, p))
					if e != nil || string(contents) != c {
						t.Fatalf("guard changed %s: %v", p, e)
					}
				}
			} else if tt.from != "" {
				r, e := Resolve(v, "other/A.md", "[g]")
				if e != nil || r.Path != "other/B.md" {
					t.Fatalf("preserved relative reference: %+v %v", r, e)
				}
			}
		})
	}
}

func TestReferenceOldSchemaRebuild(t *testing.T) {
	v := referenceVault(t, map[string]string{"A.md": "[g]\n[g]: B.md", "B.md": ""})
	db := openTestDB(t, dbPath(v))
	if _, err := db.Exec("ALTER TABLE edges DROP COLUMN reference_target"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := Resolve(v, "A.md", "[g]"); err == nil {
		t.Fatal("old schema must require build")
	}
	if _, err := Build(v); err != nil {
		t.Fatal(err)
	}
	if r, err := Resolve(v, "A.md", "[g]"); err != nil || r.Path != "B.md" {
		t.Fatalf("rebuilt: %+v %v", r, err)
	}
}

func TestReferenceGraphAndConvertPreservation(t *testing.T) {
	content := "[g] [normal](B.md) [self](#Heading)\n[g]: B.md\n"
	v := referenceVault(t, map[string]string{"A.md": content, "B.md": ""})
	g, err := Graph(v, GraphOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var types []linkmodel.LinkType
	for _, edge := range g.Edges {
		types = append(types, edge.LinkType)
	}
	if !reflect.DeepEqual(types, []linkmodel.LinkType{linkmodel.Markdown, linkmodel.MarkdownReference}) {
		t.Fatalf("graph link types: %v", types)
	}
	if _, err := Convert(v, ConvertOptions{ToFormat: "wikilink"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(v, "A.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := "[g] [[./B|normal]] [[#Heading|self]]\n[g]: B.md\n"
	if string(got) != want {
		t.Fatalf("convert changed reference: %s", got)
	}
	if _, err := Build(v); err != nil {
		t.Fatal(err)
	}
	if r, err := Resolve(v, "A.md", "[g]"); err != nil || r.Path != "B.md" {
		t.Fatalf("rebuilt converted reference: %+v %v", r, err)
	}
}

func TestMoveRewritesActiveParenthesizedReferenceDefinitions(t *testing.T) {
	const (
		source = "docs/Source.md"
		target = "docs/old.md"
		header = "---\r\n[r]: old.md (frontmatter)\r\n---\r\n\r\n" +
			"~~~\r\n[r]: old.md (fenced)\r\n~~~\r\n\r\n" +
			"[first][r] [R][] [r] [Meeting]\r\n" +
			"[r]: old.md (invalid (title))\r\n"
		prefix = " [ R ]:\t "
		title  = "  (see \\(first\\) [[old]])\t\r\n"
		rest   = "[r]: old.md (duplicate)\r\n" +
			"[unused]: old.md (unused)\r\n"
		meetingDefinition = "[Meeting]: Meeting (2024)\r\n"
	)
	for _, test := range []struct {
		name, from, to, afterSource, afterTarget, afterDestination, afterMeeting string
	}{
		{"target move", target, "new/Renamed.md", source, "new/Renamed.md", "/new/Renamed.md#Heading", meetingDefinition},
		{"source move", source, "new/deep/Source.md", "new/deep/Source.md", target, "../../docs/old.md#Heading", "[Meeting]: ../../docs/Meeting (2024)\r\n"},
		{"target and source move", "docs", "new", "new/Source.md", "new/old.md", "old.md#Heading", meetingDefinition},
	} {
		t.Run(test.name, func(t *testing.T) {
			initial := header + prefix + "old.md#Heading" + title + rest + meetingDefinition
			vault := referenceVault(t, map[string]string{
				source:                   initial,
				target:                   "# Heading\n",
				"docs/old.md (title).md": "",
				"docs/Meeting.md":        "",
				"docs/Meeting (2024).md": "",
			})
			check := func(source, target, meeting, destination string) []edgeRow {
				t.Helper()
				edges := queryEdges(t, vault, source)
				if len(edges) != 4 {
					t.Fatalf("edges = %+v, want 4 references", edges)
				}
				for _, raw := range []string{"[first][r]", "[R][]", "[r]", "[Meeting]"} {
					want, fragment := target, "#Heading"
					if raw == "[Meeting]" {
						want, fragment = meeting, ""
					}
					got, err := ResolveAtLine(vault, source, raw, 9)
					if err != nil || got.Path != want || got.Subpath != fragment {
						t.Fatalf("resolve %s: %+v, %v, want %s%s", raw, got, err, want, fragment)
					}
				}
				db := openTestDB(t, dbPath(vault))
				defer db.Close()
				var count int
				if err := db.QueryRow("SELECT COUNT(*) FROM edges WHERE link_type = ? AND reference_target = ?", linkmodel.MarkdownReference, destination).Scan(&count); err != nil || count != 3 {
					t.Fatalf("reference destination %q count = %d, error %v, want 3", destination, count, err)
				}
				return edges
			}
			check(source, target, "docs/Meeting.md", "old.md#Heading")
			if test.name == "target and source move" {
				result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: test.from, ToDir: test.to})
				if err != nil || len(result.Rewritten) != 0 {
					t.Fatalf("directory move: %+v, %v", result, err)
				}
			} else {
				result, err := runMutationMove(t, vault, MoveOptions{From: test.from, To: test.to})
				want := 1
				if test.name == "source move" {
					want = 2
				}
				if err != nil || len(result.Rewritten) != want {
					t.Fatalf("move: %+v, %v, want %d distinct definition rewrites", result, err, want)
				}
			}
			expected := header + prefix + test.afterDestination + title + rest + test.afterMeeting
			if got := readVaultFile(t, vault, test.afterSource); got != expected {
				t.Fatalf("moved body = %q, want %q", got, expected)
			}
			meeting := "docs/Meeting.md"
			if test.name == "target and source move" {
				meeting = "new/Meeting.md"
			}
			after := check(test.afterSource, test.afterTarget, meeting, test.afterDestination)
			if _, err := BuildFull(vault); err != nil {
				t.Fatal(err)
			}
			if rebuilt := check(test.afterSource, test.afterTarget, meeting, test.afterDestination); !reflect.DeepEqual(after, rebuilt) {
				t.Fatalf("rebuilt edges = %+v, want %+v", rebuilt, after)
			}
		})
	}
}
