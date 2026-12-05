package core

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRetargetedBuildLinksPairsOccurrencesBeforeSorting(t *testing.T) {
	first, second, third, current := "first.md", "second.md", "third.md", "new.md"
	old := []buildBasenameLink{
		{source: "B.md", name: "SPÉC", target: &first},
		{source: "B.md", name: "Spéc"},
		{source: "B.md", name: "Spéc", target: &second},
		{source: "B.md", name: "Spéc", target: &third},
		{source: "A.md", name: "Spéc", target: &first},
	}
	next := []buildBasenameLink{
		{source: "B.md", line: 2, raw: "[[Spéc|z]]", name: "Spéc", target: &current},
		{source: "B.md", line: 2, raw: "[[Spéc|m]]", name: "Spéc", target: &current},
		{source: "B.md", line: 2, raw: "[[Spéc|a]]", name: "Spéc"},
		{source: "A.md", line: 10, raw: "[[Spéc]]", name: "Spéc", target: &current},
		{source: "A.md", line: 11, raw: "[[Spéc]]", name: "Spéc", target: &current},
	}
	want := []RetargetedLink{
		{"A.md", 10, "[[Spéc]]", "Spéc", first, &current},
		{"B.md", 2, "[[Spéc|a]]", "Spéc", second, nil},
		{"B.md", 2, "[[Spéc|z]]", "Spéc", first, &current},
	}
	if got := retargetedBuildLinks(old, next); !reflect.DeepEqual(got, want) {
		t.Fatalf("retargeted = %+v, want %+v", got, want)
	}
}

func TestBuildRetargetedIncrementalAndFull(t *testing.T) {
	for _, mode := range []WikilinkMode{WikilinkStrict, WikilinkNearest} {
		t.Run(string(mode), func(t *testing.T) {
			vault, dir := t.TempDir(), t.TempDir()
			incremental := Locations{DBPath: filepath.Join(dir, "incremental.sqlite")}
			full := Locations{DBPath: filepath.Join(dir, "full.sqlite")}
			const source = "a/Source.md"
			const emptyBasenameSource = "b/Source.md"
			for path, content := range map[string]string{
				"mdhop.toml":        "[meta]\nlink_keys = ['related']\n",
				"docs/Spéc.md":      "",
				"docs/Gone.md":      "",
				"docs/Image.png":    "",
				"Same.md":           "",
				"z/External.md":     "[[Spéc]]\n",
				source:              "---\nquoted: '[[Spéc|frontmatter]]'\nrelated: Spéc.md\n---\n[[Spéc]] [[Spéc]] ![[Image.png]]\n[[Gone]] [[docs/Gone]] [gone](/docs/Gone.md) [[Peep]] [[Same]]\n",
				"docs/.md":          "",
				emptyBasenameSource: "---\nself: '[[.md#Local]]'\nrelated: .md\n---\n[[.md]]\n",
			} {
				writeVaultFile(t, vault, path, content)
			}

			opts := BuildOptions{WikilinkMode: &mode, IncludeRetargeted: true}
			build := func(loc Locations) *BuildComparison {
				t.Helper()
				result, err := BuildWithOptions(vault, opts, nil, loc)
				if err != nil {
					t.Fatal(err)
				}
				return result.Comparison
			}
			if got := build(incremental); !reflect.DeepEqual(got, &BuildComparison{}) {
				t.Fatalf("initial comparison = %+v", got)
			}
			before, err := os.Stat(incremental.DBPath)
			if err != nil {
				t.Fatal(err)
			}
			if got := build(incremental); !reflect.DeepEqual(got, &BuildComparison{Compared: true}) {
				t.Fatalf("unchanged comparison = %+v", got)
			}
			after, err := os.Stat(incremental.DBPath)
			if err != nil || !os.SameFile(before, after) {
				t.Fatalf("unchanged build replaced the DB: %v", err)
			}
			wantDB, err := os.ReadFile(incremental.DBPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full.DBPath, wantDB, 0o600); err != nil {
				t.Fatal(err)
			}

			newSpec, newImage := "Spéc.md", "Image.png"
			newEmptyBasename := ".md"
			if mode == WikilinkNearest {
				newSpec, newImage = "a/Spéc.md", "a/Image.png"
				newEmptyBasename = "b/.md"
			}
			for _, path := range []string{newSpec, newImage, newEmptyBasename, "Peep.md"} {
				writeVaultFile(t, vault, path, "")
			}
			if err := os.Remove(filepath.Join(vault, "docs/Gone.md")); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(vault, "z/External.md"), filepath.Join(vault, "z/Moved.md")); err != nil {
				t.Fatal(err)
			}
			writeVaultFile(t, vault, source, "---\nquoted: '[[Spéc|frontmatter]]'\nrelated: SPÉC.md\n---\n\n"+
				"[[Spéc]] [[Spéc]] ![[Image.png]] [[Spéc|extra]]\n[[Gone]] [[docs/Gone]] [gone](/docs/Gone.md) [[Peep]] [[Same]]\n")
			writeVaultFile(t, vault, emptyBasenameSource, "---\nrelated: .md\n---\n[[.md]]\n")
			want := &BuildComparison{Compared: true, Retargeted: []RetargetedLink{
				{source, 2, "[[Spéc|frontmatter]]", "Spéc", "docs/Spéc.md", &newSpec},
				{source, 3, "SPÉC.md", "SPÉC", "docs/Spéc.md", &newSpec},
				{source, 6, "[[Image.png]]", "Image.png", "docs/Image.png", &newImage},
				{source, 6, "[[Spéc]]", "Spéc", "docs/Spéc.md", &newSpec},
				{source, 6, "[[Spéc]]", "Spéc", "docs/Spéc.md", &newSpec},
				{source, 7, "[[Gone]]", "Gone", "docs/Gone.md", nil},
				{emptyBasenameSource, 2, ".md", "", "docs/.md", &newEmptyBasename},
				{emptyBasenameSource, 4, "[[.md]]", "", "docs/.md", &newEmptyBasename},
			}}
			for _, loc := range []Locations{incremental, full} {
				opts.Full = loc == full
				if got := build(loc); !reflect.DeepEqual(got, want) {
					t.Errorf("%s comparison = %+v, want %+v", loc.DBPath, got, want)
				}
			}
		})
	}
}

