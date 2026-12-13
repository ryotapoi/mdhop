package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func buildVault(t *testing.T, vaultPath string) {
	t.Helper()
	if _, err := Build(vaultPath); err != nil {
		t.Fatalf("build: %v", err)
	}
}

func TestResolveIndexedLinkKinds(t *testing.T) {
	vault := copyVault(t, "vault_build_full")
	buildVault(t, vault)

	tests := []struct {
		name, source, link string
		want               ResolveResult
	}{
		{"wikilink basename", "Index.md", "[[Design]]", ResolveResult{Type: linkmodel.NodeTypeNote, Name: "Design", Path: "Design.md", Exists: true}},
		{"wikilink case insensitive", "Index.md", "[[design]]", ResolveResult{Type: linkmodel.NodeTypeNote, Name: "Design", Path: "Design.md", Exists: true}},
		{"wikilink vault relative", "Index.md", "[[sub/Impl]]", ResolveResult{Type: linkmodel.NodeTypeNote, Name: "Impl", Path: "sub/Impl.md", Exists: true}},
		{"wikilink source relative", "Index.md", "[[./sub/Impl]]", ResolveResult{Type: linkmodel.NodeTypeNote, Name: "Impl", Path: "sub/Impl.md", Exists: true}},
		{"wikilink subpath", "Design.md", "[[sub/Impl#Details]]", ResolveResult{Type: linkmodel.NodeTypeNote, Name: "Impl", Path: "sub/Impl.md", Exists: true, Subpath: "#Details"}},
		{"self link", "Index.md", "[[#Index]]", ResolveResult{Type: linkmodel.NodeTypeNote, Name: "Index", Path: "Index.md", Exists: true, Subpath: "#Index"}},
		{"phantom", "Index.md", "[[Missing]]", ResolveResult{Type: linkmodel.NodeTypePhantom, Name: "Missing"}},
		{"body tag", "Index.md", "#overview", ResolveResult{Type: linkmodel.NodeTypeTag, Name: "#overview"}},
		{"frontmatter tag", "Index.md", "#project", ResolveResult{Type: linkmodel.NodeTypeTag, Name: "#project"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := Resolve(vault, tt.source, tt.link)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if *res != tt.want {
				t.Errorf("resolve = %+v, want %+v", *res, tt.want)
			}
		})
	}
}

func TestResolveIndexedAssetAndPathPhantoms(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	writeInterpretationFiles(t, vault, map[string]string{
		"PathLinker.md": "[photo](sub/photo.jpg)\n[gone](deep/Gone)\n[gone](deep/Gone.md)\n[missing](nonexistent/file.png)\n[draft](deep/Draft.md.Md.md#Heading)\n",
	})
	buildVault(t, vault)

	tests := []struct {
		name, link string
		want       ResolveResult
	}{
		{"asset path", "[photo](sub/photo.jpg)", ResolveResult{Type: linkmodel.NodeTypeAsset, Name: "photo.jpg", Path: "sub/photo.jpg", Exists: true}},
		{"phantom without md suffix", "[gone](deep/Gone)", ResolveResult{Type: linkmodel.NodeTypePhantom, Name: "Gone"}},
		{"phantom md suffix stripped", "[gone](deep/Gone.md)", ResolveResult{Type: linkmodel.NodeTypePhantom, Name: "Gone"}},
		{"phantom keeps asset extension", "[missing](nonexistent/file.png)", ResolveResult{Type: linkmodel.NodeTypePhantom, Name: "file.png"}},
		{"phantom fallback strips only final md suffix", "[another label](deep/Draft.md.Md.md#Heading)", ResolveResult{Type: linkmodel.NodeTypePhantom, Name: "Draft.md", Subpath: "#Heading"}},
		{"phantom fallback keeps asset extension", "[another label](nonexistent/file.png)", ResolveResult{Type: linkmodel.NodeTypePhantom, Name: "file.png"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := Resolve(vault, "PathLinker.md", tt.link)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if *res != tt.want {
				t.Errorf("resolve = %+v, want %+v", *res, tt.want)
			}
		})
	}
}

