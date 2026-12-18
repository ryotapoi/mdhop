package core

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

func TestSimplifyNearestRequiresVaultWideUniqueness(t *testing.T) {
	vault, work := t.TempDir(), t.TempDir()
	const source = "---\nref: \"[[other/Unique]]\"\n---\n[[/Root]]\n[[/icon.png]]\n[[other/photo.png]]\n[[other/pin.png]]\n[[other/Unique]]\n[text](/docs/Next.md)\n"
	const want = "---\nref: \"[[Unique]]\"\n---\n[[/Root]]\n[[/icon.png]]\n[[other/photo.png]]\n[[pin.png]]\n[[Unique]]\n[text](Next.md)\n"
	const sourcePath = "docs/Source.md"
	buildTestWrite(t, vault, sourcePath, source)
	buildTestWrite(t, vault, "other/Unselected.md", "[[other/Unique]]\n")
	for _, path := range []string{"Root.md", "docs/Root.md", "icon.png", "docs/icon.png", "other/photo.png", "docs/photo.png.md", "other/pin.png", "other/Unique.md", "docs/Next.md", "excluded/Unique.md"} {
		buildTestWrite(t, vault, path, "")
	}
	cfg := "[build]\nexclude_paths=['excluded/*']\n"
	buildTestWrite(t, work, "settings.toml", cfg)
	location := Locations{DBPath: filepath.Join(work, "index.sqlite"), ConfigPath: filepath.Join(work, "settings.toml")}

	before := buildPlacementTree(t, vault)
	options := SimplifyOptions{DryRun: true, Files: []string{sourcePath}}
	preview, err := Simplify(vault, options, location)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, buildPlacementTree(t, vault)) {
		t.Fatal("dry-run changed the vault")
	}
	if len(preview.Rewritten) != 4 || len(preview.Skipped) != 3 {
		t.Fatalf("simplify planned %+v", preview)
	}
	options.DryRun = false
	applied, err := Simplify(vault, options, location)
	if err != nil || !reflect.DeepEqual(applied, preview) {
		t.Fatalf("simplify applied %+v (%v), want %+v", applied, err, preview)
	}
	if _, err := os.Stat(location.DBPath); !os.IsNotExist(err) {
		t.Fatalf("index-free simplify created an index: %v", err)
	}
	if got := string(mustReadFile(t, filepath.Join(vault, sourcePath))); got != want {
		t.Fatalf("simplified source = %q, want %q", got, want)
	}
	if got := string(mustReadFile(t, filepath.Join(vault, "other/Unselected.md"))); got != "[[other/Unique]]\n" {
		t.Fatalf("unselected source = %q", got)
	}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	for _, target := range []struct {
		link, path string
		line       int
	}{
		{"[[/Root]]", "Root.md", 4},
		{"[[/icon.png]]", "icon.png", 5},
		{"[[other/photo.png]]", "other/photo.png", 6},
		{"[[pin.png]]", "other/pin.png", 7},
		{"[[Unique]]", "other/Unique.md", 8},
		{"[text](Next.md)", "docs/Next.md", 9},
	} {
		requireWikilinkTarget(t, vault, sourcePath, target.link, target.path, target.line, location)
	}

	strict := linkmodel.WikilinkStrict
	buildTestWrite(t, work, "settings.toml", cfg+"wikilink_mode='nearest'\n")
	if _, err := BuildWithMode(vault, false, &strict, nil, location); err != nil {
		t.Fatal(err)
	}
	strictResult, err := Simplify(vault, options, location)
	if err != nil || len(strictResult.Rewritten) != 2 {
		t.Fatalf("strict stored mode simplify = %+v (%v)", strictResult, err)
	}
	if got := string(mustReadFile(t, filepath.Join(vault, sourcePath))); got != "---\nref: \"[[Unique]]\"\n---\n[[Root]]\n[[icon.png]]\n[[other/photo.png]]\n[[pin.png]]\n[[Unique]]\n[text](Next.md)\n" {
		t.Fatalf("strict simplified source = %q", got)
	}
}

