package core

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestResolverRootCandidatesAcrossCommands(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			root := t.TempDir()
			const source = "sub/Source.md"
			writeInterpretationFiles(t, root, map[string]string{
				"mdhop.toml": "[build]\nwikilink_mode = '" + string(mode) + "'\n[meta]\nlink_keys = ['related']\n",
				source:       "---\nrelated: Target\n---\n[[Target]]\n[fixed](/sub/Target.md)\n",
				"Target.md":  "# Root",
			})
			buildVault(t, root)
			buildTestWrite(t, root, "sub/Target.md", "# Nearby")
			if _, err := runMutationAdd(t, root, AddOptions{Files: []string{"sub/Target.md"}}); err != nil {
				t.Fatal(err)
			}
			requireWikilinkTarget(t, root, source, "Target", "sub/Target.md", 2)

			const moved = "sub/deep/Target.md"
			if _, err := runMutationMove(t, root, MoveOptions{From: "sub/Target.md", To: moved}); err != nil {
				t.Fatal(err)
			}
			requireWikilinkTarget(t, root, source, "Target", moved, 2)

			diagnosis, err := Diagnose(root, DiagnoseOptions{Fields: []string{FieldDiagnoseRuleResolvedLinks}})
			if err != nil {
				t.Fatal(err)
			}
			if mode == linkmodel.WikilinkNearest {
				requireWikilinkTarget(t, root, source, "[[Target]]", moved, 4)
				if len(diagnosis.RuleResolvedLinks) != 2 {
					t.Fatalf("diagnose = %+v, want two nearest basename links", diagnosis)
				}
				for _, link := range diagnosis.RuleResolvedLinks {
					if link.Target != moved || link.Rule != "nearest" {
						t.Fatalf("diagnose selected %+v, want nearest %s", link, moved)
					}
				}
			} else if len(diagnosis.RuleResolvedLinks) != 0 {
				t.Fatalf("diagnose off = %+v", diagnosis)
			}

			pinned, err := runMutationDisambiguate(t, root, DisambiguateOptions{Name: "Target", Target: moved, Files: []string{source}})
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case linkmodel.WikilinkNearest:
				if len(pinned.Rewritten) != 1 {
					t.Fatalf("disambiguate nearest = %+v", pinned)
				}
				requireWikilinkTarget(t, root, source, pinned.Rewritten[0].NewLink, moved, 4)
			case linkmodel.WikilinkOff:
				if len(pinned.Rewritten) != 0 {
					t.Fatalf("disambiguate off = %+v", pinned)
				}
			}

			simplified, err := Simplify(root, SimplifyOptions{Files: []string{source}})
			if err != nil {
				t.Fatal(err)
			}
			for _, rewrite := range simplified.Rewritten {
				if strings.Contains(rewrite.OldLink, "[[") {
					t.Fatalf("simplify shortened a same-name wikilink: %+v", rewrite)
				}
			}
			buildVault(t, root)
			body := strings.Split(string(mustReadFile(t, filepath.Join(root, source))), "\n")
			requireWikilinkTarget(t, root, source, body[4], moved, 5)
			if mode == linkmodel.WikilinkOff {
				if _, err := ResolveAtLine(root, source, "[[Target]]", 4); !errors.Is(err, ErrLinkNotFound) {
					t.Fatalf("off resolves disabled syntax: %v", err)
				}
			}
		})
	}
}

func TestResolverDottedNamesAcrossCommands(t *testing.T) {
	for _, tc := range []struct {
		name, note, basename string
	}{
		{"a.v2.md", "a.v2.md", "a.v2"},
		{"a.b", "a.b.md", "a.b"},
		{".md", ".md", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			const source = "sub/Source.md"
			raw := "[target](" + tc.note + "#H)"
			target := "sub/" + tc.note
			writeInterpretationFiles(t, root, map[string]string{source: raw + "\n"})
			buildVault(t, root)
			if tc.basename == "" {
				requireWikilinkTarget(t, root, source, raw, source, 1)
			} else {
				got, err := ResolveAtLine(root, source, raw, 1)
				if err != nil || got.Type != linkmodel.NodeTypePhantom || got.Name != tc.basename {
					t.Fatalf("unregistered target = %+v, %v", got, err)
				}
			}
			buildTestWrite(t, root, target, "# H")
			if _, err := runMutationAdd(t, root, AddOptions{Files: []string{target}}); err != nil {
				t.Fatal(err)
			}
			requireWikilinkTarget(t, root, source, raw, target, 1)
			converted, err := Convert(root, ConvertOptions{ToFormat: "wikilink"})
			if err != nil || len(converted.Rewritten) != 1 {
				t.Fatalf("convert = %+v, %v", converted, err)
			}
			buildVault(t, root)
			requireWikilinkTarget(t, root, source, converted.Rewritten[0].NewLink, target, 1)

			if tc.basename != "" {
				bare := "[[" + tc.basename + "#H]]"
				buildTestWrite(t, root, source, bare)
				buildVault(t, root)
				pinned, err := runMutationDisambiguate(t, root, DisambiguateOptions{Name: tc.basename, Target: target, Files: []string{source}})
				if err != nil || len(pinned.Rewritten) != 1 {
					t.Fatalf("disambiguate = %+v, %v", pinned, err)
				}
				requireWikilinkTarget(t, root, source, pinned.Rewritten[0].NewLink, target, 1)
			} else {
				if pinned, err := runMutationDisambiguate(t, root, DisambiguateOptions{Name: vaultpath.Basename(target), Target: target, Files: []string{source}}); err != nil || len(pinned.Rewritten) != 0 {
					t.Fatalf("disambiguate explicit .md link = %+v, %v", pinned, err)
				}
			}

			if tc.basename == "" {
				healthy := "[target](/sub/.md#H)"
				buildTestWrite(t, root, source, healthy)
				repaired, err := Repair(root, RepairOptions{})
				if err != nil || len(repaired.Rewritten) != 0 || string(mustReadFile(t, filepath.Join(root, source))) != healthy {
					t.Fatalf("repair changed explicit .md target: %+v, %v", repaired, err)
				}
				buildVault(t, root)
				requireWikilinkTarget(t, root, source, healthy, target, 1)
				const legacyBroken, legacyRewrite = "[target](lost/.md#H)", "[target](/lost.md#H)"
				buildTestWrite(t, root, source, legacyBroken)
				repaired, err = Repair(root, RepairOptions{})
				if err != nil || len(repaired.Rewritten) != 1 || repaired.Rewritten[0].NewLink != legacyRewrite {
					t.Fatalf("repair legacy fallback = %+v, %v", repaired, err)
				}
				return
			}
			broken := "[target](lost/" + tc.note + "#H)"
			buildTestWrite(t, root, source, broken)
			repaired, err := Repair(root, RepairOptions{})
			if err != nil || len(repaired.Rewritten) != 1 {
				t.Fatalf("repair = %+v, %v", repaired, err)
			}
			buildVault(t, root)
			requireWikilinkTarget(t, root, source, repaired.Rewritten[0].NewLink, target, 1)
		})
	}
}
