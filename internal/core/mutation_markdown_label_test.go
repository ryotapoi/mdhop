package core

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestMutationReindexesMarkdownLabels(t *testing.T) {
	for _, command := range []string{"move", "add", "disambiguate"} {
		for _, outer := range []struct {
			name, suffix, definitions string
			kind                      linkmodel.LinkType
		}{
			{"inline", "(Kept.md)", "", linkmodel.Markdown},
			{"reference", "[r]", "\n[r]: Kept.md\n", linkmodel.MarkdownReference},
		} {
			t.Run(command+"/"+outer.name, func(t *testing.T) {
				root := t.TempDir()
				vault := filepath.Join(root, "vault")
				actual := Locations{DBPath: filepath.Join(root, "mutation.sqlite")}
				full := Locations{DBPath: filepath.Join(root, "full.sqlite")}
				const source = "Source.md"
				const originalTarget = "one/A.md"
				const untouched = "\n[unchanged](Other.md)\n"
				body := func(wiki, suffix string) string {
					return "[see " + wiki + "]" + suffix + "\n" + untouched + outer.definitions
				}
				buildTestWrite(t, vault, source, body("[[A|shown]]", outer.suffix))
				for _, path := range []string{originalTarget, "Kept.md", "Other.md"} {
					buildTestWrite(t, vault, path, "# "+path+"\n")
				}
				if _, err := buildFullStrict(vault, actual); err != nil {
					t.Fatal(err)
				}

				target, wiki := originalTarget, "[[one/A|shown]]"
				switch command {
				case "move":
					target, wiki = "two/Renamed.md", "[[two/Renamed|shown]]"
					if _, err := runMutationMove(t, vault, MoveOptions{From: originalTarget, To: target}, actual); err != nil {
						t.Fatal(err)
					}
				case "add":
					buildTestWrite(t, vault, "two/A.md", "# Other A\n")
					if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{"two/A.md"}, AutoDisambiguate: true}, actual); err != nil {
						t.Fatal(err)
					}
				case "disambiguate":
					if _, err := runMutationDisambiguate(t, vault, DisambiguateOptions{Name: "A", Target: target}, actual); err != nil {
						t.Fatal(err)
					}
				}
				checkIndex := func(suffix, outerTarget string) {
					t.Helper()
					if got, want := string(mustReadFile(t, filepath.Join(vault, source))), body(wiki, suffix); !reflect.DeepEqual(got, want) {
						t.Fatalf("body got %q, want %q", got, want)
					}
					links := readMutationLinks(t, actual.DBPath)
					for _, want := range []mutationLink{
						{target: target, kind: linkmodel.Wikilink, targetType: linkmodel.NodeTypeNote, raw: wiki},
						{target: outerTarget, kind: outer.kind, targetType: linkmodel.NodeTypeNote, raw: "[see " + wiki + "]" + suffix},
					} {
						found := false
						for slot, got := range links {
							if slot.source == source && slot.line == 1 && reflect.DeepEqual(got, want) {
								found = true
								break
							}
						}
						if !found {
							t.Fatalf("source line 1 is missing %+v: got %+v", want, links)
						}
					}
					if _, err := buildFullStrict(vault, full); err != nil {
						t.Fatal(err)
					}
					got, want := buildSemantics(t, actual.DBPath), buildSemantics(t, full.DBPath)
					if !slices.Equal(got, want) {
						mutationOnly, fullOnly := mutationIndexDifference(got, want), mutationIndexDifference(want, got)
						t.Fatalf("index differs from full build:\nmutation only: %v\nfull only: %v", mutationOnly, fullOnly)
					}
				}
				checkIndex(outer.suffix, "Kept.md")

				if outer.kind.String() == "markdown" {
					const destination = "sub/Kept.md"
					if _, err := runMutationMove(t, vault, MoveOptions{From: "Kept.md", To: destination}, actual); err != nil {
						t.Fatal(err)
					}
					checkIndex("(/"+destination+")", destination)
				}
			})
		}
	}
}