func TestResolvePhantomDestination(t *testing.T) {
	vault := t.TempDir()
	writeInterpretationFiles(t, vault, map[string]string{
		"Source.md": "[shown](a/Missing.md)\n",
		"notes/Source.md": "---\nrelated: ./b/Plan.md\n---\n" +
			"[shown](a/Plan.md)\n[shown][plan]\n\n[plan]: c/Plan.md#Heading\n\n" +
			"| Link |\n| --- |\n| [[./d/Plan\\|shown]] |\n\n[[Plan]]\n",
		"mdhop.toml": "[meta]\nlink_keys = [\"related\"]\n",
	})
	buildVault(t, vault)

	for _, tc := range []struct {
		source, input, name, subpath string
	}{
		{"Source.md", "[shown](b/Missing.md)", "", ""},
		{"Source.md", "[[Missing]]", "", ""},
		{"Source.md", "[other](a/Missing.md)", "Missing", ""},
		{"Source.md", "[[./A/../a/missing|other]]", "Missing", ""},
		{"notes/Source.md", "[other](b/Plan.md)", "Plan", ""},
		{"notes/Source.md", "[other](/notes/c/Plan.md#Heading)", "Plan", "#Heading"},
		{"notes/Source.md", "[[notes/d/Plan|other]]", "Plan", ""},
		{"notes/Source.md", "[[plan|other]]", "Plan", ""},
		{"notes/Source.md", "[other](c/Plan.md)", "", ""},
		{"notes/Source.md", "[other](a/Plan.md#Heading)", "", ""},
		{"notes/Source.md", "[other](Plan.md)", "", ""},
	} {
		t.Run(tc.source+"/"+tc.input, func(t *testing.T) {
			result, err := Resolve(vault, tc.source, tc.input)
			if tc.name == "" {
				if !errors.Is(err, ErrLinkNotFound) {
					t.Fatalf("resolve = %+v, %v; want ErrLinkNotFound", result, err)
				}
				return
			}
			want := ResolveResult{Type: linkmodel.NodeTypePhantom, Name: tc.name, Subpath: tc.subpath}
			if err != nil || *result != want {
				t.Fatalf("resolve = %+v, %v; want %+v", result, err, want)
			}
		})
	}
}

func TestResolveUnicodeUppercasePathLinks(t *testing.T) {
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatalf("create subdirectory: %v", err)
	}
	files := map[string]string{
		"Reference.md":  "[[sub/École.md]]\n[[sub/école.md]]\n[[sub/École]]\n[diagram](sub/École.png)\n",
		"sub/École.md":  "# École\n",
		"sub/École.png": "png",
	}
	for path, contents := range files {
		if err := os.WriteFile(filepath.Join(vault, filepath.FromSlash(path)), []byte(contents), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	buildVault(t, vault)

	tests := []struct {
		name     string
		link     string
		typeName linkmodel.NodeType
		path     string
	}{
		{name: "note with extension", link: "[[sub/École.md]]", typeName: linkmodel.NodeTypeNote, path: "sub/École.md"},
		{name: "lowercase note reference", link: "[[sub/école.md]]", typeName: linkmodel.NodeTypeNote, path: "sub/École.md"},
		{name: "note without extension", link: "[[sub/École]]", typeName: linkmodel.NodeTypeNote, path: "sub/École.md"},
		{name: "asset path", link: "[diagram](sub/École.png)", typeName: linkmodel.NodeTypeAsset, path: "sub/École.png"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := Resolve(vault, "Reference.md", tt.link)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if res.Type != tt.typeName || res.Path != tt.path || !res.Exists {
				t.Fatalf("resolved = (%q, %q, exists=%t), want (%q, %q, exists=true)", res.Type, res.Path, res.Exists, tt.typeName, tt.path)
			}
		})
	}
}

func TestResolveErrorLinkNotInSource(t *testing.T) {
	vault := copyVault(t, "vault_build_full")
	buildVault(t, vault)

	if _, err := Resolve(vault, "Index.md", "[[NotHere]]"); !errors.Is(err, ErrLinkNotFound) {
		t.Fatalf("error = %v, want ErrLinkNotFound", err)
	}
}

