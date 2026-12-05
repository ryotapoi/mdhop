package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func requireWikilinkMode(t *testing.T, vault string, mode WikilinkMode, locations ...Locations) {
	t.Helper()
	stats, err := Stats(vault, StatsOptions{Fields: []string{FieldStatsWikilinkMode}}, locations...)
	if err != nil || stats.WikilinkMode != mode {
		t.Fatalf("stats = %+v (%v), want mode %s", stats, err, mode)
	}
}

func requireWikilinkTarget(t *testing.T, vault, source, link, target string, line int, locations ...Locations) {
	t.Helper()
	got, err := resolve(vault, source, link, line, locations...)
	if err != nil || got.Path != target || got.Exists != (target != "") {
		t.Fatalf("resolve %s:%d %s = %+v (%v), want %q", source, line, link, got, err, target)
	}
}

func TestWikilinkModeSelectionAndFailedSwitch(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "a/Source.md", "[[N]]\n")
	buildTestWrite(t, vault, "a/N.md", "# Near\n")
	buildTestWrite(t, vault, "N.md", "# Root\n")
	alternate := Locations{DBPath: filepath.Join(t.TempDir(), "other.sqlite")}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkMode(t, vault, WikilinkStrict)
	requireWikilinkTarget(t, vault, "a/Source.md", "[[N]]", "N.md", 1)

	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode = 'nearest'\n")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "a/Source.md", "[[N]]", "a/N.md", 1)
	strict := WikilinkStrict
	if _, err := BuildWithMode(vault, false, &strict, nil, alternate); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []WikilinkMode{"", "off", "Nearest"} {
		if _, err := BuildWithMode(vault, false, &invalid, nil); err == nil {
			t.Fatalf("build accepted explicit mode %q", invalid)
		}
		buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode = '"+string(invalid)+"'\n")
		if _, err := Build(vault); err == nil {
			t.Fatalf("build accepted config mode %q", invalid)
		}
	}
	if err := os.Remove(filepath.Join(vault, "mdhop.toml")); err != nil {
		t.Fatal(err)
	}
	if _, err := BuildFull(vault); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault, alternate); err != nil {
		t.Fatal(err)
	}
	requireWikilinkMode(t, vault, WikilinkNearest)
	requireWikilinkMode(t, vault, WikilinkStrict, alternate)
	requireWikilinkTarget(t, vault, "a/Source.md", "[[N|different spelling]]", "a/N.md", 0)

	before := mustReadFile(t, dbPath(vault))
	if err := os.Remove(filepath.Join(vault, "N.md")); err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, "b/N.md", "# Other\n")
	if _, err := BuildWithMode(vault, false, &strict, nil); err == nil || !strings.Contains(err.Error(), "ambiguous link:") || !strings.Contains(err.Error(), "--wikilink-mode nearest") {
		t.Fatalf("strict switch = %v", err)
	}
	if !bytes.Equal(before, mustReadFile(t, dbPath(vault))) {
		t.Fatal("failed switch replaced the active index")
	}
	requireWikilinkMode(t, vault, WikilinkNearest)
	requireWikilinkTarget(t, vault, "a/Source.md", "[[N]]", "a/N.md", 1)
}

