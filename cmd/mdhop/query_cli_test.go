package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/core"
)

func TestRunQuery_RelationAndPageValidation(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("# A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := core.BuildWithOptions(vault, core.BuildOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		args []string
	}{
		{"old head flag", []string{"--include-head", "1"}},
		{"both head flags", []string{"--include-head-lines", "1", "--include-head-chars", "1"}},
		{"zero head lines", []string{"--include-head-lines", "0"}},
		{"negative head lines", []string{"--include-head-lines", "-1"}},
		{"noninteger head lines", []string{"--include-head-lines", "one"}},
		{"zero head chars", []string{"--include-head-chars", "0"}},
		{"negative head chars", []string{"--include-head-chars", "-1"}},
		{"noninteger head chars", []string{"--include-head-chars", "1.5"}},
		{"negative snippet", []string{"--include-snippet", "-1"}},
		{"noninteger snippet", []string{"--include-snippet", "one"}},
		{"explicit empty", []string{"--relations", ""}},
		{"empty member", []string{"--relations", "backlinks,"}},
		{"duplicate", []string{"--relations", "backlinks,backlinks"}},
		{"unknown", []string{"--relations", "2hoplink"}},
		{"implicit page", []string{"--limit", "1"}},
		{"multiple relation page", []string{"--relations", "backlinks,outgoing", "--offset", "0"}},
		{"zero limit", []string{"--relations", "backlinks", "--limit", "0"}},
		{"noninteger limit", []string{"--relations", "backlinks", "--limit", "one"}},
		{"negative offset", []string{"--relations", "backlinks", "--offset", "-1"}},
		{"noninteger offset", []string{"--relations", "backlinks", "--offset", "one"}},
		{"invalid via", []string{"--via", "other:x"}},
		{"empty via", []string{"--via", "tag:"}},
		{"repeated via", []string{"--via", "note:X.md", "--via", "tag:x"}},
		{"legacy fields", []string{"--fields", "backlinks"}},
		{"legacy max backlinks", []string{"--max-backlinks", "1"}},
		{"legacy max twohop", []string{"--max-twohop", "1"}},
		{"legacy max via", []string{"--max-via-per-target", "1"}},
		{"legacy exclude", []string{"--exclude", "x"}},
		{"legacy exclude tag", []string{"--exclude-tag", "x"}},
		{"legacy no exclude", []string{"--no-exclude"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--vault", vault, "--file", "A.md"}, tc.args...)
			if err := runQuery(args); err == nil {
				t.Fatalf("runQuery(%v) unexpectedly succeeded", tc.args)
			}
		})
	}
}

