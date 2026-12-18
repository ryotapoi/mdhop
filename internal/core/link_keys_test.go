package core

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

func TestFrontmatterPathOccurExternalURIsAndColonPaths(t *testing.T) {
	tests := []struct {
		name       string
		value      string
		wantOK     bool
		wantRaw    string
		wantTarget string
	}{
		{name: "empty", value: " "},
		{name: "wikilink", value: "[[Target]]"},
		{name: "unfinished wikilink", value: "[[Target"},
		{name: "literal hash", value: "dir/Note#part.md", wantOK: true, wantRaw: "dir/Note#part.md", wantTarget: "dir/Note#part"},
		{name: "mailto", value: "mailto:user@example.com"},
		{name: "uppercase ftp", value: "FTP://example.com/file"},
		{name: "ftp opaque form", value: "ftp:resource"},
		{name: "hierarchical URI", value: "git+ssh://example.com/repo"},
		{name: "opaque colon name", value: "foo:bar", wantOK: true, wantRaw: "foo:bar"},
		{name: "windows slash path", value: "C:/notes/a.md", wantOK: true, wantRaw: "C:/notes/a.md"},
		{name: "windows backslash path", value: `C:\notes\a.md`, wantOK: true, wantRaw: `C:\notes\a.md`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			occur, ok := linkparse.FrontmatterPath(tt.value, 1)
			if ok != tt.wantOK {
				t.Fatalf("frontmatterPathOccur(%q) ok = %v, want %v", tt.value, ok, tt.wantOK)
			}
			if ok && (occur.LinkType().String() != "frontmatter_path" || occur.RawLink() != tt.wantRaw) {
				t.Errorf("frontmatterPathOccur(%q) = %+v, want frontmatter_path raw=%q", tt.value, occur, tt.wantRaw)
			}
			if tt.wantTarget != "" && (occur.Target() != tt.wantTarget || occur.Subpath() != "") {
				t.Errorf("frontmatterPathOccur(%q) has target %q and subpath %q, want target %q", tt.value, occur.Target(), occur.Subpath(), tt.wantTarget)
			}
		})
	}
}

func TestBuildLinkKeysCreatesFrontmatterPathEdges(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	edges := queryEdges(t, vault, "docs/index.md")

	type want struct {
		targetName string
		targetType string
		rawLink    string
	}
	wants := []want{
		{"a", "note", "topics/a.md"},
		{"b", "note", "./b.md"},
		{"missing", "phantom", "missing.md"},
	}

	var pathEdges []edgeRow
	for _, e := range edges {
		if e.linkType.String() == "frontmatter_path" {
			pathEdges = append(pathEdges, e)
		}
	}
	if len(pathEdges) != len(wants) {
		t.Fatalf("frontmatter_path edges = %d, want %d: %+v", len(pathEdges), len(wants), pathEdges)
	}
	gotKeys := make(map[string]bool)
	for _, e := range pathEdges {
		gotKeys[e.targetName+"|"+string(e.targetType)+"|"+e.rawLink] = true
	}
	for _, w := range wants {
		if !gotKeys[w.targetName+"|"+w.targetType+"|"+w.rawLink] {
			t.Errorf("expected frontmatter_path edge %+v not found in %+v", w, pathEdges)
		}
	}

	for _, e := range edges {
		if strings.Contains(e.rawLink, "example.com") || strings.HasPrefix(strings.ToLower(e.rawLink), "mailto:") || strings.HasPrefix(strings.ToLower(e.rawLink), "ftp:") {
			t.Errorf("external URI value should not become an edge: %+v", e)
		}
	}
	meta := queryMetaForPath(t, vault, "docs/index.md")
	for _, want := range []string{"mailto:user@example.com", "FTP://example.com/file", "ftp:resource"} {
		found := false
		for _, entry := range meta {
			if entry.Value == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("metadata value %q was not retained: %+v", want, meta)
		}
	}
	var wikiCount int
	for _, e := range edges {
		if e.targetName == "Wiki Target" {
			wikiCount++
			if e.linkType.String() != "frontmatter_wikilink" {
				t.Errorf("Wiki Target edge linkType = %q, want frontmatter_wikilink", e.linkType)
			}
		}
	}
	if wikiCount != 1 {
		t.Errorf("Wiki Target edge count = %d, want 1", wikiCount)
	}
	var aCount int
	for _, e := range pathEdges {
		if e.targetName == "a" {
			aCount++
		}
	}
	if aCount != 1 {
		t.Errorf("edges to topics/a.md = %d, want 1 (key 'other' must be ignored)", aCount)
	}
}