func TestMutationProtectsShadowedMarkdownLabelTarget(t *testing.T) {
	for _, tc := range []struct {
		name, from, added, outer string
		kind                     linkmodel.NodeType
	}{
		{"add/note", "one/A.md", "two/A.md", "two/A.md.md", linkmodel.NodeTypeNote},
		{"add/asset", "one/A.png.md", "two/A.png.md", "two/A.png", linkmodel.NodeTypeAsset},
		{"move/note", "one/Old.md", "two/A.md", "two/A.md.md", linkmodel.NodeTypeNote},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			vault := filepath.Join(root, "vault")
			actual := Locations{DBPath: filepath.Join(root, "index.sqlite")}
			const source = "Source.md"
			wiki := "[[" + vaultpath.Basename(tc.from) + "]]"
			destination := strings.TrimSuffix(tc.outer, ".md")
			if tc.kind == linkmodel.NodeTypeAsset {
				destination = tc.outer
			}
			raw := "[see " + wiki + "](" + destination + ")"
			body := wiki + " [left](Kept.md) " + raw + "\n"
			buildTestWrite(t, vault, "Kept.md", "# Unchanged\n")
			buildTestWrite(t, vault, source, body)
			buildTestWrite(t, vault, tc.from, "# Inner target\n")
			buildTestWrite(t, vault, tc.outer, "# Outer target\n")
			if _, err := buildFullStrict(vault, actual); err != nil {
				t.Fatal(err)
			}
			old := readMutationLinks(t, actual.DBPath)[mutationLinkSlot{source: source, line: 1, ordinal: 3}]
			if old.target != tc.outer || old.targetType != tc.kind || old.raw != raw {
				t.Fatalf("outer link before the operation = %+v, want %s %s with raw %q", old, tc.kind, tc.outer, raw)
			}
			index := mustReadFile(t, actual.DBPath)
			var err error
			if strings.HasPrefix(tc.name, "add/") {
				buildTestWrite(t, vault, tc.added, "# Staged file\n")
				_, err = runMutationAdd(t, vault, AddOptions{Files: []string{tc.added}, AutoDisambiguate: true}, actual)
				if got := readVaultFile(t, vault, tc.added); got != "# Staged file\n" {
					t.Fatalf("staged file changed to %q", got)
				}
			} else {
				if _, err := runMutationMove(t, vault, MoveOptions{From: tc.from, To: tc.added}, actual); err != nil {
					t.Fatal(err)
				}
				const rewritten = "[see [[two/A]]](/two/A.md.md)"
				if got, want := readVaultFile(t, vault, source), "[[two/A]] [left](Kept.md) "+rewritten+"\n"; !reflect.DeepEqual(got, want) {
					t.Fatalf("source = %q, want %q", got, want)
				}
				outer := readMutationLinks(t, actual.DBPath)[mutationLinkSlot{source: source, line: 1, ordinal: 3}]
				if outer.target != tc.outer || outer.targetType != tc.kind || outer.raw != rewritten {
					t.Fatalf("outer link after move = %+v", outer)
				}
				return
			}
			if err == nil {
				t.Fatal("operation accepted a change to the original Markdown label target")
			}
			for _, want := range []string{source, raw, tc.outer} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q does not identify %q", err, want)
				}
			}
			for path, want := range map[string]string{source: body, tc.from: "# Inner target\n", tc.outer: "# Outer target\n", "Kept.md": "# Unchanged\n"} {
				if got := readVaultFile(t, vault, path); !reflect.DeepEqual(got, want) {
					t.Fatalf("%s changed to %q, want %q", path, got, want)
				}
			}
			assertUnchangedRewriteIndex(t, actual.DBPath, index)
			assertPathAbsent(t, actual.DBPath+mutationRecordSuffix)
		})
	}
}

