package core

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"gopkg.in/yaml.v3"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
)

func TestRewriteFrontmatterPreservesOtherFlowMappingEntries(t *testing.T) {
	for _, tc := range []struct {
		name    string
		yaml    string
		key     string
		value   string
		list    []string
		want    any
		created bool
	}{
		{name: "scalar", yaml: "{status: draft, title: A, extra: {x: 1}} # marker", key: "status", value: "done", want: "done"},
		{name: "scalar to list", yaml: "{status: draft, title: A, extra: {x: 1}} # marker", key: "status", list: []string{"one", "one", ""}, want: []any{"one", "one", ""}},
		{name: "sequence to list", yaml: "{status: [old], title: A, extra: {x: 1}} # marker", key: "status", list: []string{}, want: []any{}},
		{name: "missing scalar", yaml: "{title: A, extra: {x: 1}} # marker", key: "a: b", value: "new, value", want: "new, value", created: true},
		{name: "missing list", yaml: "{title: A, extra: {x: 1}} # marker", key: "status", list: []string{"new"}, want: []any{"new"}, created: true},
		{name: "quoted merge spelling", yaml: "{'<<': draft, title: A, extra: {x: 1}} # marker", key: "<<", value: "done", want: "done"},
		{name: "quoted merge spelling to list", yaml: "{'<<': draft, title: A, extra: {x: 1}} # marker", key: "<<", list: []string{"done"}, want: []any{"done"}},
		{name: "missing merge spelling", yaml: "{title: A, extra: {x: 1}} # marker", key: "<<", value: "done", want: "done", created: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := "---\n" + tc.yaml + "\n---\n# Body\nunchanged\n"
			got, created, err := rewriteFrontmatterValue([]byte(content), tc.key, tc.value, tc.list)
			if err != nil {
				t.Fatal(err)
			}
			if created != tc.created {
				t.Fatalf("created = %v, want %v", created, tc.created)
			}
			lines := strings.Split(string(got), "\n")
			var values map[string]any
			if err := yaml.Unmarshal([]byte(strings.Join(lines[1:linkparse.FrontmatterEnd(lines)], "\n")), &values); err != nil {
				t.Fatalf("invalid rewritten YAML: %v\n%s", err, got)
			}
			want := map[string]any{tc.key: tc.want, "title": "A", "extra": map[string]any{"x": 1}}
			if !reflect.DeepEqual(values, want) {
				t.Fatalf("values = %#v, want %#v", values, want)
			}
			if !strings.Contains(string(got), "# marker") || !strings.HasSuffix(string(got), "---\n# Body\nunchanged\n") {
				t.Fatalf("comment or body changed: %s", got)
			}
		})
	}
}

func TestRewriteFrontmatterQuotesKeysAndPreservesSpacing(t *testing.T) {
	for _, list := range [][]string{nil, {"new"}} {
		for _, key := range []string{"status", "a: b", "日本語\" # key", "<<"} {
			t.Run(fmt.Sprintf("key=%s/list=%v", key, list != nil), func(t *testing.T) {
				content := "---\n" + strconv.Quote(key) + ": \"draft\" # marker\n\n# independent comment\ntitle: A\n---\n# Body\n"
				got, created, err := rewriteFrontmatterValue([]byte(content), key, "new", list)
				if err != nil || created {
					t.Fatalf("rewrite = created %v, err %v", created, err)
				}
				var values map[string]any
				lines := strings.Split(string(got), "\n")
				if err := yaml.Unmarshal([]byte(strings.Join(lines[1:linkparse.FrontmatterEnd(lines)], "\n")), &values); err != nil {
					t.Fatalf("invalid rewritten YAML: %v", err)
				}
				var want any = "new"
				if list != nil {
					want = []any{"new"}
				}
				if !reflect.DeepEqual(values, map[string]any{key: want, "title": "A"}) {
					t.Fatalf("values = %#v", values)
				}
				if !strings.Contains(string(got), "# marker") || !strings.HasSuffix(string(got), "\n\n# independent comment\ntitle: A\n---\n# Body\n") {
					t.Fatalf("spacing, comment, other key, or body changed: %s", got)
				}
			})
		}
	}
}

func TestRewriteFrontmatterAddsStringKeyWithMergeSpelling(t *testing.T) {
	const body = "# Body\n"
	for _, tc := range []struct {
		name, frontmatter string
		want              map[string]any
	}{
		{name: "without frontmatter", want: map[string]any{"<<": "done"}},
		{name: "empty frontmatter", frontmatter: "---\n---\n", want: map[string]any{"<<": "done"}},
		{name: "block mapping", frontmatter: "---\ntitle: 'kept'\n---\n", want: map[string]any{"<<": "done", "title": "kept"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, created, err := rewriteFrontmatterValue([]byte(tc.frontmatter+body), "<<", "done", nil)
			if err != nil || !created {
				t.Fatalf("rewrite = created %v, err %v", created, err)
			}
			lines := strings.Split(string(got), "\n")
			var values map[string]any
			if err := yaml.Unmarshal([]byte(strings.Join(lines[1:linkparse.FrontmatterEnd(lines)], "\n")), &values); err != nil {
				t.Fatalf("invalid rewritten YAML: %v\n%s", err, got)
			}
			if !reflect.DeepEqual(values, tc.want) {
				t.Fatalf("values = %#v, want %#v", values, tc.want)
			}
			if !strings.HasSuffix(string(got), "---\n"+body) || (tc.name == "block mapping" && !strings.Contains(string(got), "\ntitle: 'kept'\n")) {
				t.Fatalf("other key or body changed: %s", got)
			}
		})
	}
}

func TestRewriteFrontmatterPreservesMergeWhenUpdatingOtherKey(t *testing.T) {
	const source = "---\ndefaults: &defaults {inherited: kept}\n<<: *defaults\nstatus: draft\n---\n# Body\n"
	got, created, err := rewriteFrontmatterValue([]byte(source), "status", "done", nil)
	if err != nil || created {
		t.Fatalf("rewrite = created %v, err %v", created, err)
	}
	lines := strings.Split(string(got), "\n")
	var values map[string]any
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:linkparse.FrontmatterEnd(lines)], "\n")), &values); err != nil {
		t.Fatalf("invalid rewritten YAML: %v\n%s", err, got)
	}
	if values["inherited"] != "kept" || values["status"] != "done" {
		t.Fatalf("values = %#v, want inherited=kept and status=done", values)
	}
}