func TestRunQuery_PageAndHiddenVia(t *testing.T) {
	vault := t.TempDir()
	for path, contents := range map[string]string{
		"A.md": "[[V]]\n",
		"B.md": "[[V]]\n",
		"C.md": "[[V]]\n",
		"V.md": "# Via\n",
	} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := core.BuildWithOptions(vault, core.BuildOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	query := func(extra ...string) map[string]json.RawMessage {
		t.Helper()
		args := append([]string{"--vault", vault, "--file", "A.md", "--format", "json"}, extra...)
		output := captureStdout(t, func() error { return runQuery(args) })
		var result map[string]json.RawMessage
		if err := json.Unmarshal([]byte(output), &result); err != nil {
			t.Fatalf("query JSON: %v: %s", err, output)
		}
		return result
	}

	first := query("--relations", "twohop", "--limit", "1", "--hide-path", "V.md")
	if _, ok := first["backlinks"]; ok {
		t.Fatal("unselected backlinks should be absent")
	}
	var page struct {
		Offset int  `json:"offset"`
		Limit  *int `json:"limit"`
		Next   *int `json:"next_offset"`
	}
	if err := json.Unmarshal(first["page"], &page); err != nil {
		t.Fatal(err)
	}
	if page.Offset != 0 || page.Limit == nil || *page.Limit != 1 || page.Next == nil || *page.Next != 1 {
		t.Fatalf("first page = %+v", page)
	}
	var targets []struct {
		Path     string            `json:"path"`
		Relation []json.RawMessage `json:"relation"`
		Hidden   bool              `json:"hidden_relation"`
	}
	if err := json.Unmarshal(first["2hoplink"], &targets); err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Path != "B.md" || len(targets[0].Relation) != 0 || !targets[0].Hidden {
		t.Fatalf("hidden via result = %+v", targets)
	}

	last := query("--relations", "twohop", "--offset", "1")
	if err := json.Unmarshal(last["page"], &page); err != nil {
		t.Fatal(err)
	}
	if page.Offset != 1 || page.Limit != nil || page.Next != nil {
		t.Fatalf("last page = %+v", page)
	}
	if err := json.Unmarshal(last["2hoplink"], &targets); err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Path != "C.md" || len(targets[0].Relation) != 1 || targets[0].Hidden {
		t.Fatalf("last page targets = %+v", targets)
	}

	past := query("--relations", "twohop", "--offset", "2")
	if string(past["2hoplink"]) != "[]" {
		t.Fatalf("past-end selected relation = %s", past["2hoplink"])
	}
}

func TestRunQuery_ViaMissKeepsDirectRelations(t *testing.T) {
	vault := t.TempDir()
	for path, contents := range map[string]string{"A.md": "[[V]]\n", "B.md": "[[V]]\n", "V.md": "# V\n"} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := core.BuildWithOptions(vault, core.BuildOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	output := captureStdout(t, func() error {
		return runQuery([]string{"--vault", vault, "--file", "A.md", "--via", "note:missing.md", "--format", "json"})
	})
	var result struct {
		Outgoing []struct{ Path string } `json:"outgoing"`
		TwoHop   []json.RawMessage       `json:"2hoplink"`
	}
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Outgoing, []struct{ Path string }{{Path: "V.md"}}) || len(result.TwoHop) != 0 {
		t.Fatalf("via miss result = %s", strings.TrimSpace(output))
	}
}

func TestRunQuery_ConfigControlsStayIndependent(t *testing.T) {
	vault := t.TempDir()
	for path, contents := range map[string]string{
		"A.md":       "[[V]]\n",
		"B.md":       "[[V]]\n",
		"C.md":       "[[V]]\n",
		"V.md":       "# V\n",
		"mdhop.toml": "[query]\n[query.hide]\npaths = ['B.md']\n\n[query.via]\n[query.via.exclude]\npaths = ['V.md']\n",
	} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := core.BuildWithOptions(vault, core.BuildOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	paths := func(extra ...string) []string {
		t.Helper()
		args := append([]string{"--vault", vault, "--file", "A.md", "--relations", "twohop", "--format", "json"}, extra...)
		output := captureStdout(t, func() error { return runQuery(args) })
		var result struct {
			TwoHop []struct{ Path string } `json:"2hoplink"`
		}
		if err := json.Unmarshal([]byte(output), &result); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, target := range result.TwoHop {
			got = append(got, target.Path)
		}
		return got
	}
	if got := paths(); len(got) != 0 {
		t.Fatalf("configured via exclusion should remove relation, got %v", got)
	}
	if got := paths("--no-config-via"); !reflect.DeepEqual(got, []string{"C.md"}) {
		t.Fatalf("configured hide should still apply, got %v", got)
	}
	if got := paths("--no-config-via", "--no-config-hide"); !reflect.DeepEqual(got, []string{"B.md", "C.md"}) {
		t.Fatalf("both config purposes disabled, got %v", got)
	}
	if got := paths("--no-config-via", "--no-config-hide", "--exclude-via-path", "V.md"); len(got) != 0 {
		t.Fatalf("CLI via exclusion should still apply, got %v", got)
	}
}

func TestRunQuery_PreviewFlags(t *testing.T) {
	vault := t.TempDir()
	for path, content := range map[string]string{"A.md": "[[B]]", "B.md": "# \"B\"\n**甲**\n\n乙"} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := core.BuildWithOptions(vault, core.BuildOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		flag, limit, head string
		includeTitle      bool
	}{
		{},
		{includeTitle: true},
		{"--include-head-lines", "2", "甲\n", false},
		{"--include-head-chars", "3", "甲 乙", true},
	} {
		args := []string{"--vault", vault, "--file", "A.md", "--relations", "outgoing", "--format", "json"}
		preview := tc.flag != ""
		if preview {
			args = append(args, tc.flag, tc.limit, "--include-snippet", "0")
		}
		if tc.includeTitle {
			args = append(args, "--include-title")
		}
		output := captureStdout(t, func() error { return runQuery(args) })
		var r struct {
			Entry    map[string]any   `json:"entry"`
			Outgoing []map[string]any `json:"outgoing"`
		}
		if err := json.Unmarshal([]byte(output), &r); err != nil {
			t.Fatal(err)
		}
		if _, ok := r.Entry["head"]; ok {
			t.Fatal("entry head")
		}
		if _, ok := r.Entry["title"]; ok {
			t.Fatal("entry title")
		}
		title, titlePresent := r.Outgoing[0]["title"]
		head, present := r.Outgoing[0]["head"]
		_, snippet := r.Outgoing[0]["snippet"]
		if titlePresent != tc.includeTitle || (titlePresent && title != `"B"`) ||
			present != preview || (present && head != tc.head) || snippet != preview {
			t.Fatalf("flag=%q output=%s", tc.flag, output)
		}
	}
	out := captureStdout(t, func() error {
		return runQuery([]string{"--vault", vault, "--file", "A.md", "--relations", "outgoing", "--include-title"})
	})
	if !strings.Contains(out, "    title: \"\\\"B\\\"\"\n") {
		t.Fatalf("missing quoted title in text: %s", out)
	}
}

func TestRunQuery_IncludeLocation(t *testing.T) {
	vault := t.TempDir()
	for path, content := range map[string]string{
		"E.md": "# E\n",
		"A.md": "---\nx: 1\n---\nsee [[E]]\n",
		"B.md": "[[E]]\n",
	} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := core.BuildWithOptions(vault, core.BuildOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(vault, "B.md")); err != nil {
		t.Fatal(err)
	}
	base := []string{"--vault", vault, "--file", "E.md", "--relations", "backlinks", "--format", "json"}
	out := captureStdout(t, func() error { return runQuery(append(base, "--include-location")) })
	var got struct {
		Backlinks []map[string]any `json:"backlinks"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	byPath := map[string]map[string]any{}
	for _, node := range got.Backlinks {
		byPath[node["path"].(string)] = node
	}
	wantA := map[string]any{"start": map[string]any{"line": 4.0, "column": 5.0}, "end": map[string]any{"line": 4.0, "column": 10.0}}
	if a := byPath["A.md"]; a["raw_link"] != "[[E]]" || !reflect.DeepEqual(a["location"], wantA) {
		t.Fatalf("A.md=%v", a)
	}
	if b := byPath["B.md"]; b["raw_link"] != "[[E]]" || b["location"] != nil {
		t.Fatalf("B.md=%v", b)
	}
	out = captureStdout(t, func() error { return runQuery(base) })
	if strings.Contains(out, "raw_link") || strings.Contains(out, "location") {
		t.Fatalf("unrequested location fields: %s", out)
	}
}

func TestRunQuery_IncludeLocationFrontmatterOrder(t *testing.T) {
	vault := t.TempDir()
	for path, content := range map[string]string{
		"mdhop.toml": `[meta]
link_keys = ["related"]
`,
		"E.md": "# E\n",
		"A.md": "---\nrelated: [\"./E.md\", \"[[E]]\"]\n---\n",
		"B.md": "---\nrelated: [\"[[E]]\", \"./E.md\"]\n---\n",
	} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := core.BuildWithOptions(vault, core.BuildOptions{Full: true}, nil); err != nil {
		t.Fatal(err)
	}
	args := []string{"--vault", vault, "--file", "E.md", "--relations", "backlinks", "--format", "json", "--include-location"}
	out := captureStdout(t, func() error { return runQuery(args) })
	var got struct {
		Backlinks []map[string]any `json:"backlinks"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	want := map[string]string{"A.md": "./E.md", "B.md": "[[E]]"}
	for _, backlink := range got.Backlinks {
		path, _ := backlink["path"].(string)
		if raw, ok := want[path]; !ok || backlink["raw_link"] != raw {
			t.Errorf("backlink %v, want raw_link %q for %q", backlink, raw, path)
		}
		if _, ok := backlink["location"]; ok {
			t.Errorf("frontmatter backlink has location: %v", backlink)
		}
		delete(want, path)
	}
	if len(want) != 0 {
		t.Errorf("missing backlinks: %v", want)
	}
}
