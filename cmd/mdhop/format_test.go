package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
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

func TestValidateFormat(t *testing.T) {
	tests := []struct {
		input   string
		wantErr bool
	}{
		{"json", false},
		{"text", false},
		{"yaml", true},
		{"", true},
	}
	for _, tt := range tests {
		err := validateFormat(tt.input)
		if (err != nil) != tt.wantErr {
			t.Errorf("validateFormat(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
		}
	}
}

func TestValidateFields(t *testing.T) {
	cases := []struct {
		name    string
		fields  []string
		valid   map[string]bool
		label   string
		wantErr string
	}{
		{"resolve nil", nil, validResolveFields, "resolve", ""},
		{"resolve valid", []string{"type", "name"}, validResolveFields, "resolve", ""},
		{"resolve invalid", []string{"type", "invalid"}, validResolveFields, "resolve", "unknown resolve field: invalid"},
		{"stats valid", []string{"notes_total"}, validStatsFieldsCLI, "stats", ""},
		{"stats invalid", []string{"bad"}, validStatsFieldsCLI, "stats", "unknown stats field: bad"},
		{"diagnose valid", []string{"phantoms"}, validDiagnoseFieldsCLI, "diagnose", ""},
		{"diagnose invalid", []string{"bad"}, validDiagnoseFieldsCLI, "diagnose", "unknown diagnose field: bad"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			err := validateFields(tt.fields, tt.valid, tt.label)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
			} else {
				if err == nil || err.Error() != tt.wantErr {
					t.Errorf("error = %v, want %q", err, tt.wantErr)
				}
			}
		})
	}
}

func TestValidateSearchFields(t *testing.T) {
	valid := [][]string{
		{"meta"},
		{"meta.type"},
		{"meta.type", "meta.status"},
		{"lines"},
		{"outgoing_count", "incoming_count"},
		{"meta", "lines", "meta.type"},
	}
	for _, fields := range valid {
		if err := validateSearchFields(fields); err != nil {
			t.Errorf("validateSearchFields(%v) = %v, want nil", fields, err)
		}
	}
	invalid := [][]string{
		{"bogus"},
		{"meta."},
		{"line"},
	}
	for _, fields := range invalid {
		if err := validateSearchFields(fields); err == nil {
			t.Errorf("validateSearchFields(%v) = nil, want error", fields)
		}
	}
}

