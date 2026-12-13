package core

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestNearestMutationUsesIndexedSources(t *testing.T) {
	vault, indexes := t.TempDir(), t.TempDir()
	config := filepath.Join(indexes, "mdhop.toml")
	buildTestWrite(t, indexes, "mdhop.toml", "[build]\nwikilink_mode='strict'\n[meta]\nlink_keys=['related']\n")
	location := Locations{DBPath: filepath.Join(indexes, "index.sqlite"), ConfigPath: config}
	const source = "---\nrelated: Target\nquoted: \"[[Target]]\"\n---\n[[Target]] ![[Target]]\n"
	buildTestWrite(t, vault, "folder/Source.md", source)
	buildTestWrite(t, vault, "Target.md", "")
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, "folder/Source.md", "external edit")
	buildTestWrite(t, vault, "folder/Target.md", "# New nearest candidate\n")
	buildTestWrite(t, vault, "Unregistered.md", "")
	added, err := runMutationWithoutOracle(t, "This fixture expects existing links to use indexed sources after link_keys changes.", func() (*AddResult, error) {
		return Add(vault, AddOptions{Files: []string{"folder/Target.md"}, AutoDisambiguate: true}, location)
	})
	if err != nil || len(added.Rewritten) != 0 {
		t.Fatalf("add = %+v, %v", added, err)
	}

	for _, raw := range []string{"Target", "[[Target]]"} {
		target, err := ResolveAtLine(vault, "folder/Source.md", raw, map[string]int{"Target": 2, "[[Target]]": 5}[raw], location)
		if err != nil || target.Path != "folder/Target.md" {
			t.Fatalf("resolve %s = %+v, %v", raw, target, err)
		}
	}
	if got := string(mustReadFile(t, filepath.Join(vault, "folder", "Source.md"))); got != "external edit" {
		t.Fatalf("source changed to %q", got)
	}
	status, err := Status(vault, location)
	if err != nil || !reflect.DeepEqual(status.Untracked, []string{"Unregistered.md"}) || !reflect.DeepEqual(status.Modified, []string{"folder/Source.md"}) {
		t.Fatalf("status = %+v, %v", status, err)
	}

	removed, err := runMutationWithoutOracle(t, "This fixture expects existing links to use indexed sources after link_keys changes.", func() (*DeleteResult, error) {
		return Delete(vault, DeleteOptions{Files: []string{"folder/Target.md"}, RemoveFiles: true}, location)
	})
	if err != nil || !reflect.DeepEqual(removed.Deleted, []string{"folder/Target.md"}) {
		t.Fatalf("delete = %+v, %v", removed, err)
	}
	target, err := Resolve(vault, "folder/Source.md", "[[Target]]", location)
	if err != nil || target.Path != "Target.md" {
		t.Fatalf("resolve after delete = %+v, %v", target, err)
	}
	if err := os.Remove(filepath.Join(vault, "Target.md")); err != nil {
		t.Fatal(err)
	}
	updated, err := runMutationWithoutOracle(t, "This fixture expects existing links to use indexed sources after link_keys changes.", func() (*UpdateResult, error) {
		return Update(vault, UpdateOptions{Files: []string{"Target.md"}}, location)
	})
	if err != nil || !reflect.DeepEqual(updated.Phantomed, []string{"Target.md"}) {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	target, err = Resolve(vault, "folder/Source.md", "[[Target]]", location)
	if err != nil || target.Type != linkmodel.NodeTypePhantom {
		t.Fatalf("resolve after update = %+v, %v", target, err)
	}
}

func TestNearestAddKeepsUnrewritablePathTargets(t *testing.T) {
	for _, source := range []string{
		"---\nrelated: ./folder/Target\n---\n",
		"[reference][r]\n\n[r]: folder/Target\n",
	} {
		t.Run(strings.Split(source, "\n")[0], func(t *testing.T) {
			vault, indexes := t.TempDir(), t.TempDir()
			buildTestWrite(t, indexes, "mdhop.toml", "[meta]\nlink_keys=['related']\n")
			location := Locations{DBPath: filepath.Join(indexes, "index.sqlite"), ConfigPath: filepath.Join(indexes, "mdhop.toml")}
			buildTestWrite(t, vault, "Source.md", source)
			buildTestWrite(t, vault, "folder/Target", "original asset")
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
				t.Fatal(err)
			}
			buildTestWrite(t, vault, "folder/Target.md", "# Conflicting note\n")
			before := mustReadFile(t, location.DBPath)
			_, err := runMutationAdd(t, vault, AddOptions{Files: []string{"folder/Target.md"}}, location)
			if err == nil || !strings.Contains(err.Error(), "non-rewritable link") {
				t.Fatalf("add error = %v", err)
			}
			if !bytes.Equal(mustReadFile(t, location.DBPath), before) || string(mustReadFile(t, filepath.Join(vault, "Source.md"))) != source {
				t.Fatal("rejecting add changed the index or source")
			}
			assertPathAbsent(t, location.DBPath+mutationRecordSuffix)
		})
	}
}