func TestRewriteFrontmatterPreservesFlowSource(t *testing.T) {
	for _, tc := range []struct {
		name, source, wantSource string
		key, value               string
		list                     []string
		created                  bool
		values                   map[string]any
	}{
		{
			name:       "implicit merge sequence",
			source:     "{<<: [{inherited: kept}], title: draft}",
			wantSource: "{<<: [{inherited: kept}], title: done}",
			key:        "title", value: "done",
			values: map[string]any{"title": "done", "inherited": "kept"},
		},
		{
			name:       "alias merge and explicit tag",
			source:     "{日本語: !<tag:yaml.org,2002:str> 001,  base: &base {inherited: kept}, <<: *base, title: 'old, } # value' } # tail",
			wantSource: "{日本語: !<tag:yaml.org,2002:str> 001,  base: &base {inherited: kept}, <<: *base, title: done } # tail",
			key:        "title", value: "done",
			values: map[string]any{"title": "done", "inherited": "kept", "base": map[string]any{"inherited": "kept"}, "日本語": "001"},
		},
		{
			name:       "multiline flow sequence",
			source:     "{title: [don't, {'strange': '], }'},\n  old], # keep },\n  <<: [{inherited: kept}],\n}",
			wantSource: "{title: [\"new, value\"], # keep },\n  <<: [{inherited: kept}],\n}",
			key:        "title", list: []string{"new, value"},
			values: map[string]any{"title": []any{"new, value"}, "inherited": "kept"},
		},
		{
			name:       "insert list with trailing comma",
			source:     "!!map {<<: [{inherited: kept}], # keep }\n}",
			wantSource: "!!map {<<: [{inherited: kept}], # keep }\ntitle: [\"new, value\"]}",
			key:        "title", list: []string{"new, value"}, created: true,
			values: map[string]any{"title": []any{"new, value"}, "inherited": "kept"},
		},
		{
			name:       "implicit null with colon",
			source:     "{title:  ,  other: kept}",
			wantSource: "{title: done  ,  other: kept}",
			key:        "title", value: "done",
			values: map[string]any{"title": "done", "other": "kept"},
		},
		{
			name:       "shorthand key",
			source:     "{'title'  ,  other: kept}",
			wantSource: "{'title': done  ,  other: kept}",
			key:        "title", value: "done",
			values: map[string]any{"title": "done", "other": "kept"},
		},
		{
			name:       "explicit empty value after key ending in colon",
			source:     "{other: kept, title:: }",
			wantSource: "{other: kept, title:: done }",
			key:        "title:", value: "done",
			values: map[string]any{"title:": "done", "other": "kept"},
		},
		{
			name:       "shorthand key ending in colon",
			source:     "{title:, other: kept}",
			wantSource: "{title:: done, other: kept}",
			key:        "title:", value: "done",
			values: map[string]any{"title:": "done", "other": "kept"},
		},
		{
			name:       "comment adjacent to quoted value",
			source:     "{title: 'draft'#comment\n, other: kept}",
			wantSource: "{title: done #comment\n, other: kept}",
			key:        "title", value: "done",
			values: map[string]any{"title": "done", "other": "kept"},
		},
		{
			name:       "plain value ending in colon before comma",
			source:     "{title: foo:,  other: kept}",
			wantSource: "{title: done,  other: kept}",
			key:        "title", value: "done",
			values: map[string]any{"title": "done", "other": "kept"},
		},
		{
			name:       "plain value ending in colon before close",
			source:     "{other: kept, title: foo:}",
			wantSource: "{other: kept, title: done}",
			key:        "title", value: "done",
			values: map[string]any{"title": "done", "other": "kept"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const body = "\n---\n# Body\n[[Target]]\n"
			got, created, err := rewriteFrontmatterValue([]byte("---\n"+tc.source+body), tc.key, tc.value, tc.list)
			if err != nil || created != tc.created {
				t.Fatalf("rewrite = created %v, err %v", created, err)
			}
			if want := "---\n" + tc.wantSource + body; string(got) != want {
				t.Fatalf("rewrite = %q, want %q", got, want)
			}
			lines := strings.Split(string(got), "\n")
			var values map[string]any
			if err := yaml.Unmarshal([]byte(strings.Join(lines[1:linkparse.FrontmatterEnd(lines)], "\n")), &values); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(values, tc.values) {
				t.Fatalf("values = %#v, want %#v", values, tc.values)
			}
		})
	}
}

func TestRewriteFrontmatterRejectsActualMultilineScalar(t *testing.T) {
	for _, source := range []string{
		"\"a: b\": long\n  continuation\n\n# comment\ntitle: A",
		"\"a: b\": \"long\n  # continuation\"\ntitle: A",
		"\"a: b\": 'long\n  continuation'\ntitle: A",
		"{\"a: b\": \"long\n  continuation\", title: A}",
		"{\"a: b\": long\n  continuation, title: A}",
		// Last key: the scan runs to the frontmatter close instead of a next key.
		"title: A\n\"a: b\": long\n  value that wraps\n",
		"title: A\n\"a: b\": \"long\n  # value\"",
	} {
		for _, list := range [][]string{nil, {"new"}} {
			_, _, err := rewriteFrontmatterValue([]byte("---\n"+source+"\n---\n# Body\n"), "a: b", "new", list)
			if err == nil || !strings.Contains(err.Error(), "multi-line") {
				t.Fatalf("source %q, list %v: error = %v, want multi-line", source, list != nil, err)
			}
		}
	}
}