func TestResolveBasenameAmbiguousNoRoot(t *testing.T) {
	// Two notes in subdirs (no root) → ambiguous.
	vault := copyVault(t, "vault_build_full")
	buildStrictVault(t, vault)

	db := openTestDB(t, dbPath(vault))
	_, err := db.Exec(
		`UPDATE nodes SET path = 'sub1/Design.md', node_key = ? WHERE path = 'Design.md'`,
		vaultpath.Normalize("sub1/Design.md").NoteKey().String(),
	)
	if err != nil {
		db.Close()
		t.Fatalf("update path: %v", err)
	}
	_, err = db.Exec(
		`INSERT INTO nodes (node_key, type, name, path, exists_flag, mtime_ns, size) VALUES (?, 'note', 'Design', 'sub2/Design.md', 1, 0, 0)`,
		vaultpath.Normalize("sub2/Design.md").NoteKey().String(),
	)
	if err != nil {
		db.Close()
		t.Fatalf("insert duplicate: %v", err)
	}
	db.Close()

	if _, err := Resolve(vault, "Index.md", "[[Design|not-indexed-alias]]"); !errors.Is(err, ErrAmbiguousLink) {
		t.Fatalf("error = %v, want ErrAmbiguousLink", err)
	}
}

func TestResolveBasenameBackendPriorityContract(t *testing.T) {
	tests := []struct {
		name          string
		notes         []string
		assets        []string
		target        string
		wantType      linkmodel.NodeType
		wantPath      string
		wantAmbiguous bool
	}{
		{
			name:     "note unique wins over asset",
			notes:    []string{"Note.md"},
			assets:   []string{"Note"},
			target:   "note",
			wantType: linkmodel.NodeTypeNote,
			wantPath: "Note.md",
		},
		{
			name:     "note root priority wins over asset",
			notes:    []string{"Note.md", "sub/Note.md"},
			assets:   []string{"Note"},
			target:   "Note",
			wantType: linkmodel.NodeTypeNote,
			wantPath: "Note.md",
		},
		{
			name:     "asset unique",
			assets:   []string{"sub/photo.png"},
			target:   "photo.png",
			wantType: linkmodel.NodeTypeAsset,
			wantPath: "sub/photo.png",
		},
		{
			name:     "asset root priority",
			assets:   []string{"logo.png", "sub/logo.png"},
			target:   "logo.png",
			wantType: linkmodel.NodeTypeAsset,
			wantPath: "logo.png",
		},
		{
			name:     "phantom fallback",
			target:   "Missing",
			wantType: linkmodel.NodeTypePhantom,
		},
		{
			name:          "ambiguous notes do not fall through in DB",
			notes:         []string{"sub1/Note.md", "sub2/Note.md"},
			target:        "Note",
			wantAmbiguous: true,
		},
		{
			name:          "ambiguous assets do not fall through in DB",
			assets:        []string{"sub1/logo.png", "sub2/logo.png"},
			target:        "logo.png",
			wantAmbiguous: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openTestDB(t, filepath.Join(t.TempDir(), "index.sqlite"))
			defer db.Close()
			if err := indexdb.InitSchema(db, linkmodel.WikilinkStrict); err != nil {
				t.Fatalf("init schema: %v", err)
			}

			rm := newResolveMaps(testLogicalPaths(tt.notes...), testLogicalPaths(tt.assets...))
			for _, path := range tt.notes {
				id, err := upsertNote(db, path, vaultpath.Basename(path), fileSignature{}, 1)
				if err != nil {
					t.Fatalf("insert note %s: %v", path, err)
				}
				rm.registerNote(vaultpath.Normalize(path), id)
			}
			for _, path := range tt.assets {
				id, err := upsertAsset(db, path, filepath.Base(path), fileSignature{})
				if err != nil {
					t.Fatalf("insert asset %s: %v", path, err)
				}
				rm.registerAsset(vaultpath.Normalize(path), id)
			}

			link := linkparse.ParseStrict("[[" + tt.target + "#Heading]]").Links[0]
			mapTarget, mapErr := resolveLink(db, vaultpath.Normalize("Source.md"), link, rm)
			dbTarget, dbErr := resolveLinkFromDB(db, vaultpath.Normalize("Source.md"), link)

			if tt.wantAmbiguous {
				if !errors.Is(mapErr, ErrAmbiguousLink) || mapTarget.IsSelected() {
					t.Fatalf("map target = %+v, error = %v, want validation to reject ambiguity", mapTarget, mapErr)
				}
				if !errors.Is(dbErr, ErrAmbiguousLink) {
					t.Fatalf("DB resolver error = %v, want ErrAmbiguousLink", dbErr)
				}
				if dbTarget.IsSelected() {
					t.Errorf("DB target = %+v, want no target on error", dbTarget)
				}
				return
			}

			if mapErr != nil || dbErr != nil {
				t.Fatalf("resolver errors: map=%v db=%v", mapErr, dbErr)
			}
			if !mapTarget.IsSelected() || !dbTarget.IsSelected() {
				t.Fatalf("resolver targets: map=%+v DB=%+v", mapTarget, dbTarget)
			}
			mapID, mapSubpath := mapTarget.Value().node.value, mapTarget.Value().subpath
			dbID, dbSubpath := dbTarget.Value().node.value, dbTarget.Value().subpath
			if mapID != dbID {
				t.Fatalf("backend target IDs differ: map=%d db=%d", mapID, dbID)
			}
			if mapSubpath != link.Subpath() || dbSubpath != link.Subpath() {
				t.Fatalf("subpaths = map:%q db:%q, want %q", mapSubpath, dbSubpath, link.Subpath())
			}

			var gotType linkmodel.NodeType
			var gotPath string
			if err := db.QueryRow(`SELECT type, COALESCE(path, '') FROM nodes WHERE id = ?`, mapID).Scan(&gotType, &gotPath); err != nil {
				t.Fatalf("query resolved target: %v", err)
			}
			if gotType != tt.wantType || gotPath != tt.wantPath {
				t.Fatalf("resolved target = (%q, %q), want (%q, %q)", gotType, gotPath, tt.wantType, tt.wantPath)
			}
		})
	}
}