func TestNearestAddAndDeleteKeepOriginalUnicodePathSpelling(t *testing.T) {
	vault, indexes := t.TempDir(), t.TempDir()
	location := Locations{DBPath: filepath.Join(indexes, "index.sqlite")}
	const spelling = "Cafe\u0301/Target.md"
	buildTestWrite(t, vault, "Source.md", "[[Target]]\n")
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
		t.Fatal(err)
	}

	checkFull := func() {
		t.Helper()
		reference := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
		if _, err := BuildWithMode(vault, true, &mode, nil, reference); err != nil {
			t.Fatal(err)
		}
		if got, want := buildSemantics(t, location.DBPath), buildSemantics(t, reference.DBPath); !reflect.DeepEqual(got, want) {
			t.Fatalf("index after mutation = %v, full build = %v", got, want)
		}
	}
	buildTestWrite(t, vault, spelling, "")
	added, err := runMutationAdd(t, vault, AddOptions{Files: []string{vaultpath.Normalize(spelling).String()}}, location)
	if err != nil || !reflect.DeepEqual(added.Promoted, []string{vaultpath.Normalize(spelling).String()}) {
		t.Fatalf("add = %+v, %v", added, err)
	}
	checkFull()

	removed, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{spelling}, RemoveFiles: true}, location)
	if err != nil || !reflect.DeepEqual(removed.Phantomed, []string{vaultpath.Normalize(spelling).String()}) {
		t.Fatalf("delete = %+v, %v", removed, err)
	}
	checkFull()
}

func TestNearestAddUsesActualCaseForAnAlias(t *testing.T) {
	vault, indexes := t.TempDir(), t.TempDir()
	location := Locations{DBPath: filepath.Join(indexes, "index.sqlite")}
	const actual, alias = "Target.md", "target.md"
	buildTestWrite(t, vault, "Source.md", "[[Target]]\n")
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, actual, "")
	requireSameIndexEntry(t, filepath.Join(vault, actual), filepath.Join(vault, alias))
	added, err := runMutationAdd(t, vault, AddOptions{Files: []string{alias}}, location)
	if err != nil || !reflect.DeepEqual(added.Promoted, []string{actual}) {
		t.Fatalf("add = %+v, %v", added, err)
	}
	reference := Locations{DBPath: filepath.Join(indexes, "full.sqlite")}
	if _, err := BuildWithMode(vault, true, &mode, nil, reference); err != nil {
		t.Fatal(err)
	}
	if got, want := buildSemantics(t, location.DBPath), buildSemantics(t, reference.DBPath); !reflect.DeepEqual(got, want) {
		t.Fatalf("index after mutation = %v, full build = %v", got, want)
	}
}