func TestSetWritesFrontmatterValue(t *testing.T) {
	for _, tc := range []struct {
		name        string
		content     string
		key         string
		value       string
		list        []string
		wantCreated bool
		want        string
		wantMeta    string // empty when the written value adds no meta row
	}{
		{
			name:    "update existing key keeps comment",
			content: "---\ntitle: Old\nreviewed: 2026-01-01 # old marker\nstatus: draft\n---\n# A\n",
			key:     "reviewed", value: "2026-07-04",
			want:     "---\ntitle: Old\nreviewed: 2026-07-04 # old marker\nstatus: draft\n---\n# A\n",
			wantMeta: "2026-07-04",
		},
		{
			name:    "update plain scalar containing a quote keeps comment",
			content: "---\ntitle: don't # c\n---\n# A\n",
			key:     "title", value: "new",
			want:     "---\ntitle: new # c\n---\n# A\n",
			wantMeta: "new",
		},
		{
			name:    "update single-quoted scalar containing hash keeps comment",
			content: "---\ntitle: 'a # b' # c\n---\n# A\n",
			key:     "title", value: "new",
			want:     "---\ntitle: new # c\n---\n# A\n",
			wantMeta: "new",
		},
		{
			name:    "update double-quoted scalar containing hash keeps comment",
			content: "---\ntitle: \"a # b\" # c\n---\n# A\n",
			key:     "title", value: "new",
			want:     "---\ntitle: new # c\n---\n# A\n",
			wantMeta: "new",
		},
		{
			name:    "update tagged double-quoted scalar with escaped quote keeps comment",
			content: "---\ntitle: " + `!!str "a \" # b" # c "quoted" # d` + "\n---\n# A\n",
			key:     "title", value: "new",
			want:     "---\ntitle: new # c \"quoted\" # d\n---\n# A\n",
			wantMeta: "new",
		},
		{
			name:    "update tagged single-quoted scalar with doubled quote keeps comment",
			content: "---\ntitle: !!str 'a '' # b' # c\n---\n# A\n",
			key:     "title", value: "new",
			want:     "---\ntitle: new # c\n---\n# A\n",
			wantMeta: "new",
		},
		{
			name:    "update verbatim tagged quoted scalar without comment",
			content: "---\ntitle: !<tag:example.com,2026:a'b> 'a # b'\n---\n# A\n",
			key:     "title", value: "new",
			want:     "---\ntitle: new\n---\n# A\n",
			wantMeta: "new",
		},
		{
			name:    "update tagged plain scalar containing a quote keeps comment",
			content: "---\ntitle: !!str don't # c\n---\n# A\n",
			key:     "title", value: "new",
			want:     "---\ntitle: new # c\n---\n# A\n",
			wantMeta: "new",
		},
		{
			name:    "add missing key before close",
			content: "---\ntitle: Old\n---\n# A\n",
			key:     "reviewed", value: "done", wantCreated: true,
			want:     "---\ntitle: Old\nreviewed: done\n---\n# A\n",
			wantMeta: "done",
		},
		{
			// "---\n---\n" unmarshals to a zero-value yaml.Node rather than an
			// empty mapping; an earlier implementation rejected it as "not a mapping".
			name:    "add key to empty frontmatter",
			content: "---\n---\n# A\n",
			key:     "reviewed", value: "done", wantCreated: true,
			want:     "---\nreviewed: done\n---\n# A\n",
			wantMeta: "done",
		},
		{
			name:    "create frontmatter",
			content: "# A\n",
			key:     "reviewed", value: "done", wantCreated: true,
			want:     "---\nreviewed: done\n---\n# A\n",
			wantMeta: "done",
		},
		{
			name:    "add key to comment-only frontmatter",
			content: "---\n# kept\n\n---\n# A\n",
			key:     "reviewed", value: "done", wantCreated: true,
			want:     "---\n# kept\n\nreviewed: done\n---\n# A\n",
			wantMeta: "done",
		},
		{
			name:    "last key before trailing blank line",
			content: "---\ntitle: A\nstatus: draft\n\n---\n# A\n",
			key:     "status", value: "new",
			want:     "---\ntitle: A\nstatus: new\n\n---\n# A\n",
			wantMeta: "new",
		},
		{
			name:    "last key before trailing comment",
			content: "---\ntitle: A\nstatus: draft\n# note\n---\n# A\n",
			key:     "status", value: "new",
			want:     "---\ntitle: A\nstatus: new\n# note\n---\n# A\n",
			wantMeta: "new",
		},
		{
			name:    "duplicate non-target key",
			content: "---\ntitle: A\nstatus: draft\nstatus: old\n---\n# A\n",
			key:     "title", value: "New",
			want:     "---\ntitle: New\nstatus: draft\nstatus: old\n---\n# A\n",
			wantMeta: "New",
		},
		{
			name:    "list adds empty sequence",
			content: "---\ntitle: A\n---\n# A\n",
			key:     "aliases", list: []string{}, wantCreated: true,
			want: "---\ntitle: A\naliases: []\n---\n# A\n",
		},
		{
			name:    "list replaces flow sequence with quoted hash item",
			content: "---\ntags: ['a # b']\n---\n# A\n",
			key:     "tags", list: []string{"z"},
			want: "---\ntags:\n  - \"z\"\n---\n# A\n",
		},
		{
			name:    "list replaces flow sequence with later quoted hash item",
			content: "---\ntags: [x, \"a # b\"]\n---\n# A\n",
			key:     "tags", list: []string{"z"},
			want: "---\ntags:\n  - \"z\"\n---\n# A\n",
		},
		{
			name:    "list creates frontmatter",
			content: "# A\n",
			key:     "aliases", list: []string{"one"}, wantCreated: true,
			want:     "---\naliases:\n  - \"one\"\n---\n# A\n",
			wantMeta: "one",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			path := filepath.Join(vault, "A.md")
			if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
				t.Fatalf("write A.md: %v", err)
			}
			if _, err := Build(vault); err != nil {
				t.Fatalf("build: %v", err)
			}

			result, err := runMutationSet(t, vault, SetOptions{File: "A.md", Key: tc.key, Value: tc.value, List: tc.list})
			if err != nil {
				t.Fatalf("set: %v", err)
			}
			if result.Created != tc.wantCreated {
				t.Fatalf("Created = %v, want %v", result.Created, tc.wantCreated)
			}
			if got := readTestFile(t, path); got != tc.want {
				t.Fatalf("content =\n%s\nwant =\n%s", got, tc.want)
			}
			if tc.wantMeta != "" {
				if meta := queryMetaForPath(t, dbPath(vault), "A.md"); !hasMeta(meta, tc.key, tc.wantMeta) {
					t.Fatalf("meta missing %s=%s: %+v", tc.key, tc.wantMeta, meta)
				}
			}
		})
	}
}

func TestSetUnregisteredFileError(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("---\ntitle: A\n---\n"), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("---\ntitle: B\n---\n"), 0o644); err != nil {
		t.Fatalf("write B.md: %v", err)
	}

	_, err := runMutationSet(t, vault, SetOptions{File: "B.md", Key: "reviewed", Value: "done"})
	if !errors.Is(err, ErrFileNotRegistered) {
		t.Fatalf("error = %v, want ErrFileNotRegistered", err)
	}
}

func TestSetMissingDiskFileError(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("---\ntitle: A\n---\n"), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.Remove(filepath.Join(vault, "A.md")); err != nil {
		t.Fatalf("remove A.md: %v", err)
	}

	_, err := runMutationSet(t, vault, SetOptions{File: "A.md", Key: "reviewed", Value: "done"})
	if !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("error = %v, want ErrFileNotFound", err)
	}
}

func TestSetRestoresContentPermissionAndMtimeWhenUpdateFails(t *testing.T) {
	vault := t.TempDir()
	path := filepath.Join(vault, "A.md")
	original := "---\ntitle: A\n---\n# A\n"
	originalMtime := time.Date(2026, time.January, 2, 3, 4, 5, 123456789, time.UTC)
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatalf("write A.md: %v", err)
	}
	if err := os.Chtimes(path, originalMtime, originalMtime); err != nil {
		t.Fatalf("set original mtime: %v", err)
	}
	baseline, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat original file: %v", err)
	}
	baselineMode := baseline.Mode().Perm()
	baselineMtime := baseline.ModTime()
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	primaryErr := errors.New("update blocked")
	oldSetUpdate := setUpdate
	setUpdate = func(_ string, _ UpdateOptions, _ *sql.DB, _ *UpdateResult, _ *updateNoteSnapshot, _ ...Locations) (updateIndexWrite, error) {
		got := readTestFile(t, path)
		if !strings.Contains(got, "reviewed: done") {
			t.Fatalf("Update reached before Set wrote new content:\n%s", got)
		}
		if record := requireMutationRecord(t, dbPath(vault)); record.Op != "set" || len(record.Files) != 1 || record.Files[0] != "A.md" {
			t.Fatalf("record while updating index = %+v", record)
		}
		return nil, primaryErr
	}
	t.Cleanup(func() { setUpdate = oldSetUpdate })

	_, err = runMutationSet(t, vault, SetOptions{File: "A.md", Key: "reviewed", Value: "done"})
	if !errors.Is(err, primaryErr) {
		t.Fatalf("error = %v, want to retain primary error", err)
	}
	assertPathAbsent(t, dbPath(vault)+mutationRecordSuffix)
	if got := readTestFile(t, path); got != original {
		t.Fatalf("content after rollback = %q, want %q", got, original)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat after rollback: %v", err)
	}
	if got := info.Mode().Perm(); got != baselineMode {
		t.Errorf("mode after rollback = %o, want baseline %o", got, baselineMode)
	}
	if got := info.ModTime(); !got.Equal(baselineMtime) {
		t.Errorf("mtime after rollback = %s, want baseline %s", got, baselineMtime)
	}
}