func TestMutationAllowsMarkdownLabelWritesWithoutTargetLoss(t *testing.T) {
	for _, command := range []string{"add", "move"} {
		for _, shape := range []string{"phantom", "unrelated"} {
			t.Run(command+"/"+shape, func(t *testing.T) {
				root := t.TempDir()
				vault := filepath.Join(root, "vault")
				index := Locations{DBPath: filepath.Join(root, "index.sqlite")}
				const source = "Source.md"
				from := "one/A.md"
				wiki := "[[A]]"
				newWiki := "[[one/A]]"
				if command == "move" {
					from = "one/Old.md"
					wiki = "[[Old]]"
					newWiki = "[[two/A]]"
				}
				body := "[see " + wiki + "](two/A.md)\n"
				if shape == "unrelated" {
					body = wiki + "\n"
					buildTestWrite(t, vault, "SeparateSource.md", "[unrelated](two/A.md)\n")
					buildTestWrite(t, vault, "two/A.md.md", "# Existing note\n")
				}
				buildTestWrite(t, vault, source, body)
				buildTestWrite(t, vault, from, "# Target\n")
				if _, err := buildFullStrict(vault, index); err != nil {
					t.Fatal(err)
				}
				if command == "add" {
					buildTestWrite(t, vault, "two/A.md", "# New note\n")
					if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{"two/A.md"}, AutoDisambiguate: true}, index); err != nil {
						t.Fatal(err)
					}
				} else if _, err := runMutationMove(t, vault, MoveOptions{From: from, To: "two/A.md"}, index); err != nil {
					t.Fatal(err)
				}
				if got, want := readVaultFile(t, vault, source), strings.Replace(body, wiki, newWiki, 1); !reflect.DeepEqual(got, want) {
					t.Fatalf("source after mutation = %q, want %q", got, want)
				}
				if shape == "phantom" {
					got := readMutationLinks(t, index.DBPath)[mutationLinkSlot{source: source, line: 1, ordinal: 1}]
					if got.target != "two/A.md" || got.targetType != linkmodel.NodeTypeNote || got.raw != "[see "+newWiki+"](two/A.md)" {
						t.Fatalf("outer link after promotion = %+v", got)
					}
				} else {
					got := readMutationLinks(t, index.DBPath)[mutationLinkSlot{source: "SeparateSource.md", line: 1, ordinal: 0}]
					wantTarget, wantRaw := "two/A.md", "[unrelated](two/A.md)"
					if command == "move" {
						wantTarget, wantRaw = "two/A.md.md", "[unrelated](/two/A.md.md)"
					}
					if got.target != wantTarget || got.targetType != linkmodel.NodeTypeNote || got.raw != wantRaw {
						t.Fatalf("link in the separate source after mutation = %+v, want %q to %s", got, wantRaw, wantTarget)
					}
					if got := readVaultFile(t, vault, "SeparateSource.md"); got != wantRaw+"\n" {
						t.Fatalf("separate source = %q, want %q", got, wantRaw+"\n")
					}
				}
			})
		}
	}
}

func TestMoveDirPreservesBothMovedTargetsInMarkdownLabel(t *testing.T) {
	root := t.TempDir()
	vault := filepath.Join(root, "vault")
	index := Locations{DBPath: filepath.Join(root, "index.sqlite")}
	full := Locations{DBPath: filepath.Join(root, "full.sqlite")}
	const source = "Source.md"
	const body = "[[old/Inner]] [first](Kept.md) [see [[old/Inner]]](old/Outer.md)\n"
	const updated = "[[new/deep/Inner]] [first](Kept.md) [see [[new/deep/Inner]]](/new/deep/Outer.md)\n"
	buildTestWrite(t, vault, source, body)
	for _, path := range []string{"old/Inner.md", "old/Outer.md", "Kept.md"} {
		buildTestWrite(t, vault, path, "# Note\n")
	}
	if _, err := buildFullStrict(vault, index); err != nil {
		t.Fatal(err)
	}
	if _, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "old", ToDir: "new/deep"}, index); err != nil {
		t.Fatal(err)
	}
	if got := readVaultFile(t, vault, source); got != updated {
		t.Fatalf("source after directory move = %q, want %q", got, updated)
	}
	got := readMutationLinks(t, index.DBPath)[mutationLinkSlot{source: source, line: 1, ordinal: 3}]
	want := mutationLink{target: "new/deep/Outer.md", kind: linkmodel.Markdown, targetType: linkmodel.NodeTypeNote, raw: "[see [[new/deep/Inner]]](/new/deep/Outer.md)"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("updated outer link = %+v, want %+v", got, want)
	}
	if _, err := buildFullStrict(vault, full); err != nil {
		t.Fatal(err)
	}
	if got, want := buildSemantics(t, index.DBPath), buildSemantics(t, full.DBPath); !slices.Equal(got, want) {
		t.Fatalf("index differs from full build:\nmutation only: %v\nfull only: %v", mutationIndexDifference(got, want), mutationIndexDifference(want, got))
	}
}