func TestNearestUpdateAndSetRejectCaseRenamedPath(t *testing.T) {
	operations := map[string]func(string, string, Locations) error{
		"update": func(vault, path string, location Locations) error {
			_, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{path}}, location)
			return err
		},
		"set": func(vault, path string, location Locations) error {
			_, err := runMutationSet(t, vault, SetOptions{File: path, Key: "state", Value: SetScalar("done")}, location)
			return err
		},
	}
	for _, command := range []string{"update", "set"} {
		t.Run(command, func(t *testing.T) {
			vault, indexes := t.TempDir(), t.TempDir()
			location := Locations{DBPath: filepath.Join(indexes, "index.sqlite")}
			const registered, actual = "Note.md", "NOTE.md"
			const content = "---\nstate: pending\n---\nNote\n"
			buildTestWrite(t, vault, registered, content)
			buildTestWrite(t, vault, "Source.md", "[[Note]]\n")
			requireSameIndexEntry(t, filepath.Join(vault, registered), filepath.Join(vault, actual))
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
				t.Fatal(err)
			}

			for _, rename := range [][2]string{{registered, "Intermediate.md"}, {"Intermediate.md", actual}} {
				if err := os.Rename(filepath.Join(vault, rename[0]), filepath.Join(vault, rename[1])); err != nil {
					t.Fatal(err)
				}
			}
			before := mustReadFile(t, location.DBPath)
			if err := operations[command](vault, registered, location); err == nil ||
				!strings.Contains(err.Error(), `registered path "Note.md" now resolves to "NOTE.md"; run mdhop build`) {
				t.Fatalf("%s error = %v", command, err)
			}
			if !bytes.Equal(mustReadFile(t, location.DBPath), before) ||
				string(mustReadFile(t, filepath.Join(vault, actual))) != content {
				t.Fatal("rejecting the renamed file changed the index or note")
			}
			assertPathAbsent(t, location.DBPath+mutationRecordSuffix)

			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			if err := operations[command](vault, actual, location); err != nil {
				t.Fatal(err)
			}
			target, err := Resolve(vault, "Source.md", "[[Note]]", location)
			if err != nil || target.Path != actual {
				t.Fatalf("resolve after %s = %+v, %v", command, target, err)
			}
		})
	}
}

func TestNearestSetRefreshesOriginalSpellingFromSnapshot(t *testing.T) {
	vault, indexes := t.TempDir(), t.TempDir()
	location := Locations{DBPath: filepath.Join(indexes, "index.sqlite")}
	const registered, decomposed = "Café.md", "Cafe\u0301.md"
	buildTestWrite(t, vault, registered, "---\nstate: pending\n---\n")
	buildTestWrite(t, vault, "Source.md", "[[Café]]\n")
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(vault, registered), filepath.Join(vault, "Intermediate.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(vault, "Intermediate.md"), filepath.Join(vault, decomposed)); err != nil {
		t.Fatal(err)
	}

	if _, err := runMutationSet(t, vault, SetOptions{File: registered, Key: "state", Value: SetScalar("done")}, location); err != nil {
		t.Fatal(err)
	}
	reference := Locations{DBPath: filepath.Join(indexes, "full.sqlite")}
	if _, err := BuildWithMode(vault, true, &mode, nil, reference); err != nil {
		t.Fatal(err)
	}
	if got, want := buildSemantics(t, location.DBPath), buildSemantics(t, reference.DBPath); !reflect.DeepEqual(got, want) {
		t.Fatalf("index after set = %v, full build = %v", got, want)
	}
}