func TestWikilinkModeReadingVersionAndSnapshot(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "a/Source.md", "[[N]]\n")
	buildTestWrite(t, vault, "a/N.md", "")
	buildTestWrite(t, vault, "N.md", "")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, dbPath(vault))
	if _, err := db.Exec("DROP TABLE index_settings; PRAGMA user_version = 20"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	requireWikilinkMode(t, vault, WikilinkStrict)
	if _, err := Update(vault, UpdateOptions{Files: []string{"a/Source.md"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	db = openTestDB(t, dbPath(vault))
	version, err := indexVersion(db)
	if err != nil || version != 21 {
		t.Fatalf("new index version = %d (%v), want 21", version, err)
	}
	db.Close()
	if _, err := Update(vault, UpdateOptions{Files: []string{"a/Source.md"}}); err != nil {
		t.Fatal(err)
	}
	requireWikilinkMode(t, vault, WikilinkStrict)
	old, closeOld, err := openReadIndex(vault)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOld()
	nearest := WikilinkNearest
	if _, err := BuildWithMode(vault, false, &nearest, nil); err != nil {
		t.Fatal(err)
	}
	mode, err := wikilinkModeFromIndex(old)
	if err != nil || mode != WikilinkStrict {
		t.Fatalf("open snapshot mode = %s (%v)", mode, err)
	}
	got, _, err := resolveBasenameFromDB(old, logicalPathOf("a/Source.md"), "N", linkOccur{})
	if err != nil {
		t.Fatal(err)
	}
	target, err := fetchNodeResult(old, got, "")
	if err != nil || target.Path != "N.md" {
		t.Fatalf("open snapshot target = %+v (%v), want N.md", target, err)
	}
	requireWikilinkMode(t, vault, WikilinkNearest)
	requireWikilinkTarget(t, vault, "a/Source.md", "[[N|other]]", "a/N.md", 0)
}

func TestMigrateKeepsLegacyWikilinkMode(t *testing.T) {
	for _, legacy := range []string{"nearest", "unrecorded", "missing"} {
		t.Run(legacy, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, "A.md", "")
			legacyDB := filepath.Join(vault, dataDirName, dbFileName)
			if legacy != "missing" {
				mode := WikilinkNearest
				if _, err := BuildWithMode(vault, false, &mode, nil, Locations{DBPath: legacyDB}); err != nil {
					t.Fatal(err)
				}
				if legacy == "unrecorded" {
					db := openTestDB(t, legacyDB)
					if _, err := db.Exec("DROP TABLE index_settings; PRAGMA user_version=20"); err != nil {
						t.Fatal(err)
					}
					db.Close()
				}
			}
			config, want := WikilinkStrict, WikilinkNearest
			if legacy == "unrecorded" || legacy == "missing" {
				config, want = WikilinkNearest, WikilinkStrict
			}
			if legacy == "missing" {
				want = WikilinkNearest
			}
			buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode = '"+string(config)+"'\n")
			if _, err := Migrate(vault); err != nil {
				t.Fatal(err)
			}
			requireWikilinkMode(t, vault, want)
		})
	}
}

func TestNearestWikilinkRoutesAndIncremental(t *testing.T) {
	vault := t.TempDir()
	for path, body := range map[string]string{
		"mdhop.toml":  "[build]\nwikilink_mode='nearest'\n[meta]\nlink_keys=['raw']\n",
		"a/Source.md": "---\nrelated: '[[N]]'\nraw: N\n---\n[[N]]\n![[N]]\n[[a/z/N]]\n[N](z/N.md)\n[[photo.png]]\n[[picture.png]]\n",
		"b/Source.md": "[[N]]\n",
		"a/x/y/N.md":  "", "a/z/N.md": "", "b/N.md": "", "N.md": "",
		"a/photo.png": "", "b/photo.png.md": "",
		"a/z/picture.png": "", "picture.png": "",
	} {
		buildTestWrite(t, vault, path, body)
	}
	assertBuildMatchesFull(t, vault)
	for _, item := range []struct {
		raw, path string
		line      int
	}{
		{"[[N]]", "a/x/y/N.md", 2},
		{"N", "a/x/y/N.md", 3},
		{"[[N]]", "a/x/y/N.md", 5},
		{"[[N]]", "a/x/y/N.md", 6},
		{"[[a/z/N]]", "a/z/N.md", 7},
		{"[N](z/N.md)", "a/z/N.md", 8},
		{"[[photo.png]]", "b/photo.png.md", 9},
		{"[[picture.png]]", "a/z/picture.png", 10},
	} {
		requireWikilinkTarget(t, vault, "a/Source.md", item.raw, item.path, item.line)
	}
	if _, err := Query(vault, EntrySpec{Name: "N"}, QueryOptions{}); !errors.Is(err, ErrAmbiguousName) {
		t.Fatalf("query by ambiguous basename = %v", err)
	}
	result, err := Query(vault, EntrySpec{File: "b/Source.md"}, QueryOptions{Relations: []string{FieldQueryOutgoing}})
	if err != nil || len(result.Outgoing) != 1 || result.Outgoing[0].Path != "b/N.md" {
		t.Fatalf("b/Source.md outgoing query = %+v (%v)", result, err)
	}
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='strict'\n[meta]\nlink_keys=['raw']\n")
	meta, err := MetaCheck(vault, MetaCheckOptions{Keys: []string{"related", "raw"}, Kind: MetaKindAuto})
	if err != nil || len(meta.Issues) != 0 {
		t.Fatalf("meta-check used config instead of index mode: %+v (%v)", meta, err)
	}
	requireWikilinkTarget(t, vault, "a/Source.md", "[[N|fallback]]", "a/x/y/N.md", 0)
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='nearest'\n[meta]\nlink_keys=['raw']\n")
	buildTestWrite(t, vault, "a/N.md", "")
	assertBuildMatchesFull(t, vault)
	requireWikilinkTarget(t, vault, "a/Source.md", "[[N]]", "a/N.md", 5)
	requireWikilinkTarget(t, vault, "b/Source.md", "[[N]]", "b/N.md", 1)
	for _, path := range []string{"a/N.md", "a/x/y/N.md", "a/z/N.md"} {
		if err := os.Remove(filepath.Join(vault, path)); err != nil {
			t.Fatal(err)
		}
	}
	assertBuildMatchesFull(t, vault)
	requireWikilinkTarget(t, vault, "a/Source.md", "[[N]]", "N.md", 5)
	requireWikilinkTarget(t, vault, "b/Source.md", "[[N]]", "b/N.md", 1)
}

func TestNearestWikilinkDirectoryOrder(t *testing.T) {
	for _, tc := range []struct {
		source, want string
		paths        []string
	}{
		{"a/sub/Source.md", "a/sub/child/N.md", []string{"a/N.md", "a/sub/child/N.md", "N.md"}},
		{"a/sub/Source.md", "a/N.md", []string{"a/other/N.md", "a/N.md", "N.md"}},
		{"a/Source.md", "a/X/deep/N.md", []string{"a/x/N.md", "a/X/deep/N.md", "a/z/N.md"}},
		{"Source.md", "ä/N.md", []string{"Ö/deep/N.md", "ä/N.md"}},
		{"Source.md", "N.md", []string{"n.md", "N.md"}},
	} {
		t.Run(tc.want, func(t *testing.T) {
			paths := make([]logicalPath, 0, len(tc.paths))
			for _, path := range tc.paths {
				paths = append(paths, logicalPathOf(path))
			}
			maps := resolveMapsForMode(paths, nil, WikilinkNearest, nil)
			got, _, found := maps.lookupBasename(logicalPathOf(tc.source), "n")
			if !found || got.normalized != tc.want {
				t.Fatalf("lookup from %s = %s, want %s", tc.source, got, tc.want)
			}
		})
	}
}

func TestNearestRejectsUnsupportedWritesBeforeMutation(t *testing.T) {
	vault := t.TempDir()
	work := t.TempDir()
	const source = "---\nstate: draft\n---\n[[docs/N]]\n"
	buildTestWrite(t, vault, "Source.md", source)
	buildTestWrite(t, vault, "docs/N.md", "")
	buildTestWrite(t, work, "settings.toml", "[build]\nwikilink_mode='strict'\n")
	location := Locations{DBPath: filepath.Join(work, "nearest.sqlite"), ConfigPath: filepath.Join(work, "settings.toml")}
	mode := WikilinkNearest
	if _, err := BuildWithMode(vault, false, &mode, nil, location); err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, "New.md", "# Unindexed\n")
	template := MoveTemplateOptions{From: "Source.md", Template: "other/{basename}"}
	scanOptions := DisambiguateOptions{Name: "N", Target: "docs/N.md"}
	beforeVault, beforeDB := buildPlacementTree(t, vault), mustReadFile(t, location.DBPath)
	for _, operation := range []struct {
		name string
		run  func() error
	}{
		{"add", func() error { _, err := Add(vault, AddOptions{Files: []string{"New.md"}}, location); return err }},
		{"update", func() error {
			_, err := Update(vault, UpdateOptions{Files: []string{"Source.md"}}, location)
			return err
		}},
		{"delete", func() error {
			_, err := Delete(vault, DeleteOptions{Files: []string{"docs"}, RemoveFiles: true}, location)
			return err
		}},
		{"set", func() error {
			_, err := Set(vault, SetOptions{File: "Source.md", Key: "state", Value: "done"}, location)
			return err
		}},
		{"move", func() error {
			_, err := Move(vault, MoveOptions{From: "Source.md", To: "Moved.md"}, location)
			return err
		}},
		{"move-dir", func() error {
			_, err := MoveDir(vault, MoveDirOptions{FromDir: "docs", ToDir: "other"}, location)
			return err
		}},
		{"move-template", func() error { _, err := MoveTemplate(vault, template, location); return err }},
		{"plan-template", func() error { _, err := PlanMoveTemplate(vault, template, location); return err }},
		{"disambiguate", func() error { _, err := Disambiguate(vault, scanOptions, location); return err }},
		{"disambiguate-scan", func() error { _, err := DisambiguateScan(vault, scanOptions, location); return err }},
		{"simplify", func() error { _, err := Simplify(vault, SimplifyOptions{}, location); return err }},
		{"convert", func() error { _, err := Convert(vault, ConvertOptions{ToFormat: "markdown"}, location); return err }},
		{"repair", func() error { _, err := Repair(vault, RepairOptions{}, location); return err }},
	} {
		t.Run(operation.name, func(t *testing.T) {
			if err := operation.run(); err == nil || !strings.Contains(err.Error(), "wikilink mode nearest is not supported") {
				t.Fatalf("operation error = %v", err)
			}
			if got := buildPlacementTree(t, vault); !reflect.DeepEqual(got, beforeVault) {
				t.Fatalf("vault state changed: %v", got)
			}
			if !bytes.Equal(beforeDB, mustReadFile(t, location.DBPath)) {
				t.Fatal("index bytes changed")
			}
			if _, err := os.Stat(location.DBPath + mutationRecordSuffix); !os.IsNotExist(err) {
				t.Fatalf("interruption record stat = %v", err)
			}
		})
	}
}

