package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

func TestMoveAssetReferenceShadowRejected(t *testing.T) {
	cases := []struct{ name, user, other string }{
		{"basename embed", "![[image.png]]\n[[Other]]\n", "# Other\n"},
		{"vault path", "![[/image.png]]\n[[Other]]\n", "# Other\n"},
		{"relative markdown", "![image](image.png)\n[[Other]]\n", "# Other\n"},
		{"moved source", "[[Other]]\n", "![[image.png]]\n"},
		{"table context", "| image |\n| --- |\n| ![[image.png\\|preview]] |\n[[Other]]\n", "# Other\n"},
		{"frontmatter wikilink", "---\nimage: '[[image.png]]'\n---\n[[Other]]\n", "# Other\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vault := newStrictMoveVault(t, map[string]string{"image.png": "asset", "Other.md": tc.other, "User.md": tc.user})
			testutil.AssertVaultUntouched(t, vault, dbPath(vault), func() {
				_, err := runMutationMove(t, vault, MoveOptions{From: "Other.md", To: "image.png.md"})
				if err == nil || !strings.Contains(err.Error(), "asset link") {
					t.Fatalf("error = %v, want asset protection rejection", err)
				}
			})
		})
	}
}

func TestMoveAssetReferenceBatchShadowRejected(t *testing.T) {
	for _, operation := range []string{"directory", "template plan", "template execution", "ambiguous notes"} {
		t.Run(operation, func(t *testing.T) {
			files := map[string]string{"src/image.png.md": "# Other\n", "src/Good.md": "# Good\n", "dest/image.png": "asset", "User.md": "![image](dest/image.png)\n[[Good]]\n"}
			if operation == "ambiguous notes" {
				files = map[string]string{"src/A.md": "---\nfolder: one\n---\n", "src/B.md": "---\nfolder: two\n---\n", "image.png": "asset", "User.md": "![[image.png]]\n"}
			}
			vault := newStrictMoveVault(t, files)
			testutil.AssertVaultUntouched(t, vault, dbPath(vault), func() {
				var err error
				switch operation {
				case "directory":
					_, err = runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "src", ToDir: "dest"})
				case "template plan":
					_, err = PlanMoveTemplate(vault, MoveTemplateOptions{From: "src", Template: "dest/{basename}", Directory: true})
				case "template execution":
					_, err = runMutationMoveTemplate(t, vault, MoveTemplateOptions{From: "src", Template: "dest/{basename}", Directory: true})
				case "ambiguous notes":
					_, err = runMutationMoveTemplate(t, vault, MoveTemplateOptions{From: "src", Template: "{folder}/image.png.md", Directory: true})
				}
				if err == nil || !(strings.Contains(err.Error(), "asset link") || strings.Contains(err.Error(), "ambiguous")) {
					t.Fatalf("move should reject changed asset resolution: %v", err)
				}
			})
		})
	}
}

func TestMoveAssetReferencesPreservedAfterFullBuild(t *testing.T) {
	for _, operation := range []string{"source", "asset", "batch"} {
		t.Run(operation, func(t *testing.T) {
			vault := newStrictMoveVault(t, map[string]string{"old/User.md": "![image](./image.png)\n![[image.png]]\n", "old/image.png": "asset", "Outside.md": "![[image.png]]\n"})
			source, asset := "old/User.md", "old/image.png"
			var err error
			switch operation {
			case "source":
				_, err = runMutationMove(t, vault, MoveOptions{From: source, To: "new/User.md"})
				source = "new/User.md"
			case "asset":
				_, err = runMutationMove(t, vault, MoveOptions{From: asset, To: "new/picture.png"})
				asset = "new/picture.png"
			case "batch":
				_, err = runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "old", ToDir: "new"})
				source = "new/User.md"
				asset = "new/image.png"
			}
			if err != nil {
				t.Fatalf("ordinary move failed: %v", err)
			}
			check := func() {
				t.Helper()
				for _, from := range []string{source, "Outside.md"} {
					content, err := os.ReadFile(filepath.Join(vault, from))
					if err != nil {
						t.Fatal(err)
					}
					for _, link := range linkparse.ParseStrict(string(content)).Links {
						result, err := Resolve(vault, from, link.RawLink())
						if err != nil || result.Type != linkmodel.NodeTypeAsset || result.Path != asset {
							t.Fatalf("%s %s resolved to %+v, err=%v, want asset %s", from, link.RawLink(), result, err, asset)
						}
					}
				}
			}
			check()
			if _, err := BuildFull(vault); err != nil {
				t.Fatal(err)
			}
			check()
		})
	}
}