func TestSetRollbackPreservesExternalEdit(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "A.md", "old body\n")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	index := dbPath(vault)
	before := mustReadFile(t, index)
	primaryErr := errors.New("update blocked")
	normalUpdate := setUpdate
	t.Cleanup(func() { setUpdate = normalUpdate })
	const edited = "---\nreviewed: done\n---\nold body\nexternal edit\n"
	editedTime := time.Unix(1234567890, 0)
	setUpdate = func(_ string, _ UpdateOptions, _ *sql.DB, _ *UpdateResult, _ *updateNoteSnapshot, _ ...Locations) (updateIndexWrite, error) {
		path := filepath.Join(vault, "A.md")
		if got := readTestFile(t, path); !strings.Contains(got, "reviewed: done") {
			t.Fatalf("body before injected failure = %q", got)
		}
		if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, editedTime, editedTime); err != nil {
			t.Fatal(err)
		}
		return nil, primaryErr
	}

	_, err := runMutationSet(t, vault, SetOptions{File: "A.md", Key: "reviewed", Value: "done"})
	if !errors.Is(err, primaryErr) {
		t.Fatalf("set error = %v", err)
	}
	assertRollbackFailureReported(t, err, primaryErr.Error(), "could not restore A.md: file changed before rollback")
	if got := readVaultFile(t, vault, "A.md"); got != edited {
		t.Fatalf("body after rollback = %q", got)
	}
	info, err := os.Stat(filepath.Join(vault, "A.md"))
	if err != nil || info.Mode().Perm() != 0o600 || !info.ModTime().Equal(editedTime) {
		t.Fatalf("external edit attributes after rollback = %v, %v", info, err)
	}
	if got := mustReadFile(t, index); !slices.Equal(got, before) {
		t.Fatal("failed set changed the index")
	}
	if record := requireMutationRecord(t, index); record.Op != "set" {
		t.Fatalf("failed set record = %+v", record)
	}
}

func TestSetReportsRestoreMtimeFailure(t *testing.T) {
	vault := t.TempDir()
	path := filepath.Join(vault, "A.md")
	original := "---\ntitle: A\n---\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatalf("write A.md: %v", err)
	}
	baseline, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat original file: %v", err)
	}
	baselineMode := baseline.Mode().Perm()
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	primaryErr := errors.New("update blocked")
	oldSetUpdate := setUpdate
	setUpdate = func(_ string, _ UpdateOptions, _ *sql.DB, _ *UpdateResult, _ *updateNoteSnapshot, _ ...Locations) (updateIndexWrite, error) {
		if got := readTestFile(t, path); !strings.Contains(got, "reviewed: done") {
			t.Fatalf("Update reached before Set wrote new content:\n%s", got)
		}
		return nil, primaryErr
	}
	t.Cleanup(func() { setUpdate = oldSetUpdate })
	oldSetChtimes := mutation.TestHooks.SetTimes
	mutation.TestHooks.SetTimes = func(disk.Path, time.Time, time.Time) error {
		return errors.New("restore mtime blocked")
	}
	t.Cleanup(func() { mutation.TestHooks.SetTimes = oldSetChtimes })

	_, err = runMutationSet(t, vault, SetOptions{File: "A.md", Key: "reviewed", Value: "done"})
	if !errors.Is(err, primaryErr) {
		t.Fatalf("error = %v, want to retain primary error", err)
	}
	assertRollbackFailureReported(t, err, "update blocked", "restore mtime blocked")
	if !strings.Contains(err.Error(), "could not restore modification time for A.md") {
		t.Fatalf("error missing mtime restore detail:\n%s", err)
	}
	if got := readTestFile(t, path); got != original {
		t.Fatalf("content after failed mtime restore = %q, want %q", got, original)
	}
	info, statErr := os.Stat(path)
	if statErr != nil {
		t.Fatalf("stat after failed mtime restore: %v", statErr)
	}
	if got := info.Mode().Perm(); got != baselineMode {
		t.Errorf("mode after failed mtime restore = %o, want baseline %o", got, baselineMode)
	}
}

// TestSetQuotesValuesWithYAMLIndicatorPrefix guards a regression where a
// value starting with a YAML plain-scalar indicator (e.g. "- ", "[", "*")
// was written unquoted. "probe: - leading dash" reparses as a YAML block
// sequence entry, corrupting the frontmatter block for every key that
// follows on subsequent parses (including the next Set/Update/Build call).
func TestSetQuotesValuesWithYAMLIndicatorPrefix(t *testing.T) {
	vault := t.TempDir()
	content := "---\ntitle: Old\n---\n# A\n"
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte(content), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	cases := []struct {
		name  string
		value string
	}{
		{"leading dash", "- leading dash"},
		{"leading bracket", "[bracket"},
		{"leading anchor", "*anchor"},
		{"leading ampersand", "&anchor2"},
		{"leading bang", "!tag"},
		{"leading fold", ">fold"},
		{"leading literal", "|literal"},
		{"leading double quote", `"quoted start`},
		{"leading single quote", "'single start"},
		{"colon space inside", "colon: inside"},
		{"trailing colon", "trailing colon:"},
		{"space hash", "has # hash"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := runMutationSet(t, vault, SetOptions{File: "A.md", Key: "probe", Value: tc.value}); err != nil {
				t.Fatalf("set: %v", err)
			}
			meta := queryMetaForPath(t, dbPath(vault), "A.md")
			if !hasMeta(meta, "probe", tc.value) {
				t.Fatalf("meta missing probe=%q: %+v", tc.value, meta)
			}
			// A corrupted frontmatter block would make this subsequent parse
			// fail (or silently drop keys), which is exactly what the bug did.
			if _, err := Build(vault); err != nil {
				t.Fatalf("build after set(%q): %v (frontmatter likely corrupted)", tc.value, err)
			}
		})
	}
}