func TestScanWikilinkModeUsesConfigOnlyWithoutSelectedIndex(t *testing.T) {
	vault, work := t.TempDir(), t.TempDir()
	const source = "[[docs/N]]\n"
	buildTestWrite(t, vault, "Source.md", source)
	buildTestWrite(t, vault, "docs/N.md", "")
	buildTestWrite(t, work, "settings.toml", "[build]\nwikilink_mode='nearest'\n")
	locations := Locations{DBPath: filepath.Join(work, "missing.sqlite"), ConfigPath: filepath.Join(work, "settings.toml")}
	if _, err := Simplify(vault, SimplifyOptions{}, locations); err == nil || !strings.Contains(err.Error(), "wikilink mode nearest is not supported") {
		t.Fatalf("index-free simplify error = %v", err)
	}
	if _, err := os.Stat(locations.DBPath); !os.IsNotExist(err) {
		t.Fatalf("index was created during mode selection: %v", err)
	}
	if got := string(mustReadFile(t, filepath.Join(vault, "Source.md"))); got != source {
		t.Fatalf("index-free simplify changed source to %q", got)
	}
	strict := WikilinkStrict
	if _, err := BuildWithMode(vault, false, &strict, nil, locations); err != nil {
		t.Fatal(err)
	}
	result, err := Simplify(vault, SimplifyOptions{}, locations)
	if err != nil || len(result.Rewritten) != 1 {
		t.Fatalf("strict index simplify = %+v (%v)", result, err)
	}
	if got := string(mustReadFile(t, filepath.Join(vault, "Source.md"))); got != "[[N]]\n" {
		t.Fatalf("strict simplify source = %q", got)
	}
}

