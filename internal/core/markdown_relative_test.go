package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestMarkdownSourceRelativeResolution(t *testing.T) {
	vault := t.TempDir()
	writeInterpretationFiles(t, vault, map[string]string{
		"sub/from.md": "[bare](to.md) [dot](./to.md) [nested](path/to.md) [nested dot](./path/to.md) [parent](../to.md) [root](/path/to.md) [missing](missing.md) ![image](pic.png) [reference]\n[reference]: to.md\n[[to]]",
		"sub/to.md":   "", "to.md": "", "other/to.md": "", "sub/path/to.md": "", "path/to.md": "", "missing.md": "", "sub/pic.png": "image", "pic.png": "other image",
	})
	buildStrictVault(t, vault)
	for raw, want := range map[string]string{
		"[bare](to.md)": "sub/to.md", "[dot](./to.md)": "sub/to.md", "[nested](path/to.md)": "sub/path/to.md", "[nested dot](./path/to.md)": "sub/path/to.md", "[parent](../to.md)": "to.md", "[root](/path/to.md)": "path/to.md", "[image](pic.png)": "sub/pic.png", "[reference]": "sub/to.md", "[[to]]": "to.md",
	} {
		got, err := Resolve(vault, "sub/from.md", raw)
		if err != nil || got.Path != want {
			t.Fatalf("%s: %+v %v, want %s", raw, got, err, want)
		}
	}
	got, err := Resolve(vault, "sub/from.md", "[missing](missing.md)")
	if err != nil || got.Type != linkmodel.NodeTypePhantom {
		t.Fatalf("missing relative path: %+v %v", got, err)
	}
}

func TestMarkdownPromotionUsesExactSourcePath(t *testing.T) {
	vault := t.TempDir()
	writeInterpretationFiles(t, vault, map[string]string{"sub/from.md": "[target](to.md) [reference]\n[reference]: to.md\n"})
	buildVault(t, vault)
	for _, added := range []string{"other/to.md", "sub/to.md"} {
		writeInterpretationFiles(t, vault, map[string]string{added: ""})
		if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{added}, AutoDisambiguate: true}); err != nil {
			t.Fatal(err)
		}
		for _, raw := range []string{"[target](to.md)", "[reference]"} {
			got, err := Resolve(vault, "sub/from.md", raw)
			if err != nil {
				t.Fatal(err)
			}
			if added == "other/to.md" && got.Type != linkmodel.NodeTypePhantom {
				t.Fatalf("wrong promotion: %+v", got)
			}
			if added == "sub/to.md" && got.Path != "sub/to.md" {
				t.Fatalf("exact promotion: %+v", got)
			}
		}
		if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"sub/from.md"}}); err != nil {
			t.Fatal(err)
		}
		got, err := Resolve(vault, "sub/from.md", "[target](to.md)")
		if err != nil || added == "other/to.md" && got.Type != linkmodel.NodeTypePhantom || added == "sub/to.md" && got.Path != "sub/to.md" {
			t.Fatalf("update: %+v %v", got, err)
		}
	}
	buildVault(t, vault)
	got, err := Resolve(vault, "sub/from.md", "[target](to.md)")
	if err != nil || got.Path != "sub/to.md" {
		t.Fatalf("full build: %+v %v", got, err)
	}
}

func TestMarkdownMoveAndConversionKeepTargets(t *testing.T) {
	vault := t.TempDir()
	writeInterpretationFiles(t, vault, map[string]string{"old/from.md": "[bare](to.md) [missing](later.md) [[unique]]", "old/to.md": "", "else/unique.md": ""})
	buildVault(t, vault)
	if _, err := runMutationMove(t, vault, MoveOptions{From: "old/from.md", To: "new/from.md"}); err != nil {
		t.Fatal(err)
	}
	const missing = "[missing](../old/later.md)"
	if target, err := ResolveAtLine(vault, "new/from.md", missing, 1); err != nil || target.Type != linkmodel.NodeTypePhantom {
		t.Fatalf("uncreated target lost its pre-move path: resolve %q = %+v, %v", missing, target, err)
	}
	for _, format := range []string{"wikilink", "markdown"} {
		if _, err := Convert(vault, ConvertOptions{ToFormat: format}); err != nil {
			t.Fatal(err)
		}
		buildVault(t, vault)
		content, err := os.ReadFile(filepath.Join(vault, "new/from.md"))
		if err != nil {
			t.Fatal(err)
		}
		links := linkparse.ParseStrict(string(content)).Links
		if len(links) != 3 {
			t.Fatalf("links: %s", content)
		}
		for i, want := range []string{"old/to.md", "", "else/unique.md"} {
			got, err := Resolve(vault, "new/from.md", links[i].RawLink())
			if err != nil || want != "" && got.Path != want || want == "" && got.Type != linkmodel.NodeTypePhantom {
				t.Fatalf("%s: %+v %v", links[i].RawLink(), got, err)
			}
		}
	}
}

