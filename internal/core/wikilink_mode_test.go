package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

func buildStrict(vault string, locations ...Locations) (*BuildResult, error) {
	mode := linkmodel.WikilinkStrict
	return BuildWithMode(vault, false, &mode, nil, locations...)
}

func buildFullStrict(vault string, locations ...Locations) (*BuildResult, error) {
	mode := linkmodel.WikilinkStrict
	return BuildWithMode(vault, true, &mode, nil, locations...)
}

func buildStrictVault(t *testing.T, vault string) {
	t.Helper()
	if _, err := buildStrict(vault); err != nil {
		t.Fatal(err)
	}
}

func writeStrictWikilinkConfig(t *testing.T, vault string) {
	t.Helper()
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode = 'strict'\n")
}

func requireWikilinkMode(t *testing.T, vault string, mode linkmodel.WikilinkMode, locations ...Locations) {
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
	if _, err := buildStrict(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkMode(t, vault, linkmodel.WikilinkStrict)
	requireWikilinkTarget(t, vault, "a/Source.md", "[[N]]", "N.md", 1)

	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode = 'nearest'\n")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "a/Source.md", "[[N]]", "a/N.md", 1)
	strict := linkmodel.WikilinkStrict
	if _, err := BuildWithMode(vault, false, &strict, nil, alternate); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []linkmodel.WikilinkMode{"", "unknown", "Nearest"} {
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
	requireWikilinkMode(t, vault, linkmodel.WikilinkNearest)
	requireWikilinkMode(t, vault, linkmodel.WikilinkStrict, alternate)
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
	requireWikilinkMode(t, vault, linkmodel.WikilinkNearest)
	requireWikilinkTarget(t, vault, "a/Source.md", "[[N]]", "a/N.md", 1)
}

func TestNewAndExistingIndexWikilinkModes(t *testing.T) {
	for _, placement := range []string{"cache", "explicit"} {
		t.Run(placement, func(t *testing.T) {
			for _, build := range []struct {
				name string
				run  func(string, ...Locations) (*BuildResult, error)
			}{
				{"build", Build}, {"full", BuildFull},
			} {
				t.Run(build.name, func(t *testing.T) {
					vault := t.TempDir()
					var locations []Locations
					if placement == "explicit" {
						locations = []Locations{{DBPath: filepath.Join(t.TempDir(), "chosen.sqlite")}}
					}
					buildTestWrite(t, vault, "a/Source.md", "[[N]]\n")
					buildTestWrite(t, vault, "a/N.md", "")
					buildTestWrite(t, vault, "N.md", "")
					if _, err := build.run(vault, locations...); err != nil {
						t.Fatal(err)
					}
					requireWikilinkMode(t, vault, linkmodel.WikilinkNearest, locations...)
					requireWikilinkTarget(t, vault, "a/Source.md", "[[N]]", "a/N.md", 1, locations...)
				})
			}
		})
	}
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, "A.md", "")
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			buildTestWrite(t, vault, "B.md", "")
			for _, build := range []func(string, ...Locations) (*BuildResult, error){Build, BuildFull} {
				if _, err := build(vault); err != nil {
					t.Fatal(err)
				}
				requireWikilinkMode(t, vault, mode)
			}
		})
	}
	t.Run("legacy full", func(t *testing.T) {
		vault := t.TempDir()
		buildTestWrite(t, vault, "a/Source.md", "[[N]]\n")
		buildTestWrite(t, vault, "a/N.md", "")
		buildTestWrite(t, vault, "N.md", "")
		if _, err := buildStrict(vault); err != nil {
			t.Fatal(err)
		}
		db := openTestDB(t, dbPath(vault))
		if _, err := db.Exec("DROP TABLE index_settings; PRAGMA user_version=20"); err != nil {
			t.Fatal(err)
		}
		db.Close()
		if _, err := BuildFull(vault); err != nil {
			t.Fatal(err)
		}
		requireWikilinkMode(t, vault, linkmodel.WikilinkStrict)
		requireWikilinkTarget(t, vault, "a/Source.md", "[[N]]", "N.md", 1)
	})
}