func TestUpdateSharesObservedDirectorySpelling(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			vault, indexes := t.TempDir(), t.TempDir()
			config := filepath.Join(indexes, "mdhop.toml")
			buildTestWrite(t, indexes, "mdhop.toml", "[meta]\nlink_keys=['related']\n")
			location := Locations{DBPath: filepath.Join(indexes, "index.sqlite"), ConfigPath: config}
			full := Locations{DBPath: filepath.Join(indexes, "full.sqlite"), ConfigPath: config}
			const composed, decomposed = "Café", "Cafe\u0301"
			const direct, child = composed + "/N.md", composed + "/child/N.md"
			const deep = composed + "/child/Résumé/Selected.md"
			source, raw, line := "[[N]]\n", "[[N]]", 1
			if mode == linkmodel.WikilinkOff {
				source, raw, line = "---\nrelated: N\n---\n", "N", 2
			}
			buildTestWrite(t, vault, "Source.md", source)
			buildTestWrite(t, vault, direct, "")
			buildTestWrite(t, vault, child, "---\nstate: pending\n---\n")
			buildTestWrite(t, vault, composed+"/cousin/Cafe\u0301.txt", "")
			buildTestWrite(t, vault, deep, "")
			buildTestWrite(t, vault, composed+"/child/Résumé/Other.md", "")
			if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
				t.Fatal(err)
			}

			for i, step := range []struct {
				from, to string
				set      bool
			}{{composed, decomposed, false}, {decomposed, composed, false}, {composed, decomposed, true}} {
				for _, rename := range [][2]string{{step.from, "Intermediate"}, {"Intermediate", step.to}} {
					if err := os.Rename(filepath.Join(vault, rename[0]), filepath.Join(vault, rename[1])); err != nil {
						t.Fatal(err)
					}
				}
				if i == 0 {
					for _, rename := range [][2]string{{"Résumé", "Intermediate"}, {"Intermediate", "Re\u0301sume\u0301"}} {
						dir := filepath.Join(vault, decomposed, "child")
						if err := os.Rename(filepath.Join(dir, rename[0]), filepath.Join(dir, rename[1])); err != nil {
							t.Fatal(err)
						}
					}
				}
				if !step.set {
					files := []string{child, deep}
					updated, err := runMutationUpdate(t, vault, UpdateOptions{Files: files}, location)
					if err != nil || !slices.Equal(updated.Updated, files) {
						t.Fatalf("update = %+v, %v", updated, err)
					}
				} else if _, err := runMutationSet(t, vault, SetOptions{File: child, Key: "state", Value: SetScalar("done")}, location); err != nil {
					t.Fatal(err)
				}
				if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
					t.Fatal(err)
				}
				for _, index := range []Locations{location, full} {
					target, err := ResolveAtLine(vault, "Source.md", raw, line, index)
					if err != nil || target.Path != direct {
						t.Errorf("%s after rename to %q: resolve = %+v, %v; want %s", index.DBPath, step.to, target, err, direct)
					}
				}
				if got, want := buildSemantics(t, location.DBPath), buildSemantics(t, full.DBPath); !slices.Equal(got, want) {
					t.Errorf("index differs from full build after rename to %q\nupdate only: %v\nfull only: %v",
						step.to, mutationIndexDifference(got, want), mutationIndexDifference(want, got))
				}
			}
		})
	}
}

func TestUpdateOrdersThreeBranchesByOriginalDirectorySpelling(t *testing.T) {
	const composed, decomposed, upper = "Café", "Cafe\u0301", "CafÉ"
	const direct, child, third = composed + "/N.md", composed + "/child/N.md", upper + "/N.md"
	const sibling, siblingSpelling = composed + "-more/Á.md", composed + "-more/A\u0301.md"
	const source, body = "Source.md", "[[N]]\n"
	orders := [][]string{{direct, child, third}, {third, child, direct}}
	for _, tc := range []struct {
		directory, initial, want string
	}{{decomposed, composed, direct}, {composed, decomposed, third}} {
		for _, order := range orders {
			t.Run(tc.directory+"/"+order[0], func(t *testing.T) {
				vault, indexes := t.TempDir(), t.TempDir()
				buildTestWrite(t, vault, tc.directory+"/child/N.md", "")
				info, err := os.Stat(filepath.Join(vault, tc.directory, "child", "N.md"))
				if err != nil {
					t.Fatal(err)
				}

				writeIndex := func(name, directDirectory string) Locations {
					t.Helper()
					location := Locations{DBPath: filepath.Join(indexes, name)}
					db := openTestDB(t, location.DBPath)
					defer db.Close()
					if err := indexdb.InitSchema(db, linkmodel.WikilinkNearest); err != nil {
						t.Fatal(err)
					}
					notes := []vaultpath.Path{vaultpath.Normalize(source), vaultpath.Normalize(sibling)}
					for _, path := range order {
						notes = append(notes, vaultpath.Normalize(path))
					}
					spellings := map[vaultpath.Path]string{vaultpath.Normalize(sibling): siblingSpelling}
					if directDirectory == decomposed {
						spellings[vaultpath.Normalize(direct)] = decomposed + "/N.md"
					}
					if tc.directory == decomposed {
						spellings[vaultpath.Normalize(child)] = decomposed + "/child/N.md"
					}
					rm := resolveMapsForMode(notes, nil, linkmodel.WikilinkNearest, spellings)
					for _, path := range notes {
						var signature fileSignature
						if path.String() == child {
							signature = signatureOf(info)
						}
						id, err := upsertNote(db, path.String(), vaultpath.Basename(path.String()), signature, 0)
						if err != nil {
							t.Fatal(err)
						}
						rm.registerNote(path, id)
					}
					if err := updateNearestPathSpellings(db, nil, spellings); err != nil {
						t.Fatal(err)
					}
					path := vaultpath.Normalize(source)
					parsed := parseIndexNote(path, body, nil, linkmodel.WikilinkNearest)
					if err := indexParsedLinks(db, rm.pathToID[path], path, parsed.Links, rm); err != nil {
						t.Fatal(err)
					}
					return location
				}

				location := writeIndex("index.sqlite", tc.initial)
				full := writeIndex("full.sqlite", tc.directory)
				for range 2 {
					updated, err := runMutationWithoutOracle(t, "The test directly constructs registrations whose notes do not all exist on disk.", func() (*UpdateResult, error) { return Update(vault, UpdateOptions{Files: []string{child}}, location) })
					if err != nil || !slices.Equal(updated.Updated, []string{child}) {
						t.Fatalf("update = %+v, %v", updated, err)
					}
					for _, index := range []Locations{location, full} {
						target, err := ResolveAtLine(vault, source, "[[N]]", 1, index)
						if err != nil || target.Path != tc.want {
							t.Fatalf("%s: resolve = %+v, %v; want %s", index.DBPath, target, err, tc.want)
						}
					}
					if got, want := buildSemantics(t, location.DBPath), buildSemantics(t, full.DBPath); !slices.Equal(got, want) {
						t.Fatalf("index differs from full-build fixture\nupdate only: %v\nfull only: %v",
							mutationIndexDifference(got, want), mutationIndexDifference(want, got))
					}
				}
			})
		}
	}
}