func TestMarkdownRepairAndSimplifyKeepTarget(t *testing.T) {
	vault := t.TempDir()
	writeInterpretationFiles(t, vault, map[string]string{"notes/from.md": "[note](broken/to.md) ![image](broken/pic.png) [ambiguous](broken/dup.md)", "notes/to.md": "", "images/pic.png": "image", "one/dup.md": "", "two/dup.md": ""})
	result, err := Repair(vault, RepairOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rewritten) != 2 || len(result.Skipped) != 1 {
		t.Fatalf("repair: %+v", result)
	}
	if _, err := Simplify(vault, SimplifyOptions{}); err != nil {
		t.Fatal(err)
	}
	buildVault(t, vault)
	for raw, want := range map[string]string{"[note](to.md)": "notes/to.md", "[image](../images/pic.png)": "images/pic.png"} {
		got, err := Resolve(vault, "notes/from.md", raw)
		if err != nil || got.Path != want {
			t.Fatalf("%s: %+v %v", raw, got, err)
		}
	}
}

func TestConvertAmbiguousWikilinkUnchanged(t *testing.T) {
	vault := t.TempDir()
	original := "[[duplicate]] [missing](elsewhere.md)"
	writeInterpretationFiles(t, vault, map[string]string{"notes/from.md": original, "one/duplicate.md": "", "two/duplicate.md": ""})
	writeStrictWikilinkConfig(t, vault)
	result, err := Convert(vault, ConvertOptions{ToFormat: "markdown"})
	if err != nil || len(result.Rewritten) != 0 {
		t.Fatalf("conversion: %+v %v", result, err)
	}
	content, err := os.ReadFile(filepath.Join(vault, "notes/from.md"))
	if err != nil || string(content) != original {
		t.Fatalf("ambiguous link changed: %s %v", content, err)
	}
}

func TestExplicitMarkdownPathResolution(t *testing.T) {
	source := vaultpath.Normalize("sub/Source.md")
	rm := newResolveMaps([]vaultpath.Path{
		vaultpath.Normalize("sub/...md"), vaultpath.Normalize("sub/F.MD"),
		vaultpath.Normalize("sub/F.md"), vaultpath.Normalize("sub/F.md.md"),
	}, []vaultpath.Path{vaultpath.Normalize("sub/image.png"), vaultpath.Normalize("sub/legacy")})
	for _, tc := range []struct{ body, want string }{
		{"[dot](...md#H)", "sub/...md"},
		{"[dot case fallback](...MD)", "sub/...md"},
		{"[upper](./F.MD)", "sub/F.MD"},
		{"![lower](/sub/F.md)", "sub/F.md"},
		{"[reference][id]\n\n[id]: F%2eMD", "sub/F.MD"},
		{"[suffix fallback](F)", "sub/F.md"},
		{"[case fallback](f.mD)", "sub/F.md"},
		{"[asset](image.png)", "sub/image.png"},
		{"[asset fallback](legacy.md)", "sub/legacy"},
		{"[outside](../../F.md)", ""},
	} {
		links := linkparse.ParseStrict(tc.body).Links
		if len(links) != 1 {
			t.Fatalf("%q: got %d links, want 1", tc.body, len(links))
		}
		got, _, err := resolveExistingLink(source, links[0], rm)
		if got.String() != tc.want || tc.want == "" && err == nil || tc.want != "" && err != nil {
			t.Errorf("%q: got %q (%v), want %q", tc.body, got.String(), err, tc.want)
		}
	}
}

func TestBuildRetargetsUnchangedExplicitMarkdownPath(t *testing.T) {
	vault := t.TempDir()
	const source, raw = "sub/Source.md", "[target](F.md)"
	writeInterpretationFiles(t, vault, map[string]string{source: raw, "sub/F.md.md": ""})
	buildVault(t, vault)
	requireWikilinkTarget(t, vault, source, raw, "sub/F.md.md", 1)

	writeInterpretationFiles(t, vault, map[string]string{"sub/F.md": ""})
	buildVault(t, vault)
	requireWikilinkTarget(t, vault, source, raw, "sub/F.md", 1)

	if err := os.Remove(filepath.Join(vault, "sub/F.md")); err != nil {
		t.Fatal(err)
	}
	buildVault(t, vault)
	requireWikilinkTarget(t, vault, source, raw, "sub/F.md.md", 1)
}

