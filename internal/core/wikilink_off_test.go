package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

const offLinkKeysConfig = "[build]\nwikilink_mode = 'off'\n[meta]\nlink_keys = ['related', 'raw', 'explicit']\n"

func TestWikilinkOffModeSwitch(t *testing.T) {
	vault := t.TempDir()
	for path, content := range map[string]string{
		"mdhop.toml":      offLinkKeysConfig,
		"a/Source.md":     "---\nrelated: '[[OnlyMeta]]'\nraw: X\nexplicit: /Target.md\n---\n[[OnlyBody]] ![[OnlyEmbed]]\n[see [[X]]](../Target.md \"title [[X]]\")\n[x](bb[[cc]]dd.md)\n![image](../pixel.png)\n[ref][r]\n\n[r]: ../Target.md\n",
		"a/Literal.md":    "[[X]] ![[X]]\n[[decorated [inner](../Target.md)]]\n[[ X #plain ]]\n`[[X]]`\n",
		"a/X.md":          "",
		"X.md":            "",
		"Target.md":       "",
		"a/bb[[cc]]dd.md": "",
		"pixel.png":       "",
	} {
		buildTestWrite(t, vault, path, content)
	}

	nearest := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, false, &nearest, nil); err != nil {
		t.Fatal(err)
	}
	requireWikilinkMode(t, vault, linkmodel.WikilinkNearest)
	before := buildSemantics(t, dbPath(vault))
	for _, name := range []string{"OnlyBody", "OnlyEmbed", "OnlyMeta"} {
		if _, err := Query(vault, EntrySpec{Phantom: name}, QueryOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	assertBuildMatchesFull(t, vault)
	requireWikilinkMode(t, vault, linkmodel.WikilinkOff)
	for _, name := range []string{"OnlyBody", "OnlyEmbed", "OnlyMeta"} {
		if _, err := Query(vault, EntrySpec{Phantom: name}, QueryOptions{}); !errors.Is(err, ErrEntryNotFound) {
			t.Fatalf("off phantom %s: %v", name, err)
		}
	}
	for _, link := range []struct {
		source, raw, target string
		line                int
	}{
		{"a/Source.md", "X", "a/X.md", 3},
		{"a/Source.md", "/Target.md", "Target.md", 4},
		{"a/Source.md", `[see [[X]]](../Target.md "title [[X]]")`, "Target.md", 7},
		{"a/Source.md", "[x](bb[[cc]]dd.md)", "a/bb[[cc]]dd.md", 8},
		{"a/Source.md", "[image](../pixel.png)", "pixel.png", 9},
		{"a/Source.md", "[ref][r]", "Target.md", 10},
		{"a/Literal.md", "[inner](../Target.md)", "Target.md", 2},
	} {
		requireWikilinkTarget(t, vault, link.source, link.raw, link.target, link.line)
	}

	for _, line := range []int{0, 1} {
		for _, raw := range []string{"[[X]]", "![[X]]"} {
			if _, err := resolve(vault, "a/Literal.md", raw, line); !errors.Is(err, ErrLinkNotFound) || !strings.Contains(err.Error(), "not a link") {
				t.Fatalf("resolve %q:%d = %v", raw, line, err)
			}
		}
	}
	diagnose, err := Diagnose(vault, DiagnoseOptions{Fields: []string{FieldDiagnoseRuleResolvedLinks}})
	if err != nil || len(diagnose.RuleResolvedLinks) != 0 {
		t.Fatalf("diagnose: %+v, %v", diagnose, err)
	}
	mentions, err := Mentions(vault, MentionsEntry{File: "a/X.md"}, MentionsOptions{})
	if err != nil || len(mentions.Incoming) != 1 || mentions.Incoming[0].Path != "a/Literal.md" ||
		mentions.Incoming[0].Location.Start != (LinkPosition{Line: 1, Column: 3}) {
		t.Fatalf("mentions: %+v, %v", mentions, err)
	}
	backlinks, err := Query(vault, EntrySpec{File: "Target.md"}, QueryOptions{IncludeLocation: true})
	if err != nil || len(backlinks.Backlinks) != 2 ||
		backlinks.Backlinks[0].Location == nil || backlinks.Backlinks[0].Location.Start != (LinkPosition{Line: 2, Column: 13}) {
		t.Fatalf("backlink locations: %+v, %v", backlinks, err)
	}
	for _, opts := range []MetaCheckOptions{
		{Keys: []string{"related", "raw", "explicit"}, Kind: MetaKindAuto},
		{Keys: []string{"raw", "explicit"}, Kind: MetaKindPath},
	} {
		meta, err := MetaCheck(vault, opts)
		if err != nil || len(meta.Issues) != 0 {
			t.Fatalf("meta-check %s: %+v, %v", opts.Kind, meta, err)
		}
	}
	if _, err := MetaCheck(vault, MetaCheckOptions{Keys: []string{"related"}, Kind: MetaKindWikilink}); err == nil ||
		!strings.Contains(err.Error(), "wikilink mode off") {
		t.Fatalf("meta-check wikilink: %v", err)
	}

	if _, err := BuildWithMode(vault, false, &nearest, nil); err != nil {
		t.Fatal(err)
	}
	if after := buildSemantics(t, dbPath(vault)); !slices.Equal(before, after) {
		t.Fatalf("restored nearest index differs\nbefore: %v\nafter: %v", before, after)
	}
}

func TestWikilinkOffRawBasenameReevaluation(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "mdhop.toml", offLinkKeysConfig)
	buildTestWrite(t, vault, "a/Source.md", "---\nraw: X\nrelated: '[[X]]'\n---\n")
	buildTestWrite(t, vault, "X.md", "")
	assertBuildMatchesFull(t, vault)
	requireWikilinkTarget(t, vault, "a/Source.md", "X", "X.md", 2)

	buildTestWrite(t, vault, "a/z/X.md", "")
	assertBuildMatchesFull(t, vault)
	requireWikilinkTarget(t, vault, "a/Source.md", "X", "a/z/X.md", 2)

	buildTestWrite(t, vault, "a/X.md", "")
	if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{"a/X.md"}}); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "a/Source.md", "X", "a/X.md", 2)
	requireWikilinkOffMutationMatchesFull(t, vault)

	if err := os.Remove(filepath.Join(vault, "a", "X.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"a/X.md"}}); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "a/Source.md", "X", "a/z/X.md", 2)
	requireWikilinkOffMutationMatchesFull(t, vault)
}

func requireWikilinkOffMutationMatchesFull(t *testing.T, vault string) {
	t.Helper()
	full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
	if _, err := BuildFull(vault, full); err != nil {
		t.Fatal(err)
	}
	if after, want := buildSemantics(t, dbPath(vault)), buildSemantics(t, full.DBPath); !slices.Equal(after, want) {
		t.Fatalf("mutation/full mismatch\nindexed: %v\nfull: %v", after, want)
	}
}

func TestWikilinkOffScanRewrites(t *testing.T) {
	vault := t.TempDir()
	const frontmatter = "---\nrelated: '[[Missing]]'\n---\n"
	const original = frontmatter + "[[Target]] ![[Missing]]\n[keep [[Target]]](/docs/Target.md \"title [[Target]]\")\n[fix [[Target]]](lost/Target.md)\n"
	source := filepath.Join(vault, "docs", "Source.md")
	buildTestWrite(t, vault, "docs/Source.md", original)
	buildTestWrite(t, vault, "docs/Target.md", "")
	buildTestWrite(t, vault, "mdhop.toml", offLinkKeysConfig)
	opts := DisambiguateOptions{Name: "Target", Files: []string{"docs/Source.md"}}
	if got, err := DisambiguateScan(vault, opts); err != nil || len(got.Rewritten) != 0 {
		t.Fatalf("pre-build scan: %+v, %v", got, err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	before := mustReadFile(t, dbPath(vault))
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nwikilink_mode='nearest'\n")
	if got, err := runMutationWithoutOracle(t, "The fixture rewrites a registered configuration asset before a scoped mutation.", func() (*DisambiguateResult, error) { return Disambiguate(vault, opts) }); err != nil || len(got.Rewritten) != 0 {
		t.Fatalf("indexed disambiguate: %+v, %v", got, err)
	}
	if got, err := DisambiguateScan(vault, opts); err != nil || len(got.Rewritten) != 0 {
		t.Fatalf("indexed mode scan: %+v, %v", got, err)
	}
	for _, to := range []string{"markdown", "wikilink"} {
		if _, err := Convert(vault, ConvertOptions{ToFormat: to}); err == nil || !strings.Contains(err.Error(), "wikilink mode off") {
			t.Fatalf("convert to %s: %v", to, err)
		}
	}
	if got := string(mustReadFile(t, source)); got != original {
		t.Fatalf("no-op and rejected operations changed file to %q", got)
	}
	if !bytes.Equal(before, mustReadFile(t, dbPath(vault))) {
		t.Fatal("no-op and rejected operations changed index")
	}
	if got, err := Repair(vault, RepairOptions{}); err != nil || len(got.Rewritten) != 1 {
		t.Fatalf("repair: %+v, %v", got, err)
	}
	if got, err := Simplify(vault, SimplifyOptions{}); err != nil || len(got.Rewritten) != 2 {
		t.Fatalf("simplify: %+v, %v", got, err)
	}
	const want = frontmatter + "[[Target]] ![[Missing]]\n[keep [[Target]]](Target.md \"title [[Target]]\")\n[fix [[Target]]](Target.md)\n"
	if got := string(mustReadFile(t, source)); got != want {
		t.Fatalf("rewritten file = %q, want %q", got, want)
	}
	if !bytes.Equal(before, mustReadFile(t, dbPath(vault))) {
		t.Fatal("direct rewrites changed index")
	}
	buildTestWrite(t, vault, "mdhop.toml", offLinkKeysConfig)
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "docs/Source.md", "[fix [[Target]]](Target.md)", "docs/Target.md", 6)
}

func TestWikilinkOffMoves(t *testing.T) {
	for _, kind := range []string{"file", "directory", "template"} {
		t.Run(kind, func(t *testing.T) {
			vault := t.TempDir()
			const source = "a/unit/Source.md"
			const destination = "b/unit/Source.md"
			const original = "---\nraw: X\nrelated: '[[../Stable]]'\nexplicit: /a/Stable.md\n---\n[[X]] ![[../Stable]]\n[see [[X]]](../Stable.md \"title [[X]]\")\n"
			const image = "![[X]](pixel.png)\n"
			const incoming = "watch [[Source]]\n[see [[Source]]](unit/Source.md)\n"
			for path, content := range map[string]string{
				"mdhop.toml": offLinkKeysConfig,
				source:       original, "a/Guide.md": incoming,
				"a/X.md": "", "b/X.md": "", "a/Stable.md": "",
				"a/Image.md": image, "a/pixel.png": "",
			} {
				buildTestWrite(t, vault, path, content)
			}
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			requireWikilinkTarget(t, vault, source, "X", "a/X.md", 2)
			requireWikilinkTarget(t, vault, "a/Image.md", "[[X]](pixel.png)", "a/pixel.png", 1)

			run := func(dryRun bool) ([]RetargetedLink, error) {
				var result *MoveDirResult
				var err error
				switch kind {
				case "file":
					opts := MoveOptions{From: source, To: destination}
					var single *MoveResult
					if dryRun {
						single, err = PlanMove(vault, opts)
					} else {
						single, err = runMutationMove(t, vault, opts)
					}
					if err != nil {
						return nil, err
					}
					return single.Retargeted, nil
				case "directory":
					opts := MoveDirOptions{FromDir: "a/unit", ToDir: "b/unit"}
					if dryRun {
						result, err = PlanMoveDir(vault, opts)
					} else {
						result, err = runMutationMoveDir(t, vault, opts)
					}
				case "template":
					opts := MoveTemplateOptions{From: source, Template: "b/unit/{basename}"}
					if dryRun {
						result, err = PlanMoveTemplate(vault, opts)
					} else {
						result, err = runMutationMoveTemplate(t, vault, opts)
					}
				}
				if err != nil {
					return nil, err
				}
				return result.Retargeted, nil
			}
			index := mustReadFile(t, dbPath(vault))
			if got, err := run(true); err != nil || len(got) != 0 {
				t.Fatalf("dry-run retargeted = %v, %v", got, err)
			}
			if !bytes.Equal(index, mustReadFile(t, dbPath(vault))) ||
				string(mustReadFile(t, filepath.Join(vault, source))) != original ||
				string(mustReadFile(t, filepath.Join(vault, "a/Guide.md"))) != incoming {
				t.Fatal("dry-run changed files or index")
			}
			if _, err := os.Stat(filepath.Join(vault, destination)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("destination exists after dry-run: %v", err)
			}
			if _, err := run(false); err != nil {
				t.Fatal(err)
			}
			const moved = "---\nraw: X\nrelated: '[[../Stable]]'\nexplicit: /a/Stable.md\n---\n[[X]] ![[../Stable]]\n[see [[X]]](/a/Stable.md \"title [[X]]\")\n"
			if contents := string(mustReadFile(t, filepath.Join(vault, destination))); contents != moved {
				t.Fatalf("moved source = %q, want %q", contents, moved)
			}
			const updated = "watch [[Source]]\n[see [[Source]]](/b/unit/Source.md)\n"
			if contents := string(mustReadFile(t, filepath.Join(vault, "a/Guide.md"))); contents != updated {
				t.Fatalf("rewritten incoming = %q, want %q", contents, updated)
			}
			requireWikilinkTarget(t, vault, destination, "X", "b/X.md", 2)
			requireWikilinkTarget(t, vault, "a/Image.md", "[[X]](pixel.png)", "a/pixel.png", 1)
			if content := string(mustReadFile(t, filepath.Join(vault, "a/Image.md"))); content != image {
				t.Fatalf("image source = %q, want %q", content, image)
			}
			requireWikilinkOffMutationMatchesFull(t, vault)
		})
	}
}

func TestWikilinkOffMovesLinksInsideAdjacentDecoration(t *testing.T) {
	vault := t.TempDir()
	const source = "[[decor [see](Target.md) text]]\n[a][[decor [see](Target.md) text]]\n[a] [[decor [see](Target.md) text]]\n[ref][keep] [a][[decor [see](Target.md) text]]\n\n[keep]: Keep.md\n"
	buildTestWrite(t, vault, "mdhop.toml", offLinkKeysConfig)
	buildTestWrite(t, vault, "Source.md", source)
	buildTestWrite(t, vault, "Target.md", "")
	buildTestWrite(t, vault, "Keep.md", "")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	for line := 1; line <= 4; line++ {
		requireWikilinkTarget(t, vault, "Source.md", "[see](Target.md)", "Target.md", line)
	}
	requireWikilinkTarget(t, vault, "Source.md", "[ref][keep]", "Keep.md", 4)

	opts := MoveOptions{From: "Target.md", To: "Renamed.md"}
	before := mustReadFile(t, dbPath(vault))
	plan, err := PlanMove(vault, opts)
	if err != nil || len(plan.Rewritten) != 4 {
		t.Fatalf("dry-run = %+v (%v), want four rewrites", plan, err)
	}
	sourcePath := filepath.Join(vault, "Source.md")
	if !bytes.Equal(before, mustReadFile(t, dbPath(vault))) || string(mustReadFile(t, sourcePath)) != source {
		t.Fatal("dry-run changed index or source")
	}

	result, err := runMutationMove(t, vault, opts)
	if err != nil || !slices.Equal(result.Rewritten, plan.Rewritten) {
		t.Fatalf("move = %+v (%v), want rewrites %+v", result, err, plan.Rewritten)
	}
	want := strings.ReplaceAll(source, "(Target.md)", "(Renamed.md)")
	if got := string(mustReadFile(t, sourcePath)); got != want {
		t.Fatalf("source after move = %q, want %q", got, want)
	}
	for line := 1; line <= 4; line++ {
		requireWikilinkTarget(t, vault, "Source.md", "[see](Renamed.md)", "Renamed.md", line)
	}
	requireWikilinkTarget(t, vault, "Source.md", "[ref][keep]", "Keep.md", 4)
	requireWikilinkOffMutationMatchesFull(t, vault)
}

func TestWikilinkOffPreservesAdjacentShortcutReference(t *testing.T) {
	vault := t.TempDir()
	const source = "[a][[decor [see](Target.md) text]]\n[a][other]\n[other][]\n\n[a]: Keep.md\n[other]: Other.md\n"
	buildTestWrite(t, vault, "Source.md", source)
	for _, path := range []string{"Keep.md", "Target.md", "Other.md"} {
		buildTestWrite(t, vault, path, "")
	}
	strict := linkmodel.WikilinkStrict
	if _, err := BuildWithMode(vault, false, &strict, nil); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "Source.md", "[a]", "Keep.md", 1)
	off := linkmodel.WikilinkOff
	if _, err := BuildWithMode(vault, false, &off, nil); err != nil {
		t.Fatal(err)
	}
	requireWikilinkTarget(t, vault, "Source.md", "[a]", "Keep.md", 1)
	requireWikilinkTarget(t, vault, "Source.md", "[see](Target.md)", "Target.md", 1)
	requireWikilinkTarget(t, vault, "Source.md", "[a][other]", "Other.md", 2)
	requireWikilinkTarget(t, vault, "Source.md", "[other][]", "Other.md", 3)

	before := mustReadFile(t, dbPath(vault))
	opts := MoveOptions{From: "Keep.md", To: "Renamed.md"}
	if _, err := PlanMove(vault, opts); err == nil || !strings.Contains(err.Error(), `non-rewritable link "[a]"`) {
		t.Fatalf("dry-run reference guard = %v", err)
	}
	if _, err := runMutationMove(t, vault, opts); err == nil || !strings.Contains(err.Error(), `non-rewritable link "[a]"`) {
		t.Fatalf("move reference guard = %v", err)
	}
	if string(mustReadFile(t, filepath.Join(vault, "Source.md"))) != source ||
		!bytes.Equal(before, mustReadFile(t, dbPath(vault))) {
		t.Fatal("rejected move changed source or index")
	}
	if _, err := os.Stat(filepath.Join(vault, opts.From)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(vault, opts.To)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected move created destination: %v", err)
	}
}