func TestNearestSetReindexesRegisteredAliasesOfSameFile(t *testing.T) {
	for _, selected := range []string{"Note.md", "nested/Alias.md"} {
		t.Run(selected, func(t *testing.T) {
			vault, indexes := t.TempDir(), t.TempDir()
			location := Locations{DBPath: filepath.Join(indexes, "index.sqlite"), ConfigPath: filepath.Join(indexes, "config.toml")}
			buildTestWrite(t, indexes, "config.toml", "[meta]\nlink_keys=['related']\n")
			buildTestWrite(t, vault, "Note.md", "---\nrelated: Old\n---\n")
			buildTestWrite(t, vault, "Old.md", "")
			buildTestWrite(t, vault, "New value.md", "")
			buildTestWrite(t, vault, "nested/New value.md", "")
			for path, dest := range map[string]string{"nested/Alias.md": "../Note.md", "physical.txt": "Note.md"} {
				if err := os.Symlink(dest, filepath.Join(vault, path)); err != nil {
					t.Fatal(err)
				}
			}
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
				t.Fatal(err)
			}

			if _, err := runMutationSet(t, vault, SetOptions{File: selected, Key: "related", Value: SetScalar("New value")}, location); err != nil {
				t.Fatal(err)
			}
			for source, want := range map[string]string{"Note.md": "New value.md", "nested/Alias.md": "nested/New value.md"} {
				target, err := ResolveAtLine(vault, source, "New value", 2, location)
				if err != nil || target.Path != want {
					t.Fatalf("resolve from %s = %+v, %v; want %s", source, target, err, want)
				}
			}
			if target, err := os.Readlink(filepath.Join(vault, "nested/Alias.md")); err != nil || target != "../Note.md" {
				t.Fatalf("logical alias changed: %q, %v", target, err)
			}
			reference := Locations{DBPath: filepath.Join(indexes, "full.sqlite"), ConfigPath: location.ConfigPath}
			if _, err := BuildWithMode(vault, true, &mode, nil, reference); err != nil {
				t.Fatal(err)
			}
			if got, want := buildSemantics(t, location.DBPath), buildSemantics(t, reference.DBPath); !reflect.DeepEqual(got, want) {
				t.Fatalf("index after set = %v, full build = %v", got, want)
			}
		})
	}
}