func TestExplicitMarkdownDotPathRewrite(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			const source = "sub/Source.md"
			writeInterpretationFiles(t, vault, map[string]string{
				source:      "[dot](/sub/...md#H) [normal](Target.md)",
				"sub/...md": "# H", "sub/Target.md": "",
			})
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := Simplify(vault, SimplifyOptions{}); err != nil {
				t.Fatal(err)
			}
			const simplified = "[dot](...md#H)"
			content := mustReadFile(t, filepath.Join(vault, source))
			if want := simplified + " [normal](Target.md)"; string(content) != want {
				t.Fatalf("body = %q, want %q", content, want)
			}
			buildVault(t, vault)
			requireWikilinkTarget(t, vault, source, simplified, "sub/...md", 1)
			const moved = "moved/Source.md"
			if _, err := runMutationMove(t, vault, MoveOptions{From: source, To: moved}); err != nil {
				t.Fatal(err)
			}
			content = mustReadFile(t, filepath.Join(vault, moved))
			links := linkparse.ParseStrict(string(content)).Links
			if len(links) != 2 || links[0].LinkType().String() != "markdown" {
				t.Fatalf("expected the dot-path Markdown link after move: %q", content)
			}
			requireWikilinkTarget(t, vault, moved, links[0].RawLink(), "sub/...md", 1)
			buildVault(t, vault)
			requireWikilinkTarget(t, vault, moved, links[0].RawLink(), "sub/...md", 1)
			if _, err := Convert(vault, ConvertOptions{ToFormat: "wikilink"}); err != nil {
				t.Fatal(err)
			}
			buildVault(t, vault)
			requireWikilinkTarget(t, vault, moved, "[[../sub/...md.md#H|dot]]", "sub/...md", 1)
		})
	}
}

func TestExplicitMarkdownCoexistingExtensionCase(t *testing.T) {
	vault := t.TempDir()
	const source = "sub/Source.md"
	writeInterpretationFiles(t, vault, map[string]string{source: "[upper](F.MD)\n[lower](F.md)", "sub/F.MD": ""})
	lower, err := os.OpenFile(filepath.Join(vault, "sub/F.md"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if os.IsExist(err) {
		t.Skip("filesystem does not distinguish F.MD and F.md")
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := lower.Close(); err != nil {
		t.Fatal(err)
	}
	buildVault(t, vault)
	requireWikilinkTarget(t, vault, source, "[upper](F.MD)", "sub/F.MD", 1)
	requireWikilinkTarget(t, vault, source, "[lower](F.md)", "sub/F.md", 2)
}

func TestBuildReparsesExplicitMarkdownPathsFromVersion24(t *testing.T) {
	vault := t.TempDir()
	const source, raw = "Source.md", "[dot](...md)"
	writeInterpretationFiles(t, vault, map[string]string{source: raw, "...md": ""})
	buildStrictVault(t, vault)
	db := openTestDB(t, dbPath(vault))
	if _, err := db.Exec("PRAGMA user_version=24"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM edges"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(vault, source, raw); err == nil || !strings.Contains(err.Error(), "mdhop build") {
		t.Fatalf("resolve old index: %v", err)
	}
	if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{source}}); err == nil || !strings.Contains(err.Error(), "mdhop build") {
		t.Fatalf("update old index: %v", err)
	}
	buildVault(t, vault)
	requireWikilinkMode(t, vault, linkmodel.WikilinkStrict)
	requireWikilinkTarget(t, vault, source, raw, "...md", 1)
}

func TestSimplifyKeepsExplicitMarkdownDotMDTarget(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			const source = "sub/Source.md"
			writeInterpretationFiles(t, vault, map[string]string{
				source:    "[target](/sub/.md#Heading)\n[alias](/sub/.md.md#Heading)\n",
				"sub/.md": "# Heading",
			})
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			requireWikilinkTarget(t, vault, source, "[target](/sub/.md#Heading)", "sub/.md", 1)
			requireWikilinkTarget(t, vault, source, "[alias](/sub/.md.md#Heading)", "sub/.md", 2)
			if _, err := Simplify(vault, SimplifyOptions{}); err != nil {
				t.Fatal(err)
			}
			const after = "[target](./.md#Heading)\n[alias](./.md#Heading)\n"
			if got := mustReadFile(t, filepath.Join(vault, source)); string(got) != after {
				t.Fatalf("body = %q, want %q", got, after)
			}
			buildVault(t, vault)
			requireWikilinkTarget(t, vault, source, "[target](./.md#Heading)", "sub/.md", 1)
			requireWikilinkTarget(t, vault, source, "[alias](./.md#Heading)", "sub/.md", 2)
		})
	}
}