func TestBuildRepairsInvalidStoredWikilinkModeWithExplicitFull(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "A.md", "")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, dbPath(vault))
	if _, err := db.Exec("DELETE FROM index_settings"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := Stats(vault, StatsOptions{}); err == nil {
		t.Fatal("stats accepted a v21 index with no recorded mode")
	}
	if _, err := Build(vault); err == nil {
		t.Fatal("build reused a v21 index with no recorded mode")
	}
	mode := WikilinkNearest
	if _, err := BuildWithMode(vault, true, &mode, nil); err != nil {
		t.Fatal(err)
	}
	requireWikilinkMode(t, vault, mode)
}

func TestNearestWikilinkUsesOriginalSpellingAfterNFCTie(t *testing.T) {
	vault := t.TempDir()
	const decomposed = "I\u0307"
	const composed = "İ"
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='nearest'\n")
	buildTestWrite(t, vault, "Source.md", "[[N]]\n")
	buildTestWrite(t, vault, decomposed+"/N.md", "# N\n")
	buildTestWrite(t, vault, "i/N.md", "# N\n")
	before, err := os.Stat(filepath.Join(vault, decomposed, "N.md"))
	if err != nil {
		t.Fatal(err)
	}
	lower, err := os.Stat(filepath.Join(vault, "i", "N.md"))
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, lower) {
		t.Skip("filesystem aliases the two directory entries")
	}
	hasDirSpelling := func(name string) bool {
		t.Helper()
		entries, err := os.ReadDir(vault)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.Name() == name {
				return true
			}
		}
		return false
	}
	if !hasDirSpelling(decomposed) {
		t.Skip("filesystem does not preserve decomposed directory spellings")
	}

	assertBuildMatchesFull(t, vault)
	requireWikilinkTarget(t, vault, "Source.md", "[[N]]", composed+"/N.md", 1)
	requireWikilinkTarget(t, vault, "Source.md", "[[N|fallback]]", composed+"/N.md", 0)

	if err := os.Rename(filepath.Join(vault, decomposed), filepath.Join(vault, composed)); err != nil {
		t.Fatal(err)
	}
	if !hasDirSpelling(composed) {
		t.Skip("filesystem does not preserve composed directory spellings")
	}
	after, err := os.Stat(filepath.Join(vault, composed, "N.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || signatureOf(before) != signatureOf(after) {
		t.Fatal("directory rename changed the candidate's identity or signature")
	}
	assertBuildMatchesFull(t, vault)
	requireWikilinkTarget(t, vault, "Source.md", "[[N]]", "i/N.md", 1)
	requireWikilinkTarget(t, vault, "Source.md", "[[N|fallback]]", "i/N.md", 0)
}