func TestPrintSearchText_ComputedAndMetaKey(t *testing.T) {
	r := &core.SearchResult{
		Total: 1,
		Items: []core.SearchResultItem{
			{
				Node:          core.NodeInfo{Type: linkmodel.NodeTypeNote, Name: "A", Path: "A.md", Exists: true},
				Lines:         15,
				OutgoingCount: 4,
				IncomingCount: 2,
				Meta: []core.MetaRow{
					{Key: "type", Value: "note"},
				},
			},
		},
	}
	var buf bytes.Buffer
	if err := printSearchText(newTextErrorWriter(&buf), r, []string{"lines", "outgoing_count", "meta.type"}); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	want := `total: 1
items:
- note: A.md
  lines: 15
  outgoing_count: 4
  meta:
  - type: note
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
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

func TestPrintDeleteText(t *testing.T) {
	r := &core.DeleteResult{Deleted: []string{"C.md"}, Phantomed: []string{"B.md"}}
	var buf bytes.Buffer
	printDeleteText(newTextErrorWriter(&buf), r)
	got := buf.String()
	if !strings.Contains(got, "deleted:\n- C.md\n") {
		t.Errorf("missing deleted section:\n%s", got)
	}
	if !strings.Contains(got, "phantomed:\n- B.md\n") {
		t.Errorf("missing phantomed section:\n%s", got)
	}
}

func TestPrintDeleteText_Empty(t *testing.T) {
	r := &core.DeleteResult{}
	var buf bytes.Buffer
	printDeleteText(newTextErrorWriter(&buf), r)
	if buf.String() != "" {
		t.Errorf("expected empty output for empty result, got:\n%s", buf.String())
	}
}

func TestPrintDeleteJSON(t *testing.T) {
	r := &core.DeleteResult{Phantomed: []string{"B.md"}}
	var buf bytes.Buffer
	if err := printDeleteJSON(&buf, r); err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if string(m["deleted"]) != "[]" {
		t.Errorf("deleted = %s, want []", m["deleted"])
	}
	var phantomed []string
	if err := json.Unmarshal(m["phantomed"], &phantomed); err != nil {
		t.Fatal(err)
	}
	if len(phantomed) != 1 || phantomed[0] != "B.md" {
		t.Errorf("phantomed = %v, want [B.md]", phantomed)
	}
}

func TestPrintUpdateText(t *testing.T) {
	r := &core.UpdateResult{Updated: []string{"A.md"}, Deleted: []string{"C.md"}, Phantomed: []string{"B.md"}}
	var buf bytes.Buffer
	printUpdateText(newTextErrorWriter(&buf), r)
	got := buf.String()
	if !strings.Contains(got, "updated:\n- A.md\n") {
		t.Errorf("missing updated:\n%s", got)
	}
	if !strings.Contains(got, "deleted:\n- C.md\n") {
		t.Errorf("missing deleted:\n%s", got)
	}
	if !strings.Contains(got, "phantomed:\n- B.md\n") {
		t.Errorf("missing phantomed:\n%s", got)
	}
}

func TestPrintUpdateJSON_EmptySlices(t *testing.T) {
	r := &core.UpdateResult{Updated: []string{"A.md"}}
	var buf bytes.Buffer
	if err := printUpdateJSON(&buf, r); err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if string(m["deleted"]) != "[]" {
		t.Errorf("deleted = %s, want []", m["deleted"])
	}
	if string(m["phantomed"]) != "[]" {
		t.Errorf("phantomed = %s, want []", m["phantomed"])
	}
}

func TestPrintAddText(t *testing.T) {
	r := &core.AddResult{
		Added:    []string{"C.md"},
		Promoted: []string{"C.md"},
		Rewritten: []core.RewrittenLink{
			{File: "B.md", OldLink: "[[A]]", NewLink: "[[sub/A]]"},
		},
	}
	var buf bytes.Buffer
	printAddText(newTextErrorWriter(&buf), r)
	got := buf.String()
	if !strings.Contains(got, "added:\n- C.md\n") {
		t.Errorf("missing added:\n%s", got)
	}
	if !strings.Contains(got, "promoted:\n- C.md\n") {
		t.Errorf("missing promoted:\n%s", got)
	}
	if !strings.Contains(got, "rewritten:\n- file: B.md\n") {
		t.Errorf("missing rewritten:\n%s", got)
	}
	if !strings.Contains(got, `old: "[[A]]"`) {
		t.Errorf("missing old:\n%s", got)
	}
	if !strings.Contains(got, `new: "[[sub/A]]"`) {
		t.Errorf("missing new:\n%s", got)
	}
}

func TestPrintAddJSON(t *testing.T) {
	r := &core.AddResult{Added: []string{"C.md"}}
	var buf bytes.Buffer
	if err := printAddJSON(&buf, r); err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if string(m["promoted"]) != "[]" {
		t.Errorf("promoted = %s, want []", m["promoted"])
	}
	if string(m["rewritten"]) != "[]" {
		t.Errorf("rewritten = %s, want []", m["rewritten"])
	}
}

func TestPrintMoveText(t *testing.T) {
	r := &core.MoveResult{
		Rewritten: []core.RewrittenLink{
			{File: "B.md", OldLink: "[[A]]", NewLink: "[[sub/A]]"},
		},
	}
	var buf bytes.Buffer
	printMoveText(newTextErrorWriter(&buf), "A.md", "sub/A.md", r)
	got := buf.String()
	if !strings.Contains(got, "from: A.md\n") {
		t.Errorf("missing from:\n%s", got)
	}
	if !strings.Contains(got, "to: sub/A.md\n") {
		t.Errorf("missing to:\n%s", got)
	}
	if !strings.Contains(got, "rewritten:\n- file: B.md\n") {
		t.Errorf("missing rewritten:\n%s", got)
	}
}

func TestPrintMoveJSON(t *testing.T) {
	r := &core.MoveResult{}
	var buf bytes.Buffer
	if err := printMoveJSON(&buf, "A.md", "sub/A.md", r); err != nil {
		t.Fatal(err)
	}
	var m struct {
		From      string          `json:"from"`
		To        string          `json:"to"`
		Rewritten []rewrittenJSON `json:"rewritten"`
	}
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m.From != "A.md" {
		t.Errorf("from = %s, want A.md", m.From)
	}
	if m.To != "sub/A.md" {
		t.Errorf("to = %s, want sub/A.md", m.To)
	}
	if m.Rewritten == nil || len(m.Rewritten) != 0 {
		t.Errorf("rewritten = %v, want []", m.Rewritten)
	}
}

func TestPrintRewrittenText(t *testing.T) {
	links := []core.RewrittenLink{{File: "B.md", OldLink: "[[A]]", NewLink: "[[sub/A]]"}}

	t.Run("populated", func(t *testing.T) {
		var buf bytes.Buffer
		printRewrittenText(newTextErrorWriter(&buf), links)
		want := "rewritten:\n- file: B.md\n  old: \"[[A]]\"\n  new: \"[[sub/A]]\"\n"
		if got := buf.String(); got != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("empty", func(t *testing.T) {
		var buf bytes.Buffer
		printRewrittenText(newTextErrorWriter(&buf), nil)
		if got := buf.String(); got != "" {
			t.Errorf("got %q, want empty output", got)
		}
	})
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

func TestPrintSearchText_Full(t *testing.T) {
	r := &core.SearchResult{
		Total: 2,
		Items: []core.SearchResultItem{
			{
				Node: core.NodeInfo{Type: linkmodel.NodeTypeNote, Name: "A", Path: "A.md", Exists: true},
				Meta: []core.MetaRow{
					{Key: "priority", Value: "1"},
					{Key: "status", Value: "active"},
				},
				Head: []string{"# A"},
			},
			{
				Node: core.NodeInfo{Type: linkmodel.NodeTypeNote, Name: "B", Path: "sub/B.md", Exists: true},
			},
		},
	}
	var buf bytes.Buffer
	if err := printSearchText(newTextErrorWriter(&buf), r, []string{"meta"}); err != nil {
		t.Fatal(err)
	}
	got := buf.String()

	want := `total: 2
items:
- note: A.md
  meta:
  - priority: 1
  - status: active
  head:
  - "# A"
- note: sub/B.md
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func decodeSearchMetaText(t *testing.T, value string) string {
	t.Helper()
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] != '\\' {
			out.WriteByte(value[i])
			continue
		}
		i++
		if i == len(value) {
			t.Fatal("trailing escape")
		}
		switch value[i] {
		case '\\':
			out.WriteByte('\\')
		case 'b':
			out.WriteByte('\b')
		case 'f':
			out.WriteByte('\f')
		case 't':
			out.WriteByte('\t')
		case 'n':
			out.WriteByte('\n')
		case 'r':
			out.WriteByte('\r')
		case 'u':
			if i+4 >= len(value) {
				t.Fatal("short hex escape")
			}
			code, err := strconv.ParseUint(value[i+1:i+5], 16, 16)
			if err != nil {
				t.Fatal(err)
			}
			out.WriteRune(rune(code))
			i += 4
		default:
			t.Fatalf("unknown escape: %q", value[i])
		}
	}
	return out.String()
}