func TestResolveAtLinePhysicalContextAndSnapshot(t *testing.T) {
	vault := t.TempDir()
	raw := `[[X\|shown]]`
	content := "---\ntitle: Source\n---\n" + raw + "\n\n| column |\n| --- |\n| " + raw + " |\n[ref][guide]\n[guide]: X.md#Heading\n[[X]] [[X]]\n"
	writeInterpretationFiles(t, vault, map[string]string{"Source.md": content, "X.md": "x"})
	buildVault(t, vault)
	for _, tc := range []struct {
		raw                 string
		line                int
		path, name, subpath string
	}{
		{raw, 4, "", `X\`, ""},
		{raw, 8, "X.md", "X", ""},
		{"[ref][guide]", 9, "X.md", "X", "#Heading"},
		{"[[X]]", 11, "X.md", "X", ""},
	} {
		got, err := ResolveAtLine(vault, "./Source.md", tc.raw, tc.line)
		if err != nil || got.Path != tc.path || got.Name != tc.name || got.Subpath != tc.subpath {
			t.Fatalf("line %d: %+v, %v; want %s %s %s", tc.line, got, err, tc.path, tc.name, tc.subpath)
		}
	}
	if _, err := Resolve(vault, "Source.md", raw); !errors.Is(err, ErrAmbiguousLink) {
		t.Fatalf("omitted line: %v", err)
	}
	for _, tc := range []struct {
		raw  string
		line int
	}{
		{raw, 7}, {raw, 12}, {"[[x]]", 11}, {"[[X|alias]]", 11}, {" [[X]]", 11}, {"[ref][guide]", 10},
	} {
		if _, err := ResolveAtLine(vault, "Source.md", tc.raw, tc.line); !errors.Is(err, ErrLinkNotFound) {
			t.Fatalf("no fallback %q/%d: %v", tc.raw, tc.line, err)
		}
	}
	// Matching an old position is intentionally based only on the index snapshot.
	writeInterpretationFiles(t, vault, map[string]string{"Source.md": "\n" + content})
	if got, err := ResolveAtLine(vault, "Source.md", raw, 8); err != nil || got.Path != "X.md" {
		t.Fatalf("old snapshot: %+v %v", got, err)
	}
	if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"Source.md"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveAtLine(vault, "Source.md", raw, 8); !errors.Is(err, ErrLinkNotFound) {
		t.Fatalf("old line after update: %v", err)
	}
	if got, err := ResolveAtLine(vault, "Source.md", raw, 9); err != nil || got.Path != "X.md" {
		t.Fatalf("new line: %+v %v", got, err)
	}
	if _, err := ResolveAtLine(vault, "Missing.md", raw, 9); !errors.Is(err, ErrFileNotRegistered) {
		t.Fatalf("source error: %v", err)
	}
	for _, line := range []int{0, -1} {
		if _, err := ResolveAtLine(vault, "Source.md", raw, line); err == nil {
			t.Fatalf("accepted %d", line)
		}
	}
	if _, err := ResolveAtLine(t.TempDir(), "Source.md", raw, 9); !errors.Is(err, ErrIndexNotFound) {
		t.Fatalf("missing DB: %v", err)
	}
}

func TestResolveAtLineDistinctIndexedMeanings(t *testing.T) {
	// Same-line conflicting meanings are an index fixture, not new parser syntax.
	for _, kind := range []string{"same", "target", "subpath", "null and empty", "line end"} {
		t.Run(kind, func(t *testing.T) {
			vault := t.TempDir()
			writeInterpretationFiles(t, vault, map[string]string{"Source.md": "[[X]]\n", "X.md": "x", "Y.md": "y"})
			buildVault(t, vault)
			db := openTestDB(t, dbPath(vault))
			subpath := "''"
			target := "target_id"
			if kind == "target" {
				target = "(SELECT id FROM nodes WHERE path = 'Y.md')"
			}
			if kind == "subpath" {
				subpath = "'#Other'"
			}
			if kind == "null and empty" {
				if _, err := db.Exec("UPDATE edges SET subpath = NULL"); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "line end" {
				if _, err := db.Exec("UPDATE edges SET line_end = 3"); err != nil {
					t.Fatal(err)
				}
			} else {
				_, err := db.Exec("INSERT INTO edges (source_id,target_id,raw_link,link_type,subpath,line_start,line_end) SELECT source_id," + target + ",raw_link,link_type," + subpath + ",line_start,line_end FROM edges")
				if err != nil {
					t.Fatal(err)
				}
			}
			db.Close()
			line := 1
			if kind == "line end" {
				line = 2
			}
			got, err := ResolveAtLine(vault, "Source.md", "[[X]]", line)
			switch kind {
			case "target", "subpath":
				if !errors.Is(err, ErrAmbiguousLink) {
					t.Fatalf("got %+v %v", got, err)
				}
			case "line end":
				if !errors.Is(err, ErrLinkNotFound) {
					t.Fatalf("range match: %+v %v", got, err)
				}
			default:
				if err != nil || got.Path != "X.md" || got.Subpath != "" {
					t.Fatalf("got %+v %v", got, err)
				}
			}
		})
	}
}

func TestResolveFallbackMarkdownSuffixMatchesBuild(t *testing.T) {
	for _, tc := range []struct {
		name, source, destination, want string
		suffixes                        int
	}{
		{"reported root", "Source.md", "F.md.md", "F.md.md", 2},
		{"multiple suffixes relative", "sub/Source.md", "F.md.md.md", "sub/F.md.md.md", 3},
		{"multiple suffixes root", "sub/Source.md", "/F.md.md.md", "F.md.md.md", 3},
		{"alias collision", "Source.md", "F.md.md", "F.md.md", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Dir(tc.want)
			for i := 1; i <= tc.suffixes; i++ {
				path := filepath.Join(vault, dir, "F"+strings.Repeat(".md", i))
				if err := os.WriteFile(path, []byte("# F\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			original := "[original](" + tc.destination + ")"
			// Include an edge to F.md so the reported wrong selection still
			// passes edgeExists and is detected by the target assertion.
			body := original + "\n[[F]]\n"
			if err := os.WriteFile(filepath.Join(vault, filepath.FromSlash(tc.source)), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			buildVault(t, vault)
			for _, input := range []string{original, "[other](" + tc.destination + ")"} {
				result, err := Resolve(vault, tc.source, input)
				if err != nil {
					t.Fatalf("resolve %q: %v", input, err)
				}
				if result.Type != linkmodel.NodeTypeNote || result.Path != tc.want {
					t.Fatalf("resolve %q = %+v, want note %s", input, result, tc.want)
				}
			}
		})
	}
}

func TestZeroNodeIDCannotBackAnIndexedEdge(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "index.sqlite"))
	defer db.Close()
	if err := indexdb.InitSchema(db, linkmodel.WikilinkStrict); err != nil {
		t.Fatal(err)
	}
	link := linkparse.ParseStrict("[[Target]]").Links[0]
	target, err := resolvedTarget(0, "section", nil)
	if err != nil || target.IsSelected() {
		t.Fatalf("zero ID resolved to %+v, error %v", target, err)
	}
	for _, ids := range [][2]resolvedNodeID{{{0}, {1}}, {{1}, {0}}} {
		if err := insertEdge(db, ids[0], ids[1], link, ""); err == nil || !strings.Contains(err.Error(), "without source and target node IDs") {
			t.Fatalf("insertEdge(%v) error = %v", ids, err)
		}
	}
}
