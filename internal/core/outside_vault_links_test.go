package core

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestOutsideVaultLinksAreOmittedFromIndex(t *testing.T) {
	const source = "docs/Source.md"
	const content = `---
wiki: "[[../../Outside]]"
path: "../../Outside.md"
---
[up](../../Outside.md)
[root](/sub/../../Outside.md)
[encoded](%2E%2E/%2E%2E/Outside.md)
[[sub/../../Outside]]
![[../../Outside#Heading|label]]
[outside][ref] [see [[Keep]]][ref]
[ref]: ../../Outside.md

[keep](nested/../Keep.md)
`
	for _, command := range []string{"build", "incremental", "update", "add"} {
		t.Run(command, func(t *testing.T) {
			vault := t.TempDir()
			writeInterpretationFiles(t, vault, map[string]string{
				"mdhop.toml":      "[meta]\nlink_keys = ['path']\n",
				"docs/Keep.md":    "# Keep\n",
				"docs/Outside.md": "# Same basename\n",
			})
			if command == "incremental" || command == "update" {
				writeInterpretationFiles(t, vault, map[string]string{source: "[[Keep]]\n"})
			}
			if command != "build" {
				buildVault(t, vault)
			}
			writeInterpretationFiles(t, vault, map[string]string{source: content})

			var warnings []MetaWarning
			switch command {
			case "update":
				result, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{source}})
				if err != nil {
					t.Fatal(err)
				}
				warnings = result.Warnings
			case "add":
				result, err := runMutationAdd(t, vault, AddOptions{Files: []string{source}})
				if err != nil {
					t.Fatal(err)
				}
				warnings = result.Warnings
			default:
				result, err := Build(vault)
				if err != nil {
					t.Fatal(err)
				}
				warnings = result.Warnings
			}
			if len(warnings) != 0 {
				t.Fatalf("warnings = %+v", warnings)
			}

			dbp := dbPath(vault)
			wantEdges := []edgeRow{
				{source, vaultpath.Normalize("docs/Keep.md").NoteKey().String(), linkmodel.NodeTypeNote, "Keep", linkmodel.Wikilink, "[[Keep]]", "", 10, 10},
				{source, vaultpath.Normalize("docs/Keep.md").NoteKey().String(), linkmodel.NodeTypeNote, "Keep", linkmodel.Markdown, "[keep](nested/../Keep.md)", "", 13, 13},
			}
			if got := queryEdges(t, dbp, source); !reflect.DeepEqual(got, wantEdges) {
				t.Fatalf("edges = %+v, want %+v", got, wantEdges)
			}
			if phantoms := queryNodes(t, dbp, linkmodel.NodeTypePhantom); len(phantoms) != 0 {
				t.Fatalf("phantom nodes = %+v", phantoms)
			}
			meta := make(map[string]string)
			for _, row := range queryMetaForPath(t, dbp, source) {
				meta[row.Key] = row.Value
			}
			if want := map[string]string{"wiki": "[[../../Outside]]", "path": "../../Outside.md"}; !reflect.DeepEqual(meta, want) {
				t.Fatalf("metadata = %v, want %v", meta, want)
			}
			if data, err := os.ReadFile(filepath.Join(vault, source)); err != nil || string(data) != content {
				t.Fatalf("source changed: %q, %v", data, err)
			}

			if command == "build" || command == "incremental" {
				db := openTestDB(t, dbp)
				var linkCount, savedCount int
				err := db.QueryRow("SELECT link_count, (SELECT COUNT(*) FROM build_links WHERE source_path = ?) FROM build_files WHERE path = ?", source, source).
					Scan(&linkCount, &savedCount)
				db.Close()
				if err != nil || linkCount != len(wantEdges) || savedCount != len(wantEdges) {
					t.Fatalf("saved link count = %d, rows = %d, err = %v", linkCount, savedCount, err)
				}
			}
			if command == "incremental" {
				before, err := os.Stat(dbp)
				if err != nil {
					t.Fatal(err)
				}
				buildVault(t, vault)
				after, err := os.Stat(dbp)
				if err != nil || !os.SameFile(before, after) {
					t.Fatalf("unchanged build replaced the index: %v", err)
				}
			}

			before := indexSnapshot(t, vault)
			result, err := BuildFull(vault)
			if err != nil || len(result.Warnings) != 0 {
				t.Fatalf("full build = %+v, %v", result, err)
			}
			if after := indexSnapshot(t, vault); !reflect.DeepEqual(before, after) {
				t.Fatalf("index before full build = %v, after = %v", before, after)
			}

			if command == "build" {
				for raw, line := range map[string]int{
					"[[../../Outside]]":                   2,
					"../../Outside.md":                    3,
					"[up](../../Outside.md)":              5,
					"[root](/sub/../../Outside.md)":       6,
					"[encoded](%2E%2E/%2E%2E/Outside.md)": 7,
					"[[sub/../../Outside]]":               8,
					"[[../../Outside#Heading|label]]":     9,
					"[outside][ref]":                      10,
					"[see [[Keep]]][ref]":                 10,
				} {
					if _, err := Resolve(vault, source, raw); !errors.Is(err, ErrLinkNotFound) {
						t.Errorf("Resolve(%q) error = %v", raw, err)
					}
					if _, err := ResolveAtLine(vault, source, raw, line); !errors.Is(err, ErrLinkNotFound) {
						t.Errorf("ResolveAtLine(%q, %d) error = %v", raw, line, err)
					}
				}
			}
		})
	}
}

