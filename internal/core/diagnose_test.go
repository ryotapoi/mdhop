package core

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func setupVaultForDiagnose(t *testing.T, name string) string {
	t.Helper()
	vault := copyVaultForQuery(t, name)
	buildForQuery(t, vault)
	return vault
}

func TestDiagnose_BasenameConflicts_OrderByFoldedNameAndPath(t *testing.T) {
	vault := t.TempDir()
	for _, path := range []string{
		"a/Zebra.md", "z/zebra.md", "a/é.md", "z/É.md",
		"a/Zebra.png", "z/zebra.png", "a/é.png", "z/É.png",
		"a/alpha.md", "z/Alpha.md", "a/alpha.png", "z/Alpha.png",
	} {
		writeVaultFile(t, vault, path, "no links\n")
	}
	buildForQuery(t, vault)

	result, err := Diagnose(vault, DiagnoseOptions{Fields: []string{
		FieldDiagnoseBasenameConflicts, FieldDiagnoseAssetBasenameConflicts,
	}})
	if err != nil {
		t.Fatalf("diagnose: %v", err)
	}
	for _, tc := range []struct {
		field string
		got   []BasenameConflict
		want  []BasenameConflict
	}{
		{FieldDiagnoseBasenameConflicts, result.BasenameConflicts,
			[]BasenameConflict{
				{Name: "alpha", Paths: []string{"a/alpha.md", "z/Alpha.md"}},
				{Name: "Zebra", Paths: []string{"a/Zebra.md", "z/zebra.md"}},
				{Name: "é", Paths: []string{"a/é.md", "z/É.md"}},
			}},
		{FieldDiagnoseAssetBasenameConflicts, result.AssetBasenameConflicts,
			[]BasenameConflict{
				{Name: "alpha.png", Paths: []string{"a/alpha.png", "z/Alpha.png"}},
				{Name: "Zebra.png", Paths: []string{"a/Zebra.png", "z/zebra.png"}},
				{Name: "é.png", Paths: []string{"a/é.png", "z/É.png"}},
			}},
	} {
		t.Run(tc.field, func(t *testing.T) {
			assertOutputOrder(t, "conflicts and paths", tc.got, tc.want)
		})
	}
}