func TestSetRejectsUnsupportedFrontmatterWithoutChangingFileOrIndex(t *testing.T) {
	const anchored = "---\nstatus: &state draft\ncopy: *state\ntags: [kept]\n---\n# Body\n[[Target]]\n"
	for _, tc := range []struct {
		name    string
		content string
		key     string
		list    []string
		wantErr string
	}{
		{name: "scalar write to sequence", content: "---\naliases:\n  - one\n  - two\n---\n# A\n", key: "aliases", wantErr: "sequence value"},
		{name: "multi-line plain scalar", content: "---\ntitle: This is a long\n  title that wraps\nstatus: draft\n---\n# A\n", key: "title", list: []string{"New"}, wantErr: "multi-line"},
		{name: "duplicate target key", content: "---\ntitle: A\ntitle: B\nstatus: draft\n---\n# A\n", key: "title", wantErr: "duplicate"},
		{name: "block merge key", content: "---\n<<:\n  - {inherited: kept}\nstatus: draft\n---\n# A\n", key: "<<", list: []string{"done"}, wantErr: "YAML merge key"},
		{name: "flow merge key", content: "---\n{<<: [{inherited: kept}], status: draft}\n---\n# A\n", key: "<<", list: []string{"done"}, wantErr: "YAML merge key"},
		{name: "indented scalar replacement", content: "---\n  title: A\n  status: draft\n---\n# A\n", key: "title", wantErr: "set candidate"},
		{name: "indented list replacement", content: "---\n  title: A\n  status: draft\n---\n# A\n", key: "title", list: []string{"done"}, wantErr: "set candidate"},
		{name: "indented key insertion", content: "---\n  title: A\n  status: draft\n---\n# A\n", key: "new", wantErr: "set candidate"},
		{name: "explicit null document", content: "---\nnull\n---\n# A\n", key: "status", wantErr: "must be a mapping"},
		{name: "tilde document", content: "---\n~ # marker\n---\n# A\n", key: "status", list: []string{"done"}, wantErr: "must be a mapping"},
		{name: "flow mapping with second YAML document", content: "---\n{status: old, other: kept}\n--- # second YAML document\nreviewed: approved\n---\n# Body\n", key: "status", wantErr: "single YAML document"},
		{name: "flow mapping with invalid trailing YAML", content: "---\n{status: old, other: kept}\n...\nreviewed: [approved\n---\n# Body\n", key: "status", wantErr: "invalid frontmatter source"},
		{name: "anchored scalar", content: anchored, key: "status", wantErr: "unsupported"},
		{name: "anchored scalar to list", content: anchored, key: "status", list: []string{"done"}, wantErr: "unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			path := filepath.Join(vault, "A.md")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			mtime := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
			if err := os.Chtimes(path, mtime, mtime); err != nil {
				t.Fatal(err)
			}
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			beforeInfo, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			beforeDB := readTestFile(t, dbPath(vault))
			_, err = runMutationSet(t, vault, SetOptions{File: "A.md", Key: tc.key, Value: "done", List: tc.list})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want %s", err, tc.wantErr)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := readTestFile(t, path); got != tc.content || info.Mode() != beforeInfo.Mode() || !info.ModTime().Equal(beforeInfo.ModTime()) {
				t.Fatalf("file changed on rejection: %q, mode %v, mtime %v", got, info.Mode(), info.ModTime())
			}
			if afterDB := readTestFile(t, dbPath(vault)); afterDB != beforeDB {
				t.Fatal("index changed on rejection")
			}
			if _, err := os.Lstat(dbPath(vault) + mutationRecordSuffix); !os.IsNotExist(err) {
				t.Fatalf("mutation record after rejection: %v", err)
			}
			for _, pattern := range []string{
				filepath.Join(vault, ".mdhop-set-*"),
				dbPath(vault) + mutationRecordSuffix + ".tmp-*",
			} {
				if leftovers, err := filepath.Glob(pattern); err != nil || len(leftovers) != 0 {
					t.Fatalf("temporary files after rejection: %v, %v", leftovers, err)
				}
			}
		})
	}
}

func TestSetRejectsCandidatesWithDifferentYAMLMeaning(t *testing.T) {
	const source = "---\nfirst: 'kept'\nstatus: draft\nduplicate: one\nduplicate: two\n---"
	original, err := linkparse.ParseFrontmatterMapping(strings.Split(source, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(source, "status: draft", "status: done", 1)
	for _, tc := range []struct {
		name      string
		candidate string
		list      []string
		wantErr   string
	}{
		{name: "changed value", candidate: strings.Replace(source, "status: draft", "status: wrong", 1), wantErr: "requested value"},
		{name: "missing target", candidate: strings.Replace(source, "status: draft\n", "", 1), wantErr: "requested value"},
		{name: "duplicate target", candidate: strings.Replace(source, "status: draft", "status: done\nstatus: done", 1), wantErr: "requested value"},
		{name: "wrong list type", candidate: strings.Replace(source, "status: draft", "status: [123, '']", 1), list: []string{"123", ""}, wantErr: "requested value"},
		{name: "wrong list order", candidate: strings.Replace(source, "status: draft", "status: ['', one, one]", 1), list: []string{"one", "", "one"}, wantErr: "requested value"},
		{name: "wrong list length", candidate: strings.Replace(source, "status: draft", "status: [one, '']", 1), list: []string{"one", "", "one"}, wantErr: "requested value"},
		{name: "lost duplicate", candidate: strings.Replace(updated, "duplicate: one\n", "", 1), wantErr: "other than"},
		{name: "different duplicate order", candidate: strings.Replace(updated, "duplicate: one\nduplicate: two", "duplicate: two\nduplicate: one", 1), wantErr: "other than"},
		{name: "different non-target value", candidate: strings.Replace(updated, "'kept'", "'changed'", 1), wantErr: "other than"},
		{name: "added unrelated key", candidate: strings.Replace(updated, "first: 'kept'\n", "first: 'kept'\nextra: new\n", 1), wantErr: "other than"},
		{name: "second document", candidate: strings.TrimSuffix(updated, "---") + "--- # second YAML document\nreviewed: approved\n---", wantErr: "single YAML document"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateSetFrontmatter(original, []byte(tc.candidate), "status", "done", tc.list)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("candidate error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestSetListWithCRLFFrontmatter(t *testing.T) {
	vault := t.TempDir()
	path := filepath.Join(vault, "A.md")
	const prefix = "---\r\nrelated: \"[[Target]]\"\r\ntitle: A\r\n"
	const suffix = "status: draft\r\n---\r\n# Body\r\n"
	buildTestWrite(t, vault, "A.md", prefix+"aliases: [old] # retained\r\n"+suffix)
	buildTestWrite(t, vault, "Target.md", "# Target\r\n")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	before := queryEdges(t, dbPath(vault), "A.md")
	if len(before) != 1 || before[0].rawLink != "[[Target]]" || before[0].lineStart != 2 {
		t.Fatalf("original links = %+v", before)
	}
	result, err := runMutationSet(t, vault, SetOptions{File: "A.md", Key: "aliases", List: []string{"one", "", "one"}})
	if err != nil || result.Created {
		t.Fatalf("set = %+v, %v", result, err)
	}
	want := prefix + "aliases: # retained\r\n  - \"one\"\n  - \"\"\n  - \"one\"\n" + suffix
	if got := readTestFile(t, path); got != want {
		t.Fatalf("content = %q, want %q", got, want)
	}
	if got := queryEdges(t, dbPath(vault), "A.md"); !reflect.DeepEqual(got, before) {
		t.Fatalf("updated links = %+v, want %+v", got, before)
	}
	if meta := queryMetaForPath(t, dbPath(vault), "A.md"); metaCount(meta, "aliases", "one") != 2 || hasMeta(meta, "aliases", "old") || !hasMeta(meta, "status", "draft") {
		t.Fatalf("updated metadata = %+v", meta)
	}
}

func TestSetListReplacesScalarAndSequencesAndRefreshesIndex(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "scalar",
			content: "---\ntitle: A\naliases: old # retained\nstatus: draft\n---\n# A\n",
			want:    "---\ntitle: A\naliases: # retained\n  - \"one\"\n  - \"\"\n  - \"one\"\nstatus: draft\n---\n# A\n",
		},
		{
			name:    "block sequence",
			content: "---\ntitle: A\naliases: # retained\n  - old\n  - older\nstatus: draft\n---\n# A\n",
			want:    "---\ntitle: A\naliases: # retained\n  - \"one\"\n  - \"\"\n  - \"one\"\nstatus: draft\n---\n# A\n",
		},
		{
			name:    "flow sequence",
			content: "---\ntitle: A\naliases: [old, older] # retained\nstatus: draft\n---\n# A\n",
			want:    "---\ntitle: A\naliases: # retained\n  - \"one\"\n  - \"\"\n  - \"one\"\nstatus: draft\n---\n# A\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			path := filepath.Join(vault, "A.md")
			if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
				t.Fatalf("write A.md: %v", err)
			}
			if _, err := Build(vault); err != nil {
				t.Fatalf("build: %v", err)
			}

			result, err := runMutationSet(t, vault, SetOptions{File: "A.md", Key: "aliases", List: []string{"one", "", "one"}})
			if err != nil {
				t.Fatalf("set list: %v", err)
			}
			if result.Created || !slices.Equal(result.List, []string{"one", "", "one"}) {
				t.Fatalf("result = %+v, want existing list result", result)
			}
			if got := readTestFile(t, path); got != tc.want {
				t.Fatalf("content =\n%s\nwant =\n%s", got, tc.want)
			}
			meta := queryMetaForPath(t, dbPath(vault), "A.md")
			if metaCount(meta, "aliases", "one") != 2 {
				t.Fatalf("list metadata = %+v, want duplicate entries", meta)
			}
		})
	}
}

func TestSetListReplacesMultilineSequenceItemsAndRefreshesIndex(t *testing.T) {
	vault := t.TempDir()
	path := filepath.Join(vault, "A.md")
	content := "---\ntitle: A\naliases:\n  - |\n    obsolete literal\n    continuation\n  - >\n    obsolete folded\n    continuation\n  - \"obsolete quoted\n    continuation\"\n  - 'obsolete single\n    continuation'\n  - obsolete plain\n    continuation\n\n  # independent comment\n\nstatus: draft\n---\nbody\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if meta := queryMetaForPath(t, dbPath(vault), "A.md"); !hasMeta(meta, "aliases", "obsolete quoted continuation") {
		t.Fatalf("old list metadata missing before set: %+v", meta)
	}

	if _, err := runMutationSet(t, vault, SetOptions{File: "A.md", Key: "aliases", List: []string{"new"}}); err != nil {
		t.Fatalf("set list: %v", err)
	}
	want := "---\ntitle: A\naliases:\n  - \"new\"\n\n  # independent comment\n\nstatus: draft\n---\nbody\n"
	if got := readTestFile(t, path); got != want {
		t.Fatalf("content =\n%s\nwant =\n%s", got, want)
	}
	meta := queryMetaForPath(t, dbPath(vault), "A.md")
	if hasMeta(meta, "aliases", "obsolete quoted continuation") {
		t.Fatalf("old list metadata remains: %+v", meta)
	}
	if !hasMeta(meta, "aliases", "new") {
		t.Fatalf("new list metadata missing: %+v", meta)
	}
}

