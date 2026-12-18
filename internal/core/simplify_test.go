package core_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/testutil"
)

func TestSimplifyBasic(t *testing.T) {
	tmp := t.TempDir()
	if err := testutil.CopyDir("../../testdata/vault_simplify", tmp); err != nil {
		t.Fatal(err)
	}

	result, err := core.Simplify(tmp, core.SimplifyOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}

	found := map[string]string{}
	for _, r := range result.Rewritten {
		found[r.File+"\x00"+r.OldLink] = r.NewLink
		if r.OldLink == "#mytag" {
			t.Errorf("tag was reported as a rewritten link: %+v", r)
		}
	}
	for _, tc := range []struct{ name, file, old, want string }{
		{"note wikilink", "A.md", "[[sub/B]]", "[[B]]"},
		{"note Markdown", "A.md", "[text](/sub/C.md)", "[text](sub/C.md)"},
		{"asset", "A.md", "[[images/photo.png]]", "[[photo.png]]"},
		{"relative parent", "deep/D.md", "[[../sub/B]]", "[[B]]"},
		{"relative current", "deep/D.md", "[[./E]]", "[[E]]"},
		{"subpath", "A.md", "[[sub/B#Heading]]", "[[B#Heading]]"},
		{"alias", "A.md", "[[sub/B|alias]]", "[[B|alias]]"},
		{"Markdown fragment", "A.md", "[text](/sub/B.md#section)", "[text](sub/B.md#section)"},
		{"Markdown without extension", "A.md", "[noext](/sub/B)", "[noext](sub/B)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := found[tc.file+"\x00"+tc.old]
			if !ok || got != tc.want {
				t.Errorf("%s: %q → %q (present=%v), want %q", tc.file, tc.old, got, ok, tc.want)
			}
		})
	}
}

func TestSimplifyStrictKeepsRepeatedMarkdownSuffixTarget(t *testing.T) {
	vault := t.TempDir()
	index := core.Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	const source = "S.md"
	const target = "docs/N.md.md"
	writeFile(t, vault, source, "[[docs/N.md.md]]\n")
	writeFile(t, vault, target, "# Target\n")
	writeFile(t, vault, "other/N.md", "# Other\n")
	mode := linkmodel.WikilinkStrict
	if _, err := core.BuildWithMode(vault, false, &mode, nil, index); err != nil {
		t.Fatal(err)
	}
	if _, err := core.Simplify(vault, core.SimplifyOptions{}, index); err != nil {
		t.Fatal(err)
	}
	if _, err := core.BuildWithMode(vault, true, &mode, nil, index); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(vault, source))
	if err != nil {
		t.Fatal(err)
	}
	raw := strings.TrimSuffix(string(body), "\n")
	got, err := core.ResolveAtLine(vault, source, raw, 1, index)
	if err != nil || got.Path != target {
		t.Fatalf("resolve %s = %+v (%v), want %s", raw, got, err, target)
	}
	if raw != "[[N.md.md]]" {
		t.Errorf("simplify wrote %q, want [[N.md.md]]", raw)
	}
}

func TestSimplifyRejectsMarkdownSelfFallbackSpelling(t *testing.T) {
	vault := t.TempDir()
	index := core.Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	const source = "docs/Source.md"
	const target = "docs/.md"
	const raw = "[label](/docs/.md#Heading)"
	writeFile(t, vault, source, raw+"\n")
	writeFile(t, vault, target, "# Heading\n")
	if _, err := core.Build(vault, index); err != nil {
		t.Fatal(err)
	}
	result, err := core.Simplify(vault, core.SimplifyOptions{}, index)
	if err != nil || len(result.Rewritten) != 1 || result.Rewritten[0].NewLink != "[label](./.md#Heading)" {
		t.Fatalf("simplify = %+v (%v), want [label](./.md#Heading)", result, err)
	}
	if _, err := core.Build(vault, index); err != nil {
		t.Fatal(err)
	}
	got, err := core.ResolveAtLine(vault, source, result.Rewritten[0].NewLink, 1, index)
	if err != nil || got.Path != target || got.Subpath != "#Heading" {
		t.Fatalf("resolve = %+v (%v), want %s#Heading", got, err, target)
	}
}

func TestSimplifyKeepsExplicitMarkdownSelfLinkTarget(t *testing.T) {
	vault := t.TempDir()
	const source = "docs/.md"
	writeFile(t, vault, source, "# Heading\n[label](/docs/.md/#Heading)\n")
	result, err := core.Simplify(vault, core.SimplifyOptions{})
	if err != nil || len(result.Rewritten) != 1 || result.Rewritten[0].NewLink != "[label](#Heading)" {
		t.Fatalf("simplify = %+v (%v), want [label](#Heading)", result, err)
	}
}