func TestBuildReparsesUnchangedNotesFromOldInterpretations(t *testing.T) {
	const fence = "    ~~~\n[[Target]] #visible\n"
	const table = "> | Link |\n> | --- |\n> | [[Target\\|shown]] #visible |\n"
	const tableCells = "| A | B |\n| --- | --- |\n| [[Missing" + `\\` + "|shown]] [[Target]] #visible |\n"
	const quotedReference = "> [alpha\n> beta]\n\n[alpha beta]: Target.md\n"
	const longHashTable = "A | B\n--- | ---\n####### row | [[Target\\|shown]]\n"
	for _, tc := range []struct {
		name      string
		mode      linkmodel.WikilinkMode
		legacySQL string
		body      string
		want      []string
	}{
		{"unrecorded", linkmodel.WikilinkStrict, "DROP TABLE index_settings; PRAGMA user_version=20", fence, []string{"[[Target]]", "#visible"}},
		{"strict", linkmodel.WikilinkStrict, "PRAGMA user_version=21", fence, []string{"[[Target]]", "#visible"}},
		{"nearest", linkmodel.WikilinkNearest, "PRAGMA user_version=21", fence, []string{"[[Target]]", "#visible"}},
		{"off", linkmodel.WikilinkOff, "PRAGMA user_version=21", fence, []string{"#visible"}},
		{"quoted table strict", linkmodel.WikilinkStrict, "PRAGMA user_version=22", table, []string{`[[Target\|shown]]`, "#visible"}},
		{"quoted table nearest", linkmodel.WikilinkNearest, "PRAGMA user_version=22", table, []string{`[[Target\|shown]]`, "#visible"}},
		{"quoted table off", linkmodel.WikilinkOff, "PRAGMA user_version=22", table, []string{"#visible"}},
		{"table cells strict", linkmodel.WikilinkStrict, "PRAGMA user_version=23", tableCells, []string{"[[Target]]", "#visible"}},
		{"table cells nearest", linkmodel.WikilinkNearest, "PRAGMA user_version=23", tableCells, []string{"[[Target]]", "#visible"}},
		{"table cells off", linkmodel.WikilinkOff, "PRAGMA user_version=23", tableCells, []string{"#visible"}},
		{"quoted reference", linkmodel.WikilinkNearest, "PRAGMA user_version=26", quotedReference, []string{"[alpha\n> beta]"}},
		{"long hash table row", linkmodel.WikilinkStrict, "PRAGMA user_version=27", longHashTable, []string{`[[Target\|shown]]`}},
		{"before frontmatter key constraint", linkmodel.WikilinkNearest, "PRAGMA user_version=29", "---\nrelated: '[[Target]]'\n---\n[[Target]]\n", []string{"[[Target]]", "[[Target]]"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			loc := Locations{DBPath: filepath.Join(t.TempDir(), "chosen.sqlite")}
			const source = "Source.md"
			buildTestWrite(t, vault, source, tc.body)
			buildTestWrite(t, vault, "Target.md", "")
			if _, err := BuildWithMode(vault, false, &tc.mode, nil, loc); err != nil {
				t.Fatal(err)
			}
			db := openTestDB(t, loc.DBPath)
			if _, err := db.Exec("DELETE FROM edges; DELETE FROM build_links; " + tc.legacySQL); err != nil {
				t.Fatal(err)
			}
			var edges int
			err := db.QueryRow("SELECT COUNT(*) FROM edges").Scan(&edges)
			if closeErr := db.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			if err != nil || edges != 0 {
				t.Fatalf("old interpretation fixture has %d edges, error %v", edges, err)
			}

			testutil.AssertVaultUntouched(t, vault, loc.DBPath, func() {
				if _, err := Stats(vault, StatsOptions{}, loc); !errors.Is(err, ErrIndexRequiresRebuild) {
					t.Fatalf("stats with old index = %v, want rebuild", err)
				}
			})
			testutil.AssertVaultUntouched(t, vault, loc.DBPath, func() {
				if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{source}}, loc); !errors.Is(err, ErrIndexRequiresRebuild) {
					t.Fatalf("update with old index = %v, want rebuild", err)
				}
			})
			result, err := BuildWithOptions(vault, BuildOptions{IncludeRetargeted: true}, nil, loc)
			if err != nil {
				t.Fatal(err)
			}
			if result.Comparison == nil || result.Comparison.Compared {
				t.Fatalf("build comparison = %+v, want incompatible previous index", result.Comparison)
			}
			requireWikilinkMode(t, vault, tc.mode, loc)
			var links []string
			for _, edge := range queryEdges(t, vault, source, loc) {
				links = append(links, edge.rawLink)
			}
			if !slices.Equal(links, tc.want) {
				t.Fatalf("links of unchanged source = %q, want %q", links, tc.want)
			}
			if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{source}}, loc); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWikilinkModeSnapshot(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "a/Source.md", "[[N]]\n")
	buildTestWrite(t, vault, "a/N.md", "")
	buildTestWrite(t, vault, "N.md", "")
	if _, err := buildStrict(vault); err != nil {
		t.Fatal(err)
	}
	old, closeOld, err := openReadIndex(vault)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOld()
	nearest := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, false, &nearest, nil); err != nil {
		t.Fatal(err)
	}
	mode, err := indexdb.WikilinkMode(old)
	if err != nil || mode != linkmodel.WikilinkStrict {
		t.Fatalf("open snapshot mode = %s (%v)", mode, err)
	}
	got, _, err := resolveBasenameFromDB(old, vaultpath.Normalize("a/Source.md"), "N", linkOccur{})
	if err != nil {
		t.Fatal(err)
	}
	target, err := fetchNodeResult(old, got, "")
	if err != nil || target.Path != "N.md" {
		t.Fatalf("open snapshot target = %+v (%v), want N.md", target, err)
	}
	requireWikilinkMode(t, vault, linkmodel.WikilinkNearest)
	requireWikilinkTarget(t, vault, "a/Source.md", "[[N|other]]", "a/N.md", 0)
}