func TestAddRejectsRetargetingAnotherLinkInReindexedNote(t *testing.T) {
	root := t.TempDir()
	vault := filepath.Join(root, "vault")
	index := Locations{DBPath: filepath.Join(root, "index.sqlite")}
	const unchanged = "[untouched](two/A.png)"
	const source = "[see [[A.png]]](Kept.md)\n" + unchanged + "\n"
	files := map[string]string{
		"one/A.png.md":      "# Inner\n",
		"Kept.md":           "# Kept\n",
		"two/A.png":         "asset",
		"Source.md":         source,
		"SeparateSource.md": unchanged + "\n",
	}
	for path, content := range files {
		buildTestWrite(t, vault, path, content)
	}
	if _, err := buildFullStrict(vault, index); err != nil {
		t.Fatal(err)
	}
	countAssetEdges := func() int {
		count := 0
		for _, link := range readMutationLinks(t, index.DBPath) {
			if link.raw == unchanged && link.target == "two/A.png" && link.targetType == linkmodel.NodeTypeAsset {
				count++
			}
		}
		return count
	}
	if got := countAssetEdges(); got != 2 {
		t.Fatalf("asset references before add = %d, want 2", got)
	}
	before := mustReadFile(t, index.DBPath)
	files["two/A.png.md"] = "# Staged\n"
	buildTestWrite(t, vault, "two/A.png.md", files["two/A.png.md"])
	_, err := runMutationAdd(t, vault, AddOptions{Files: []string{"two/A.png.md"}, AutoDisambiguate: true}, index)
	if err == nil || !strings.Contains(err.Error(), unchanged) || !strings.Contains(err.Error(), "would no longer resolve to two/A.png") {
		t.Fatalf("add error = %v, want rejection of the unselected asset reference", err)
	}
	for path, want := range files {
		if got := readVaultFile(t, vault, path); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s changed to %q, want %q", path, got, want)
		}
	}
	assertUnchangedRewriteIndex(t, index.DBPath, before)
	assertPathAbsent(t, index.DBPath+mutationRecordSuffix)
	if got := countAssetEdges(); got != 2 {
		t.Fatalf("asset references after rejected add = %d, want 2", got)
	}

	buildTestWrite(t, vault, "elsewhere/A.png.md", "# Non-shadowing add\n")
	if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{"elsewhere/A.png.md"}, AutoDisambiguate: true}, index); err != nil {
		t.Fatal(err)
	}
	if got := countAssetEdges(); got != 2 {
		t.Fatalf("asset references after successful add = %d, want 2", got)
	}
	if got, want := readVaultFile(t, vault, "Source.md"), "[see [[one/A.png]]](Kept.md)\n"+unchanged+"\n"; !reflect.DeepEqual(got, want) {
		t.Fatalf("source after successful add = %q, want %q", got, want)
	}
}