func TestRepairLeavesNormalizedMarkdownSelfLink(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			const source, raw = "sub/Source.md", "[target](.md#Heading)"
			writeInterpretationFiles(t, vault, map[string]string{source: raw, "other/.md": "# Heading"})
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			requireWikilinkTarget(t, vault, source, raw, source, 1)
			result, err := Repair(vault, RepairOptions{})
			if err != nil || len(result.Rewritten) != 0 {
				t.Fatalf("repair = %+v (%v), want unchanged link", result, err)
			}
			if got := mustReadFile(t, filepath.Join(vault, source)); string(got) != raw {
				t.Fatalf("body = %q, want %q", got, raw)
			}
			buildVault(t, vault)
			requireWikilinkTarget(t, vault, source, raw, source, 1)
		})
	}
}

func TestBuildRetargetsBareDotMDFragment(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			const source, target = "sub/Source.md", "sub/.md"
			const inline, reference = "[bare](.md#H)", "[reference][id]"
			writeInterpretationFiles(t, vault, map[string]string{source: inline + "\n" + reference + "\n\n[id]: .md#H\n"})
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			check := func(want string) {
				t.Helper()
				for i, raw := range []string{inline, reference} {
					got, err := resolve(vault, source, raw, i+1)
					if err != nil || got.Path != want || got.Subpath != "#H" {
						t.Errorf("resolve %q = %+v (%v), want %s#H", raw, got, err, want)
					}
				}
			}
			check(source)
			writeInterpretationFiles(t, vault, map[string]string{target: "# H"})
			assertBuildMatchesFullWithMode(t, vault, &mode)
			check(target)
			if err := os.Remove(filepath.Join(vault, target)); err != nil {
				t.Fatal(err)
			}
			assertBuildMatchesFullWithMode(t, vault, &mode)
			check(source)
		})
	}
}

func TestRepairProtectsExcludedMarkdownFallback(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			const source, raw, target = "Source.md", "[target](sub/..md#H)", "other/..md"
			writeInterpretationFiles(t, vault, map[string]string{
				source: raw, "sub.md": "# H", target: "# H",
				"mdhop.toml": "[build]\nexclude_paths = ['sub.md']\n",
			})
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			protected, err := Repair(vault, RepairOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := mustReadFile(t, filepath.Join(vault, source)); string(got) != raw || len(protected.Rewritten) != 0 {
				t.Fatalf("repair with excluded file: body = %q, rewrites = %+v", got, protected.Rewritten)
			}

			if err := os.Remove(filepath.Join(vault, "sub.md")); err != nil {
				t.Fatal(err)
			}
			const replacement = "[target](/other/..md#H)"
			repaired, err := Repair(vault, RepairOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := mustReadFile(t, filepath.Join(vault, source)); string(got) != replacement || len(repaired.Rewritten) != 1 {
				t.Fatalf("repair without excluded file: body = %q, rewrites = %+v", got, repaired.Rewritten)
			}
			buildVault(t, vault)
			requireWikilinkTarget(t, vault, source, replacement, target, 1)
		})
	}
}

func TestMutationsRetargetBareDotMDFragment(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest} {
		t.Run(string(mode), func(t *testing.T) {
			const source, target, raw = "sub/Source.md", "sub/.md", "[bare](.md#H)"
			check := func(t *testing.T, vault, want string) {
				t.Helper()
				full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
				if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
					t.Fatal(err)
				}
				requireWikilinkTarget(t, vault, source, raw, want, 1, full)
				requireWikilinkTarget(t, vault, source, raw, want, 1)
			}
			t.Run("add", func(t *testing.T) {
				vault := t.TempDir()
				writeInterpretationFiles(t, vault, map[string]string{source: raw})
				if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
					t.Fatal(err)
				}
				writeInterpretationFiles(t, vault, map[string]string{target: "# H"})
				if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{target}}); err != nil {
					t.Fatal(err)
				}
				check(t, vault, target)
			})
			t.Run("delete", func(t *testing.T) {
				vault := t.TempDir()
				writeInterpretationFiles(t, vault, map[string]string{source: raw, target: "# H"})
				if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
					t.Fatal(err)
				}
				if _, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{target}, RemoveFiles: true}); err != nil {
					t.Fatal(err)
				}
				check(t, vault, source)
			})
		})
	}
}