func TestPrintSearchText_MetaEscapes(t *testing.T) {
	var controls strings.Builder
	for r := rune(0); r <= 0x9f; r++ {
		if r < 0x20 || r >= 0x7f {
			controls.WriteRune(r)
		}
	}
	cases := []struct {
		name, original, escaped string
	}{
		{"representative", "日本語 😀 \"quoted\" \x1b[2J\n\t\r\x7f\u0080\u009f \\x1b \\\\ \\n", `日本語 😀 "quoted" \u001b[2J\n\t\r\u007f\u0080\u009f \\x1b \\\\ \\n`},
		{"all controls", controls.String(), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			meta := []core.MetaRow{{Key: tc.original, Value: tc.original}, {Key: "status", Value: "active"}}
			r := &core.SearchResult{Total: 1, Items: []core.SearchResultItem{{
				Node: core.NodeInfo{Type: linkmodel.NodeTypeNote, Path: "A.md"},
			}}}
			for _, fields := range [][]string{{"meta." + tc.original}, {"meta"}} {
				selected := meta[:1]
				if fields[0] == "meta" {
					selected = meta
				}
				r.Items[0].Meta = append([]core.MetaRow(nil), selected...)
				var buf bytes.Buffer
				if err := printSearchText(newTextErrorWriter(&buf), r, fields); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(r.Items[0].Meta, selected) {
					t.Fatal("text formatter mutated input metadata")
				}
				lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
				wantLines := 5
				if fields[0] == "meta" {
					wantLines++
					if lines[len(lines)-1] != "  - status: active" {
						t.Fatalf("ordinary metadata changed: %q", buf.String())
					}
				}
				if len(lines) != wantLines {
					t.Fatalf("metadata broke output structure: %q", buf.String())
				}
				payload := strings.TrimPrefix(lines[4], "  - ")
				for _, c := range payload {
					if c < 0x20 || (c >= 0x7f && c <= 0x9f) {
						t.Fatalf("raw control U+%04X in payload %q", c, payload)
					}
				}
				key, value, ok := strings.Cut(payload, ": ")
				if !ok {
					t.Fatalf("missing metadata separator: %q", payload)
				}
				for _, escaped := range []string{key, value} {
					if tc.escaped != "" && escaped != tc.escaped {
						t.Errorf("escaped = %q, want %q", escaped, tc.escaped)
					}
					if decoded := decodeSearchMetaText(t, escaped); decoded != tc.original {
						t.Errorf("decoded = %q, want %q", decoded, tc.original)
					}
				}
			}
			var buf bytes.Buffer
			if err := printSearchJSON(&buf, r, []string{"meta"}); err != nil {
				t.Fatal(err)
			}
			var decoded struct {
				Items []struct {
					Meta map[string][]string `json:"meta"`
				} `json:"items"`
			}
			if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
				t.Fatal(err)
			}
			want := map[string][]string{tc.original: {tc.original}, "status": {"active"}}
			if !reflect.DeepEqual(decoded.Items[0].Meta, want) {
				t.Fatalf("JSON metadata changed: %q", buf.String())
			}
		})
	}
}

func TestPrintSearchText_Empty(t *testing.T) {
	r := &core.SearchResult{Total: 0}
	var buf bytes.Buffer
	if err := printSearchText(newTextErrorWriter(&buf), r, nil); err != nil {
		t.Fatal(err)
	}
	want := "total: 0\n"
	if buf.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", buf.String(), want)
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