func TestMoveDirPreservesMarkdownLabelTargetInMovedSource(t *testing.T) {
	const raw = "[see [[one/A]]](../two/A.md)"
	files := map[string]string{"one/A.md": "# Inner\n", "one/Source.md": raw + "\n", "two/A.md.md": "# Outer\n"}
	for _, tc := range []struct {
		name, to, movedRaw string
	}{
		{name: "shadowed", to: "two", movedRaw: "[see [[two/A]]](/two/A.md.md)"},
		{name: "rebased", to: "three/deep", movedRaw: "[see [[three/deep/A]]](../../two/A.md)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			vault := filepath.Join(root, "vault")
			index := Locations{DBPath: filepath.Join(root, "index.sqlite")}
			for path, content := range files {
				buildTestWrite(t, vault, path, content)
			}
			if _, err := buildFullStrict(vault, index); err != nil {
				t.Fatal(err)
			}
			outer := readMutationLinks(t, index.DBPath)[mutationLinkSlot{source: "one/Source.md", line: 1, ordinal: 1}]
			if outer.target != "two/A.md.md" || outer.raw != raw {
				t.Fatalf("outer link before move = %+v", outer)
			}
			if _, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "one", ToDir: tc.to}, index); err != nil {
				t.Fatal(err)
			}
			movedSource := tc.to + "/Source.md"
			if got := readVaultFile(t, vault, movedSource); got != tc.movedRaw+"\n" {
				t.Fatalf("moved source = %q, want %q", got, tc.movedRaw+"\n")
			}
			outer = readMutationLinks(t, index.DBPath)[mutationLinkSlot{source: movedSource, line: 1, ordinal: 1}]
			if outer.target != "two/A.md.md" || outer.raw != tc.movedRaw {
				t.Fatalf("outer link after move = %+v", outer)
			}
		})
	}
}

func TestMoveRejectsRewriteConsumedBySurroundingSyntax(t *testing.T) {
	for _, tt := range []struct {
		name, line, raw, to string
	}{
		{"wikilink in new reference definition", "[[old]]]:", "[[old]]", "new/open[.md"},
		{"markdown in outer destination", "[]([](old ))", "[](old )", "new/Renamed.md"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			vault := filepath.Join(root, "vault")
			index := Locations{DBPath: filepath.Join(root, "index.sqlite")}
			const source = "docs/Source.md"
			const from = "docs/old.md"
			body := "# Source\n\n" + tt.line + "\n"
			buildTestWrite(t, vault, source, body)
			buildTestWrite(t, vault, from, "# Old\n")
			if _, err := buildStrict(vault, index); err != nil {
				t.Fatal(err)
			}
			if link := readMutationLinks(t, index.DBPath)[mutationLinkSlot{source: source, line: 3}]; link.raw != tt.raw || link.target != from {
				t.Fatalf("indexed link before move = %+v", link)
			}
			before := mustReadFile(t, index.DBPath)
			result, err := runMutationMove(t, vault, MoveOptions{From: from, To: tt.to}, index)
			want := fmt.Sprintf("link %q in %s at line 3 would no longer resolve to %s", tt.raw, source, tt.to)
			if result != nil || err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("move result = %+v, error = %v; want %s", result, err, want)
			}
			if got := readVaultFile(t, vault, source); got != body {
				t.Fatalf("source after rejected move = %q, want %q", got, body)
			}
			if got := readVaultFile(t, vault, from); got != "# Old\n" {
				t.Fatalf("note after rejected move = %q", got)
			}
			assertPathAbsent(t, filepath.Join(vault, tt.to))
			assertPathAbsent(t, index.DBPath+mutationRecordSuffix)
			assertUnchangedRewriteIndex(t, index.DBPath, before)
		})
	}
}