func TestSimplifyPreservesMarkdownReference(t *testing.T) {
	const source = "From.md"
	const reference = "[see][ref]"
	const definition = "[ref]: docs/Target.md\n"
	const oldInline = "[other](/docs/Other.md)"
	const newInline = "[other](docs/Other.md)"
	const before = reference + "\n" + oldInline + "\n\n" + definition
	const after = reference + "\n" + newInline + "\n\n" + definition
	wantRewrite := core.RewrittenLink{File: source, OldLink: oldInline, NewLink: newInline}

	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			index := core.Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
			writeFile(t, vault, source, before)
			writeFile(t, vault, "docs/Target.md", "# Target\n")
			writeFile(t, vault, "docs/Other.md", "# Other\n")

			checkReferenceTarget := func() {
				t.Helper()
				if _, err := core.BuildWithMode(vault, false, &mode, nil, index); err != nil {
					t.Fatal(err)
				}
				resolved, err := core.ResolveAtLine(vault, source, reference, 1, index)
				if err != nil || resolved.Path != "docs/Target.md" {
					t.Fatalf("resolve %s: %+v (%v), want docs/Target.md", reference, resolved, err)
				}
			}
			checkReferenceTarget()

			for _, phase := range []struct {
				dryRun   bool
				wantBody string
			}{
				{dryRun: true, wantBody: before},
				{dryRun: false, wantBody: after},
			} {
				result, err := core.Simplify(vault, core.SimplifyOptions{DryRun: phase.dryRun}, index)
				if err != nil {
					t.Fatalf("simplify (dry-run=%v): %v", phase.dryRun, err)
				}
				if len(result.Rewritten) != 1 || result.Rewritten[0] != wantRewrite || len(result.Skipped) != 0 {
					t.Fatalf("simplify (dry-run=%v) = %+v, want only rewrite %+v", phase.dryRun, result, wantRewrite)
				}
				body, err := os.ReadFile(filepath.Join(vault, source))
				if err != nil {
					t.Fatal(err)
				}
				if string(body) != phase.wantBody {
					t.Fatalf("body (dry-run=%v) = %q, want %q", phase.dryRun, body, phase.wantBody)
				}
			}
			checkReferenceTarget()
		})
	}
}

func TestSimplifySkippedAmbiguous(t *testing.T) {
	tmp := t.TempDir()
	if err := testutil.CopyDir("../../testdata/vault_simplify", tmp); err != nil {
		t.Fatal(err)
	}

	writeFile(t, tmp, "mdhop.toml", "[build]\nwikilink_mode = 'strict'\n")
	result, err := core.Simplify(tmp, core.SimplifyOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, rawLink string
		candidates    []string
	}{
		{"note", "[[dir1/M]]", []string{"dir1/M.md", "dir2/M.md"}},
		{"asset", "[[assets1/icon.png]]", []string{"assets1/icon.png", "assets2/icon.png"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var found bool
			for _, s := range result.Skipped {
				if s.RawLink == tc.rawLink {
					found = true
					if strings.Join(s.Candidates, ",") != strings.Join(tc.candidates, ",") {
						t.Errorf("candidates = %v, want %v", s.Candidates, tc.candidates)
					}
				}
			}
			if !found {
				t.Errorf("expected %s in skipped list", tc.rawLink)
			}
			for _, r := range result.Rewritten {
				if r.OldLink == tc.rawLink {
					t.Errorf("%s should not be rewritten", tc.rawLink)
				}
			}
		})
	}
}

func TestSimplifyReportsAmbiguousLinksOncePerFileAndRawLink(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			writeFile(t, vault, "mdhop.toml", "[build]\nwikilink_mode = '"+string(mode)+"'\n")
			writeFile(t, vault, "a/Note.md", "")
			writeFile(t, vault, "z/Note.md", "")
			writeFile(t, vault, "A.md", "[[z/Note]]\n\n[[a/Note]]\n\n[[z/Note]]\n")
			writeFile(t, vault, "B.md", "[[z/Note]]\n")

			result, err := core.Simplify(vault, core.SimplifyOptions{DryRun: true})
			if err != nil {
				t.Fatal(err)
			}
			candidates := []string{"a/Note.md", "z/Note.md"}
			want := []core.SkippedLink{
				{File: "A.md", RawLink: "[[z/Note]]", Basename: "Note", Candidates: candidates},
				{File: "A.md", RawLink: "[[a/Note]]", Basename: "Note", Candidates: candidates},
				{File: "B.md", RawLink: "[[z/Note]]", Basename: "Note", Candidates: candidates},
			}
			if len(result.Rewritten) != 0 || !reflect.DeepEqual(result.Skipped, want) {
				t.Fatalf("simplify = %+v, want no rewrites and skipped %+v", result, want)
			}
		})
	}
}

