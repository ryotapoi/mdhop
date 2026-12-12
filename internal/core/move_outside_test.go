package core

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestMovePreservesOutsideLinks(t *testing.T) {
	const body = "---\nrelated: '[[POutside.MD#Meta|front]]'\n---\n\n" +
		"[outside](<POutside.MD#Heading> \"display title\")\n" +
		"![[POutside.md#Section|wiki]]\n" +
		"[first][r] [second][r] [third][t]\n" +
		"[r]: POutside.md\n" +
		"[t]: <POutside.md#Heading> (Title)\r\n" +
		"[r]: POutside.md (duplicate)\n" +
		"[unused]: POutside.md\n" +
		"[root](/../Outside.md) [[/../Outside.md]]\n" +
		"[keep](/Keep.md)\n"

	for _, tc := range []struct {
		name, from, to, beforePrefix, afterPrefix string
	}{
		{"file", "A.md", "sub/A.md", "../", "../../"},
		{"directory", "old/A.md", "sub/deep/A.md", "../../", "../../../"},
		{"template", "old/deep/A.md", "A.md", "../../../", "../"},
		{"same depth", "old/A.md", "new/A.md", "../../", "../../"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initial := strings.ReplaceAll(body, "POutside", tc.beforePrefix+"Outside")
			expected := strings.ReplaceAll(body, "POutside", tc.afterPrefix+"Outside")
			for _, definition := range []string{"[r]: POutside.md (duplicate)", "[unused]: POutside.md"} {
				expected = strings.Replace(expected,
					strings.Replace(definition, "POutside", tc.afterPrefix+"Outside", 1),
					strings.Replace(definition, "POutside", tc.beforePrefix+"Outside", 1), 1)
			}
			vault := referenceVault(t, map[string]string{
				tc.from:      initial,
				"Outside.md": "# In-vault namesake\n",
				"Keep.md":    "# Internal target\n",
			})
			var err error
			switch tc.name {
			case "directory":
				_, err = runMutationMoveDir(t, vault, MoveDirOptions{FromDir: filepath.Dir(tc.from), ToDir: filepath.Dir(tc.to)})
			case "template":
				_, err = runMutationMoveTemplate(t, vault, MoveTemplateOptions{From: tc.from, Template: "{basename}"})
			default:
				_, err = runMutationMove(t, vault, MoveOptions{From: tc.from, To: tc.to})
			}
			if err != nil {
				t.Fatalf("move: %v", err)
			}
			assertPathAbsent(t, filepath.Join(vault, tc.from))
			if got := readVaultFile(t, vault, tc.to); got != expected {
				t.Fatalf("moved note = %q, want %q", got, expected)
			}
			for _, phase := range []string{"move", "full build"} {
				if phase == "full build" {
					if _, err := BuildFull(vault); err != nil {
						t.Fatal(err)
					}
				}
				if edges := queryEdges(t, dbPath(vault), tc.to); len(edges) != 1 || edges[0].rawLink != "[keep](/Keep.md)" {
					t.Fatalf("%s edges = %+v, want only internal link", phase, edges)
				}
			}
		})
	}
}

func TestMoveOutsideRawPathGuard(t *testing.T) {
	for _, tc := range []struct {
		name, raw, to string
		wantError     bool
	}{
		{"becomes internal", "../Outside.md", "sub/A.md", true},
		{"stays outside but changes destination", "../../Outside.md", "sub/A.md", true},
		{"same parent", "../Outside.md", "Renamed.md", false},
		{"vault relative", "/../Outside.md", "sub/A.md", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := "---\nlinks: ['" + tc.raw + "']\n---\n"
			const ref = "[a](/A.md)\n"
			vault := referenceVault(t, map[string]string{
				"mdhop.toml": "[meta]\nlink_keys = ['links']\n",
				"A.md":       original,
				"Outside.md": "# Inside\n",
				"Ref.md":     ref,
			})
			index := dbPath(vault)
			before := mustReadFile(t, index)
			result, err := runMutationMove(t, vault, MoveOptions{From: "A.md", To: tc.to})
			assertPathAbsent(t, index+mutationRecordSuffix)
			if tc.wantError {
				if result != nil || err == nil || !strings.Contains(err.Error(), tc.raw) || !strings.Contains(err.Error(), "cannot be rewritten") {
					t.Fatalf("move = %+v, %v, want a non-rewritable path error for %s", result, err, tc.raw)
				}
				assertPathAbsent(t, filepath.Join(vault, "sub"))
				assertUnchangedRewriteIndex(t, index, before)
				if readVaultFile(t, vault, "A.md") != original || readVaultFile(t, vault, "Ref.md") != ref {
					t.Fatal("rejected move changed a note")
				}
				return
			}
			if err != nil {
				t.Fatalf("move: %v", err)
			}
			if got := readVaultFile(t, vault, tc.to); got != original {
				t.Fatalf("moved note = %q, want %q", got, original)
			}
			if edges := queryEdges(t, index, tc.to); len(edges) != 0 {
				t.Fatalf("outside frontmatter path created edges: %+v", edges)
			}
		})
	}
}