func TestMutationsRetargetExplicitMarkdownFallback(t *testing.T) {
	const source, exact, folded, fallback, raw = "Source.md", "sub/..md", "sub/..MD", "sub.md", "[X](sub/..md#H)"
	const single, double, doubleRaw = "two/A.md", "two/A.md.md", "[x](two/A.md#H)"
	for _, tc := range []struct {
		name, path, want, link string
		add, update            bool
		files                  []string
	}{
		{name: "add over fallback", path: exact, want: exact, add: true, files: []string{fallback}},
		{name: "add from phantom", path: exact, want: exact, add: true},
		{name: "delete to fallback", path: exact, want: fallback, files: []string{exact, fallback}},
		{name: "delete to phantom", path: exact, files: []string{exact}},
		{name: "update missing", path: exact, want: fallback, update: true, files: []string{exact, fallback}},
		{name: "add preferred legacy fallback", path: fallback, want: fallback, add: true, files: []string{folded}},
		{name: "delete preferred legacy fallback", path: fallback, want: folded, files: []string{folded, fallback}},
		{name: "update missing legacy fallback", path: fallback, want: folded, update: true, files: []string{folded, fallback}},
		{name: "add exact over double extension", path: single, want: single, link: doubleRaw, add: true, files: []string{double}},
		{name: "delete exact to double extension", path: single, want: double, link: doubleRaw, files: []string{single, double}},
		{name: "update missing exact to double extension", path: single, want: double, link: doubleRaw, update: true, files: []string{single, double}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			link := tc.link
			if link == "" {
				link = raw
			}
			files := map[string]string{source: link}
			for _, path := range tc.files {
				files[path] = "# H"
			}
			writeInterpretationFiles(t, vault, files)
			buildStrictVault(t, vault)
			switch {
			case tc.add:
				writeInterpretationFiles(t, vault, map[string]string{tc.path: "# H"})
				if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{tc.path}}); err != nil {
					t.Fatal(err)
				}
			case tc.update:
				if err := os.Remove(filepath.Join(vault, tc.path)); err != nil {
					t.Fatal(err)
				}
				if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{tc.path}}); err != nil {
					t.Fatal(err)
				}
			default:
				deleted, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{tc.path}, RemoveFiles: true})
				if err != nil {
					t.Fatal(err)
				}
				if tc.path == single && (len(deleted.Deleted) != 1 || deleted.Deleted[0] != single || len(deleted.Phantomed) != 0) {
					t.Fatalf("delete = %+v, want %s deleted", deleted, single)
				}
			}
			if got := string(mustReadFile(t, filepath.Join(vault, source))); got != link {
				t.Fatalf("body = %q, want %q", got, link)
			}
			got, err := resolve(vault, source, link, 1)
			if err != nil || got.Path != tc.want || got.Subpath != "#H" ||
				tc.want == "" && (got.Type != linkmodel.NodeTypePhantom || got.Name != "sub") {
				t.Fatalf("after mutation: %+v (%v), want %q or phantom sub", got, err, tc.want)
			}
			full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
			mode := linkmodel.WikilinkStrict
			if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
				t.Fatal(err)
			}
			expected, err := resolve(vault, source, link, 1, full)
			if err != nil || *got != *expected {
				t.Fatalf("full build: %+v (%v), mutation: %+v", expected, err, got)
			}
		})
	}
}

func TestRepairKeepsLegacyMarkdownCandidateKey(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			const source, raw, target = "Source.md", "[X](sub/.md#H)", "other/sub.md"
			writeInterpretationFiles(t, vault, map[string]string{source: raw, target: "# H", "elsewhere/.md": "# H"})
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			result, err := Repair(vault, RepairOptions{})
			const want = "[X](/other/sub.md#H)"
			if err != nil || len(result.Rewritten) != 1 || result.Rewritten[0].NewLink != want {
				t.Fatalf("repair = %+v (%v), want %q", result, err, want)
			}
			if content := mustReadFile(t, filepath.Join(vault, source)); string(content) != want {
				t.Fatalf("content = %q, want %q", content, want)
			}
			buildVault(t, vault)
			requireWikilinkTarget(t, vault, source, want, target, 1)
		})
	}
}

