package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func assertJSONEqual(t *testing.T, actual []byte, expected string) {
	t.Helper()

	var got, want any
	if err := json.Unmarshal(actual, &got); err != nil {
		t.Fatalf("unmarshal actual JSON: %v", err)
	}
	if err := json.Unmarshal([]byte(expected), &want); err != nil {
		t.Fatalf("unmarshal expected JSON: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("JSON differs:\ngot:  %s\nwant: %s", actual, expected)
	}
}

func TestParseFields(t *testing.T) {
	tests := []struct {
		input string
		want  []string
	}{
		{"", nil},
		{"  ", nil},
		{"type", []string{"type"}},
		{"type,name", []string{"type", "name"}},
		{" type , name , path ", []string{"type", "name", "path"}},
		{",,,", nil},
	}
	for _, tt := range tests {
		got := parseFields(tt.input)
		if tt.want == nil && got != nil {
			t.Errorf("parseFields(%q) = %v, want nil", tt.input, got)
			continue
		}
		if len(got) != len(tt.want) {
			t.Errorf("parseFields(%q) = %v, want %v", tt.input, got, tt.want)
			continue
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("parseFields(%q)[%d] = %q, want %q", tt.input, i, got[i], tt.want[i])
			}
		}
	}
}

func TestPrintSearchText(t *testing.T) {
	note := func(name, path string) core.NodeInfo {
		return core.NodeInfo{Type: linkmodel.NodeTypeNote, Name: name, Path: path, Exists: true}
	}
	for _, tc := range []struct {
		name   string
		result *core.SearchResult
		fields []string
		want   string
	}{
		{
			name: "computed fields and metadata key",
			result: &core.SearchResult{Total: 1, Items: []core.SearchResultItem{{
				Node: note("A", "A.md"), Lines: 15, OutgoingCount: 4, IncomingCount: 2,
				Meta: []core.MetaRow{{Key: "type", Value: "note"}},
			}}},
			fields: []string{"lines", "outgoing_count", "meta.type"},
			want:   "total: 1\nitems:\n- note: A.md\n  lines: 15\n  outgoing_count: 4\n  meta:\n  - type: note\n",
		},
		{
			name: "metadata and head",
			result: &core.SearchResult{Total: 2, Items: []core.SearchResultItem{
				{
					Node: note("A", "A.md"),
					Meta: []core.MetaRow{{Key: "priority", Value: "1"}, {Key: "status", Value: "active"}},
					Head: []string{"# A"},
				},
				{Node: note("B", "sub/B.md")},
			}},
			fields: []string{"meta"},
			want:   "total: 2\nitems:\n- note: A.md\n  meta:\n  - priority: 1\n  - status: active\n  head:\n  - \"# A\"\n- note: sub/B.md\n",
		},
		{name: "empty", result: &core.SearchResult{}, want: "total: 0\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := printSearchText(newTextErrorWriter(&buf), tc.result, tc.fields); err != nil {
				t.Fatal(err)
			}
			if got := buf.String(); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPrintResolve(t *testing.T) {
	cases := []struct {
		name     string
		result   core.ResolveResult
		fields   []string
		wantText string
		wantJSON string
	}{
		{
			name:     "note with subpath",
			result:   core.ResolveResult{Type: "note", Name: "Design", Path: "Notes/Design.md", Exists: true, Subpath: "#Overview"},
			wantText: "type: note\nname: Design\npath: Notes/Design.md\nexists: true\nsubpath: #Overview\n",
			wantJSON: `{"type":"note","name":"Design","path":"Notes/Design.md","exists":true,"subpath":"#Overview"}`,
		},
		{
			name:     "phantom omits path and exists",
			result:   core.ResolveResult{Type: "phantom", Name: "MissingNote"},
			wantText: "type: phantom\nname: MissingNote\n",
			wantJSON: `{"type":"phantom","name":"MissingNote"}`,
		},
		{
			name:     "tag omits path and subpath",
			result:   core.ResolveResult{Type: "tag", Name: "#project"},
			wantText: "type: tag\nname: #project\n",
			wantJSON: `{"type":"tag","name":"#project"}`,
		},
		{
			name:     "fields filter",
			result:   core.ResolveResult{Type: "note", Name: "A", Path: "A.md", Exists: true, Subpath: "#h"},
			fields:   []string{"type", "path"},
			wantText: "type: note\npath: A.md\n",
			wantJSON: `{"type":"note","path":"A.md"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var text bytes.Buffer
			if err := printResolveText(newTextErrorWriter(&text), &tc.result, tc.fields); err != nil {
				t.Fatal(err)
			}
			if got := text.String(); got != tc.wantText {
				t.Errorf("text = %q, want %q", got, tc.wantText)
			}
			var js bytes.Buffer
			if err := printResolveJSON(&js, &tc.result, tc.fields); err != nil {
				t.Fatal(err)
			}
			assertJSONEqual(t, js.Bytes(), tc.wantJSON)
		})
	}
}

func TestPrintStats(t *testing.T) {
	result := &core.StatsResult{NotesTotal: 3, NotesExists: 2, EdgesTotal: 20, TagsTotal: 6, PhantomsTotal: 1, AssetsTotal: 4, WikilinkMode: linkmodel.WikilinkStrict}
	cases := []struct {
		name     string
		fields   []string
		wantText string
		wantJSON string
	}{
		{
			name:     "all fields",
			wantText: "notes_total: 3\nnotes_exists: 2\nedges_total: 20\ntags_total: 6\nphantoms_total: 1\nassets_total: 4\n",
			wantJSON: `{"notes_total":3,"notes_exists":2,"edges_total":20,"tags_total":6,"phantoms_total":1,"assets_total":4,"wikilink_mode":"strict"}`,
		},
		{
			name:     "fields filter",
			fields:   []string{"tags_total", "notes_total"},
			wantText: "notes_total: 3\ntags_total: 6\n",
			wantJSON: `{"notes_total":3,"tags_total":6}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var text bytes.Buffer
			if err := printStatsText(newTextErrorWriter(&text), result, tc.fields); err != nil {
				t.Fatal(err)
			}
			if got := text.String(); got != tc.wantText {
				t.Errorf("text = %q, want %q", got, tc.wantText)
			}
			var js bytes.Buffer
			if err := printStatsJSON(&js, result, tc.fields); err != nil {
				t.Fatal(err)
			}
			assertJSONEqual(t, js.Bytes(), tc.wantJSON)
		})
	}
}

func TestPrintIndexChangeText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		print func(*textErrorWriter) error
		want  string
	}{
		{"delete", func(w *textErrorWriter) error {
			return printDeleteText(w, &core.DeleteResult{Deleted: []string{"C.md"}, Phantomed: []string{"B.md"}})
		}, "deleted:\n- C.md\nphantomed:\n- B.md\n"},
		{"empty delete", func(w *textErrorWriter) error {
			return printDeleteText(w, &core.DeleteResult{})
		}, ""},
		{"update", func(w *textErrorWriter) error {
			return printUpdateText(w, &core.UpdateResult{Updated: []string{"A.md"}, Deleted: []string{"C.md"}, Phantomed: []string{"B.md"}})
		}, "updated:\n- A.md\ndeleted:\n- C.md\nphantomed:\n- B.md\n"},
		{"add", func(w *textErrorWriter) error {
			return printAddText(w, &core.AddResult{
				Added:     []string{"C.md"},
				Promoted:  []string{"C.md"},
				Rewritten: []core.RewrittenLink{{File: "B.md", OldLink: "[[A]]", NewLink: "[[sub/A]]"}},
			})
		}, "added:\n- C.md\npromoted:\n- C.md\nrewritten:\n- file: B.md\n  old: \"[[A]]\"\n  new: \"[[sub/A]]\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := tc.print(newTextErrorWriter(&buf)); err != nil {
				t.Fatal(err)
			}
			if got := buf.String(); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPrintDeleteAndUpdateJSON(t *testing.T) {
	var buf bytes.Buffer
	if err := printDeleteJSON(&buf, &core.DeleteResult{Phantomed: []string{"B.md"}}); err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, buf.Bytes(), `{"deleted":[],"phantomed":["B.md"]}`)

	buf.Reset()
	if err := printUpdateJSON(&buf, &core.UpdateResult{Updated: []string{"A.md"}}); err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, buf.Bytes(), `{"updated":["A.md"],"deleted":[],"phantomed":[]}`)
}