func TestConvertWithoutIndexUsesConfiguredModeOrNearest(t *testing.T) {
	for _, tc := range []struct {
		name, config, want string
		cacheUnavailable   bool
	}{
		{"default", "", "[N](/a/N.md)", false},
		{"configured strict", "[build]\nwikilink_mode='strict'\n", "[N](/N.md)", false},
		{"dry-run without cache location", "", "[N](/a/N.md)", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, "a/Source.md", "[[N]]\n")
			buildTestWrite(t, vault, "a/N.md", "")
			buildTestWrite(t, vault, "N.md", "")
			if tc.config != "" {
				buildTestWrite(t, vault, "mdhop.toml", tc.config)
			}
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			if tc.cacheUnavailable {
				t.Setenv("XDG_CACHE_HOME", "")
				t.Setenv("HOME", "")
			}
			result, err := Convert(vault, ConvertOptions{ToFormat: "markdown", DryRun: true})
			want := []RewrittenLink{{File: "a/Source.md", OldLink: "[[N]]", NewLink: tc.want}}
			if err != nil || !reflect.DeepEqual(result.Rewritten, want) {
				t.Fatalf("convert preview = %+v (%v), want %+v", result, err, want)
			}
			if got := string(mustReadFile(t, filepath.Join(vault, "a/Source.md"))); got != "[[N]]\n" {
				t.Fatalf("dry-run changed source to %q", got)
			}
		})
	}
}

func TestConvertNearestUsesCurrentFilesAndSourceLocation(t *testing.T) {
	vault, work := t.TempDir(), t.TempDir()
	const source = "[[N]]\n[[pin.png]]\n[[photo.png]]\n"
	for _, path := range []string{"a/Source.md", "b/Source.md"} {
		buildTestWrite(t, vault, path, source)
	}
	for _, path := range []string{"N.md", "photo.png", "a/pin.png", "b/pin.png", "b/notes/photo.png.md"} {
		buildTestWrite(t, vault, path, "")
	}
	buildTestWrite(t, work, "settings.toml", "[build]\nwikilink_mode='strict'\n")
	location := Locations{DBPath: filepath.Join(work, "index.sqlite"), ConfigPath: filepath.Join(work, "settings.toml")}
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, false, &mode, nil, location); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "a/Source.md", "[[N]]", "N.md", 1, location)
	buildTestWrite(t, vault, "a/N.md", "")
	buildTestWrite(t, vault, "b/N.md", "")

	type linkTarget struct{ source, link, target string }
	cases := []struct {
		format string
		want   []linkTarget
	}{
		{"markdown", []linkTarget{
			{"a/Source.md", "[N](/a/N.md)", "a/N.md"},
			{"a/Source.md", "[pin.png](/a/pin.png)", "a/pin.png"},
			{"a/Source.md", "[photo.png](/b/notes/photo.png.md)", "b/notes/photo.png.md"},
			{"b/Source.md", "[N](/b/N.md)", "b/N.md"},
			{"b/Source.md", "[pin.png](/b/pin.png)", "b/pin.png"},
			{"b/Source.md", "[photo.png](/b/notes/photo.png.md)", "b/notes/photo.png.md"},
		}},
		{"wikilink", []linkTarget{
			{"a/Source.md", "[[/a/N]]", "a/N.md"},
			{"a/Source.md", "[[/a/pin.png]]", "a/pin.png"},
			{"a/Source.md", "[[/b/notes/photo.png]]", "b/notes/photo.png.md"},
			{"b/Source.md", "[[/b/N]]", "b/N.md"},
			{"b/Source.md", "[[/b/pin.png]]", "b/pin.png"},
			{"b/Source.md", "[[/b/notes/photo.png]]", "b/notes/photo.png.md"},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			beforeVault, beforeDB := buildPlacementTree(t, vault), mustReadFile(t, location.DBPath)
			preview, err := Convert(vault, ConvertOptions{DryRun: true, ToFormat: tc.format}, location)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(beforeVault, buildPlacementTree(t, vault)) || !bytes.Equal(beforeDB, mustReadFile(t, location.DBPath)) {
				t.Fatal("dry-run changed the vault or index")
			}
			applied, err := Convert(vault, ConvertOptions{ToFormat: tc.format}, location)
			if err != nil || !reflect.DeepEqual(applied, preview) || len(applied.Rewritten) != len(tc.want) {
				t.Fatalf("convert planned %+v, applied %+v (%v)", preview, applied, err)
			}
			if !bytes.Equal(beforeDB, mustReadFile(t, location.DBPath)) {
				t.Fatal("convert changed the index")
			}
			if _, err := BuildWithMode(vault, false, &mode, nil, location); err != nil {
				t.Fatal(err)
			}
			for i, link := range tc.want {
				requireWikilinkTarget(t, vault, link.source, link.link, link.target, i%3+1, location)
			}
		})
	}
}