func TestMoveKeepsExistingMarkdownFallbackTarget(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			const source, raw, target = "Source.md", "[X](sub/..md#H)", "sub.md"
			writeInterpretationFiles(t, vault, map[string]string{source: raw, target: "# H", "other/..md": "# Other"})
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			opts := MoveOptions{From: "other/..md", To: "sub/..md"}
			planned, err := PlanMove(vault, opts)
			if err != nil || len(planned.Rewritten) != 1 {
				t.Fatalf("dry-run = %+v (%v), want one rewrite preserving %s", planned, err, target)
			}
			if content := mustReadFile(t, filepath.Join(vault, source)); string(content) != raw {
				t.Fatalf("dry-run changed source to %q", content)
			}
			requireWikilinkTarget(t, vault, source, raw, target, 1)
			applied, err := runMutationMove(t, vault, opts)
			if err != nil || len(applied.Rewritten) != 1 || applied.Rewritten[0] != planned.Rewritten[0] {
				t.Fatalf("move = %+v (%v), dry-run = %+v", applied, err, planned)
			}
			spelling := applied.Rewritten[0].NewLink
			if content := mustReadFile(t, filepath.Join(vault, source)); string(content) != spelling {
				t.Fatalf("content = %q, want %q", content, spelling)
			}
			requireWikilinkTarget(t, vault, source, spelling, target, 1)
			if _, err := BuildWithMode(vault, true, &mode, nil); err != nil {
				t.Fatal(err)
			}
			requireWikilinkTarget(t, vault, source, spelling, target, 1)
		})
	}
}

func TestMovePreservesMarkdownPriorityTargets(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		for _, tc := range []struct {
			name, body, target, from, to string
			reject                       bool
		}{
			{name: "inline folded target", body: "[X](sub/..md#H)", target: "sub/..MD", from: "other/sub.md", to: "sub.md"},
			{name: "titled reference legacy target", body: "[X][id]\n\n[id]: sub/..md#H (title)", target: "sub.md", from: "other/..md", to: "sub/..md"},
			{name: "titled reference folded target", body: "[X][id]\n\n[id]: sub/..md#H (title)", target: "sub/..MD", from: "other/sub.md", to: "sub.md"},
			{name: "untitled reference", body: "[X][id]\n\n[id]: sub/..md#H", target: "sub.md", from: "other/..md", to: "sub/..md", reject: true},
			{name: "inline double extension", body: "[X](two/A.md#H)", target: "two/A.md.md", from: "B.md", to: "two/A.md"},
			{name: "titled reference double extension", body: "[X][id]\n\n[id]: two/A.md#H (title)", target: "two/A.md.md", from: "B.md", to: "two/A.md"},
			{name: "untitled reference double extension", body: "[X][id]\n\n[id]: two/A.md#H", target: "two/A.md.md", from: "B.md", to: "two/A.md", reject: true},
		} {
			t.Run(string(mode)+"/"+tc.name, func(t *testing.T) {
				vault := t.TempDir()
				const source = "Source.md"
				writeInterpretationFiles(t, vault, map[string]string{source: tc.body, tc.target: "# H", tc.from: "# Other"})
				if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
					t.Fatal(err)
				}
				opts := MoveOptions{From: tc.from, To: tc.to}
				plan, planErr := PlanMove(vault, opts)
				if got := string(mustReadFile(t, filepath.Join(vault, source))); got != tc.body {
					t.Fatalf("dry-run body = %q", got)
				}
				original, _, _ := strings.Cut(tc.body, "\n")
				requireWikilinkTarget(t, vault, source, original, tc.target, 1)
				assertPathAbsent(t, filepath.Join(vault, tc.to))
				applied, moveErr := runMutationMove(t, vault, opts)
				if tc.reject {
					if planErr == nil || moveErr == nil || !strings.Contains(moveErr.Error(), "non-rewritable link") {
						t.Fatalf("plan = %v, move = %v, want rejection", planErr, moveErr)
					}
					assertPathAbsent(t, filepath.Join(vault, tc.to))
					assertPathAbsent(t, dbPath(vault)+mutationRecordSuffix)
				} else if planErr != nil || moveErr != nil || len(plan.Rewritten) != 1 ||
					len(applied.Rewritten) != 1 || plan.Rewritten[0] != applied.Rewritten[0] {
					t.Fatalf("plan = %+v (%v), move = %+v (%v)", plan, planErr, applied, moveErr)
				}
				body := string(mustReadFile(t, filepath.Join(vault, source)))
				raw, _, _ := strings.Cut(body, "\n")
				if !strings.HasPrefix(raw, "[X]") || tc.reject && body != tc.body {
					t.Fatalf("body = %q, original = %q", body, tc.body)
				}
				got, err := resolve(vault, source, raw, 1)
				if err != nil || got.Path != tc.target || got.Subpath != "#H" {
					t.Fatalf("after move = %+v (%v), want %s#H", got, err, tc.target)
				}
				if _, err := BuildWithMode(vault, true, &mode, nil); err != nil {
					t.Fatal(err)
				}
				requireWikilinkTarget(t, vault, source, raw, tc.target, 1)
			})
		}
	}
}