func TestBuildRetargetedUsesCompatibleIndexAcrossModeChange(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "X.md", "")
	writeVaultFile(t, vault, "a/X.md", "")
	writeVaultFile(t, vault, "a/Source.md", "[[X]]")
	loc := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	if _, err := Build(vault, loc); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, loc.DBPath)
	if _, err := db.Exec("DROP TABLE index_settings; DROP TABLE build_links; PRAGMA user_version = 20"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	mode := WikilinkNearest
	result, err := BuildWithOptions(vault, BuildOptions{WikilinkMode: &mode, IncludeRetargeted: true}, nil, loc)
	if err != nil {
		t.Fatal(err)
	}
	newTarget := "a/X.md"
	want := &BuildComparison{Compared: true, Retargeted: []RetargetedLink{{"a/Source.md", 1, "[[X]]", "X", "X.md", &newTarget}}}
	if !reflect.DeepEqual(result.Comparison, want) {
		t.Fatalf("comparison = %+v, want %+v", result.Comparison, want)
	}
}

func TestBuildRetargetedRecoversDamagedIndex(t *testing.T) {
	vault := t.TempDir()
	loc := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	old := []byte("not a database")
	if err := os.WriteFile(loc.DBPath, old, 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := BuildWithOptions(vault, BuildOptions{Full: true, IncludeRetargeted: true}, nil, loc)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Comparison, &BuildComparison{}) {
		t.Fatalf("damaged previous index comparison = %+v", result.Comparison)
	}
	newDB, err := os.ReadFile(loc.DBPath)
	if err != nil || !bytes.HasPrefix(newDB, []byte("SQLite format 3\x00")) {
		t.Fatalf("build did not replace the damaged index: %v", err)
	}
	result, err = BuildWithOptions(vault, BuildOptions{IncludeRetargeted: true}, nil, loc)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Comparison, &BuildComparison{Compared: true}) {
		t.Fatalf("empty previous index comparison = %+v", result.Comparison)
	}
}