func TestSetListReplacesParsedFlowSequences(t *testing.T) {
	for _, source := range []string{
		"[don't,\n  old\n]",
		"[say\"hello,\n  old\n]",
		"[don't, # retained\n  old\n]",
		"[\"quoted ]\", # ignored ]\n  ['nested', old],\n  {key: old}\n]",
		"!!seq [don't,\n  old\n]",
		"# retained\n  [old, older]",
	} {
		t.Run(source, func(t *testing.T) {
			const prefix = "---\ntitle: A\n"
			const suffix = "\n\n# independent comment\n\nstatus: draft\ntags: [kept]\n---\n# Body\n[[Target]] #bodytag\n"
			content := prefix + "aliases: " + source + suffix
			lines := strings.Split(content, "\n")
			var values map[string]any
			if err := yaml.Unmarshal([]byte(strings.Join(lines[1:linkparse.FrontmatterEnd(lines)], "\n")), &values); err != nil {
				t.Fatalf("original YAML: %v", err)
			}
			vault := t.TempDir()
			path := filepath.Join(vault, "A.md")
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			before, err := Inspect(vault, "A.md", InspectOptions{})
			if err != nil {
				t.Fatal(err)
			}
			beforeEdges := queryEdges(t, dbPath(vault), "A.md")
			if _, err := runMutationSet(t, vault, SetOptions{File: "A.md", Key: "aliases", List: []string{"new"}}); err != nil {
				t.Fatalf("set list: %v", err)
			}
			got := readTestFile(t, path)
			comment := ""
			if strings.Contains(source, "# ignored ]") {
				comment = " # ignored ]"
			}
			if strings.Contains(source, "# retained") {
				comment = " # retained"
			}
			want := prefix + "aliases:" + comment + "\n  - \"new\"" + suffix
			if got != want {
				t.Fatalf("content = %q, want %q", got, want)
			}
			lines = strings.Split(got, "\n")
			values = nil
			if err := yaml.Unmarshal([]byte(strings.Join(lines[1:linkparse.FrontmatterEnd(lines)], "\n")), &values); err != nil {
				t.Fatalf("rewritten YAML: %v", err)
			}
			if !reflect.DeepEqual(values["aliases"], []any{"new"}) {
				t.Fatalf("aliases = %#v", values["aliases"])
			}
			after, err := Inspect(vault, "A.md", InspectOptions{})
			if err != nil {
				t.Fatal(err)
			}
			before.Meta["aliases"] = []string{"new"}
			if !reflect.DeepEqual(after.Meta, before.Meta) || !reflect.DeepEqual(after.Tags, before.Tags) {
				t.Fatalf("index = %+v, want meta %v and tags %v", after, before.Meta, before.Tags)
			}
			afterEdges := queryEdges(t, dbPath(vault), "A.md")
			for i := range beforeEdges {
				beforeEdges[i].lineStart, beforeEdges[i].lineEnd = 0, 0
			}
			for i := range afterEdges {
				afterEdges[i].lineStart, afterEdges[i].lineEnd = 0, 0
			}
			if !reflect.DeepEqual(afterEdges, beforeEdges) {
				t.Fatalf("links changed: %+v, want %+v", afterEdges, beforeEdges)
			}
		})
	}
}