func TestMovePreservesMarkdownDestinationWikilinks(t *testing.T) {
	for _, tt := range []struct {
		name, raw, extra, from, outerPath, after string
	}{
		{"valid destination", "[aa](bb[[cc]]dd.md)", "", "cc.md", "bb[[cc]]dd.md", "[aa](bb[[cc]]dd.md)"},
		{"angle destination with leading space", `[aa](< bb[[cc]]dd.md> "title")`, "", "bb[[cc]]dd.md", " bb[[cc]]dd.md", `[aa](< bb[[cc]]dd.md> "title")`},
		{"former counterexample", "[](0[[old]]0)", "", "old.md", "0[[old]]0.md", "[](0[[old]]0)"},
		{"same spelling outside", "[](0[[old]]0)", " [[old]]", "old.md", "0[[old]]0.md", "[](0[[old]]0) [[new/with space]]"},
		{"invalid bare destination", "", "[](0[[old note]]0.md)", "old note.md", "", "[](0[[new/with space]]0.md)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			vault := filepath.Join(root, "vault")
			index := Locations{DBPath: filepath.Join(root, "mutation.sqlite")}
			full := Locations{DBPath: filepath.Join(root, "full.sqlite")}
			const source = "Source.md"
			const to = "new/with space.md"
			buildTestWrite(t, vault, source, tt.raw+tt.extra+"\n")
			buildTestWrite(t, vault, tt.from, "# Inner target\n")
			if tt.outerPath != "" {
				buildTestWrite(t, vault, tt.outerPath, "# Outer target\n")
			}
			if _, err := buildFullStrict(vault, index); err != nil {
				t.Fatal(err)
			}
			checkLinks := func(wikiTarget, wikiRaw string) {
				t.Helper()
				var want []mutationLink
				if wikiRaw != "" {
					want = append(want, mutationLink{target: wikiTarget, kind: linkmodel.Wikilink, targetType: linkmodel.NodeTypeNote, raw: wikiRaw})
				}
				if tt.outerPath != "" {
					want = append(want, mutationLink{target: tt.outerPath, kind: linkmodel.Markdown, targetType: linkmodel.NodeTypeNote, raw: tt.raw})
				}
				links := readMutationLinks(t, index.DBPath)
				for i, link := range want {
					if got := links[mutationLinkSlot{source: source, line: 1, ordinal: i}]; !reflect.DeepEqual(got, link) {
						t.Fatalf("link %d = %+v, want %+v", i, got, link)
					}
				}
				if len(links) != len(want) {
					t.Fatalf("index links = %+v, want %d", links, len(want))
				}
			}
			wikiBefore, wikiAfter := "", ""
			if tt.extra != "" {
				wikiBefore = "[[" + strings.TrimSuffix(tt.from, ".md") + "]]"
				wikiAfter = "[[new/with space]]"
			}
			checkLinks(tt.from, wikiBefore)
			if _, err := runMutationMove(t, vault, MoveOptions{From: tt.from, To: to}, index); err != nil {
				t.Fatal(err)
			}
			if got := readVaultFile(t, vault, source); got != tt.after+"\n" {
				t.Fatalf("source after move = %q, want %q", got, tt.after+"\n")
			}
			checkLinks(to, wikiAfter)
			if _, err := buildFullStrict(vault, full); err != nil {
				t.Fatal(err)
			}
			if got, want := buildSemantics(t, index.DBPath), buildSemantics(t, full.DBPath); !slices.Equal(got, want) {
				t.Fatalf("index differs from full build:\nmutation only: %v\nfull only: %v", mutationIndexDifference(got, want), mutationIndexDifference(want, got))
			}
		})
	}
}

func TestMovePreservesMarkdownLinkInsideInvalidDestination(t *testing.T) {
	const source = "Source.md"
	const from = "bb[[cc]]dd.md"
	const to = "Renamed.md"
	const before = "[words](type [aa](bb[[cc]]dd.md))"
	const after = "[words](type [aa](/Renamed.md))"
	vault := newStrictMoveVault(t, map[string]string{source: before + "\n", from: ""})
	check := func(raw, path string) {
		t.Helper()
		edges := queryEdges(t, dbPath(vault), source)
		if len(edges) != 1 || edges[0].linkType.String() != "markdown" || edges[0].rawLink != raw || edges[0].targetKey != "note:path:"+path {
			t.Fatalf("indexed edges = %+v, want %q to %q", edges, raw, path)
		}
	}
	check("[aa](bb[[cc]]dd.md)", from)
	if _, err := runMutationMove(t, vault, MoveOptions{From: from, To: to}); err != nil {
		t.Fatal(err)
	}
	if got := readVaultFile(t, vault, source); got != after+"\n" {
		t.Fatalf("source = %q, want %q", got, after)
	}
	check("[aa](/Renamed.md)", to)
	if _, err := buildFullStrict(vault); err != nil {
		t.Fatal(err)
	}
	check("[aa](/Renamed.md)", to)
}