func TestMigrateKeepsLegacyWikilinkMode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		legacy linkmodel.WikilinkMode
		config linkmodel.WikilinkMode
		want   linkmodel.WikilinkMode
	}{
		{"nearest", linkmodel.WikilinkNearest, linkmodel.WikilinkStrict, linkmodel.WikilinkNearest},
		{"off", linkmodel.WikilinkOff, linkmodel.WikilinkStrict, linkmodel.WikilinkOff},
		{"strict", linkmodel.WikilinkStrict, linkmodel.WikilinkNearest, linkmodel.WikilinkStrict},
		{"unrecorded", linkmodel.WikilinkStrict, linkmodel.WikilinkNearest, linkmodel.WikilinkStrict},
		{"missing with config", "", linkmodel.WikilinkStrict, linkmodel.WikilinkStrict},
		{"missing without config", "", "", linkmodel.WikilinkNearest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, "A.md", "")
			legacyDB := filepath.Join(vault, dataDirName, dbFileName)
			if tc.legacy != "" {
				if _, err := BuildWithMode(vault, false, &tc.legacy, nil, Locations{DBPath: legacyDB}); err != nil {
					t.Fatal(err)
				}
				db := openTestDB(t, legacyDB)
				versionSQL := "PRAGMA user_version=21"
				if tc.name == "unrecorded" {
					versionSQL = "DROP TABLE index_settings; PRAGMA user_version=20"
				}
				if _, err := db.Exec(versionSQL); err != nil {
					t.Fatal(err)
				}
				db.Close()
			}
			if tc.config != "" {
				buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode = '"+string(tc.config)+"'\n")
			}
			if _, err := Migrate(vault); err != nil {
				t.Fatal(err)
			}
			requireWikilinkMode(t, vault, tc.want)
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
	if err != nil || len(result.Outgoing.Value()) != 1 || result.Outgoing.Value()[0].Path != "b/N.md" {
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
			paths := make([]vaultpath.Path, 0, len(tc.paths))
			for _, path := range tc.paths {
				paths = append(paths, vaultpath.Normalize(path))
			}
			maps := resolveMapsForMode(paths, nil, linkmodel.WikilinkNearest, nil)
			got, _, found := maps.lookupBasename(vaultpath.Normalize(tc.source), "n")
			if !found || got.String() != tc.want {
				t.Fatalf("lookup from %s = %s, want %s", tc.source, got, tc.want)
			}
		})
	}
}

func TestBuildRepairsInvalidStoredWikilinkModeWithExplicitFull(t *testing.T) {
	for _, tc := range []struct {
		name, corrupt, diagnostic string
	}{
		{"missing", "DELETE FROM index_settings", "index wikilink mode is missing"},
		{"unknown", "PRAGMA ignore_check_constraints=ON; UPDATE index_settings SET wikilink_mode='unknown'", "invalid wikilink mode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, "A.md", "")
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			db := openTestDB(t, dbPath(vault))
			if _, err := db.Exec(tc.corrupt); err != nil {
				t.Fatal(err)
			}
			db.Close()
			if _, err := Stats(vault, StatsOptions{}); err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("stats with %s stored mode = %v, want %q", tc.name, err, tc.diagnostic)
			}
			db = openTestDB(t, dbPath(vault))
			if _, err := db.Exec("PRAGMA user_version=21"); err != nil {
				t.Fatal(err)
			}
			db.Close()
			for _, build := range []func(string, ...Locations) (*BuildResult, error){Build, BuildFull} {
				if _, err := build(vault); err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
					t.Fatalf("build with %s v21 mode = %v, want %q", tc.name, err, tc.diagnostic)
				}
			}
			if _, err := buildFullStrict(vault); err != nil {
				t.Fatal(err)
			}
			requireWikilinkMode(t, vault, linkmodel.WikilinkStrict)
		})
	}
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