func TestSetListWritesExplicitYAMLStrings(t *testing.T) {
	values := []string{"2026-01-02", "true", "123", "", "plain"}
	content := "---\ntitle: A\n---\n"
	got, _, err := rewriteFrontmatterValue([]byte(content), "aliases", "", values)
	if err != nil {
		t.Fatalf("rewrite frontmatter: %v", err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(got[4:len(got)-4], &doc); err != nil {
		t.Fatalf("parse written YAML: %v", err)
	}
	mapping := doc.Content[0]
	sequence := mapping.Content[3]
	if sequence.Kind != yaml.SequenceNode || len(sequence.Content) != len(values) {
		t.Fatalf("sequence = %#v, want %d items", sequence, len(values))
	}
	for i, item := range sequence.Content {
		if item.Tag != "!!str" || item.Value != values[i] {
			t.Errorf("item %d = tag %q value %q, want !!str %q", i, item.Tag, item.Value, values[i])
		}
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

func hasMeta(rows []MetaRow, key, value string) bool {
	for _, row := range rows {
		if row.Key == key && row.Value == value {
			return true
		}
	}
	return false
}

func metaCount(rows []MetaRow, key, value string) int {
	count := 0
	for _, row := range rows {
		if row.Key == key && row.Value == value {
			count++
		}
	}
	return count
}

func TestRewriteFrontmatterRejectsAnchorAndAliasEdits(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
		key  string
		list []string
	}{
		{name: "shared scalar", yaml: "status: &state draft\ncopy: *state", key: "status"},
		{name: "shared scalar to list", yaml: "status: &state draft\ncopy: *state", key: "status", list: []string{"done"}},
		{name: "flow mapping", yaml: "{status: &state draft, copy: *state}", key: "status"},
		{name: "sequence anchor", yaml: "status: &state [draft]\ncopy: *state", key: "status", list: []string{"done"}},
		{name: "sequence descendant", yaml: "status:\n  - &state draft\ncopy: *state", key: "status", list: []string{"done"}},
		{name: "nested descendant", yaml: "status: [{nested: &state draft}]\ncopy: *state", key: "status", list: []string{"done"}},
		{name: "key anchor", yaml: "&state status: draft\ncopy: *state", key: "status"},
		{name: "flow key anchor", yaml: "{&state status: draft, copy: *state}", key: "status"},
		{name: "redefined anchor", yaml: "first: &state old\nstatus: &state draft\ncopy: *state", key: "status"},
		{name: "alias value", yaml: "first: &state draft\nstatus: *state", key: "status"},
		{name: "alias sequence item", yaml: "first: &state draft\nstatus: [*state]", key: "status", list: []string{"done"}},
		{name: "root anchor update", yaml: "&root {status: draft, copy: *root}", key: "status"},
		{name: "root anchor insert", yaml: "&root {title: A}", key: "status"},
		{name: "alias key", yaml: "name: &name status\n*name : draft", key: "status"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := []byte("---\n" + tc.yaml + "\n---\n# Body\n")
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte(tc.yaml), &doc); err != nil {
				t.Fatalf("fixture must be valid YAML: %v", err)
			}
			got, created, err := rewriteFrontmatterValue(content, tc.key, "done", tc.list)
			if err == nil || !strings.Contains(err.Error(), "unsupported") || got != nil || created {
				t.Fatalf("rewrite = %q, created %v, error %v; want unsupported without content", got, created, err)
			}
		})
	}
}

func TestSetPreservesIndependentAnchorsAndAliases(t *testing.T) {
	for _, flow := range []bool{false, true} {
		for _, create := range []bool{false, true} {
			t.Run(fmt.Sprintf("flow=%v/create=%v", flow, create), func(t *testing.T) {
				source := "shared: &state draft\ncopy: *state\ntags: [kept]"
				if flow {
					source = "{shared: &state draft, copy: *state, tags: [kept]"
				}
				if !create {
					if flow {
						source += ", status: old"
					} else {
						source += "\nstatus: old"
					}
				}
				if flow {
					source += "} # retained"
				} else {
					source += " # retained"
				}
				vault := t.TempDir()
				path := filepath.Join(vault, "A.md")
				if err := os.WriteFile(path, []byte("---\n"+source+"\n---\n# Body\n[[Target]]\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if _, err := Build(vault); err != nil {
					t.Fatal(err)
				}
				before, err := Inspect(vault, "A.md", InspectOptions{})
				if err != nil {
					t.Fatal(err)
				}
				beforeEdges := queryEdges(t, dbPath(vault), "A.md")
				var list []string
				var wantStatus any = "done"
				if create {
					list = []string{"done"}
					wantStatus = []any{"done"}
				}
				result, err := runMutationSet(t, vault, SetOptions{File: "A.md", Key: "status", Value: "done", List: list})
				if err != nil || result.Created != create {
					t.Fatalf("set = %+v, %v", result, err)
				}
				got := readTestFile(t, path)
				lines := strings.Split(got, "\n")
				var values map[string]any
				if err := yaml.Unmarshal([]byte(strings.Join(lines[1:linkparse.FrontmatterEnd(lines)], "\n")), &values); err != nil {
					t.Fatalf("rewritten YAML: %v", err)
				}
				want := map[string]any{"shared": "draft", "copy": "draft", "tags": []any{"kept"}, "status": wantStatus}
				if !reflect.DeepEqual(values, want) || !strings.Contains(got, "# retained") || !strings.HasSuffix(got, "---\n# Body\n[[Target]]\n") {
					t.Fatalf("changed unrelated YAML, comment, or body: %s; values %#v", got, values)
				}
				after, err := Inspect(vault, "A.md", InspectOptions{})
				if err != nil {
					t.Fatal(err)
				}
				afterEdges := queryEdges(t, dbPath(vault), "A.md")
				// Inserting a key shifts indexed source lines; link meanings stay fixed.
				for i := range beforeEdges {
					beforeEdges[i].lineStart, beforeEdges[i].lineEnd = 0, 0
				}
				for i := range afterEdges {
					afterEdges[i].lineStart, afterEdges[i].lineEnd = 0, 0
				}
				if !reflect.DeepEqual(afterEdges, beforeEdges) {
					t.Fatalf("links changed: %+v, want %+v", afterEdges, beforeEdges)
				}
				before.Meta["status"] = []string{"done"}
				if !reflect.DeepEqual(after.Meta, before.Meta) || !reflect.DeepEqual(after.Tags, before.Tags) {
					t.Fatalf("index = %+v, want meta %v and tags %v", after, before.Meta, before.Tags)
				}
			})
		}
	}
}

func TestSetRejectsRetargetBeforePublish(t *testing.T) {
	vault, alias, source, other, index := setSymlinkTestVault(t)
	before := mustReadFile(t, index)
	retargeted := false
	const external = "External save before publication\n"
	beforeRewriteRead(t, func(string) error {
		if retargeted {
			return nil
		}
		entries, err := filepath.Glob(filepath.Join(filepath.Dir(source), ".mdhop-set-*"))
		if err != nil || len(entries) == 0 {
			return err
		}
		requireMutationRecord(t, index)
		retargetSetTestLink(t, alias, other)
		if err := os.WriteFile(source, []byte(external), 0o600); err != nil {
			t.Fatal(err)
		}
		retargeted = true
		return nil
	})

	_, err := runMutationSet(t, vault, SetOptions{File: "Note.md", Key: "status", Value: "ready"}, Locations{DBPath: index})
	if err == nil || !retargeted {
		t.Fatalf("set returned %v, retargeted=%t", err, retargeted)
	}
	if got := readTestFile(t, source); got != external {
		t.Fatalf("original target after failed set = %q, want external save %q", got, external)
	}
	if got := readTestFile(t, alias); got != "Original body\n" {
		t.Fatalf("new target after failed set = %q", got)
	}
	if !slices.Equal(before, mustReadFile(t, index)) {
		t.Fatal("failed set changed the index")
	}
	assertPathAbsent(t, index+mutationRecordSuffix)
	assertNoSetTempFiles(t, filepath.Dir(source))
}

func setSymlinkTestVault(t *testing.T) (vault, alias, source, other, index string) {
	t.Helper()
	vault = t.TempDir()
	outside := t.TempDir()
	index = filepath.Join(outside, "index.sqlite")
	source = filepath.Join(outside, "Original.md")
	other = filepath.Join(outside, "Other.md")
	for _, target := range []string{source, other} {
		if err := os.WriteFile(target, []byte("Original body\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	alias = filepath.Join(vault, "Note.md")
	if err := os.Symlink(source, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault, Locations{DBPath: index}); err != nil {
		t.Fatal(err)
	}
	return vault, alias, source, other, index
}

func retargetSetTestLink(t *testing.T, alias, target string) {
	t.Helper()
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, alias); err != nil {
		t.Fatal(err)
	}
}

func assertNoSetTempFiles(t *testing.T, dir string) {
	t.Helper()
	if entries, err := filepath.Glob(filepath.Join(dir, ".mdhop-set-*")); err != nil || len(entries) != 0 {
		t.Fatalf("set staging files in %s = %v, error %v", dir, entries, err)
	}
}

func TestSetRollsBackPublishedTargetAfterRetarget(t *testing.T) {
	for _, external := range []bool{false, true} {
		t.Run(fmt.Sprintf("external-edit-%t", external), func(t *testing.T) {
			vault, alias, source, other, index := setSymlinkTestVault(t)
			before := mustReadFile(t, index)
			const original = "Original body\n"
			const candidate = "---\nstatus: ready\n---\nOriginal body\n"
			const externalBody = "External save after publication\n"
			normalUpdate := setUpdate
			t.Cleanup(func() { setUpdate = normalUpdate })
			setUpdate = func(vault string, opts UpdateOptions, db *sql.DB, result *UpdateResult, snapshot *updateNoteSnapshot, locations ...Locations) (updateIndexWrite, error) {
				requireMutationRecord(t, index)
				if got := readTestFile(t, source); got != candidate {
					t.Fatalf("published file = %q, want %q", got, candidate)
				}
				if err := os.WriteFile(other, []byte(candidate), 0o600); err != nil {
					t.Fatal(err)
				}
				retargetSetTestLink(t, alias, other)
				if external {
					if err := os.WriteFile(source, []byte(externalBody), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				return normalUpdate(vault, opts, db, result, snapshot, locations...)
			}

			_, err := runMutationSet(t, vault, SetOptions{File: "Note.md", Key: "status", Value: "ready"}, Locations{DBPath: index})
			if err == nil {
				t.Fatal("set committed after the logical path stopped naming the published file")
			}
			want := original
			if external {
				want = externalBody
				var rollback *mutation.FailedMutationRollback
				if !errors.As(err, &rollback) {
					t.Fatalf("set error = %v, want a rollback failure", err)
				}
				if record := requireMutationRecord(t, index); record.Op != "set" || !slices.Equal(record.Files, []string{"Note.md"}) {
					t.Fatalf("retained interruption record = %+v", record)
				}
				if _, err := runMutationSet(t, vault, SetOptions{File: "Note.md", Key: "status", Value: "retry"}, Locations{DBPath: index}); err == nil {
					t.Fatal("set retried despite an unresolved interruption")
				} else {
					var interrupted *InterruptedMutation
					if !errors.As(err, &interrupted) {
						t.Fatalf("retry error = %v, want an interrupted mutation", err)
					}
				}
			} else {
				assertPathAbsent(t, index+mutationRecordSuffix)
			}
			if got := readTestFile(t, source); got != want {
				t.Fatalf("published target after rollback = %q, want %q", got, want)
			}
			if got := readTestFile(t, alias); got != candidate {
				t.Fatalf("retargeted file after rollback = %q, want unchanged %q", got, candidate)
			}
			if !slices.Equal(before, mustReadFile(t, index)) {
				t.Fatal("failed set changed the index")
			}
			assertNoSetTempFiles(t, filepath.Dir(source))
		})
	}
}

func TestSetRejectsMultipleHardLinks(t *testing.T) {
	vault := t.TempDir()
	const original = "---\nstatus: draft\n---\nA\n"
	buildTestWrite(t, vault, "A.md", original)
	path := filepath.Join(vault, "A.md")
	linked := filepath.Join(vault, "Linked.md")
	if err := os.Link(path, linked); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(vault, "Alias.md")
	if err := os.Symlink(path, symlink); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(t.TempDir(), "index.sqlite")
	location := Locations{DBPath: index}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	before := mustReadFile(t, index)
	initial, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, note := range []string{"A.md", "Alias.md"} {
		_, err := runMutationSet(t, vault, SetOptions{File: note, Key: "status", Value: "ready"}, location)
		if !errors.Is(err, mutation.ErrSetHardlinked) {
			t.Fatalf("set %s = %v, want explicit hard-link rejection", note, err)
		}
	}
	for _, name := range []string{path, linked, symlink} {
		info, err := os.Stat(name)
		if err != nil || !os.SameFile(initial, info) || readTestFile(t, name) != original {
			t.Fatalf("set altered linked note %s, stat error %v", name, err)
		}
	}
	if !slices.Equal(before, mustReadFile(t, index)) {
		t.Fatal("refused set changed the index")
	}
	assertPathAbsent(t, index+mutationRecordSuffix)
	assertNoSetTempFiles(t, vault)
}

func TestNearestSetRollsBackIfSharedAliasRetargetsBeforeCommit(t *testing.T) {
	vault, indexes := t.TempDir(), t.TempDir()
	location := Locations{DBPath: filepath.Join(indexes, "index.sqlite")}
	const original = "---\nstate: old\n---\n"
	buildTestWrite(t, vault, "Note.md", original)
	buildTestWrite(t, vault, "Other.md", "independent\n")
	alias := filepath.Join(vault, "Alias.md")
	if err := os.Symlink("Note.md", alias); err != nil {
		t.Fatal(err)
	}
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
		t.Fatal(err)
	}
	before := mustReadFile(t, location.DBPath)
	prepare := setUpdate
	t.Cleanup(func() { setUpdate = prepare })
	setUpdate = func(vault string, opts UpdateOptions, db *sql.DB, result *UpdateResult, snapshot *updateNoteSnapshot, locations ...Locations) (updateIndexWrite, error) {
		write, err := prepare(vault, opts, db, result, snapshot, locations...)
		if err != nil {
			return nil, err
		}
		return func(tx *sql.Tx) error {
			if err := write(tx); err != nil {
				return err
			}
			retargetSetTestLink(t, alias, "Other.md")
			return nil
		}, nil
	}

	_, err := runMutationSet(t, vault, SetOptions{File: "Note.md", Key: "state", Value: "new"}, location)
	var conflict *mutation.ForwardRewriteConflict
	if !errors.As(err, &conflict) || !strings.HasSuffix(conflict.Path, "Alias.md") {
		t.Fatalf("set error = %v, want an alias conflict", err)
	}
	if got := string(mustReadFile(t, filepath.Join(vault, "Note.md"))); got != original {
		t.Fatalf("set did not restore the original note: %q", got)
	}
	if target, err := os.Readlink(alias); err != nil || target != "Other.md" {
		t.Fatalf("set did not preserve the external alias change: %q, %v", target, err)
	}
	if !bytes.Equal(mustReadFile(t, location.DBPath), before) {
		t.Fatal("set published changes before checking its affected alias")
	}
	assertPathAbsent(t, location.DBPath+mutationRecordSuffix)
}
