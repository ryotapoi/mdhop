package core

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadConfig_MissingOrEmptyIsZero(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write bool
	}{{"missing", false}, {"empty", true}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.write {
				if err := os.WriteFile(filepath.Join(dir, "mdhop.toml"), []byte(""), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := LoadConfig(dir)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(cfg, Config{}) {
				t.Errorf("expected zero config, got %+v", cfg)
			}
		})
	}
}

func TestLoadConfig_DecodesSections(t *testing.T) {
	dir := t.TempDir()
	content := "[build]\nexclude_paths = ['daily/*', 'templates/*']\n\n[exclude]\npaths = ['archive/*']\ntags = ['#daily', '#template']\n"
	if err := os.WriteFile(filepath.Join(dir, "mdhop.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := Config{
		Build:   BuildConfig{ExcludePaths: []string{"daily/*", "templates/*"}},
		Exclude: ExcludeConfig{Paths: []string{"archive/*"}, Tags: []string{"#daily", "#template"}},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("config = %+v, want %+v", cfg, want)
	}
}

func TestNewExcludeFilter_MergesAndNormalizes(t *testing.T) {
	cfg := ExcludeConfig{
		Paths: []string{"daily/*"},
		Tags:  []string{"#daily"},
	}
	ef, err := NewExcludeFilter(cfg, []string{"templates/*"}, []string{"Template", "#ARCHIVE"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := &ExcludeFilter{PathGlobs: []string{"daily/*", "templates/*"}, Tags: []string{"#daily", "#template", "#archive"}}
	if !reflect.DeepEqual(ef, want) {
		t.Errorf("filter = %+v, want %+v", ef, want)
	}
}

func TestNewExcludeFilter_NilWhenEmpty(t *testing.T) {
	ef, err := NewExcludeFilter(ExcludeConfig{}, nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ef != nil {
		t.Errorf("expected nil, got %+v", ef)
	}
}

func TestNewExcludeFilter_BracketPatternError(t *testing.T) {
	_, err := NewExcludeFilter(ExcludeConfig{}, []string{"[abc]/*"}, nil)
	if err == nil {
		t.Fatal("expected error for bracket pattern")
	}
}

func TestPathExcludeSQL(t *testing.T) {
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s", filepath.Join(t.TempDir(), "exclude.sqlite")))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE n (path TEXT); INSERT INTO n VALUES ('daily/a.md'), ('templates/t.md'), ('A.md'), (NULL)"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		ef   *ExcludeFilter
		want []string
	}{
		{"nil filter", nil, []string{"A.md", "daily/a.md", "templates/t.md", ""}},
		// NULL paths (phantom/tag nodes) must survive path exclusion.
		{"globs", &ExcludeFilter{PathGlobs: []string{"daily/*", "templates/*"}}, []string{"A.md", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fragment, args := tc.ef.PathExcludeSQL("n.path")
			rows, err := db.Query("SELECT COALESCE(n.path, '') FROM n WHERE 1=1"+fragment+" ORDER BY n.path IS NULL, n.path", args...)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var got []string
			for rows.Next() {
				var p string
				if err := rows.Scan(&p); err != nil {
					t.Fatal(err)
				}
				got = append(got, p)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("paths = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestIsViaExcluded(t *testing.T) {
	ef := &ExcludeFilter{
		PathGlobs: []string{"daily/*"},
		Tags:      []string{"#daily"},
	}

	tests := []struct {
		name string
		info NodeInfo
		want bool
	}{
		{"tag excluded", NodeInfo{Type: "tag", Name: "#daily"}, true},
		{"tag not excluded", NodeInfo{Type: "tag", Name: "#project"}, false},
		{"tag case-insensitive", NodeInfo{Type: "tag", Name: "#Daily"}, true},
		{"note excluded", NodeInfo{Type: "note", Name: "D", Path: "daily/D.md"}, true},
		{"note not excluded", NodeInfo{Type: "note", Name: "A", Path: "A.md"}, false},
		{"asset excluded", NodeInfo{Type: "asset", Path: "daily/photo.png"}, true},
		{"phantom never excluded", NodeInfo{Type: "phantom", Name: "Missing"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ef.IsViaExcluded(tt.info)
			if got != tt.want {
				t.Errorf("IsViaExcluded(%+v) = %v, want %v", tt.info, got, tt.want)
			}
		})
	}
}

func TestIsViaExcluded_Nil(t *testing.T) {
	var ef *ExcludeFilter
	if ef.IsViaExcluded(NodeInfo{Type: "note", Path: "daily/D.md"}) {
		t.Error("nil filter should not exclude anything")
	}
}

func TestValidateGlobPatterns(t *testing.T) {
	tests := []struct {
		name     string
		patterns []string
		wantErr  bool
	}{
		{"valid patterns", []string{"daily/*", "templates/*"}, false},
		{"empty", []string{}, false},
		{"nil", nil, false},
		{"bracket error", []string{"[abc]/*"}, true},
		{"mixed valid and bracket", []string{"daily/*", "[x]"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateGlobPatterns(tt.patterns)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateGlobPatterns(%v) error = %v, wantErr %v", tt.patterns, err, tt.wantErr)
			}
		})
	}
}

func TestLoadConfig_MetaTypes(t *testing.T) {
	dir := t.TempDir()
	content := "[meta]\n[meta.types]\ncreated = 'date'\npriority = 'number'\ntitle = 'string'\nversion = 'semver'\n\n[meta.types.severity]\nordered = ['low', 'middle', 'high', 'critical']\n"
	if err := os.WriteFile(filepath.Join(dir, "mdhop.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]MetaTypeInfo{
		"created":  {Name: MetaTypeDate},
		"priority": {Name: MetaTypeNumber},
		"title":    {Name: MetaTypeString},
		"version":  {Name: MetaTypeSemver},
		"severity": {Name: MetaTypeOrdered, OrderedValues: []string{"low", "middle", "high", "critical"}},
	}
	if !reflect.DeepEqual(cfg.Meta.Types, want) {
		t.Errorf("meta types = %+v, want %+v", cfg.Meta.Types, want)
	}
}

func TestLoadConfig_OrderedValueLimit(t *testing.T) {
	var values strings.Builder
	for i := range 100_000 {
		fmt.Fprintf(&values, "'v%d',", i)
	}
	const prefix = "[meta.types]\nother = { ordered = ['first'] }\nrank = { ordered = ["
	const suffix = "] }\n"
	for _, tc := range []struct {
		name, extraValue, wantErr string
	}{
		{"at limit", "", ""},
		{"above limit", "'v100000'", "meta.types.rank: ordered type allows at most 100000 values"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			content := prefix + values.String() + tc.extraValue + suffix
			if err := os.WriteFile(filepath.Join(dir, "mdhop.toml"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadConfig(dir)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			rank := cfg.Meta.Types["rank"]
			if got := len(rank.OrderedValues); got != 100_000 {
				t.Errorf("loaded %d ordered values, want 100000", got)
			}
			for _, bound := range []struct{ value, want string }{
				{"v0", "00000"},
				{"v99999", "99999"},
			} {
				if got, warning := NormalizeSortValue(bound.value, rank); got != bound.want || warning != "" {
					t.Errorf("rank for %s = %q (%q), want %q", bound.value, got, warning, bound.want)
				}
			}
		})
	}
}

func TestConfigMetaProfiles(t *testing.T) {
	dir := t.TempDir()
	content := "[meta]\n[[meta.profiles]]\nrequire = ['type', 'status']\n\n[[meta.profiles]]\npath = 'media/*'\nrequire = ['isbn']\n"
	if err := os.WriteFile(filepath.Join(dir, "mdhop.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Meta.Profiles) != 2 {
		t.Fatalf("profiles = %+v, want 2 items", cfg.Meta.Profiles)
	}
	if cfg.Meta.Profiles[0].Path != "" {
		t.Errorf("profiles[0].Path = %q, want empty", cfg.Meta.Profiles[0].Path)
	}
	if got := cfg.Meta.Profiles[0].Require; len(got) != 2 || got[0] != "type" || got[1] != "status" {
		t.Errorf("profiles[0].Require = %v, want [type status]", got)
	}
	if cfg.Meta.Profiles[1].Path != "media/*" {
		t.Errorf("profiles[1].Path = %q, want media/*", cfg.Meta.Profiles[1].Path)
	}
	if got := cfg.Meta.Profiles[1].Require; len(got) != 1 || got[0] != "isbn" {
		t.Errorf("profiles[1].Require = %v, want [isbn]", got)
	}
}

func TestConfigMetaProfilesRejectsInvalid(t *testing.T) {
	for _, tc := range []struct {
		name, profile, want string
	}{
		{"empty require", "path = 'media/*'\nrequire = []\n", "meta.profiles[0]: require must not be empty"},
		{"bracket path", "path = '[media]/*'\nrequire = ['isbn']\n", "meta.profiles[0].path: unsupported glob pattern"},
		{"empty key", "require = ['', 'isbn']\n", "meta.profiles[0].require: empty key is not allowed"},
		{"duplicate key", "require = ['isbn', 'isbn']\n", `meta.profiles[0].require: duplicate key "isbn"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "mdhop.toml"), []byte("[meta]\n[[meta.profiles]]\n"+tc.profile), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadConfig(dir); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestLookupMetaType(t *testing.T) {
	mc := MetaConfig{
		Types: map[string]MetaTypeInfo{
			"date":     {Name: MetaTypeDate},
			"priority": {Name: MetaTypeNumber},
		},
	}
	info, ok := mc.LookupType("date")
	if !ok {
		t.Error("expected ok=true for existing key")
	}
	if info.Name != MetaTypeDate {
		t.Errorf("Name = %q, want %q", info.Name, MetaTypeDate)
	}
	info, ok = mc.LookupType("missing")
	if ok {
		t.Error("expected ok=false for missing key")
	}
	if info.Name != MetaTypeString {
		t.Errorf("Name = %q, want %q for missing key", info.Name, MetaTypeString)
	}
	var empty MetaConfig
	info, ok = empty.LookupType("anything")
	if ok {
		t.Error("expected ok=false for nil Types")
	}
	if info.Name != MetaTypeString {
		t.Errorf("Name = %q, want %q for nil Types", info.Name, MetaTypeString)
	}
}

func TestFilterBuildExcludes(t *testing.T) {
	files := []string{"A.md", "B.md", "daily/D.md", "daily/E.md", "templates/T.md"}
	tests := []struct {
		name     string
		patterns []string
		want     []string
		files    []string
	}{
		{"no patterns", nil, []string{"A.md", "B.md", "daily/D.md", "daily/E.md", "templates/T.md"}, nil},
		{"empty patterns", []string{}, []string{"A.md", "B.md", "daily/D.md", "daily/E.md", "templates/T.md"}, nil},
		{"single pattern", []string{"daily/*"}, []string{"A.md", "B.md", "templates/T.md"}, nil},
		{"multiple patterns", []string{"daily/*", "templates/*"}, []string{"A.md", "B.md"}, nil},
		{"case sensitive", []string{"Daily/*"}, []string{"A.md", "B.md", "daily/D.md", "daily/E.md", "templates/T.md"}, nil},
		{"no match", []string{"archive/*"}, []string{"A.md", "B.md", "daily/D.md", "daily/E.md", "templates/T.md"}, nil},
		{"NFC exclude", []string{"Café.md"}, []string{"Keep.md"}, []string{"Café.md", "Keep.md"}},
		{"NFD exclude", []string{"Cafe\u0301.md"}, []string{"Keep.md"}, []string{"Café.md", "Keep.md"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := files
			if tt.files != nil {
				input = tt.files
			}
			got := filterBuildExcludes(testLogicalPaths(input...), tt.patterns)
			if len(got) != len(tt.want) {
				t.Fatalf("filterBuildExcludes len = %d, want %d (got %v)", len(got), len(tt.want), got)
			}
			for i, f := range got {
				if f.String() != tt.want[i] {
					t.Errorf("filterBuildExcludes[%d] = %q, want %q", i, f, tt.want[i])
				}
			}
		})
	}
}

func TestLoadConfigIgnoresYAML(t *testing.T) {
	dir := t.TempDir()
	legacy := []byte("meta: [invalid legacy configuration\n")
	path := filepath.Join(dir, "mdhop.yaml")
	if err := os.WriteFile(path, legacy, 0644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(dir)
	if err != nil || cfg.Meta.Types != nil {
		t.Fatalf("YAML-only config: %+v, %v", cfg, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mdhop.toml"), []byte("[meta.types]\ndate = 'date'\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadConfig(dir)
	if err != nil || cfg.Meta.Types["date"].Name != MetaTypeDate {
		t.Fatalf("TOML config: %+v, %v", cfg, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(legacy) {
		t.Fatalf("legacy changed: %q, %v", got, err)
	}
}