func TestConvertNearestPreservesAssetTarget(t *testing.T) {
	for _, tc := range []struct {
		name, symlinkTarget, wantPath string
	}{
		{"broken symlink", "../missing.svg", "b/icon.svg"},
		{"symlink loop", "icon.svg", "b/icon.svg"},
		{"non-directory symlink target parent", "../b/icon.svg/child", "b/icon.svg"},
		{"valid symlink", "../b/icon.svg", "a/icon.svg"},
		{"regular file", "", "a/icon.svg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const sourcePath = "a/Source.md"
			const source = "[[icon.svg]]"
			vault := t.TempDir()
			location := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
			buildTestWrite(t, vault, sourcePath, source+"\n")
			buildTestWrite(t, vault, "b/icon.svg", "<svg/>")
			if tc.symlinkTarget == "" {
				buildTestWrite(t, vault, "a/icon.svg", "<svg/>")
			} else if err := os.Symlink(tc.symlinkTarget, filepath.Join(vault, "a/icon.svg")); err != nil {
				t.Fatal(err)
			}

			wantLink := "[icon.svg](/" + tc.wantPath + ")"
			want := []RewrittenLink{{File: sourcePath, OldLink: source, NewLink: wantLink}}
			options := ConvertOptions{ToFormat: "markdown", DryRun: true}
			checkConvert := func() {
				t.Helper()
				result, err := Convert(vault, options, location)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(result.Rewritten, want) {
					t.Fatalf("convert (dry-run=%t) = %+v, want %+v", options.DryRun, result.Rewritten, want)
				}
			}
			checkTarget := func() {
				t.Helper()
				result, err := Query(vault, EntrySpec{File: sourcePath}, QueryOptions{Relations: []string{FieldQueryOutgoing}}, location)
				if err != nil {
					t.Fatal(err)
				}
				if got := result.Outgoing.Value(); len(got) != 1 || got[0].Type != linkmodel.NodeTypeAsset || got[0].Path != tc.wantPath {
					t.Fatalf("outgoing = %+v, want one asset at %s", got, tc.wantPath)
				}
			}

			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			checkTarget()
			indexBefore := mustReadFile(t, location.DBPath)
			checkConvert()
			if got := string(mustReadFile(t, filepath.Join(vault, sourcePath))); got != source+"\n" {
				t.Fatalf("dry-run source = %q, want %q", got, source+"\n")
			}
			if !bytes.Equal(indexBefore, mustReadFile(t, location.DBPath)) {
				t.Fatal("dry-run changed the index")
			}
			options.DryRun = false
			checkConvert()
			if got := string(mustReadFile(t, filepath.Join(vault, sourcePath))); got != wantLink+"\n" {
				t.Fatalf("converted source = %q, want %q", got, wantLink+"\n")
			}
			if !bytes.Equal(indexBefore, mustReadFile(t, location.DBPath)) {
				t.Fatal("convert changed the index")
			}
			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			checkTarget()
		})
	}
}

func TestRepairNearestSkipsMultipleCandidates(t *testing.T) {
	vault, work := t.TempDir(), t.TempDir()
	const old = "[[gone/N]]\n[ambiguous](/gone/N.md)\n[[gone/icon.png]]\n[icons](/gone/icon.png)\n[[gone/Only]]\n[one](/gone/Only.md)\n[[gone/pin.png]]\n"
	const want = "[[gone/N]]\n[ambiguous](/gone/N.md)\n[[gone/icon.png]]\n[icons](/gone/icon.png)\n[[Only]]\n[one](/b/Only.md)\n[[pin.png]]\n"
	buildTestWrite(t, vault, "a/Source.md", old)
	buildTestWrite(t, vault, "b/Unselected.md", old)
	for _, path := range []string{"N.md", "a/N.md", "icon.png", "a/icon.png", "b/Only.md", "b/pin.png"} {
		buildTestWrite(t, vault, path, "")
	}
	location := Locations{DBPath: filepath.Join(work, "index.sqlite")}
	beforeVault := buildPlacementTree(t, vault)
	options := RepairOptions{DryRun: true, Path: []string{"a/Source.md"}}
	preview, err := Repair(vault, options, location)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(beforeVault, buildPlacementTree(t, vault)) {
		t.Fatal("dry-run changed the vault")
	}
	if _, err := os.Stat(location.DBPath); !os.IsNotExist(err) {
		t.Fatalf("index-free repair created an index: %v", err)
	}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	beforeDB := mustReadFile(t, location.DBPath)
	options.DryRun = false
	applied, err := Repair(vault, options, location)
	if err != nil || !reflect.DeepEqual(applied, preview) || len(applied.Rewritten) != 3 || len(applied.Skipped) != 4 {
		t.Fatalf("repair planned %+v, applied %+v (%v)", preview, applied, err)
	}
	for i, skipped := range applied.Skipped {
		candidates := []string{"N.md", "a/N.md"}
		if i >= 2 {
			candidates = []string{"a/icon.png", "icon.png"}
		}
		if !reflect.DeepEqual(skipped.Candidates, candidates) {
			t.Fatalf("skipped link %+v, want candidates %v", skipped, candidates)
		}
	}
	if !bytes.Equal(beforeDB, mustReadFile(t, location.DBPath)) {
		t.Fatal("repair changed the index")
	}
	if got := string(mustReadFile(t, filepath.Join(vault, "a/Source.md"))); got != want {
		t.Fatalf("repaired source = %q, want %q", got, want)
	}
	if got := string(mustReadFile(t, filepath.Join(vault, "b/Unselected.md"))); got != old {
		t.Fatalf("unselected source = %q", got)
	}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "a/Source.md", "[[Only]]", "b/Only.md", 5, location)
	requireWikilinkTarget(t, vault, "a/Source.md", "[one](/b/Only.md)", "b/Only.md", 6, location)
	requireWikilinkTarget(t, vault, "a/Source.md", "[[pin.png]]", "b/pin.png", 7, location)
}