func TestSimplifyRootPriority(t *testing.T) {
	tmp := t.TempDir()
	if err := testutil.CopyDir("../../testdata/vault_simplify_root", tmp); err != nil {
		t.Fatal(err)
	}

	writeFile(t, tmp, "mdhop.toml", "[build]\nwikilink_mode = 'strict'\n")
	result, err := core.Simplify(tmp, core.SimplifyOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}

	found := map[string]string{}
	for _, r := range result.Rewritten {
		found[r.OldLink] = r.NewLink
	}

	if _, ok := found["[[sub/B]]"]; ok {
		t.Error("[[sub/B]] should not be simplified (points to non-root, but basename resolves to root)")
	}

	if _, ok := found["[[sub2/B]]"]; ok {
		t.Error("[[sub2/B]] should not be simplified")
	}

	for _, s := range result.Skipped {
		if s.RawLink == "[[sub/B]]" || s.RawLink == "[[sub2/B]]" {
			t.Errorf("root-priority non-root link should not be in skipped: %s", s.RawLink)
		}
	}
}

func TestSimplifyRootPriorityAsset(t *testing.T) {
	tmp := t.TempDir()
	writeFile(t, tmp, "linker.md", "[[sub/icon.png]]\n[[icon.png]]\n")
	writeFile(t, tmp, "icon.png", "root icon")
	os.MkdirAll(filepath.Join(tmp, "sub"), 0o755)
	writeFile(t, tmp, "sub/icon.png", "sub icon")

	writeFile(t, tmp, "mdhop.toml", "[build]\nwikilink_mode = 'strict'\n")
	result, err := core.Simplify(tmp, core.SimplifyOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}

	for _, r := range result.Rewritten {
		if r.OldLink == "[[sub/icon.png]]" {
			t.Error("[[sub/icon.png]] should not be simplified (non-root, root-priority)")
		}
	}
}

func TestSimplifyBrokenPathSkipped(t *testing.T) {
	tmp := t.TempDir()
	writeFile(t, tmp, "A.md", "[[sub/NonExistent]]\n")
	os.MkdirAll(filepath.Join(tmp, "sub"), 0o755)

	result, err := core.Simplify(tmp, core.SimplifyOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}

	if len(result.Rewritten) != 0 {
		t.Errorf("expected no rewrites for broken links, got %d", len(result.Rewritten))
	}
}

