package core

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/testutil"
)

func TestInterpretationPinsMatchCurrentBuild(t *testing.T) {
	versionFile := testutil.InterpretationVersions
	caseFile := testutil.InterpretationCases
	versions, versionErr := os.ReadFile(versionFile)
	cases, caseErr := os.ReadFile(caseFile)
	if err := errors.Join(versionErr, caseErr); err != nil {
		t.Fatal(err)
	}
	recorded, err := testutil.ParseInterpretationPins(string(versions), string(cases))
	if err != nil {
		t.Fatal(err)
	}

	current := testutil.InterpretationPins{
		Versions: slices.Clone(recorded.Versions),
		Cases:    make(map[string]testutil.InterpretationCase),
	}
	schema := testutil.InterpretationDigest(currentIndexDDL(t))
	latest := testutil.InterpretationVersion{Number: indexdb.InterpretationVersion, Schema: schema}
	pinned := recorded.Versions[len(recorded.Versions)-1]
	if pinned.Number < latest.Number {
		current.Versions = append(current.Versions, latest)
	} else if pinned != latest {
		t.Fatalf("index schema digest %s at version %d does not match last pin %+v; raise indexdb.InterpretationVersion and append a version for schema changes", schema, latest.Number, pinned)
	}

	for _, name := range slices.Sorted(maps.Keys(interpretationCorpus)) {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			vault := filepath.Join(root, "vault")
			loc := Locations{DBPath: filepath.Join(root, "index.sqlite")}
			writeInterpretationFiles(t, vault, interpretationCorpus[name])
			if _, err := Build(vault, loc); err != nil {
				t.Fatal(err)
			}
			db := openTestDB(t, loc.DBPath)
			defer db.Close()
			rows := interpretationIndexRows(t, db)
			digest := testutil.InterpretationDigest(rows)
			pin := recorded.Cases[name]
			if digest != pin.Digest {
				if !*updateGolden {
					t.Errorf("build produced digest %s, expected %s (since version %d)\n%s", digest, pin.Digest, pin.SinceVersion, rows)
				}
				pin = testutil.InterpretationCase{Digest: digest, SinceVersion: latest.Number}
			}
			current.Cases[name] = pin
		})
	}
	if err := testutil.CheckInterpretationHistory(recorded, current); err != nil {
		t.Fatal(err)
	}
	if t.Failed() {
		return
	}
	versionTable, caseTable := current.Tables()
	testutil.CheckGolden(t, versionFile, []byte(versionTable), *updateGolden)
	testutil.CheckGolden(t, caseFile, []byte(caseTable), *updateGolden)
}

func interpretationIndexRows(t *testing.T, db *sql.DB) string {
	t.Helper()
	queries := []struct{ table, sql string }{
		{"index_settings", "SELECT wikilink_mode FROM index_settings"},
		{"nearest_path_spellings", "SELECT path, spelling FROM nearest_path_spellings"},
		{"nodes", "SELECT node_key, type, name, path, exists_flag, lines FROM nodes"},
		{"edges", `SELECT s.node_key, d.node_key, e.link_type, e.raw_link, e.wiki_syntax, e.frontmatter_key,
			e.reference_target, e.in_table, e.subpath, e.line_start, e.line_end FROM edges e
			JOIN nodes s ON s.id=e.source_id JOIN nodes d ON d.id=e.target_id`},
		{"meta", `SELECT n.node_key, m.key, m.value, m.line, m.sort_value, m.value_type
			FROM meta m JOIN nodes n ON n.id=m.node_id`},
		{"build_files", "SELECT path, kind, link_count, warnings FROM build_files"},
		{"build_links", `SELECT l.source_path, l.ordinal, l.dependency, f.key, f.type, f.value
			FROM build_links l, json_each(l.link) f`},
	}
	var snapshot strings.Builder
	for _, query := range queries {
		fmt.Fprintln(&snapshot, query.table)
		rows := indexRowsJSON(t, db, query.sql)
		slices.Sort(rows)
		for _, row := range rows {
			fmt.Fprintln(&snapshot, row)
		}
	}
	return snapshot.String()
}

var interpretationCorpus = map[string]map[string]string{
	"container-fences": {
		"Source.md": "> -\t~~~text\n>   [[Hidden]] #hidden\n>   ~~~\n>   [[Keep]]\n\n    ~~~\n[[Keep]] #visible\n",
		"Keep.md":   "",
	},
	"explicit-markdown-paths": {
		"notes/Source.md": "[dot](...md#H)\n[case](./F.MD)\n[ref][encoded]\n[encoded]: /notes/nested/../F%2eMD\n",
		"notes/...md":     "",
		"notes/F.MD":      "",
		"notes/F.MD.md":   "",
		"F.MD":            "",
	},
	"frontmatter-physical-lines": {
		"mdhop.toml": "[meta]\nlink_keys = ['path', '関連']\n",
		"Source.md": "---\r\npath: >-\r\n  dir/Target\r\n  Page.md\r\n" +
			"status: active\u0085kind: note\r\n関連: [Target, \u2028\"[[Target]]\", '[[Target]]']\u2029tags: topic/child\r\n---\r\n[[Target]]\r\n",
		"dir/Target Page.md": "",
		"Target.md":          "",
	},
	"meta-sort-values": {
		"mdhop.toml": `[meta.types]
date = "date"
priority = "number"
release = "semver"
[meta.types.severity]
ordered = ["low", "high"]
`,
		"Source.md": "---\ndate: 2024-03-15\npriority: [-2.5, 42]\nrelease: 1.2.3-beta\nseverity: high\ntitle: 漢字\n---\n",
	},
	"nfd-paths": {
		"notes/Cafe\u0301.md": "# Café\n",
		"notes/Source.md":     "[[Café]]\n[normalized](Cafe%CC%81.md#Café)\n",
	},
	"outside-vault": {
		"mdhop.toml": "[meta]\nlink_keys = ['path']\n",
		"docs/Source.md": "---\nwiki: '[[../../Outside]]'\npath: '../../Outside.md'\n---\n[up](../../Outside.md)\n" +
			"[root](/sub/../../Outside.md)\n[encoded](%2E%2E/%2E%2E/Outside.md)\n[[sub/../../Outside]]\n![[../../Outside#H|shown]]\n" +
			"[outside][ref] [see [[Keep]]][ref]\n[ref]: ../../Outside.md\n\n[keep](nested/../Keep.md)\n",
		"docs/Keep.md":    "",
		"docs/Outside.md": "# Same basename\n",
	},
	"quoted-reference-labels": {
		"Source.md": "> [alpha\r\n> beta]\r\n\r\n[alpha beta]: Target.md#Heading\r\n",
		"Target.md": "# Heading\n",
	},
	"quoted-table-cells": {
		"Source.md": "> > | A | B |\n> > | --- | --- |\n> > | [[Keep\\|shown]] | `[[Hidden]]` |\n" +
			"> > | `open | [[Keep]] |\n> > | close` | [[Split\\\\|label]] #visible |\n> | [[Keep\\|outside table]] |\n",
		"Keep.md": "",
	},
	"table-atx-headings": {
		"Source.md": "A | B\n--- | ---\n####### row | [[Keep\\|shown]]\n###### heading\nrow | [[Keep\\|outside table]]\n",
		"Keep.md":   "",
	},
}