func TestNearestUpdateReindexesRegisteredAliasesOfSelectedFile(t *testing.T) {
	for _, selected := range []string{"Note.md", "nested/Alias.md", "physical.txt"} {
		t.Run(selected, func(t *testing.T) {
			vault, indexes := t.TempDir(), t.TempDir()
			location := Locations{DBPath: filepath.Join(indexes, "index.sqlite"), ConfigPath: filepath.Join(indexes, "config.toml")}
			buildTestWrite(t, indexes, "config.toml", "[meta]\nlink_keys=['related']\n")
			buildTestWrite(t, vault, "Note.md", "---\nrelated: Old\n---\n[[Old]]\n")
			buildTestWrite(t, vault, "Unrelated.md", "[[Old]]\n")
			buildTestWrite(t, vault, "Old.md", "")
			buildTestWrite(t, vault, "New.md", "")
			buildTestWrite(t, vault, "nested/New.md", "")
			for path, dest := range map[string]string{"nested/Alias.md": "../Note.md", "physical.txt": "Note.md"} {
				if err := os.Symlink(dest, filepath.Join(vault, path)); err != nil {
					t.Fatal(err)
				}
			}
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
				t.Fatal(err)
			}

			buildTestWrite(t, vault, "Note.md", "---\nrelated: New\n---\n[[New]]\nExtra line\n")
			if _, err := runMutationWithoutOracle(t, "A separate edited source must remain stale after updating registered aliases.", func() (*UpdateResult, error) {
				return Update(vault, UpdateOptions{Files: []string{selected}}, location)
			}); err != nil {
				t.Fatal(err)
			}
			for source, want := range map[string]string{"Note.md": "New.md", "nested/Alias.md": "nested/New.md"} {
				target, err := ResolveAtLine(vault, source, "[[New]]", 4, location)
				if err != nil || target.Path != want {
					t.Fatalf("resolve from %s = %+v, %v; want %s", source, target, err, want)
				}
			}
			reference := Locations{DBPath: filepath.Join(indexes, "full.sqlite"), ConfigPath: location.ConfigPath}
			if _, err := BuildWithMode(vault, true, &mode, nil, reference); err != nil {
				t.Fatal(err)
			}
			if got, want := buildSemantics(t, location.DBPath), buildSemantics(t, reference.DBPath); !reflect.DeepEqual(got, want) {
				t.Fatalf("index after update = %v, full build = %v", got, want)
			}

			buildTestWrite(t, vault, "Unrelated.md", "[[New]]\n")
			if _, err := runMutationWithoutOracle(t, "A separate edited source must remain stale after updating registered aliases.", func() (*UpdateResult, error) {
				return Update(vault, UpdateOptions{Files: []string{selected}}, location)
			}); err != nil {
				t.Fatal(err)
			}
			target, err := ResolveAtLine(vault, "Unrelated.md", "[[Old]]", 1, location)
			if err != nil || target.Path != "Old.md" {
				t.Fatalf("update indexed an unrelated edit: %+v, %v", target, err)
			}
		})
	}
}

func TestNearestAndOffScopedMutationMatchesFullBuild(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			vault, indexes := t.TempDir(), t.TempDir()
			config := filepath.Join(indexes, "mdhop.toml")
			buildTestWrite(t, indexes, "mdhop.toml", "[meta]\nlink_keys=['related']\n")
			location := Locations{DBPath: filepath.Join(indexes, "index.sqlite"), ConfigPath: config}
			const prefix = "---\nrelated: Target\n---\n[explicit](/a/Target.md)\n"
			const variants = "#proJECT [a](/MiSSing.md)\n#pROJECT [b](/missING.md)\n"
			buildTestWrite(t, vault, "a/Source.md", prefix+variants)
			buildTestWrite(t, vault, "a-/Other.md", "#project [c](/missing.md)\n[still missing](/unregistered/TARGET.md)\n")
			buildTestWrite(t, vault, "Target.md", "")
			if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
				t.Fatal(err)
			}
			update := func(content string) {
				t.Helper()
				buildTestWrite(t, vault, "a/Source.md", content)
				if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"a/Source.md"}}, location); err != nil {
					t.Fatal(err)
				}
			}
			update(prefix + "#pROJECT [b](/missING.md)\n")
			update(prefix)

			buildTestWrite(t, vault, "a/Target.md", "#PrOjEcT [d](/mIsSiNg.md)\n")
			added, err := runMutationAdd(t, vault, AddOptions{Files: []string{"a/Target.md"}}, location)
			if err != nil || !slices.Equal(added.Promoted, []string{"a/Target.md"}) {
				t.Fatalf("add = %+v, %v", added, err)
			}

			if err := os.Remove(filepath.Join(vault, "a", "Target.md")); err != nil {
				t.Fatal(err)
			}
			updated, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"a/Target.md"}}, location)
			if err != nil || !slices.Equal(updated.Phantomed, []string{"a/Target.md"}) {
				t.Fatalf("update after removal = %+v, %v", updated, err)
			}
		})
	}
}