func TestSimplifyFileScope(t *testing.T) {
	tmp := t.TempDir()
	if err := testutil.CopyDir("../../testdata/vault_simplify", tmp); err != nil {
		t.Fatal(err)
	}

	result, err := core.Simplify(tmp, core.SimplifyOptions{
		DryRun: true,
		Files:  []string{"deep/D.md"},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, r := range result.Rewritten {
		if r.File != "deep/D.md" {
			t.Errorf("unexpected rewrite in file %s (expected only deep/D.md)", r.File)
		}
	}
	if len(result.Rewritten) == 0 {
		t.Error("expected rewrites for deep/D.md")
	}
}

func TestSimplifyBuildExclude(t *testing.T) {
	tmp := t.TempDir()
	if err := testutil.CopyDir("../../testdata/vault_simplify", tmp); err != nil {
		t.Fatal(err)
	}

	writeFile(t, tmp, "mdhop.toml", "[build]\nexclude_paths = ['deep/**', 'assets1/**']\n")
	aPath := filepath.Join(tmp, "A.md")
	aContent, err := os.ReadFile(aPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(aPath, append(aContent, []byte("\n[[assets2/icon.png]]\n")...), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := core.Simplify(tmp, core.SimplifyOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}

	foundUniqueAsset := false
	for _, r := range result.Rewritten {
		if r.File == "deep/D.md" {
			t.Error("deep/D.md should be excluded by build.exclude_paths")
		}
		if r.File == "A.md" && r.OldLink == "[[assets2/icon.png]]" && r.NewLink == "[[icon.png]]" {
			foundUniqueAsset = true
		}
	}
	if !foundUniqueAsset {
		t.Error("assets1 exclusion should leave assets2/icon.png as a unique asset target")
	}
}

func TestSimplifyAssetNoteNamespaceConflict(t *testing.T) {
	tmp := t.TempDir()
	os.MkdirAll(filepath.Join(tmp, "images"), 0o755)
	writeFile(t, tmp, "images/photo.png", "fake png")
	writeFile(t, tmp, "photo.png.md", "# Photo\n")
	writeFile(t, tmp, "A.md", "[[images/photo.png]]\n")

	result, err := core.Simplify(tmp, core.SimplifyOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}

	for _, r := range result.Rewritten {
		if r.OldLink == "[[images/photo.png]]" {
			t.Error("[[images/photo.png]] should not be simplified (namespace conflict with note)")
		}
	}
}

func TestSimplifyFrontmatterWikilink(t *testing.T) {
	tmp := t.TempDir()
	if err := testutil.CopyDir("../../testdata/vault_simplify_frontmatter", tmp); err != nil {
		t.Fatal(err)
	}

	result, err := core.Simplify(tmp, core.SimplifyOptions{})
	if err != nil {
		t.Fatal(err)
	}

	found := map[string]string{}
	for _, r := range result.Rewritten {
		if r.File == "Index.md" {
			found[r.OldLink] = r.NewLink
		}
	}

	if got, ok := found["[[sub/B]]"]; !ok || got != "[[B]]" {
		t.Errorf("expected [[sub/B]] → [[B]], got %q (ok=%v)", got, ok)
	}
	if got, ok := found["[[sub/C|alias C]]"]; !ok || got != "[[C|alias C]]" {
		t.Errorf("expected [[sub/C|alias C]] → [[C|alias C]], got %q (ok=%v)", got, ok)
	}
	if got, ok := found["[[sub/B#Heading]]"]; !ok || got != "[[B#Heading]]" {
		t.Errorf("expected [[sub/B#Heading]] → [[B#Heading]], got %q (ok=%v)", got, ok)
	}

	if _, ok := found["[[dir1/M]]"]; ok {
		t.Error("[[dir1/M]] in frontmatter should not be simplified (ambiguous)")
	}
	var ambiguousReported bool
	for _, s := range result.Skipped {
		if s.File == "Index.md" && s.RawLink == "[[dir1/M]]" {
			ambiguousReported = true
			if len(s.Candidates) != 2 {
				t.Errorf("expected 2 candidates for [[dir1/M]], got %d: %v", len(s.Candidates), s.Candidates)
			}
		}
	}
	if !ambiguousReported {
		t.Error("expected ambiguous frontmatter [[dir1/M]] in skipped list")
	}

	content, err := os.ReadFile(filepath.Join(tmp, "Index.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(content)
	for _, want := range []string{`parent: "[[B]]"`, `"[[C|alias C]]"`, `"[[B#Heading]]"`, `ambiguous: "[[dir1/M]]"`, "Body link to keep behavior consistent: [[B]]"} {
		if !strings.Contains(got, want) {
			t.Errorf("Index.md missing %q, got:\n%s", want, got)
		}
	}
}

func TestSimplifyDryRunPreflightsFrontmatterCandidates(t *testing.T) {
	for _, tt := range []struct {
		name    string
		content string
		wantErr bool
	}{
		{
			name:    "unsafe encoded candidate",
			content: "---\nref: \"\\u005b\\u005bsub/B\\u005d\\u005d\"\n---\n",
			wantErr: true,
		},
		{
			name:    "safe quoted candidate",
			content: "---\nref: \"[[sub/B]]\"\n---\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			vault := t.TempDir()
			writeFile(t, vault, "A.md", tt.content)
			writeFile(t, vault, "sub/B.md", "# B\n")
			original, err := os.ReadFile(filepath.Join(vault, "A.md"))
			if err != nil {
				t.Fatal(err)
			}

			_, dryRunErr := core.Simplify(vault, core.SimplifyOptions{DryRun: true})
			if (dryRunErr != nil) != tt.wantErr {
				t.Fatalf("dry-run error = %v, wantErr %v", dryRunErr, tt.wantErr)
			}
			if dryRunErr != nil && !strings.Contains(dryRunErr.Error(), "correspondence") {
				t.Fatalf("dry-run error = %v, want correspondence rejection", dryRunErr)
			}
			if got, err := os.ReadFile(filepath.Join(vault, "A.md")); err != nil || string(got) != string(original) {
				t.Fatalf("A.md changed during dry-run: got %q, err=%v", got, err)
			}

			_, executionErr := core.Simplify(vault, core.SimplifyOptions{})
			if (executionErr != nil) != tt.wantErr {
				t.Fatalf("execution error = %v, wantErr %v", executionErr, tt.wantErr)
			}
			if tt.wantErr {
				if got, err := os.ReadFile(filepath.Join(vault, "A.md")); err != nil || string(got) != string(original) {
					t.Fatalf("A.md changed during rejected execution: got %q, err=%v", got, err)
				}
			}
		})
	}
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSimplifyMultipleBacktickSameLink(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "sub/B.md"), []byte("# B\n"), 0644); err != nil {
		t.Fatal(err)
	}
	content := "[[sub/B]] ``[[sub/B]] [B](sub/B.md) #hidden`` [B](sub/B.md)\n"
	if err := os.WriteFile(filepath.Join(tmp, "A.md"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := core.Simplify(tmp, core.SimplifyOptions{}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(tmp, "A.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := "[[B]] ``[[sub/B]] [B](sub/B.md) #hidden`` [B](sub/B.md)\n"
	if string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