func TestMoveKeepsMarkdownFallbackTargetInMovedSource(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			const source, moved, target = "other/Source.md", "sub/Source.md", "sub.md"
			const absolute, relative = "[absolute](/sub/..md#H)", "[relative](../sub/..md#H)"
			writeInterpretationFiles(t, vault, map[string]string{
				source: absolute + "\n" + relative, target: "# H", "other/..md": "# Other",
			})
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			requireWikilinkTarget(t, vault, source, absolute, target, 1)
			requireWikilinkTarget(t, vault, source, relative, target, 2)
			opts := MoveDirOptions{FromDir: "other", ToDir: "sub"}
			result, err := runMutationMoveDir(t, vault, opts)
			if err != nil || len(result.Rewritten) != 2 {
				t.Fatalf("directory move = %+v (%v), want two rewrites to preserve %s", result, err, target)
			}
			content := string(mustReadFile(t, filepath.Join(vault, moved)))
			lines := strings.Split(content, "\n")
			for i, line := range lines {
				requireWikilinkTarget(t, vault, moved, line, target, i+1)
			}
			if _, err := BuildWithMode(vault, true, &mode, nil); err != nil {
				t.Fatal(err)
			}
			for i, line := range lines {
				requireWikilinkTarget(t, vault, moved, line, target, i+1)
			}
		})
	}
}

func TestMarkdownDotMDFallbackAndPhantom(t *testing.T) {
	const source = "Source.md"
	for _, destination := range []string{"sub/.md", "sub/..md", "sub/nested/...md", "/sub/nested/...md"} {
		t.Run(destination, func(t *testing.T) {
			raw := "[target](" + destination + "#H)"
			explicit := strings.TrimPrefix(destination, "/")
			for _, tc := range []struct{ name, target string }{
				{"exact", explicit},
				{"fallback", "sub.md"},
				{"phantom", ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					vault := t.TempDir()
					files := map[string]string{source: raw + "\n[outside](../sub/.md)"}
					if tc.target != "" {
						files["sub.md"] = "# Fallback"
					}
					if tc.name == "exact" {
						files[explicit] = "# H"
					}
					writeInterpretationFiles(t, vault, files)
					buildVault(t, vault)
					for _, spelling := range []string{raw, "[another label](" + destination + "#H)"} {
						got, err := Resolve(vault, source, spelling)
						if err != nil || got.Subpath != "#H" || got.Path != tc.target ||
							tc.target == "" && (got.Type != linkmodel.NodeTypePhantom || got.Name != "sub") {
							t.Fatalf("resolve %q = %+v (%v), want %q or phantom sub", spelling, got, err, tc.target)
						}
					}
					assertEdgeRawLinks(t, vault, source, []string{raw})
				})
			}
		})
	}
}

func TestMarkdownFallbackDoesNotEscapeVault(t *testing.T) {
	source := vaultpath.Normalize("Source.md")
	rm := newResolveMaps(nil, nil)
	for _, raw := range []string{"[target](...md#H)", "[target](/...md#H)"} {
		link := linkparse.ParseStrict(raw).Links[0]
		if path := resolveLinkPath(source, link).Fallback; path.String() != "...md" {
			t.Fatalf("fallback path for %q = %q, want the in-vault destination", raw, path.String())
		}
		got, _, err := resolveExistingLink(source, link, rm)
		if err != nil || got != (vaultpath.Path{}) {
			t.Fatalf("resolve %q = %q (%v), want no fallback outside the vault", raw, got.String(), err)
		}
		rm.addNote(vaultpath.Normalize("...md"))
		got, _, err = resolveExistingLink(source, link, rm)
		if err != nil || got.String() != "...md" {
			t.Fatalf("resolve %q = %q (%v), want explicit ...md", raw, got.String(), err)
		}
		rm.removeNote(vaultpath.Normalize("...md"))
	}
}

func TestBuildRetargetsMarkdownFallbackFromOriginalSpelling(t *testing.T) {
	vault := t.TempDir()
	const source, raw, candidate = "Source.md", "[target](sub/F.md/.#H)", "sub/F.md.md.md"
	writeInterpretationFiles(t, vault, map[string]string{source: raw})
	buildVault(t, vault)
	requireWikilinkTarget(t, vault, source, raw, "", 1)

	writeInterpretationFiles(t, vault, map[string]string{candidate: "# H"})
	buildVault(t, vault)
	requireWikilinkTarget(t, vault, source, raw, candidate, 1)

	if err := os.Remove(filepath.Join(vault, candidate)); err != nil {
		t.Fatal(err)
	}
	buildVault(t, vault)
	requireWikilinkTarget(t, vault, source, raw, "", 1)
}

