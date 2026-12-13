package core

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func setupSearchVault(t *testing.T) string {
	t.Helper()
	vault := copyVaultForQuery(t, "vault_query_where")
	buildForQuery(t, vault)
	return vault
}

func searchVaultConfig(t *testing.T, vault string) MetaConfig {
	t.Helper()
	cfg, err := LoadConfig(vault)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	return cfg.Meta
}

func searchPaths(items []SearchResultItem) []string {
	paths := make([]string, len(items))
	for i, item := range items {
		paths[i] = item.Node.Path
	}
	return paths
}

func TestSearch_AllNotes(t *testing.T) {
	vault := setupSearchVault(t)

	result, err := Search(vault, SearchOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Total != 5 {
		t.Errorf("total = %d, want 5", result.Total)
	}
	if len(result.Items) != 5 {
		t.Fatalf("items = %d, want 5", len(result.Items))
	}

	wantPaths := []string{"A.md", "B.md", "C.md", "D.md", "E.md"}
	for i, want := range wantPaths {
		got := result.Items[i].Node.Path
		if got != want {
			t.Errorf("items[%d].path = %q, want %q", i, got, want)
		}
		if result.Items[i].Node.Type != linkmodel.NodeTypeNote {
			t.Errorf("items[%d].type = %q, want %q", i, result.Items[i].Node.Type, "note")
		}
		if !result.Items[i].Node.Exists {
			t.Errorf("items[%d].exists = false, want true", i)
		}
	}

	for i, item := range result.Items {
		if item.Meta != nil {
			t.Errorf("items[%d].meta should be nil when not requested", i)
		}
		if item.Head != nil {
			t.Errorf("items[%d].head should be nil when not requested", i)
		}
	}
}

func TestSearch_WhereEq(t *testing.T) {
	vault := setupSearchVault(t)
	meta := searchVaultConfig(t, vault)

	wc, err := ParseWhere([]string{"status=active"}, meta)
	if err != nil {
		t.Fatalf("parse where: %v", err)
	}

	result, err := Search(vault, SearchOptions{Where: wc})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Total != 3 {
		t.Errorf("total = %d, want 3", result.Total)
	}
	paths := searchPaths(result.Items)
	want := []string{"A.md", "B.md", "E.md"}
	for i, w := range want {
		if i >= len(paths) || paths[i] != w {
			t.Errorf("paths = %v, want %v", paths, want)
			break
		}
	}
}

func TestSearch_WhereEqualityDistinguishesValueTypes(t *testing.T) {
	vault := t.TempDir()
	today := time.Now().Format("2006-01-02")
	writeInterpretationFiles(t, vault, map[string]string{
		"mdhop.toml": "[meta.types]\nrank = { ordered = ['low', 'high'] }\n",
		"Checked.md": "---\nchecked: '" + today + "'\n---\n",
		"Unknown.md": "---\nrank: '00000'\n---\n",
		"Low.md":     "---\nrank: low\n---\n",
	})
	buildForQuery(t, vault)
	meta := searchVaultConfig(t, vault)

	for _, tt := range []struct {
		expr string
		want []string
	}{
		{"checked=today", nil},
		{"checked!=today", []string{"Checked.md"}},
		{"rank=low", []string{"Low.md"}},
		{"rank!=low", []string{"Unknown.md"}},
	} {
		t.Run(tt.expr, func(t *testing.T) {
			where, err := ParseWhere([]string{tt.expr}, meta)
			if err != nil {
				t.Fatal(err)
			}
			result, err := Search(vault, SearchOptions{Where: where})
			if err != nil {
				t.Fatal(err)
			}
			if result.Total != len(tt.want) {
				t.Errorf("total = %d, want %d", result.Total, len(tt.want))
			}
			assertSearchPaths(t, result.Items, tt.want)
		})
	}
}

func TestSearch_WhereRelativeDate_DeclaredString(t *testing.T) {
	vault := t.TempDir()
	writeInterpretationFiles(t, vault, map[string]string{
		"mdhop.toml": "[meta.types]\nstatus = 'string'\nreviewed = 'date'\n",
		"Future.md":  "---\nstatus: today\nreviewed: 9999-12-31\n---\n",
		"Literal.md": "---\nstatus: today\n---\n",
		"Past.md":    "---\nreviewed: 2000-01-01\n---\n",
	})
	buildForQuery(t, vault)
	meta := searchVaultConfig(t, vault)

	for _, tt := range []struct {
		expr string
		want []string
	}{
		{"status=today", []string{"Future.md", "Literal.md"}},
		{"coalesce(status, reviewed)<=today", []string{"Future.md", "Literal.md", "Past.md"}},
		{"coalesce(reviewed, status)<=today", []string{"Literal.md", "Past.md"}},
	} {
		t.Run(tt.expr, func(t *testing.T) {
			where, err := ParseWhere([]string{tt.expr}, meta)
			if err != nil {
				t.Fatal(err)
			}
			result, err := Search(vault, SearchOptions{Where: where})
			if err != nil {
				t.Fatal(err)
			}
			if result.Total != len(tt.want) {
				t.Errorf("total = %d, want %d", result.Total, len(tt.want))
			}
			assertSearchPaths(t, result.Items, tt.want)
		})
	}
}

func TestSearch_ComputedFields(t *testing.T) {
	vault := setupSearchVault(t)

	result, err := Search(vault, SearchOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	byPath := make(map[string]SearchResultItem)
	for _, item := range result.Items {
		byPath[item.Node.Path] = item
	}

	// A links to B, C, D, E → outgoing 4. B/C/D/E each link back to A.
	a := byPath["A.md"]
	if a.OutgoingCount != 4 {
		t.Errorf("A outgoing_count = %d, want 4", a.OutgoingCount)
	}
	if a.IncomingCount != 4 {
		t.Errorf("A incoming_count = %d, want 4", a.IncomingCount)
	}
	// Every note has a positive line count; D is the smallest (no frontmatter).
	for _, p := range []string{"A.md", "B.md", "C.md", "D.md", "E.md"} {
		if byPath[p].Lines <= 0 {
			t.Errorf("%s lines = %d, want > 0", p, byPath[p].Lines)
		}
	}
	if byPath["D.md"].Lines >= byPath["A.md"].Lines {
		t.Errorf("D lines (%d) should be smaller than A lines (%d)", byPath["D.md"].Lines, byPath["A.md"].Lines)
	}
}

func TestSearch_SortByComputedField(t *testing.T) {
	vault := setupSearchVault(t)

	result, err := Search(vault, SearchOptions{Sort: "-incoming_count"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.Items) == 0 {
		t.Fatal("no items")
	}
	if result.Items[0].Node.Path != "A.md" {
		t.Errorf("first by -incoming_count = %q, want A.md", result.Items[0].Node.Path)
	}

	resultLines, err := Search(vault, SearchOptions{Sort: "lines"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resultLines.Items[0].Node.Path != "D.md" {
		t.Errorf("first by lines = %q, want D.md", resultLines.Items[0].Node.Path)
	}
}

func writeVaultWithMtimes(t *testing.T, files map[string]string, offsets map[string]int64) string {
	t.Helper()
	vault := t.TempDir()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for path, content := range files {
		full := filepath.Join(vault, filepath.FromSlash(path))
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := base.Add(time.Duration(offsets[path]) * time.Second)
		if err := os.Chtimes(full, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	buildForQuery(t, vault)
	return vault
}

func TestSearch_SortByMtime(t *testing.T) {
	// C and D share a second, so they fall back to path order in both directions.
	vault := writeVaultWithMtimes(t,
		map[string]string{
			"A.md": "---\nmtime: apple\nmeta.mtime: zebra\n---\na\n",
			"B.md": "---\nmeta.mtime: apple\n---\nb\n",
			"C.md": "---\nmtime: zebra\n---\nc\n",
			"D.md": "d\n",
		},
		map[string]int64{"A.md": 30, "B.md": 10, "C.md": 20, "D.md": 20},
	)
	for _, tt := range []struct {
		sort string
		want []string
	}{
		{"mtime", []string{"B.md", "C.md", "D.md", "A.md"}},
		{"-mtime", []string{"A.md", "C.md", "D.md", "B.md"}},
		{"meta.mtime", []string{"A.md", "C.md", "B.md", "D.md"}},
		{"-meta.mtime", []string{"C.md", "A.md", "B.md", "D.md"}},
		{"meta.meta.mtime", []string{"B.md", "A.md", "C.md", "D.md"}},
		{"meta.unknown", []string{"A.md", "B.md", "C.md", "D.md"}},
	} {
		t.Run(tt.sort, func(t *testing.T) {
			result, err := Search(vault, SearchOptions{Sort: tt.sort})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertSearchPaths(t, result.Items, tt.want)
		})
	}
}

// TestSearch_WhereRelativeDate_UndeclaredKey documents that relative date
// comparison only works on keys declared `date` in meta.types. An undeclared
// key is stored with value_type="string", so the value_type='date' guard in the
// comparison SQL skips it — even though its raw value looks like a date.
func TestSearch_WhereRelativeDate_UndeclaredKey(t *testing.T) {
	vault := copyVaultForQuery(t, "vault_query_where")
	// checked holds a date-looking value but is NOT declared in meta.types.
	note := "---\nchecked: 2025-01-01\n---\n\n# Checked\n"
	if err := os.WriteFile(filepath.Join(vault, "reviewed.md"), []byte(note), 0o644); err != nil {
		t.Fatalf("write note: %v", err)
	}
	buildForQuery(t, vault)
	meta := searchVaultConfig(t, vault)

	if _, ok := meta.Types["checked"]; ok {
		t.Fatal("checked must be undeclared for this test")
	}

	wc, err := ParseWhere([]string{"checked<today"}, meta)
	if err != nil {
		t.Fatalf("parse where: %v", err)
	}
	result, err := Search(vault, SearchOptions{Where: wc})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// The value_type='date' guard skips the string-stored value → no match.
	if result.Total != 0 {
		t.Errorf("checked<today on undeclared key total = %d, want 0 (date guard skips string value_type)", result.Total)
	}

	// Contrast: declaring checked as `date` (and rebuilding) makes the same
	// query match, confirming the guard — not the syntax — is what gates it.
	yaml := "[meta]\n[meta.types]\nchecked = 'date'\ncreated = 'date'\npriority = 'number'\nstatus = 'string'\n"
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte(yaml), 0o644); err != nil {
		t.Fatalf("write mdhop.toml: %v", err)
	}
	buildForQuery(t, vault)
	metaDate := searchVaultConfig(t, vault)
	if metaDate.Types["checked"].Name != MetaTypeDate {
		t.Fatal("checked must be declared date after rewrite")
	}
	wc2, err := ParseWhere([]string{"checked<today"}, metaDate)
	if err != nil {
		t.Fatalf("parse where: %v", err)
	}
	result2, err := Search(vault, SearchOptions{Where: wc2})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result2.Total != 1 {
		t.Errorf("checked<today after declaring date total = %d, want 1", result2.Total)
	}
}

func TestSearch_SortByMeta(t *testing.T) {
	vault := setupSearchVault(t)
	for _, tt := range []struct {
		sort string
		want []string
	}{
		{"meta.priority", []string{"A.md", "B.md", "C.md", "E.md", "D.md"}},
		{"-meta.priority", []string{"E.md", "C.md", "B.md", "A.md", "D.md"}},
	} {
		t.Run(tt.sort, func(t *testing.T) {
			result, err := Search(vault, SearchOptions{Sort: tt.sort})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertSearchPaths(t, result.Items, tt.want)
		})
	}
}

func TestSearch_NumberPrecision(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte("[meta]\n[meta.types]\nfallback = 'number'\npriority = 'number'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"A": "-1.000000001", "B": "-1", "C": "1", "D": "1.000000000"} {
		if err := os.WriteFile(filepath.Join(vault, name+".md"), []byte("---\npriority: '"+value+"'\n---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	buildForQuery(t, vault)
	meta := searchVaultConfig(t, vault)
	for _, tt := range []struct {
		name, sort, where string
		want              string
	}{
		{"ascending", "meta.priority", "", "A.md,B.md,C.md,D.md"},
		{"descending", "-meta.priority", "", "C.md,D.md,B.md,A.md"},
		{"negative boundary", "", "priority<-1", "A.md"},
		{"equal decimal", "", "priority=1.000000000", "C.md,D.md"},
		{"not equal integer", "", "priority!=1", "A.md,B.md"},
		{"coalesce boundary", "", "coalesce(fallback, priority)<-1", "A.md"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			opts := SearchOptions{Sort: tt.sort}
			if tt.where != "" {
				var err error
				opts.Where, err = ParseWhere([]string{tt.where}, meta)
				if err != nil {
					t.Fatal(err)
				}
			}
			result, err := Search(vault, opts)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(searchPaths(result.Items), ","); got != tt.want {
				t.Errorf("paths = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestSearch_WhereMulti(t *testing.T) {
	vault := setupSearchVault(t)
	meta := searchVaultConfig(t, vault)

	// status=active AND priority>0 (different keys = AND)
	wc, err := ParseWhere([]string{"status=active", "priority>0"}, meta)
	if err != nil {
		t.Fatalf("parse where: %v", err)
	}

	result, err := Search(vault, SearchOptions{Where: wc})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// E has status=active but priority=abc (value_type=string, excluded by >0 type guard).
	if result.Total != 2 {
		t.Errorf("total = %d, want 2", result.Total)
	}
	paths := searchPaths(result.Items)
	want := []string{"A.md", "B.md"}
	for i, w := range want {
		if i >= len(paths) || paths[i] != w {
			t.Errorf("paths = %v, want %v", paths, want)
			break
		}
	}
}

func TestSearch_LimitOffset(t *testing.T) {
	vault := setupSearchVault(t)
	for _, tt := range []struct {
		name          string
		limit, offset int
		want          []string
	}{
		{"offset only", 0, 3, []string{"D.md", "E.md"}},
		{"limit and offset", 2, 1, []string{"B.md", "C.md"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result, err := Search(vault, SearchOptions{Limit: tt.limit, Offset: tt.offset})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result.Total != 5 {
				t.Errorf("total = %d, want 5", result.Total)
			}
			assertSearchPaths(t, result.Items, tt.want)
		})
	}
}

func TestSearch_Sample(t *testing.T) {
	vault := setupSearchVault(t)
	meta := searchVaultConfig(t, vault)
	wc, err := ParseWhere([]string{"status=active"}, meta)
	if err != nil {
		t.Fatalf("parse where: %v", err)
	}

	opts := SearchOptions{
		Where:       wc,
		Fields:      []string{"meta.status", FieldLines, FieldOutgoingCount, FieldIncomingCount},
		IncludeHead: 3,
	}
	matched, err := Search(vault, opts)
	if err != nil {
		t.Fatal(err)
	}
	assertSearchPaths(t, matched.Items, []string{"A.md", "B.md", "E.md"})
	candidates := make(map[string]SearchResultItem, len(matched.Items))
	for _, item := range matched.Items {
		candidates[item.Node.Path] = item
	}

	opts.Sample = 2
	result, err := Search(vault, opts)
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 3 || len(result.Items) != 2 {
		t.Fatalf("total = %d, items = %d; want 3 and 2", result.Total, len(result.Items))
	}
	for _, item := range result.Items {
		path := item.Node.Path
		want, ok := candidates[path]
		if !ok {
			t.Fatalf("unexpected or repeated sample path: %q", path)
		}
		if !reflect.DeepEqual(item, want) {
			t.Errorf("sample item = %+v, want %+v", item, want)
		}
		delete(candidates, path)
	}
}

func TestSearch_SampleGreaterThanTotal(t *testing.T) {
	vault := setupSearchVault(t)

	result, err := Search(vault, SearchOptions{Sample: math.MaxInt})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Total != 5 {
		t.Errorf("total = %d, want 5", result.Total)
	}
	if len(result.Items) != 5 {
		t.Fatalf("items = %d, want 5", len(result.Items))
	}
	seen := map[string]bool{}
	for _, item := range result.Items {
		if seen[item.Node.Path] {
			t.Fatalf("duplicate sample item %q", item.Node.Path)
		}
		seen[item.Node.Path] = true
	}
}

func setupSearchVaultWithSub(t *testing.T) string {
	t.Helper()
	vault := copyVaultForQuery(t, "vault_search")
	buildForQuery(t, vault)
	return vault
}

func setupSearchIsolationVault(t *testing.T) string {
	t.Helper()
	vault := copyVaultForQuery(t, "vault_search_isolation")
	buildForQuery(t, vault)
	return vault
}

func assertSearchPaths(t *testing.T, items []SearchResultItem, want []string) {
	t.Helper()
	paths := searchPaths(items)
	if len(paths) != len(want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
	for i := range want {
		if paths[i] != want[i] {
			t.Fatalf("paths = %v, want %v", paths, want)
		}
	}
}

func TestSearch_PathInclude(t *testing.T) {
	vault := setupSearchVaultWithSub(t)

	result, err := Search(vault, SearchOptions{Path: []string{"sub/*"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Total != 2 {
		t.Errorf("total = %d, want 2", result.Total)
	}
	assertSearchPaths(t, result.Items, []string{"sub/B.md", "sub/C.md"})
}

func TestSearch_IsolationFilters(t *testing.T) {
	vault := setupSearchIsolationVault(t)
	for _, tt := range []struct {
		name string
		opts SearchOptions
		want []string
	}{
		{"no tags", SearchOptions{NoTags: true}, []string{"B.md", "D.md"}},
		{"no outgoing", SearchOptions{NoOutgoing: true}, []string{"D.md"}},
		{"no incoming", SearchOptions{NoIncoming: true}, []string{"C.md", "D.md"}},
		{"no tags and no incoming", SearchOptions{NoTags: true, NoIncoming: true}, []string{"D.md"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result, err := Search(vault, tt.opts)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result.Total != len(tt.want) {
				t.Errorf("total = %d, want %d", result.Total, len(tt.want))
			}
			assertSearchPaths(t, result.Items, tt.want)
		})
	}
}

func TestSearch_FieldsMeta(t *testing.T) {
	vault := setupSearchVault(t)

	result, err := Search(vault, SearchOptions{
		Fields: []string{"meta.status", "meta"},
		Limit:  1,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(result.Items))
	}
	item := result.Items[0]
	if item.Node.Path != "A.md" {
		t.Fatalf("path = %q, want A.md", item.Node.Path)
	}
	if item.Meta == nil {
		t.Fatal("meta should not be nil when requested")
	}
	if len(item.Meta) < 2 {
		t.Errorf("meta count = %d, want >= 2", len(item.Meta))
	}
}

func TestSearch_FieldsMetaKeys(t *testing.T) {
	vault := setupSearchVault(t)
	result, err := Search(vault, SearchOptions{
		Fields: []string{"meta.status", "meta.created", "meta.status", "meta.Status"},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertSearchPaths(t, result.Items, []string{"A.md", "B.md", "C.md", "D.md", "E.md"})

	want := []MetaRow{
		{Key: "created", Value: "2025-01-15", SortValue: "2025-01-15", ValueType: "date"},
		{Key: "status", Value: "active", SortValue: "active", ValueType: "string"},
	}
	if got := result.Items[0].Meta; !slices.Equal(got, want) {
		t.Errorf("meta for A.md = %+v, want %+v", got, want)
	}
	if got := result.Items[3].Meta; got == nil || len(got) != 0 {
		t.Errorf("meta for D.md = %#v, want a non-nil empty slice", got)
	}
}

func TestSearch_IncludeHead(t *testing.T) {
	vault := setupSearchVault(t)

	result, err := Search(vault, SearchOptions{
		IncludeHead: 2,
		Limit:       1,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	item := result.Items[0]
	if item.Node.Path != "A.md" {
		t.Fatalf("path = %q, want A.md", item.Node.Path)
	}
	if item.Head == nil {
		t.Fatal("head should not be nil when requested")
	}
	if len(item.Head) == 0 {
		t.Fatal("head should not be empty")
	}
	if item.Head[0] != "# A" {
		t.Errorf("head[0] = %q, want %q", item.Head[0], "# A")
	}
}

func TestSearch_ExcludeFilter(t *testing.T) {
	vault := setupSearchVaultWithSub(t)

	ef, err := NewExcludeFilter(ExcludeConfig{}, []string{"sub/*"}, nil)
	if err != nil {
		t.Fatalf("new exclude filter: %v", err)
	}
	result, err := Search(vault, SearchOptions{Exclude: ef})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Total != 2 {
		t.Errorf("total = %d, want 2", result.Total)
	}
	assertSearchPaths(t, result.Items, []string{"A.md", "D.md"})
}

func TestSearch_NoDB(t *testing.T) {
	vault := t.TempDir()
	_, err := Search(vault, SearchOptions{})
	if err == nil {
		t.Fatal("expected error for missing DB")
	}
}

// Option validation runs before the index is opened, so an empty directory is enough.
func TestSearch_InvalidOptions(t *testing.T) {
	vault := t.TempDir()
	for _, tt := range []struct {
		name string
		opts SearchOptions
		want string
	}{
		{"negative limit", SearchOptions{Limit: -1}, "limit must be >= 0"},
		{"negative offset", SearchOptions{Offset: -1}, "offset must be >= 0"},
		{"negative sample", SearchOptions{Sample: -1}, "sample must be >= 0"},
		{"negative include head", SearchOptions{IncludeHead: -1}, "include-head must be >= 0"},
		{"negative include head with count", SearchOptions{Count: true, IncludeHead: -1}, "include-head must be >= 0"},
		{"sample with limit", SearchOptions{Sample: 2, Limit: 1}, "sample cannot be used with limit or offset"},
		{"sample with offset", SearchOptions{Sample: 2, Offset: 1}, "sample cannot be used with limit or offset"},
		{"sample with sort", SearchOptions{Sample: 2, Sort: "meta.priority"}, "sample cannot be used with sort"},
		{"count with fields", SearchOptions{Count: true, Fields: []string{"meta"}}, "count cannot be used with fields"},
		{"count with include head", SearchOptions{Count: true, IncludeHead: 1}, "count cannot be used with include-head"},
		{"count with sample", SearchOptions{Count: true, Sample: 1}, "count cannot be used with sample"},
		{"count with sort", SearchOptions{Count: true, Sort: "meta.priority"}, "count cannot be used with sort"},
		{"count with limit", SearchOptions{Count: true, Limit: 1}, "count cannot be used with limit or offset"},
		{"count with offset", SearchOptions{Count: true, Offset: 1}, "count cannot be used with limit or offset"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Search(vault, tt.opts)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestSearch_Count(t *testing.T) {
	vault := setupSearchVault(t)
	meta := searchVaultConfig(t, vault)
	wc, err := ParseWhere([]string{"status=active"}, meta)
	if err != nil {
		t.Fatalf("parse where: %v", err)
	}

	result, err := Search(vault, SearchOptions{Where: wc, Count: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Total != 3 {
		t.Errorf("total = %d, want 3", result.Total)
	}
	if len(result.Items) != 0 {
		t.Errorf("items = %d, want 0", len(result.Items))
	}
}

func TestSearch_InvalidSortKey(t *testing.T) {
	vault := t.TempDir()
	for _, tt := range []struct{ sort, want string }{
		{"-", "empty sort key"},
		{"priority", `invalid sort key "priority": use meta.<key> for frontmatter`},
		{"meta.", `invalid sort key "meta.": use meta.<key> for frontmatter`},
		{"-meta.", `invalid sort key "meta.": use meta.<key> for frontmatter`},
	} {
		t.Run(tt.sort, func(t *testing.T) {
			_, err := Search(vault, SearchOptions{Sort: tt.sort})
			if err == nil || err.Error() != tt.want {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestSearchSelectsFortyThousandMetadataKeysWithoutWritableTemp(t *testing.T) {
	vault := newMoveVault(t, map[string]string{"note.md": "# Note\n"})
	db := openTestDB(t, dbPath(vault))
	for _, key := range []string{"x\x00keep", "x\x00omit", "\xff", "�", "last"} {
		if _, err := db.Exec("INSERT INTO meta (node_id, key, value, line) SELECT id, ?, ?, 1 FROM nodes WHERE path='note.md'", key, key); err != nil {
			t.Fatal(err)
		}
	}

	temp := t.TempDir()
	if err := os.Chmod(temp, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(temp, 0o700); err != nil {
			t.Error(err)
		}
	})
	if file, err := os.CreateTemp(temp, "check-write"); err == nil {
		file.Close()
		t.Skip("temporary directory permissions do not prevent writes")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", temp)
	t.Setenv("SQLITE_TMPDIR", temp)

	const count = 40_000
	fields := make([]string, 0, count)
	for i := range count - 3 {
		fields = append(fields, fmt.Sprintf("meta.absent-%d", i))
	}
	fields = append(fields, "meta.x\x00keep", "meta.\xff", "meta.last")
	result, err := Search(vault, SearchOptions{Fields: fields})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(result.Items))
	}
	meta := result.Items[0].Meta
	if !slices.EqualFunc(meta, []string{"last", "x\x00keep", "\xff"}, func(row MetaRow, key string) bool {
		return row.Key == key && row.Value == key
	}) {
		t.Fatalf("meta = %+v, want only selected byte-exact keys", meta)
	}
}