func TestPrintRewrittenJSON(t *testing.T) {
	t.Run("populated", func(t *testing.T) {
		var buf bytes.Buffer
		if err := printRewrittenJSON(&buf, []core.RewrittenLink{{File: "Note.md", OldLink: "[Target](Target.md)", NewLink: "[[Target]]"}}); err != nil {
			t.Fatal(err)
		}
		assertJSONEqual(t, buf.Bytes(), `{"rewritten":[{"file":"Note.md","old":"[Target](Target.md)","new":"[[Target]]"}]}`)
	})

	t.Run("empty", func(t *testing.T) {
		var buf bytes.Buffer
		if err := printRewrittenJSON(&buf, nil); err != nil {
			t.Fatal(err)
		}
		assertJSONEqual(t, buf.Bytes(), `{"rewritten":[]}`)
	})
}

func TestPrintRewriteResultText(t *testing.T) {
	rewritten := []core.RewrittenLink{{File: "A.md", OldLink: "[[old/path/X]]", NewLink: "[[X]]"}}
	skipped := []core.SkippedLink{{File: "A.md", RawLink: "[[old/M]]", Basename: "M", Candidates: []string{"dir1/M.md", "dir2/M.md"}}}

	t.Run("skipped present", func(t *testing.T) {
		var buf bytes.Buffer
		printRewriteResultText(newTextErrorWriter(&buf), rewritten, skipped)
		want := `rewritten:
- file: A.md
  old: "[[old/path/X]]"
  new: "[[X]]"
skipped:
- file: A.md
  raw_link: "[[old/M]]"
  basename: M
  candidates:
  - dir1/M.md
  - dir2/M.md
`
		if got := buf.String(); got != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("skipped absent", func(t *testing.T) {
		var buf bytes.Buffer
		printRewriteResultText(newTextErrorWriter(&buf), rewritten, nil)
		if got, want := buf.String(), "rewritten:\n- file: A.md\n  old: \"[[old/path/X]]\"\n  new: \"[[X]]\"\n"; got != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("empty", func(t *testing.T) {
		var buf bytes.Buffer
		printRewriteResultText(newTextErrorWriter(&buf), nil, nil)
		if got := buf.String(); got != "" {
			t.Errorf("got %q, want empty output", got)
		}
	})
}

func TestPrintRewriteResultJSON(t *testing.T) {
	rewritten := []core.RewrittenLink{{File: "A.md", OldLink: "[[old/path/X]]", NewLink: "[[X]]"}}
	skipped := []core.SkippedLink{{File: "A.md", RawLink: "[[old/M]]", Basename: "M", Candidates: []string{"dir1/M.md", "dir2/M.md"}}}

	t.Run("populated", func(t *testing.T) {
		var buf bytes.Buffer
		if err := printRewriteResultJSON(&buf, rewritten, skipped); err != nil {
			t.Fatal(err)
		}
		assertJSONEqual(t, buf.Bytes(), `{"rewritten":[{"file":"A.md","old":"[[old/path/X]]","new":"[[X]]"}],"skipped":[{"file":"A.md","raw_link":"[[old/M]]","basename":"M","candidates":["dir1/M.md","dir2/M.md"]}]}`)
	})

	t.Run("empty", func(t *testing.T) {
		var buf bytes.Buffer
		if err := printRewriteResultJSON(&buf, nil, nil); err != nil {
			t.Fatal(err)
		}
		assertJSONEqual(t, buf.Bytes(), `{"rewritten":[],"skipped":[]}`)
	})
}

func TestPrintSearch_MetaEscapes(t *testing.T) {
	const original = "日本語 😀 \"quoted\" \x1b[2J\n\t\r\x7f\u0080\u009f \\x1b \\\\ \\n"
	const escaped = `日本語 😀 "quoted" \u001b[2J\n\t\r\u007f\u0080\u009f \\x1b \\\\ \\n`
	r := &core.SearchResult{Total: 1, Items: []core.SearchResultItem{{
		Node: core.NodeInfo{Type: linkmodel.NodeTypeNote, Path: "A.md"},
		Meta: []core.MetaRow{{Key: original, Value: original}, {Key: "status", Value: "active"}},
	}}}
	var text bytes.Buffer
	if err := printSearchText(newTextErrorWriter(&text), r, []string{"meta"}); err != nil {
		t.Fatal(err)
	}
	want := "total: 1\nitems:\n- note: A.md\n  meta:\n  - " + escaped + ": " + escaped + "\n  - status: active\n"
	if got := text.String(); got != want {
		t.Errorf("text = %q, want %q", got, want)
	}

	var js bytes.Buffer
	if err := printSearchJSON(&js, r, []string{"meta"}); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Items []struct {
			Meta map[string][]string `json:"meta"`
		} `json:"items"`
	}
	if err := json.Unmarshal(js.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if want := map[string][]string{original: {original}, "status": {"active"}}; !reflect.DeepEqual(decoded.Items[0].Meta, want) {
		t.Errorf("JSON metadata = %q, want %q", decoded.Items[0].Meta, want)
	}
}

func TestPrintMetaCheckText(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		var buf bytes.Buffer
		if err := printMetaCheckText(newTextErrorWriter(&buf), &core.MetaCheckResult{}); err != nil {
			t.Fatal(err)
		}
		if got := buf.String(); got != "" {
			t.Errorf("got %q, want empty output", got)
		}
	})

	t.Run("issues", func(t *testing.T) {
		r := &core.MetaCheckResult{Issues: []core.MetaIssue{
			{SourcePath: "Notes/A.md", Key: "related", Value: "Missing.md", Line: 4, Reason: core.ReasonNotFound},
			{SourcePath: "Notes/B.md", Key: "parent", Value: "Spec", Line: 7, Reason: core.ReasonAmbiguous},
		}}
		var buf bytes.Buffer
		if err := printMetaCheckText(newTextErrorWriter(&buf), r); err != nil {
			t.Fatal(err)
		}
		want := `issues:
- source_path: Notes/A.md
  key: related
  value: Missing.md
  location: Notes/A.md:4
  reason: not_found
- source_path: Notes/B.md
  key: parent
  value: Spec
  location: Notes/B.md:7
  reason: ambiguous
`
		if got := buf.String(); got != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	})
}

func TestPrintMetaCheckJSON(t *testing.T) {
	r := &core.MetaCheckResult{Issues: []core.MetaIssue{
		{SourcePath: "Notes/A.md", Key: "related", Value: "Missing.md", Line: 4, Reason: core.ReasonNotFound},
	}}
	var buf bytes.Buffer
	if err := printMetaCheckJSON(&buf, r); err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, buf.Bytes(), `{"issues":[{"source_path":"Notes/A.md","key":"related","value":"Missing.md","line":4,"reason":"not_found"}]}`)
}

func TestPrintMetaValidateText(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		var buf bytes.Buffer
		if err := printMetaValidateText(newTextErrorWriter(&buf), &core.MetaValidateResult{}); err != nil {
			t.Fatal(err)
		}
		if got := buf.String(); got != "" {
			t.Errorf("got %q, want empty output", got)
		}
	})

	t.Run("violations", func(t *testing.T) {
		r := &core.MetaValidateResult{Violations: []core.MetaViolation{
			{SourcePath: "Notes/A.md", Key: "status", Value: "", Line: 1, Reason: core.ReasonMissing},
			{SourcePath: "Notes/B.md", Key: "due", Value: "tomorrow", Line: 5, Reason: core.ReasonType},
		}}
		var buf bytes.Buffer
		if err := printMetaValidateText(newTextErrorWriter(&buf), r); err != nil {
			t.Fatal(err)
		}
		want := `violations:
- source_path: Notes/A.md
  key: status
  value:` + " \n" + `  location: Notes/A.md:1
  reason: missing
- source_path: Notes/B.md
  key: due
  value: tomorrow
  location: Notes/B.md:5
  reason: type
`
		if got := buf.String(); got != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	})
}

func TestPrintMetaValidateJSON(t *testing.T) {
	r := &core.MetaValidateResult{Violations: []core.MetaViolation{
		{SourcePath: "Notes/A.md", Key: "status", Value: "", Line: 1, Reason: core.ReasonMissing},
	}}
	var buf bytes.Buffer
	if err := printMetaValidateJSON(&buf, r); err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, buf.Bytes(), `{"violations":[{"source_path":"Notes/A.md","key":"status","value":"","line":1,"reason":"missing"}]}`)
}