func TestRootMarkdownRewriteKeepsLegacySpellingWhenItResolves(t *testing.T) {
	for _, tc := range []struct {
		name, raw, target, rewritten string
		notes, assets                []string
	}{
		{"unique uppercase", "[F](old/F.md#H)", "docs/F.MD", "[F](/docs/F.md#H)", []string{"docs/F.MD"}, nil},
		{"coexisting extensions", "[F](old/F.md#H)", "docs/F.MD", "[F](/docs/F.MD#H)", []string{"docs/F.MD", "docs/F.md"}, nil},
		{"dot-prefixed note", "[dot](old/Dot)", "docs/...md", "[dot](/docs/...md)", []string{"docs/...md"}, nil},
		{"extensionless", "[F](old/F)", "docs/F.MD", "[F](/docs/F)", []string{"docs/F.MD"}, nil},
		{"asset", "[pic](old/pic.png)", "docs/pic.png", "[pic](/docs/pic.png)", nil, []string{"docs/pic.png"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rm := newResolveMaps(testLogicalPaths(tc.notes...), testLogicalPaths(tc.assets...))
			rewritten := rewriteRawLink(tc.raw, "", linkmodel.Markdown, tc.target, linkmodel.WikilinkStrict, rm, false)
			if rewritten != tc.rewritten {
				t.Fatalf("rewrite = %q, want %q", rewritten, tc.rewritten)
			}
			before, after := linkparse.ParseStrict(tc.raw).Links, linkparse.ParseStrict(rewritten).Links
			if len(before) != 1 || len(after) != 1 {
				t.Fatalf("links before = %v, after = %v", before, after)
			}
			resolved, fragment, err := resolveExistingLink(vaultpath.Normalize("notes/Source.md"), after[0], rm)
			if err != nil || resolved.String() != tc.target || fragment != before[0].Subpath() {
				t.Fatalf("rewrite resolved to %q %q (%v), want %q %q", resolved, fragment, err, tc.target, before[0].Subpath())
			}
		})
	}
}

func TestNearestConvertChoosesResolvableDotNoteSpelling(t *testing.T) {
	for _, tc := range []struct {
		name, competingNote, raw string
	}{
		{"legacy spelling works", "", "[dot](/sub/...md.md#H)"},
		{"legacy spelling selects another note", "sub/...md.md", "[dot](/sub/...md#H)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			const source, target = "Source.md", "sub/...md"
			files := map[string]string{source: "[[..#H|dot]]", target: "# H"}
			if tc.competingNote != "" {
				files[tc.competingNote] = "# Other"
			}
			writeInterpretationFiles(t, vault, files)
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			result, err := Convert(vault, ConvertOptions{ToFormat: "markdown"})
			if err != nil || len(result.Rewritten) != 1 || result.Rewritten[0].NewLink != tc.raw {
				t.Fatalf("conversion = %+v (%v), want %q", result, err, tc.raw)
			}
			buildVault(t, vault)
			got, err := resolve(vault, source, tc.raw, 1)
			if err != nil || got.Path != target || got.Subpath != "#H" {
				t.Fatalf("resolve = %+v (%v), want %s#H", got, err, target)
			}
		})
	}
}

func TestMoveTemplateKeepsMarkdownTargetWhenLegacySpellingSelectsAnotherNote(t *testing.T) {
	vault := t.TempDir()
	writeInterpretationFiles(t, vault, map[string]string{
		"old/Source.md": "---\ndest: Source\n---\n[F](F#H)\n",
		"old/F.md":      "---\ndest: Z.md\n---\n# H\n",
		"new/Z.md":      "# Other\n",
	})
	mode := linkmodel.WikilinkStrict
	if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
		t.Fatal(err)
	}
	opts := MoveTemplateOptions{From: "old/", Template: "new/{dest}.md", Directory: true}
	plan, err := PlanMoveTemplate(vault, opts)
	if err != nil || len(plan.Rewritten) != 1 {
		t.Fatalf("dry-run = %+v (%v), want one rewrite", plan, err)
	}
	applied, err := runMutationMoveTemplate(t, vault, opts)
	if err != nil || len(applied.Rewritten) != 1 || applied.Rewritten[0] != plan.Rewritten[0] {
		t.Fatalf("move = %+v (%v), dry-run = %+v", applied, err, plan)
	}
	const source, target = "new/Source.md", "new/Z.md.md"
	raw := applied.Rewritten[0].NewLink
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if _, err := BuildWithMode(vault, true, &mode, nil); err != nil {
				t.Fatal(err)
			}
		}
		got, err := resolve(vault, source, raw, 4)
		if err != nil || got.Path != target || got.Subpath != "#H" {
			t.Fatalf("resolve with full build %t = %+v (%v), want %s#H", rebuild, got, err, target)
		}
	}
}