func TestDiagnose_BrokenAnchors(t *testing.T) {
	vault := setupVaultForDiagnose(t, "vault_anchor_check")

	// Without "anchors" in fields, broken anchors must not be computed.
	def, err := Diagnose(vault, DiagnoseOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if def.BrokenAnchors != nil {
		t.Errorf("BrokenAnchors should be nil when not requested, got %v", def.BrokenAnchors)
	}

	result, err := Diagnose(vault, DiagnoseOptions{Fields: []string{"anchors"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got := make(map[string]string)
	for _, a := range result.BrokenAnchors {
		if a.SourcePath != "source.md" {
			t.Errorf("unexpected source path %q", a.SourcePath)
		}
		got[a.Fragment] = a.TargetPath
	}

	// "Setup" and "Usage Tips" resolve; "^abc123" (block ref) is skipped.
	if len(result.BrokenAnchors) != 2 {
		t.Fatalf("broken anchors = %d (%+v), want 2", len(result.BrokenAnchors), result.BrokenAnchors)
	}
	if got["Missing"] != "target.md" {
		t.Errorf("expected broken fragment Missing → target.md, got %v", got)
	}
	if got["Nonexistent"] != "target.md" {
		t.Errorf("expected broken fragment Nonexistent → target.md, got %v", got)
	}
}

func TestDiagnose_BrokenAnchors_ReadsTargetDirectoryOnce(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "source.md", "[[notes/first#First]]\n[[notes/first#Second]]\n[[notes/second#First]]\n[[notes/second#Second]]\n")
	writeVaultFile(t, vault, "notes/first.md", "# First\n")
	writeVaultFile(t, vault, "notes/second.md", "# Second\n")
	buildForQuery(t, vault)

	tx, closeIndex, err := openReadIndex(vault)
	if err != nil {
		t.Fatal(err)
	}
	defer closeIndex()

	targetDir := filepath.Join(vault, "notes")
	targetDirReads := 0
	readDir := func(path disk.Path) ([]os.DirEntry, error) {
		if string(path) == targetDir {
			targetDirReads++
		}
		return disk.ReadDir(path)
	}
	got, err := brokenAnchors(tx, vault, DiagnoseOptions{Fields: []string{FieldDiagnoseAnchors}}, readDir)
	if err != nil {
		t.Fatal(err)
	}
	want := []BrokenAnchor{
		{SourcePath: "source.md", RawLink: "[[notes/first#Second]]", TargetPath: "notes/first.md", Fragment: "Second"},
		{SourcePath: "source.md", RawLink: "[[notes/second#First]]", TargetPath: "notes/second.md", Fragment: "First"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("broken anchors = %+v, want %+v", got, want)
	}
	if targetDirReads != 1 {
		t.Errorf("target directory read %d times, want 1", targetDirReads)
	}
}

func TestIndexBodyAfterTripleBacktickCodeSpan(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "Note.md", "```ls```\n[[From]] #sample\n## Visible\n\n```sh\n[[Hidden]] #hidden\n## Hidden\n```\n\n~~~ `info`\n[[AlsoHidden]] #also-hidden\n~~~\n")
	writeVaultFile(t, vault, "From.md", "[[Note#Visible]]\n[[Note#Hidden]]\n")
	buildForQuery(t, vault)

	query, err := Query(vault, EntrySpec{File: "Note.md"}, QueryOptions{Relations: []string{FieldQueryOutgoing}})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, node := range query.Outgoing.Value() {
		names = append(names, node.Name)
	}
	if want := []string{"From", "#sample"}; !reflect.DeepEqual(names, want) {
		t.Errorf("outgoing names = %v, want %v", names, want)
	}

	diagnosis, err := Diagnose(vault, DiagnoseOptions{Fields: []string{"anchors"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := diagnosis.BrokenAnchors; len(got) != 1 || got[0].RawLink != "[[Note#Hidden]]" {
		t.Errorf("broken anchors = %+v, want [[Note#Hidden]] only", got)
	}
}

func TestDiagnose_BrokenAnchors_CaretHeading(t *testing.T) {
	vault := t.TempDir()
	for name, content := range map[string]string{
		"target.md": "# ^Config\n",
		"source.md": "[[target#Config]]\n[[target#^missing]]\n[[target#Missing]]\n[[target#config]]\n",
	} {
		if err := os.WriteFile(filepath.Join(vault, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	buildForQuery(t, vault)
	result, err := Diagnose(vault, DiagnoseOptions{Fields: []string{"anchors"}})
	if err != nil {
		t.Fatalf("diagnose: %v", err)
	}
	if len(result.BrokenAnchors) != 2 {
		t.Fatalf("broken anchors = %+v, want Missing and config only", result.BrokenAnchors)
	}
	for i, want := range []string{"Missing", "config"} {
		got := result.BrokenAnchors[i]
		if got.SourcePath != "source.md" || got.TargetPath != "target.md" || got.Fragment != want {
			t.Errorf("broken anchor[%d] = %+v, want source.md → target.md#%s", i, got, want)
		}
	}
}

func TestDiagnose_BrokenAnchors_StaleTargetDeleted(t *testing.T) {
	vault := setupVaultForDiagnose(t, "vault_anchor_check")

	// Delete the target note from disk after the index was built (stale index).
	// The edge still points at it as an existing note, so brokenAnchors will
	// try to read it. A missing file must not abort the whole diagnose; the
	// anchors targeting it are simply reported broken.
	if err := os.Remove(filepath.Join(vault, "target.md")); err != nil {
		t.Fatalf("remove target: %v", err)
	}

	result, err := Diagnose(vault, DiagnoseOptions{Fields: []string{"anchors"}})
	if err != nil {
		t.Fatalf("diagnose must not fail on a stale (deleted) target: %v", err)
	}

	// Every non-block-ref anchor into the deleted target is now broken.
	frags := make(map[string]bool)
	for _, a := range result.BrokenAnchors {
		if a.TargetPath != "target.md" {
			t.Errorf("unexpected target path %q", a.TargetPath)
		}
		frags[a.Fragment] = true
	}
	for _, want := range []string{"Missing", "Nonexistent", "Setup", "Usage Tips"} {
		if !frags[want] {
			t.Errorf("fragment %q should be reported broken against the deleted target, got %+v", want, result.BrokenAnchors)
		}
	}
}

func TestDiagnose_BrokenAnchors_StaleTargetAncestorIsFile(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "source.md", "[target](folder/target.md#Heading)\n")
	writeVaultFile(t, vault, "folder/target.md", "# Heading\n")
	buildForQuery(t, vault)

	if err := os.Rename(filepath.Join(vault, "folder"), filepath.Join(t.TempDir(), "folder")); err != nil {
		t.Fatal(err)
	}
	writeVaultFile(t, vault, "folder", "regular file\n")

	result, err := Diagnose(vault, DiagnoseOptions{Fields: []string{FieldDiagnoseAnchors}})
	if err != nil {
		t.Fatal(err)
	}
	want := []BrokenAnchor{{
		SourcePath: "source.md",
		RawLink:    "[target](folder/target.md#Heading)",
		TargetPath: "folder/target.md",
		Fragment:   "Heading",
	}}
	if !reflect.DeepEqual(result.BrokenAnchors, want) {
		t.Errorf("broken anchors = %+v, want %+v", result.BrokenAnchors, want)
	}
}

func TestDiagnose_BrokenAnchors_TabSeparatedHeading(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "source.md", "[target](target.md#Heading)\n")
	writeVaultFile(t, vault, "target.md", "#\tHeading\n")
	buildForQuery(t, vault)

	result, err := Diagnose(vault, DiagnoseOptions{Fields: []string{FieldDiagnoseAnchors}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.BrokenAnchors) != 0 {
		t.Errorf("broken anchors = %+v, want none", result.BrokenAnchors)
	}
}

func TestDiagnose_PathFilter_NoFilterReportsAll(t *testing.T) {
	vault := setupVaultForDiagnose(t, "vault_diagnose_path")

	result, err := Diagnose(vault, DiagnoseOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.BasenameConflicts) != 1 {
		t.Fatalf("basename_conflicts count = %d, want 1", len(result.BasenameConflicts))
	}
	if got := result.BasenameConflicts[0].Paths; len(got) != 2 || got[0] != "Conflict.md" || got[1] != "docs/Conflict.md" {
		t.Errorf("conflict paths = %v, want [Conflict.md docs/Conflict.md]", got)
	}
	if len(result.AssetBasenameConflicts) != 1 {
		t.Fatalf("asset_basename_conflicts count = %d, want 1", len(result.AssetBasenameConflicts))
	}
	if got := result.AssetBasenameConflicts[0].Paths; len(got) != 2 || got[0] != "img/logo.png" || got[1] != "pics/logo.png" {
		t.Errorf("asset conflict paths = %v, want [img/logo.png pics/logo.png]", got)
	}
	if len(result.Phantoms) != 2 || result.Phantoms[0] != "MissingDoc" || result.Phantoms[1] != "MissingOther" {
		t.Errorf("phantoms = %v, want [MissingDoc MissingOther]", result.Phantoms)
	}
}

func TestDiagnose_PathFilter(t *testing.T) {
	vault := setupVaultForDiagnose(t, "vault_diagnose_path")
	// docs/a.md links [[Conflict]] (basename) and [[MissingDoc]]. other/b.md
	// links [[docs/Conflict]] (a path link, so no resolution risk) and
	// [[MissingOther]]. No note links the conflicting assets by basename.
	for _, tt := range []struct {
		name      string
		opts      DiagnoseOptions
		conflicts []string
		phantoms  []string
	}{
		{"basename link source", DiagnoseOptions{Path: []string{"docs/*"}}, []string{"Conflict"}, []string{"MissingDoc"}},
		{"path link is not a conflict risk", DiagnoseOptions{Path: []string{"other/*"}}, nil, []string{"MissingOther"}},
		{"exclude", DiagnoseOptions{Exclude: []string{"docs/*"}}, nil, []string{"MissingOther"}},
		{"include and exclude", DiagnoseOptions{Path: []string{"*"}, Exclude: []string{"other/*"}}, []string{"Conflict"}, []string{"MissingDoc"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result, err := Diagnose(vault, tt.opts)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			var conflicts []string
			for _, c := range result.BasenameConflicts {
				conflicts = append(conflicts, c.Name)
			}
			if !reflect.DeepEqual(conflicts, tt.conflicts) {
				t.Errorf("basename conflicts = %v, want %v", conflicts, tt.conflicts)
			}
			if len(result.AssetBasenameConflicts) != 0 {
				t.Errorf("asset basename conflicts = %v, want none", result.AssetBasenameConflicts)
			}
			if !reflect.DeepEqual(result.Phantoms, tt.phantoms) {
				t.Errorf("phantoms = %v, want %v", result.Phantoms, tt.phantoms)
			}
		})
	}
}

func TestDiagnose_PathFilter_InvalidGlob(t *testing.T) {
	vault := t.TempDir()

	_, err := Diagnose(vault, DiagnoseOptions{Path: []string{"[abc]/*"}})
	if err == nil || !strings.Contains(err.Error(), "unsupported glob pattern") {
		t.Errorf("error = %v, want unsupported glob pattern", err)
	}

	_, err = Diagnose(vault, DiagnoseOptions{Exclude: []string{"[abc]/*"}})
	if err == nil || !strings.Contains(err.Error(), "unsupported glob pattern") {
		t.Errorf("error = %v, want unsupported glob pattern", err)
	}
}

func TestDiagnose_NoDB(t *testing.T) {
	vault := t.TempDir()

	_, err := Diagnose(vault, DiagnoseOptions{})
	if err == nil {
		t.Fatal("expected error for missing DB")
	}
	if got := err.Error(); got != "index not found: run 'mdhop build' first" {
		t.Errorf("error = %q, want index not found message", got)
	}
}

func TestDiagnose_FieldsFilter(t *testing.T) {
	vault := setupVaultForDiagnose(t, "vault_build_full")

	result, err := Diagnose(vault, DiagnoseOptions{Fields: []string{"phantoms"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.Phantoms) != 2 {
		t.Errorf("phantoms count = %d, want 2", len(result.Phantoms))
	}
	if result.BasenameConflicts != nil {
		t.Errorf("basename_conflicts = %v, want nil (not requested)", result.BasenameConflicts)
	}
}

func TestDiagnose_PathFilter_FrontmatterPathBasenameSource(t *testing.T) {
	vault := copyVaultForQuery(t, "vault_diagnose_path")
	// link_keys raw basename value referencing the Conflict group
	// (root-priority resolves it to Conflict.md, so build succeeds).
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte("[meta]\nlink_keys = ['related']\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if err := os.Mkdir(filepath.Join(vault, "topics"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "topics", "ref.md"), []byte("---\nrelated: Conflict\n---\n\n# Ref\n"), 0o644); err != nil {
		t.Fatalf("write note: %v", err)
	}
	buildForQuery(t, vault)

	result, err := Diagnose(vault, DiagnoseOptions{Path: []string{"topics/*"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.BasenameConflicts) != 1 {
		t.Fatalf("basename_conflicts = %v, want the Conflict group referenced via frontmatter_path", result.BasenameConflicts)
	}
	if got := result.BasenameConflicts[0].Paths; len(got) != 2 || got[0] != "Conflict.md" || got[1] != "docs/Conflict.md" {
		t.Errorf("conflict paths = %v, want [Conflict.md docs/Conflict.md]", got)
	}
}

func TestDiagnose_RuleResolvedLinks(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			const source = "a/Source.md"
			const rawTable = `[[Spéc\|caption]]`
			for path, content := range map[string]string{
				"mdhop.toml":      "[meta]\nlink_keys = ['related']\n",
				"Spéc.md":         "",
				"a/SPÉC.md":       "",
				"b/Spéc.md":       "",
				"Version.md.md":   "",
				"a/Version.md.md": "",
				"image.png":       "",
				"a/Image.PNG":     "",
				"Priority.png.md": "",
				"Priority.png":    "",
				"a/Priority.png":  "",
				"a/Only.md":       "",
				"b/Source.md":     "[[Spéc]]\n",
				"z.md":            "[[Spéc]]\n",
				source: "---\nquoted: '[[Spéc#Heading|label]]'\nrelated: SPÉC.md\ntags: [Spéc]\n---\n" +
					"[[Spéc]] [[Spéc]] ![[image.png]] [[Version.md.md]]\n" +
					"[[a/SPÉC]] [[Only]] [[missing]] [[#self]] #Spéc [[Priority.png]]\n" +
					"[inline](SP%C3%89C.md) [reference][ref]\n\n" +
					"[ref]: SP%C3%89C.md\n\n" +
					"| Header |\n| --- |\n| " + rawTable + " |\n",
			} {
				writeVaultFile(t, vault, path, content)
			}
			locations := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
			if _, err := BuildWithMode(vault, false, &mode, nil, locations); err != nil {
				t.Fatal(err)
			}

			writeVaultFile(t, vault, source, "[[Only]]\n")
			otherMode := linkmodel.WikilinkNearest
			if mode == linkmodel.WikilinkNearest {
				otherMode = linkmodel.WikilinkStrict
			}
			writeVaultFile(t, vault, "mdhop.toml", "[build]\nwikilink_mode = '"+string(otherMode)+"'\n")

			opts := DiagnoseOptions{Fields: []string{FieldDiagnoseRuleResolvedLinks}}
			rule, localNote, localAsset, otherNote, version := "root", "Spéc.md", "image.png", "Spéc.md", "Version.md.md"
			if mode == linkmodel.WikilinkNearest {
				rule, localNote, localAsset, otherNote, version = "nearest", "a/SPÉC.md", "a/Image.PNG", "b/Spéc.md", "a/Version.md.md"
			}
			noteCandidates := []string{"Spéc.md", "a/SPÉC.md", "b/Spéc.md"}
			assetCandidates := []string{"a/Image.PNG", "image.png"}
			want := []RuleResolvedLink{
				{source, 2, "[[Spéc#Heading|label]]", "Spéc", localNote, noteCandidates, rule},
				{source, 3, "SPÉC.md", "SPÉC", localNote, noteCandidates, rule},
				{source, 6, "[[Spéc]]", "Spéc", localNote, noteCandidates, rule},
				{source, 6, "[[Spéc]]", "Spéc", localNote, noteCandidates, rule},
				{source, 6, "[[image.png]]", "image.png", localAsset, assetCandidates, rule},
				{source, 6, "[[Version.md.md]]", "Version.md.md", version, []string{"Version.md.md", "a/Version.md.md"}, rule},
				{source, 14, rawTable, "Spéc", localNote, noteCandidates, rule},
				{"b/Source.md", 1, "[[Spéc]]", "Spéc", otherNote, noteCandidates, rule},
				{"z.md", 1, "[[Spéc]]", "Spéc", "Spéc.md", noteCandidates, rule},
			}
			requireLinks := func(opts DiagnoseOptions, want []RuleResolvedLink) {
				t.Helper()
				result, err := Diagnose(vault, opts, locations)
				if err != nil {
					t.Fatal(err)
				}
				assertOutputOrder(t, "rule_resolved_links", result.RuleResolvedLinks, want)
			}
			requireLinks(opts, want)
			opts.Path = []string{"a/**", "b/**"}
			opts.Exclude = []string{"b/**"}
			requireLinks(opts, want[:7])
			requireLinks(DiagnoseOptions{}, nil)
			requireLinks(DiagnoseOptions{Fields: []string{FieldDiagnosePhantoms}}, nil)
		})
	}
}

func TestDiagnose_RuleResolvedLinksFromMutatedIndex(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "Spec.md", "")
	writeVaultFile(t, vault, "a/Spec.md", "")
	writeVaultFile(t, vault, "a/Source.md", "")
	locations := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	if _, err := buildStrict(vault, locations); err != nil {
		t.Fatal(err)
	}
	writeVaultFile(t, vault, "a/Source.md", "[[Spec]]\n")
	if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"a/Source.md"}}, locations); err != nil {
		t.Fatal(err)
	}

	result, err := Diagnose(vault, DiagnoseOptions{Fields: []string{FieldDiagnoseRuleResolvedLinks}}, locations)
	if err != nil {
		t.Fatal(err)
	}
	want := []RuleResolvedLink{
		{"a/Source.md", 1, "[[Spec]]", "Spec", "Spec.md", []string{"Spec.md", "a/Spec.md"}, "root"},
	}
	if !reflect.DeepEqual(result.RuleResolvedLinks, want) {
		t.Fatalf("rule_resolved_links = %+v, want %+v", result.RuleResolvedLinks, want)
	}
}

func TestDiagnose_SortsPhantomsByName(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "notes/a.md", "[[Zulu]] [[Mike]]\n")
	buildTestWrite(t, vault, "notes/b.md", "[[Alpha]]\n")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	for _, opts := range []DiagnoseOptions{{}, {Path: []string{"notes/*"}}} {
		result, err := Diagnose(vault, opts)
		if err != nil {
			t.Fatal(err)
		}
		assertOutputOrder(t, "phantoms", result.Phantoms, []string{"Alpha", "Mike", "Zulu"})
	}
}

func TestDiagnose_BrokenAnchorsOrderBySourceAndRawLink(t *testing.T) {
	vault := locationVault(t, map[string]string{
		"target.md": "# Existing\n",
		"b.md":      "[[target#A]]\n",
		"a.md":      "[[target#Z]]\n[[target#M]]\n",
	})
	result, err := Diagnose(vault, DiagnoseOptions{Fields: []string{FieldDiagnoseAnchors}})
	if err != nil {
		t.Fatal(err)
	}
	assertOutputOrder(t, "broken anchors", result.BrokenAnchors, []BrokenAnchor{
		{SourcePath: "a.md", RawLink: "[[target#M]]", TargetPath: "target.md", Fragment: "M"},
		{SourcePath: "a.md", RawLink: "[[target#Z]]", TargetPath: "target.md", Fragment: "Z"},
		{SourcePath: "b.md", RawLink: "[[target#A]]", TargetPath: "target.md", Fragment: "A"},
	})
}
