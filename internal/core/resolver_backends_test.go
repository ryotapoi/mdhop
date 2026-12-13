package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/linkparse"
	"github.com/ryotapoi/mdhop/internal/resolution"
	"github.com/ryotapoi/mdhop/internal/vaultpath"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

func TestResolverBackendsAgree(t *testing.T) {
	tests := []struct {
		name, raw                    string
		mode                         linkmodel.WikilinkMode
		notes, assets                []string
		ambiguous, caseSensitiveOnly bool
	}{
		{name: "strict root", raw: "[[A#Heading]]", mode: linkmodel.WikilinkStrict, notes: []string{"A.md", "sub/A.md"}},
		{name: "nearest directory", raw: "[[A]]", mode: linkmodel.WikilinkNearest, notes: []string{"A.md", "sub/A.md"}},
		{name: "off source relative", raw: "[A](A.md)", mode: linkmodel.WikilinkOff, notes: []string{"A.md", "sub/A.md"}},
		{name: "note before asset", raw: "[[a.b]]", mode: linkmodel.WikilinkStrict, notes: []string{"sub/a.b.md"}, assets: []string{"a.b"}},
		{name: "asset", raw: "[[a.b]]", mode: linkmodel.WikilinkStrict, assets: []string{"sub/a.b"}},
		{name: "explicit note extension", raw: "[v2](a.v2.md)", mode: linkmodel.WikilinkOff, notes: []string{"sub/a.v2.md"}},
		{name: "dot md", raw: "[dot](.md#Heading)", mode: linkmodel.WikilinkOff, notes: []string{"sub/.md"}},
		{name: "missing", raw: "[[Missing]]", mode: linkmodel.WikilinkStrict},
		{name: "self", raw: "[[#Heading]]", mode: linkmodel.WikilinkStrict},
		{name: "tag", raw: "#Topic", mode: linkmodel.WikilinkStrict},
		{name: "strict ambiguous", raw: "[[A]]", mode: linkmodel.WikilinkStrict, notes: []string{"a/A.md", "b/A.md"}, ambiguous: true},
		{name: "nearest tie", raw: "[[A]]", mode: linkmodel.WikilinkNearest, notes: []string{"a/A.md", "b/A.md"}},
		{name: "case-only root names", raw: "[[A]]", mode: linkmodel.WikilinkStrict, notes: []string{"A.md", "a.md"}, caseSensitiveOnly: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.caseSensitiveOnly {
				probe := filepath.Join(root, "A.md")
				if err := os.WriteFile(probe, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if testutil.ObserveFS(t, probe, filepath.Join(root, "a.md")) != testutil.NameAbsent {
					t.Skip("A.md and a.md must name distinct files to exercise both resolver candidates")
				}
			}
			source := vaultpath.Normalize("sub/Source.md")
			files := map[string]string{source.String(): tc.raw + "\n"}
			if tc.ambiguous {
				files[source.String()] = ""
			}
			for _, name := range tc.notes {
				files[name] = "# Heading\n"
			}
			for _, name := range tc.assets {
				files[name] = "asset"
			}
			writeInterpretationFiles(t, root, files)
			if _, err := BuildWithMode(root, true, &tc.mode, nil); err != nil {
				t.Fatal(err)
			}

			occur := selectLinkOccur(linkparse.Parse(tc.raw, nil, tc.mode).Links, tc.raw)
			if occur == nil {
				t.Fatalf("no parsed occurrence for %q", tc.raw)
			}
			rm := resolveMapsForMode(testLogicalPaths(append(tc.notes, source.String())...), testLogicalPaths(tc.assets...), tc.mode, nil)
			db, closeIndex, err := openReadIndex(root)
			if err != nil {
				t.Fatal(err)
			}
			defer closeIndex()
			var full *ResolveResult
			if !tc.ambiguous {
				full, err = Resolve(root, source.String(), tc.raw)
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, backend := range []resolverComparison{
				compareCandidateSource("db", &dbCandidateSource{db: db}, source, *occur),
				compareValidatedMap("map", rm.paths().Validate, source, *occur),
			} {
				t.Run(backend.name, func(t *testing.T) {
					got, err := backend.resolve()
					if tc.ambiguous {
						if !errors.Is(err, ErrAmbiguousLink) {
							t.Fatalf("ambiguous link %q: %v, want %v", tc.raw, err, ErrAmbiguousLink)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					wantName := ""
					if !full.Exists {
						wantName = full.Name
					}
					if got.Path.String() != full.Path || got.Type != full.Type || got.Subpath != full.Subpath || got.Name != wantName {
						t.Errorf("backend result: %+v, full build: %+v", got, *full)
					}
				})
			}
			if tc.ambiguous {
				return
			}
			dry, _, err := resolveExistingLink(source, *occur, rm)
			if err != nil || dry.String() != full.Path {
				t.Errorf("dry: %v (%v), full build: %+v", dry, err, *full)
			}
			virtual, err := resolveVirtualName(source, *occur, rm)
			wantVirtual := ""
			if full.Type == linkmodel.NodeTypePhantom || full.Type == linkmodel.NodeTypeTag {
				wantVirtual = full.Name
			}
			if err != nil || virtual.name != wantVirtual {
				t.Errorf("virtual name: %v (%v), full build: %+v", virtual.name, err, *full)
			}
			dependency, err := buildDependency(source, *occur)
			if err != nil {
				t.Fatal(err)
			}
			if dependency != "" && full.Exists {
				want := string(full.Type) + ":" + full.Path
				if got := dependencyResolution(source, dependency, rm); got != want {
					t.Errorf("incremental dependency: %q, full build: %q", got, want)
				}
			}
		})
	}
}

type resolverComparison struct {
	name    string
	resolve func() (resolution.Result, error)
}

func compareCandidateSource(name string, candidates resolution.CandidateSource, from vaultpath.Path, link linkOccur) resolverComparison {
	return resolverComparison{name: name, resolve: func() (resolution.Result, error) {
		return resolution.Resolve(candidates, from, link)
	}}
}

func compareValidatedMap(name string, validate func(vaultpath.Path, linkOccur) (resolution.Validated, error), from vaultpath.Path, link linkOccur) resolverComparison {
	return resolverComparison{name: name, resolve: func() (resolution.Result, error) {
		result, err := validate(from, link)
		return result.Result(), err
	}}
}

func TestTagLookupIgnoresCase(t *testing.T) {
	root := t.TempDir()
	writeInterpretationFiles(t, root, map[string]string{"Source.md": "#Équipe\n"})
	buildVault(t, root)
	got, err := Resolve(root, "Source.md", "#éQUIPE")
	if err != nil || got.Type != linkmodel.NodeTypeTag || got.Name != "#Équipe" {
		t.Fatalf("resolve tag by case variant = %+v, %v", got, err)
	}
	result, err := Query(root, EntrySpec{Tag: "éQUIPE"}, QueryOptions{})
	if err != nil || result.Entry.Type != linkmodel.NodeTypeTag {
		t.Fatalf("query tag by case variant = %+v, %v", result, err)
	}
}