func TestReindexAndDisambiguatePreserveOutsideLinks(t *testing.T) {
	const original = "---\npath: ../B.md\nwiki: \"[[../B]]\"\n---\n[[B]]\n[[../B]]\n[shown](/sub/../../B.md)\n[out][ref]\n[ref]: ../B.md\n"
	want := strings.Replace(original, "[[B]]", "[[sub/B]]", 1)
	for _, command := range []string{"add", "disambiguate", "scan"} {
		t.Run(command, func(t *testing.T) {
			vault := t.TempDir()
			writeInterpretationFiles(t, vault, map[string]string{
				"mdhop.toml": "[meta]\nlink_keys = ['path']\n",
				"A.md":       original,
				"sub/B.md":   "# Original B\n",
			})
			if command != "scan" {
				buildStrictVault(t, vault)
			}
			var rewritten []RewrittenLink
			switch command {
			case "add":
				writeInterpretationFiles(t, vault, map[string]string{"other/B.md": "# New B\n"})
				result, err := runMutationAdd(t, vault, AddOptions{Files: []string{"other/B.md"}, AutoDisambiguate: true})
				if err != nil {
					t.Fatal(err)
				}
				rewritten = result.Rewritten
			case "disambiguate":
				result, err := runMutationDisambiguate(t, vault, DisambiguateOptions{Name: "B"})
				if err != nil {
					t.Fatal(err)
				}
				rewritten = result.Rewritten
			case "scan":
				writeStrictWikilinkConfig(t, vault)
				result, err := DisambiguateScan(vault, DisambiguateOptions{Name: "B"})
				if err != nil {
					t.Fatal(err)
				}
				rewritten = result.Rewritten
			}
			if len(rewritten) != 1 {
				t.Fatalf("rewrites = %+v", rewritten)
			}
			if got, err := os.ReadFile(filepath.Join(vault, "A.md")); err != nil || string(got) != want {
				t.Fatalf("A.md = %q, %v, want %q", got, err, want)
			}
			if command != "scan" {
				edges := queryEdges(t, dbPath(vault), "A.md")
				if len(edges) != 1 || edges[0].rawLink != "[[sub/B]]" || edges[0].targetKey != vaultpath.Normalize("sub/B.md").NoteKey().String() {
					t.Fatalf("edges = %+v", edges)
				}
			}
		})
	}
}

func TestResolveOutsideVaultWikilinkWithTableAlias(t *testing.T) {
	vault := t.TempDir()
	const source = "sub/A.md"
	const outside = `[[../..\|shown]]`
	const inside = `[[../Keep\|shown]]`
	writeInterpretationFiles(t, vault, map[string]string{
		source:     "[outside spelling](../..%5C.md)\n[inside spelling](../Keep%5C.md)\n\n| Link |\n| --- |\n| " + outside + " |\n| " + inside + " |\n",
		`..\.md`:   "# Dots and a backslash\n",
		"Keep.md":  "# Keep\n",
		`Keep\.md`: "# Keep with a backslash\n",
	})
	buildVault(t, vault)

	if _, err := Resolve(vault, source, outside); !errors.Is(err, ErrLinkNotFound) {
		t.Errorf("Resolve(%q) error = %v, want %v", outside, err, ErrLinkNotFound)
	}
	if _, err := ResolveAtLine(vault, source, outside, 6); !errors.Is(err, ErrLinkNotFound) {
		t.Errorf("ResolveAtLine(%q, 6) error = %v, want %v", outside, err, ErrLinkNotFound)
	}
	if got, err := ResolveAtLine(vault, source, inside, 7); err != nil || got.Path != "Keep.md" {
		t.Errorf("ResolveAtLine(%q, 7) = %+v, %v, want Keep.md", inside, got, err)
	}
	for raw, want := range map[string]string{
		inside:                         "Keep.md",
		`[[../Keep\|different alias]]`: `Keep\.md`,
		"[renamed label](../..%5C.md)": `..\.md`,
	} {
		if got, err := Resolve(vault, source, raw); err != nil || got.Path != want {
			t.Errorf("Resolve(%q) = %+v, %v, want %s", raw, got, err, want)
		}
	}
}

func TestRepairPreservesOutsideLinks(t *testing.T) {
	vault := t.TempDir()
	const outside = "[[../../Match]]\n[[sub/../../Match]]\n[relative](../../Match.md)\n[root](/sub/../../Match.md)\n[outside][ref]\n[ref]: ../../Match.md\n"
	writeInterpretationFiles(t, vault, map[string]string{
		"A.md":         outside + "\n[[old/Match]]\n",
		"new/Match.md": "# Match\n",
	})
	result, err := Repair(vault, RepairOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []RewrittenLink{{File: "A.md", OldLink: "[[old/Match]]", NewLink: "[[Match]]"}}
	if !reflect.DeepEqual(result.Rewritten, want) || len(result.Skipped) != 0 {
		t.Fatalf("repair = %+v, want rewrite %+v", result, want)
	}
	if got, err := os.ReadFile(filepath.Join(vault, "A.md")); err != nil || string(got) != outside+"\n[[Match]]\n" {
		t.Fatalf("source = %q, %v", got, err)
	}
}