func TestBuildLinkKeysUnsetKeepsBehavior(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if err := os.Remove(filepath.Join(vault, "mdhop.toml")); err != nil {
		t.Fatalf("remove config: %v", err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	edges := queryEdges(t, vault, "docs/index.md")
	for _, e := range edges {
		if e.linkType.String() == "frontmatter_path" {
			t.Errorf("unexpected frontmatter_path edge without link_keys: %+v", e)
		}
	}
}

func TestBuildLinkKeysAmbiguousBasenameFails(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	for _, p := range []string{"x/dup.md", "y/dup.md"} {
		full := filepath.Join(vault, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("# dup\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(vault, "docs", "amb.md"), []byte("---\nrelated: dup.md\n---\n\n# Amb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := buildStrict(vault)
	if err == nil || !strings.Contains(err.Error(), "ambiguous link") {
		t.Errorf("error = %v, want ambiguous link", err)
	}
}

func TestResolveFrontmatterPathDryUsesCanonicalResolverWithoutPhantoms(t *testing.T) {
	rm := newResolveMaps(
		testLogicalPaths("A.md", "Caf\u00e9.md", "sub/A.md", "sub/B.md"),
		testLogicalPaths("assets/image.png"),
	)

	tests := []struct {
		name       string
		sourcePath string
		raw        string
		link       linkOccur
		want       string
		wantErr    error
	}{
		{name: "self", sourcePath: "Source.md", link: linkparse.ParseStrict("[[#Heading]]").Links[0], want: "Source.md"},
		{name: "root priority", sourcePath: "Source.md", raw: "A.md", want: "A.md"},
		{name: "relative note", sourcePath: "sub/Source.md", raw: "./B.md", want: "sub/B.md"},
		{name: "vault absolute", sourcePath: "sub/Source.md", raw: "/sub/B.md", want: "sub/B.md"},
		{name: "unicode normalized path", sourcePath: "Source.md", raw: "Cafe\u0301.md", want: "Caf\u00e9.md"},
		{name: "asset", sourcePath: "Source.md", raw: "assets/image.png", want: "assets/image.png"},
		{name: "phantom", sourcePath: "Source.md", raw: "missing.md", want: ""},
		{name: "escape", sourcePath: "sub/Source.md", raw: "../../outside.md", wantErr: ErrLinkEscapesVault},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			link := tt.link
			if link.LinkType().String() == "" {
				var ok bool
				link, ok = linkparse.FrontmatterPath(tt.raw, 0)
				if !ok {
					t.Fatalf("frontmatterPathOccur(%q) = false", tt.raw)
				}
			}
			got, err := resolveFrontmatterPathDry(tt.sourcePath, link, rm)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("resolveFrontmatterPathDry() error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("resolveFrontmatterPathDry() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildLinkKeysUpdatePreservesEdges(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	full := filepath.Join(vault, "docs", "index.md")
	content, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, append(content, []byte("\nMore text.\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"docs/index.md"}}); err != nil {
		t.Fatalf("update: %v", err)
	}
	edges := queryEdges(t, vault, "docs/index.md")
	var pathEdges int
	for _, e := range edges {
		if e.linkType.String() == "frontmatter_path" {
			pathEdges++
		}
	}
	if pathEdges != 3 {
		t.Errorf("frontmatter_path edges after update = %d, want 3", pathEdges)
	}
}

func TestBuildLinkKeysMovePreservesEdges(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if _, err := runMutationMove(t, vault, MoveOptions{From: "docs/index.md", To: "docs/index2.md"}); err != nil {
		t.Fatalf("move: %v", err)
	}
	edges := queryEdges(t, vault, "docs/index2.md")
	var pathEdges int
	for _, e := range edges {
		if e.linkType.String() == "frontmatter_path" {
			pathEdges++
		}
	}
	if pathEdges != 3 {
		t.Errorf("frontmatter_path edges after move = %d, want 3", pathEdges)
	}
}

func TestAddLinkKeysBasenameConflictFails(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if err := os.WriteFile(filepath.Join(vault, "docs", "c.md"), []byte("---\nrelated: a.md\n---\n\n# C\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := buildStrict(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	full := filepath.Join(vault, "x", "a.md")
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("# another a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := runMutationAdd(t, vault, AddOptions{Files: []string{"x/a.md"}})
	if err == nil || !strings.Contains(err.Error(), "cannot be rewritten") {
		t.Errorf("error = %v, want frontmatter_path guard error", err)
	}
}

func TestAddLinkKeysPhantomBecomesAmbiguousFails(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if _, err := buildStrict(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	for _, p := range []string{"x/missing.md", "y/missing.md"} {
		full := filepath.Join(vault, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("# missing\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, err := runMutationAdd(t, vault, AddOptions{Files: []string{"x/missing.md", "y/missing.md"}})
	if !errors.Is(err, ErrAmbiguousLink) {
		t.Errorf("error = %v, want ambiguous link", err)
	}
}

func TestAddLinkKeysAssetNoteCandidates(t *testing.T) {
	tests := []struct {
		name          string
		initialNotes  []string
		addedNotes    []string
		wantAmbiguous bool
		wantChanged   bool
		wantTarget    string
		wantType      linkmodel.NodeType
	}{
		{name: "ambiguous notes override asset", addedNotes: []string{"x/LICENSE.md", "y/LICENSE.md"}, wantAmbiguous: true},
		{name: "unique note changes asset target", addedNotes: []string{"x/LICENSE.md"}, wantChanged: true, wantTarget: "x/LICENSE.md", wantType: linkmodel.NodeTypeNote},
		{name: "root note changes asset target", addedNotes: []string{"LICENSE.md", "x/LICENSE.md", "y/LICENSE.md"}, wantChanged: true, wantTarget: "LICENSE.md", wantType: linkmodel.NodeTypeNote},
		{name: "existing root note keeps priority", initialNotes: []string{"LICENSE.md"}, addedNotes: []string{"x/LICENSE.md", "y/LICENSE.md"}, wantTarget: "LICENSE.md", wantType: linkmodel.NodeTypeNote},
		{name: "unrelated note keeps asset", addedNotes: []string{"Other.md"}, wantTarget: "LICENSE", wantType: linkmodel.NodeTypeAsset},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vault := t.TempDir()
			contents := map[string]string{
				"mdhop.toml": "[meta]\nlink_keys = [\"related\"]\n",
				"Source.md":  "---\nrelated: LICENSE\n---\n\n# Source\n",
				"LICENSE":    "License text\n",
			}
			write := func(path, content string) {
				t.Helper()
				full := filepath.Join(vault, path)
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
				contents[path] = content
			}
			for path, content := range contents {
				write(path, content)
			}
			for _, path := range tt.initialNotes {
				write(path, "# License note\n")
			}
			if _, err := buildStrict(vault); err != nil {
				t.Fatalf("initial build: %v", err)
			}
			beforeEdges := queryEdges(t, vault, "Source.md")
			initialTarget, initialType := "LICENSE", linkmodel.NodeTypeAsset
			if len(tt.initialNotes) != 0 {
				initialTarget, initialType = "LICENSE.md", linkmodel.NodeTypeNote
			}
			if len(beforeEdges) != 1 || beforeEdges[0].targetLabel != initialTarget || beforeEdges[0].targetType != initialType {
				t.Fatalf("initial edges = %+v, want target %s", beforeEdges, initialTarget)
			}
			beforeNotes := queryNodes(t, vault, linkmodel.NodeTypeNote)
			for _, path := range tt.addedNotes {
				write(path, "# Added note\n")
			}
			_, err := runMutationAdd(t, vault, AddOptions{Files: tt.addedNotes, AutoDisambiguate: true})
			if tt.wantAmbiguous {
				if !errors.Is(err, ErrAmbiguousLink) {
					t.Fatalf("add error = %v, want ambiguous link", err)
				}
			} else if tt.wantChanged {
				if err == nil || errors.Is(err, ErrAmbiguousLink) || !strings.Contains(err.Error(), "would no longer resolve") {
					t.Fatalf("add error = %v, want target meaning change", err)
				}
			} else if err != nil {
				t.Fatalf("add: %v", err)
			}
			assertIndexUnchanged := func() {
				t.Helper()
				if got := queryEdges(t, vault, "Source.md"); !reflect.DeepEqual(got, beforeEdges) {
					t.Errorf("source edges changed: %+v, want %+v", got, beforeEdges)
				}
				if got := queryNodes(t, vault, linkmodel.NodeTypeNote); !reflect.DeepEqual(got, beforeNotes) {
					t.Errorf("indexed notes changed: %+v, want %+v", got, beforeNotes)
				}
			}
			if tt.wantAmbiguous || tt.wantChanged {
				assertIndexUnchanged()
			} else if edges := queryEdges(t, vault, "Source.md"); len(edges) != 1 || edges[0].targetLabel != tt.wantTarget || edges[0].targetType != tt.wantType {
				t.Errorf("add edges = %+v, want target %s", edges, tt.wantTarget)
			}
			_, err = Build(vault)
			if tt.wantAmbiguous {
				if err == nil || !strings.Contains(err.Error(), "ambiguous link") {
					t.Fatalf("build error = %v, want ambiguous link", err)
				}
				assertIndexUnchanged()
			} else {
				if err != nil {
					t.Fatalf("build: %v", err)
				}
				if edges := queryEdges(t, vault, "Source.md"); len(edges) != 1 || edges[0].targetLabel != tt.wantTarget || edges[0].targetType != tt.wantType {
					t.Errorf("build edges = %+v, want target %s", edges, tt.wantTarget)
				}
			}
			for path, want := range contents {
				got, err := os.ReadFile(filepath.Join(vault, path))
				if err != nil || string(got) != want {
					t.Errorf("file %s changed: %q, error %v, want %q", path, got, err, want)
				}
			}
		})
	}
}

func TestAddLinkKeysNonBasenamePhantomNotPromoted(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if err := os.WriteFile(filepath.Join(vault, "docs", "np.md"), []byte("---\nrelated: topics/missing.md\n---\n\n# NP\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	full := filepath.Join(vault, "x", "missing.md")
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("# missing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := runMutationAdd(t, vault, AddOptions{Files: []string{"x/missing.md"}})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if len(res.Promoted) != 1 || res.Promoted[0] != "x/missing.md" {
		t.Errorf("Promoted = %v, want [x/missing.md]", res.Promoted)
	}
	for _, e := range queryEdges(t, vault, "docs/np.md") {
		if e.rawLink == "topics/missing.md" && string(e.targetType) != "phantom" {
			t.Errorf("path raw edge promoted to %s, want phantom: %+v", e.targetType, e)
		}
	}
	var basenamePromoted bool
	for _, e := range queryEdges(t, vault, "docs/index.md") {
		if e.rawLink == "missing.md" && string(e.targetType) == "note" {
			basenamePromoted = true
		}
	}
	if !basenamePromoted {
		t.Errorf("basename raw edge not promoted to note")
	}
}

func TestAddLinkKeysPartialPromoteKeepsPhantom(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if err := os.WriteFile(filepath.Join(vault, "docs", "w.md"), []byte("# W\n\n[[missing2]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "docs", "np.md"), []byte("---\nrelated: topics/missing2.md\n---\n\n# NP\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	full := filepath.Join(vault, "x", "missing2.md")
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("# missing2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{"x/missing2.md"}}); err != nil {
		t.Fatalf("add: %v", err)
	}
	var wikiPromoted bool
	for _, e := range queryEdges(t, vault, "docs/w.md") {
		if e.targetName == "missing2" && string(e.targetType) == "note" && e.linkType.String() == "wikilink" {
			wikiPromoted = true
		}
	}
	if !wikiPromoted {
		t.Errorf("wikilink edge not promoted to note")
	}
	var rawOnPhantom bool
	for _, e := range queryEdges(t, vault, "docs/np.md") {
		if e.rawLink == "topics/missing2.md" && string(e.targetType) == "phantom" {
			rawOnPhantom = true
		}
	}
	if !rawOnPhantom {
		t.Errorf("path raw edge must stay on the phantom")
	}
}

func TestMoveLinkKeysNonBasenamePhantomNotPromoted(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if err := os.WriteFile(filepath.Join(vault, "docs", "np.md"), []byte("---\nrelated: topics/missing.md\n---\n\n# NP\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "free.md"), []byte("# Free\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if _, err := runMutationMove(t, vault, MoveOptions{From: "free.md", To: "x/missing.md"}); err != nil {
		t.Fatalf("move: %v", err)
	}
	for _, e := range queryEdges(t, vault, "docs/np.md") {
		if e.rawLink == "topics/missing.md" && string(e.targetType) != "phantom" {
			t.Errorf("path raw edge promoted to %s, want phantom: %+v", e.targetType, e)
		}
	}
	var basenamePromoted bool
	for _, e := range queryEdges(t, vault, "docs/index.md") {
		if e.rawLink == "missing.md" && string(e.targetType) == "note" {
			basenamePromoted = true
		}
	}
	if !basenamePromoted {
		t.Errorf("basename raw edge not promoted to note")
	}
}

func TestMoveDirLinkKeysNonBasenamePhantomNotPromoted(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	full := filepath.Join(vault, "mv", "missing.md")
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("# missing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "docs", "np.md"), []byte("---\nrelated: topics/missing.md\n---\n\n# NP\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if _, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "mv", ToDir: "x"}); err != nil {
		t.Fatalf("move dir: %v", err)
	}
	for _, e := range queryEdges(t, vault, "docs/np.md") {
		if e.rawLink == "topics/missing.md" && string(e.targetType) != "phantom" {
			t.Errorf("path raw edge promoted to %s, want phantom: %+v", e.targetType, e)
		}
	}
}

func TestMoveLinkKeysConfigAddedAfterBuildAmbiguousFails(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if err := os.Remove(filepath.Join(vault, "mdhop.toml")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"x/dup.md", "y/dup.md"} {
		full := filepath.Join(vault, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("# dup\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(vault, "docs", "amb.md"), []byte("---\nrelated: dup.md\n---\n\n# Amb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := buildStrict(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte("[meta]\nlink_keys = ['related']\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := runMutationMove(t, vault, MoveOptions{From: "docs/amb.md", To: "docs/amb2.md"})
	if !errors.Is(err, ErrAmbiguousLink) {
		t.Errorf("error = %v, want ambiguous link", err)
	}
}

func TestMoveDirLinkKeysConfigAddedAfterBuildAmbiguousFails(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if err := os.Remove(filepath.Join(vault, "mdhop.toml")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"x/dup.md", "y/dup.md"} {
		full := filepath.Join(vault, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("# dup\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(vault, "docs", "amb.md"), []byte("---\nrelated: dup.md\n---\n\n# Amb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := buildStrict(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte("[meta]\nlink_keys = ['related']\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "docs", ToDir: "docs2"})
	if !errors.Is(err, ErrAmbiguousLink) {
		t.Errorf("error = %v, want ambiguous link", err)
	}
}

func TestMoveLinkKeysIncomingPathRawFails(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if err := os.WriteFile(filepath.Join(vault, "docs", "c.md"), []byte("---\nrelated: topics/a.md\n---\n\n# C\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	_, err := runMutationMove(t, vault, MoveOptions{From: "topics/a.md", To: "topics/a2.md"})
	if err == nil || !strings.Contains(err.Error(), "cannot be rewritten") {
		t.Errorf("error = %v, want frontmatter_path guard error", err)
	}
}

func TestMoveLinkKeysBasenameRawSameBasenameOK(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if err := os.WriteFile(filepath.Join(vault, "topics", "solo.md"), []byte("# solo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "docs", "c.md"), []byte("---\nrelated: solo.md\n---\n\n# C\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if _, err := runMutationMove(t, vault, MoveOptions{From: "topics/solo.md", To: "moved/solo.md"}); err != nil {
		t.Fatalf("move: %v", err)
	}
	edges := queryEdges(t, vault, "docs/c.md")
	var found bool
	for _, e := range edges {
		if e.linkType.String() == "frontmatter_path" && e.targetName == "solo" && e.rawLink == "solo.md" {
			found = true
		}
	}
	if !found {
		t.Errorf("frontmatter_path edge to moved note not preserved: %+v", edges)
	}
}

func TestMoveLinkKeysRelativeRawInMovedFileFails(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	_, err := runMutationMove(t, vault, MoveOptions{From: "docs/index.md", To: "other/index.md"})
	if err == nil || !strings.Contains(err.Error(), "cannot be rewritten") {
		t.Errorf("error = %v, want frontmatter_path guard error", err)
	}
}

func TestMoveLinkKeysUnresolvedRelativeRawMeaning(t *testing.T) {
	for _, tt := range []struct {
		name, raw, to string
		targetExists  bool
		moveDir       bool
		wantError     bool
	}{
		{name: "new target exists", raw: "./Missing.md", to: "new/Source.md", targetExists: true, wantError: true},
		{name: "both destinations missing", raw: "./Missing.md", to: "new/Source.md", wantError: true},
		{name: "directory move", raw: "./Missing.md", to: "new/Source.md", moveDir: true, wantError: true},
		{name: "same directory rename", raw: "./Missing.md", to: "old/Renamed.md"},
		{name: "parent destination preserved", raw: "../Missing.md", to: "new/Source.md"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			source := "---\nrelated: " + tt.raw + "\n---\n\n# Source\n"
			files := map[string]string{
				"mdhop.toml":    "[meta]\nlink_keys = ['related']\n",
				"old/Source.md": source,
				"Other.md":      "[source](old/Source.md)\n",
			}
			if tt.targetExists {
				files["new/Missing.md"] = "# Existing target\n"
			}
			vault := referenceVault(t, files)
			beforeEdges := queryEdges(t, vault, "old/Source.md")
			if len(beforeEdges) != 1 || beforeEdges[0].targetType != linkmodel.NodeTypePhantom {
				t.Fatalf("expected unresolved raw edge: %+v", beforeEdges)
			}
			if tt.wantError {
				testutil.AssertVaultUntouched(t, vault, dbPath(vault), func() {
					var err error
					if tt.moveDir {
						_, err = runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "old", ToDir: "new"})
					} else {
						_, err = runMutationMove(t, vault, MoveOptions{From: "old/Source.md", To: tt.to})
					}
					if err == nil || !strings.Contains(err.Error(), "cannot be rewritten") {
						t.Fatalf("error = %v, want non-rewritable relative path guard error", err)
					}
				})
				return
			}
			_, err := runMutationMove(t, vault, MoveOptions{From: "old/Source.md", To: tt.to})
			if err != nil {
				t.Fatalf("meaning-preserving move: %v", err)
			}
			contents, err := os.ReadFile(filepath.Join(vault, tt.to))
			if err != nil || string(contents) != source {
				t.Fatalf("raw value changed: %q, error = %v", contents, err)
			}
			beforeEdges[0].sourcePath = tt.to
			if after := queryEdges(t, vault, tt.to); !reflect.DeepEqual(beforeEdges, after) {
				t.Fatalf("move changed unresolved edge: before=%+v after=%+v", beforeEdges, after)
			}
		})
	}
}

func TestMoveDirLinkKeysPathRawFails(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if err := os.WriteFile(filepath.Join(vault, "c.md"), []byte("---\nrelated: docs/b.md\n---\n\n# C\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	_, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "docs", ToDir: "docs2"})
	if err == nil || !strings.Contains(err.Error(), "cannot be rewritten") {
		t.Errorf("error = %v, want frontmatter_path guard error", err)
	}
}

func TestMoveDirLinkKeysRelativeRawSurvives(t *testing.T) {
	vault := copyVault(t, "vault_build_link_keys")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	if _, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "docs", ToDir: "docs2"}); err != nil {
		t.Fatalf("move dir: %v", err)
	}
	edges := queryEdges(t, vault, "docs2/index.md")
	var pathEdges int
	for _, e := range edges {
		if e.linkType.String() == "frontmatter_path" {
			pathEdges++
		}
	}
	if pathEdges != 3 {
		t.Errorf("frontmatter_path edges after dir move = %d, want 3", pathEdges)
	}
}

func TestLoadConfigLinkKeysTagsRejected(t *testing.T) {
	vault := t.TempDir()
	cfgContent := "[meta]\nlink_keys = ['tags']\n"
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte(cfgContent), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadConfig(vault)
	if err == nil || !strings.Contains(err.Error(), "link_keys") {
		t.Errorf("error = %v, want link_keys validation error", err)
	}
}