func TestConvertNearestUsesOriginalDiskSpelling(t *testing.T) {
	vault := t.TempDir()
	const decomposed, composed = "I\u0307", "İ"
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='nearest'\n")
	buildTestWrite(t, vault, "Source.md", "[[N]]\n[[pin.png]]\n")
	for _, dir := range []string{decomposed, "i"} {
		buildTestWrite(t, vault, dir+"/N.md", "")
		buildTestWrite(t, vault, dir+"/pin.png", "")
	}
	entries, err := os.ReadDir(vault)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, e := range entries {
		found[e.Name()] = true
	}
	if !found[decomposed] || !found["i"] {
		t.Skip("filesystem does not preserve the two distinct directory spellings")
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "Source.md", "[[N]]", composed+"/N.md", 1)
	requireWikilinkTarget(t, vault, "Source.md", "[[pin.png]]", composed+"/pin.png", 2)
	if _, err := Convert(vault, ConvertOptions{ToFormat: "markdown"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "Source.md", "[N](/"+composed+"/N.md)", composed+"/N.md", 1)
	requireWikilinkTarget(t, vault, "Source.md", "[pin.png](/"+composed+"/pin.png)", composed+"/pin.png", 2)
}

func TestScanNearestPreservesRepeatedMarkdownSuffix(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='nearest'\n")
	buildTestWrite(t, vault, "Source.md", "[[docs/Name.md.md]]\n[[gone/Name.md.md]]\n")
	buildTestWrite(t, vault, "docs/Name.md", "")
	buildTestWrite(t, vault, "docs/Name.md.md", "")

	if _, err := Simplify(vault, SimplifyOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Repair(vault, RepairOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	for _, line := range []int{1, 2} {
		requireWikilinkTarget(t, vault, "Source.md", "[[Name.md.md]]", "docs/Name.md.md", line)
	}

	if _, err := Convert(vault, ConvertOptions{ToFormat: "markdown"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	for _, line := range []int{1, 2} {
		requireWikilinkTarget(t, vault, "Source.md", "[Name.md.md](/docs/Name.md.md)", "docs/Name.md.md", line)
	}

	if _, err := Convert(vault, ConvertOptions{ToFormat: "wikilink"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	for _, line := range []int{1, 2} {
		requireWikilinkTarget(t, vault, "Source.md", "[[/docs/Name.md.md]]", "docs/Name.md.md", line)
	}
}

func TestConvertNearestPreservesExtensionCaseTie(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='nearest'\n")
	buildTestWrite(t, vault, "docs/Source.md", "[[N]]\n")
	buildTestWrite(t, vault, "docs/N.MD", "# Upper\n")
	buildTestWrite(t, vault, "docs/N.md", "# Lower\n")
	upper, err := os.Stat(filepath.Join(vault, "docs/N.MD"))
	if err != nil {
		t.Fatal(err)
	}
	lower, err := os.Stat(filepath.Join(vault, "docs/N.md"))
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(upper, lower) {
		t.Skip("filesystem aliases the case-distinct extensions")
	}

	const source = "docs/Source.md"
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, source, "[[N]]", "docs/N.MD", 1)
	if _, err := Convert(vault, ConvertOptions{ToFormat: "markdown"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Simplify(vault, SimplifyOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, source, "[N](N.MD)", "docs/N.MD", 1)
	if _, err := Convert(vault, ConvertOptions{ToFormat: "wikilink"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, source, "[[./N.MD.md|N]]", "docs/N.MD", 1)
}

func TestRepairNearestLeavesResolvedPathsUnchanged(t *testing.T) {
	vault := t.TempDir()
	const source = "[[i/cat.png]]\n[cat](/i/cat.png)\n[[docs/Only.md.md]]\n"
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='nearest'\n")
	buildTestWrite(t, vault, "Source.md", source)
	for _, path := range []string{"İ/cat.png", "notes/cat.png.md", "docs/Only.md.md"} {
		buildTestWrite(t, vault, path, "")
	}

	assertTargets := func() {
		t.Helper()
		requireWikilinkTarget(t, vault, "Source.md", "[[i/cat.png]]", "İ/cat.png", 1)
		requireWikilinkTarget(t, vault, "Source.md", "[cat](/i/cat.png)", "İ/cat.png", 2)
		requireWikilinkTarget(t, vault, "Source.md", "[[docs/Only.md.md]]", "docs/Only.md.md", 3)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	assertTargets()
	for _, dryRun := range []bool{true, false} {
		got, err := Repair(vault, RepairOptions{DryRun: dryRun})
		if err != nil || len(got.Rewritten) != 0 || len(got.Skipped) != 0 {
			t.Fatalf("repair (dry-run=%t) = %+v (%v), want no changes", dryRun, got, err)
		}
	}
	if got := string(mustReadFile(t, filepath.Join(vault, "Source.md"))); got != source {
		t.Fatalf("repair changed source to %q", got)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	assertTargets()
}

func TestConvertNearestKeepsPhantomFromResolvingToAnotherNote(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='nearest'\n")
	buildTestWrite(t, vault, "Source.md", "[[Name.md.md]]\n[[Missing]]\n")
	buildTestWrite(t, vault, "Name.md", "")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	assertPhantom := func(raw, name string, line int) {
		t.Helper()
		got, err := resolve(vault, "Source.md", raw, line)
		if err != nil || got.Type != linkmodel.NodeTypePhantom || got.Name != name {
			t.Fatalf("resolve %q = %+v (%v), want phantom %q", raw, got, err, name)
		}
	}
	assertPhantom("[[Name.md.md]]", "Name.md", 1)
	assertPhantom("[[Missing]]", "Missing", 2)

	result, err := Convert(vault, ConvertOptions{ToFormat: "markdown"})
	if err != nil || len(result.Rewritten) != 1 || result.Rewritten[0].OldLink != "[[Missing]]" {
		t.Fatalf("convert = %+v (%v), want only the safely convertible phantom", result, err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	assertPhantom("[[Name.md.md]]", "Name.md", 1)
	assertPhantom("[Missing](/Missing.md)", "Missing", 2)
}

func TestScanNearestPreservesNotesWithEmptyBasenames(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='nearest'\n")
	buildTestWrite(t, vault, "Source.md", "[[docs/.md.md]]\n[[.md]]\n[[docs/.md.md#Heading]]\n")
	buildTestWrite(t, vault, "docs/.md", "# Heading\n")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "Source.md", "[[docs/.md.md]]", "docs/.md", 1)
	requireWikilinkTarget(t, vault, "Source.md", "[[.md]]", "docs/.md", 2)
	requireWikilinkTarget(t, vault, "Source.md", "[[docs/.md.md#Heading]]", "docs/.md", 3)

	result, err := Simplify(vault, SimplifyOptions{})
	if err != nil || len(result.Rewritten) != 1 || result.Rewritten[0].NewLink != "[[.md]]" {
		t.Fatalf("simplify = %+v (%v), want [[.md]]", result, err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	for _, line := range []int{1, 2} {
		requireWikilinkTarget(t, vault, "Source.md", "[[.md]]", "docs/.md", line)
	}
	requireWikilinkTarget(t, vault, "Source.md", "[[docs/.md.md#Heading]]", "docs/.md", 3)

	if _, err := Convert(vault, ConvertOptions{ToFormat: "markdown"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	for _, line := range []int{1, 2} {
		requireWikilinkTarget(t, vault, "Source.md", "[.md](/docs/.md.md)", "docs/.md", line)
	}
	requireWikilinkTarget(t, vault, "Source.md", "[.md.md#Heading](/docs/.md.md#Heading)", "docs/.md", 3)
}

func TestConvertNearestPreservesNormalizedMarkdownSelfLink(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='nearest'\n")
	buildTestWrite(t, vault, "Source.md", "# heading\n[x](.md#heading)\n")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "Source.md", "[x](.md#heading)", "Source.md", 2)
	if _, err := Convert(vault, ConvertOptions{ToFormat: "wikilink"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	got, err := resolve(vault, "Source.md", "[[#heading|x]]", 2)
	if err != nil || got.Path != "Source.md" || got.Subpath != "#heading" || !got.Exists {
		t.Fatalf("converted self-link resolved to %+v (%v)", got, err)
	}
}

func TestScanNearestRejectsConflictingSharedRewrites(t *testing.T) {
	for _, tc := range []struct {
		name, raw, first, second string
		run                      func(string, bool) error
	}{
		{"convert all", "[[N]]", "a/N.md", "b/N.md", func(vault string, dryRun bool) error {
			_, err := Convert(vault, ConvertOptions{DryRun: dryRun, ToFormat: "markdown"})
			return err
		}},
		{"convert one", "[[N]]", "a/N.md", "b/N.md", func(vault string, dryRun bool) error {
			_, err := Convert(vault, ConvertOptions{DryRun: dryRun, ToFormat: "markdown", Files: []string{"a/Source.md"}})
			return err
		}},
		{"simplify", "[N](/a/N.md)", "a/N.md", "a/N.md", func(vault string, dryRun bool) error {
			_, err := Simplify(vault, SimplifyOptions{DryRun: dryRun, Files: []string{"a/Source.md"}})
			return err
		}},
		{"repair", "[[./photo.png]]", "", "b/photo.png", func(vault string, dryRun bool) error {
			_, err := Repair(vault, RepairOptions{DryRun: dryRun, Path: []string{"a/Source.md"}})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='nearest'\n")
			buildTestWrite(t, vault, "a/Source.md", tc.raw+"\n")
			for _, path := range []string{"a/N.md", "b/N.md", "b/photo.png", "top/photo.png.md"} {
				buildTestWrite(t, vault, path, "")
			}
			if err := os.Symlink("../a/Source.md", filepath.Join(vault, "b", "Source.md")); err != nil {
				t.Fatal(err)
			}
			assertTargets := func() {
				t.Helper()
				for _, node := range []struct{ source, target string }{{"a/Source.md", tc.first}, {"b/Source.md", tc.second}} {
					requireWikilinkTarget(t, vault, node.source, tc.raw, node.target, 1)
				}
			}
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			assertTargets()
			index := dbPath(vault)
			var preview error
			testutil.AssertVaultUntouched(t, vault, index, func() {
				preview = tc.run(vault, true)
				if preview == nil || !strings.Contains(preview.Error(), "conflicting link rewrites for shared file") {
					t.Fatalf("dry-run error = %v, want a conflicting shared-file rewrite", preview)
				}
			})
			testutil.AssertVaultUntouched(t, vault, index, func() {
				applied := tc.run(vault, false)
				if applied == nil || applied.Error() != preview.Error() {
					t.Fatalf("dry-run error = %v, apply error = %v, want matching shared-file errors", preview, applied)
				}
			})
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			assertTargets()
		})
	}
}

func TestConvertNearestAppliesAgreedSharedRewrites(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='nearest'\n")
	buildTestWrite(t, vault, "a/Source.md", "[[N]]\n")
	buildTestWrite(t, vault, "N.md", "")
	if err := os.Mkdir(filepath.Join(vault, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(vault, "a", "Source.md"), filepath.Join(vault, "b", "Source.md")); err != nil {
		t.Fatal(err)
	}
	opts := ConvertOptions{ToFormat: "markdown", DryRun: true, Files: []string{"a/Source.md"}}
	preview, err := Convert(vault, opts)
	if err != nil || len(preview.Rewritten) != 1 {
		t.Fatalf("dry-run = %+v (%v), want one rewrite", preview, err)
	}
	opts.DryRun = false
	applied, err := Convert(vault, opts)
	if err != nil || !reflect.DeepEqual(preview, applied) {
		t.Fatalf("applied = %+v (%v), want %+v", applied, err, preview)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"a/Source.md", "b/Source.md"} {
		requireWikilinkTarget(t, vault, path, "[N](/N.md)", "N.md", 1)
	}
}
