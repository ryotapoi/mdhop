package core

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestMoveTemplate_BacklogExample(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"Projects/Alpha.v1.md": "---\nclient: Acme\nupdated: 2026-07-04\ntags: [project, active]\n---\n# Alpha\n",
	})

	result, err := runMutationMoveTemplate(t, vault, MoveTemplateOptions{
		From:     "Projects/Alpha.v1.md",
		Template: "99-Archive/02-Projects/{client|others}/{updated:year}/{basename}",
	})
	if err != nil {
		t.Fatalf("move template: %v", err)
	}
	want := "99-Archive/02-Projects/Acme/2026/Alpha.v1.md"
	if len(result.Moved) != 1 || result.Moved[0] != (MovedFile{From: "Projects/Alpha.v1.md", To: want}) {
		t.Fatalf("moved = %+v, want one move to %q", result.Moved, want)
	}
	if _, err := os.Stat(filepath.Join(vault, want)); err != nil {
		t.Fatalf("expanded destination should exist: %v", err)
	}
}

func TestPlanMoveTemplate_DatePartsUseNormalizedSortValue(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"mdhop.toml": "[meta]\n[meta.types]\nupdated = 'date'\n",
		"Project.md": "---\nupdated: 2026/7/4\n---\n# Project\n",
	})

	plan, err := PlanMoveTemplate(vault, MoveTemplateOptions{
		From:     "Project.md",
		Template: "archive/{updated:year}/{updated:month}/{updated:day}/{basename}",
	})
	if err != nil {
		t.Fatalf("plan move template: %v", err)
	}
	if len(plan.Moved) != 1 || plan.Moved[0] != (MovedFile{From: "Project.md", To: "archive/2026/07/04/Project.md"}) {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestPlanMoveTemplate_FallbackLiteral(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"Project.md": "---\nupdated: 2026-07-04\n---\n# Project\n",
	})

	plan, err := PlanMoveTemplate(vault, MoveTemplateOptions{
		From:     "Project.md",
		Template: "archive/{client|others}/{basename}",
	})
	if err != nil {
		t.Fatalf("plan move template: %v", err)
	}
	if len(plan.Moved) != 1 || plan.Moved[0] != (MovedFile{From: "Project.md", To: "archive/others/Project.md"}) {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestPlanMoveTemplate_DatePartFallbackOnlyWhenMissing(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"Missing.md": "---\nupdated: 2026-07-04\n---\n# Missing\n",
		"Invalid.md": "---\nclosed: someday\n---\n# Invalid\n",
	})

	plan, err := PlanMoveTemplate(vault, MoveTemplateOptions{
		From:     "Missing.md",
		Template: "archive/{closed:year|2099}/{basename}",
	})
	if err != nil {
		t.Fatalf("plan move template with fallback: %v", err)
	}
	if len(plan.Moved) != 1 || plan.Moved[0] != (MovedFile{From: "Missing.md", To: "archive/2099/Missing.md"}) {
		t.Fatalf("plan = %+v", plan)
	}

	_, err = PlanMoveTemplate(vault, MoveTemplateOptions{
		From:     "Invalid.md",
		Template: "archive/{closed:year|2099}/{basename}",
	})
	if err == nil || !strings.Contains(err.Error(), "cannot be parsed as date") {
		t.Fatalf("error = %v, want invalid date error", err)
	}
}

func TestPlanMoveTemplate_Errors(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		template string
		wantErr  string
	}{
		{
			name:     "missing field without fallback",
			content:  "---\nupdated: 2026-07-04\n---\n# Project\n",
			template: "archive/{client}/{basename}",
			wantErr:  "template field missing: client",
		},
		{
			name:     "invalid date year extraction",
			content:  "---\nclient: Acme\nupdated: someday\n---\n# Project\n",
			template: "archive/{client}/{updated:year}/{basename}",
			wantErr:  "cannot be parsed as date",
		},
		{
			name:     "unsupported date extraction with missing field and fallback",
			content:  "# Project\n",
			template: "archive/{updated:yer|2099}/{basename}",
			wantErr:  "unsupported template date extraction: yer",
		},
		{
			name:     "placeholder value contains slash",
			content:  "---\nclient: Acme/Research\n---\n# Project\n",
			template: "{client}",
			wantErr:  "placeholder value contains /",
		},
		{
			name:     "template literal escapes vault",
			content:  "---\nclient: Acme\n---\n# Project\n",
			template: "../{basename}",
			wantErr:  "escapes vault",
		},
		{
			name:     "multiple referenced field values",
			content:  "---\nclient: [Acme, Beta]\n---\n# Project\n",
			template: "archive/{client}/{basename}",
			wantErr:  "multiple values: client",
		},
		{
			name:     "unterminated placeholder",
			content:  "---\nclient: Acme\n---\n# Project\n",
			template: "archive/{client",
			wantErr:  "unterminated template placeholder",
		},
		{
			name:     "nested placeholder",
			content:  "---\nclient: Acme\n---\n# Project\n",
			template: "archive/{client/{basename}",
			wantErr:  "nested template placeholder",
		},
		{
			name:     "empty expanded path",
			content:  "---\nclient: Acme\n---\n# Project\n",
			template: ".",
			wantErr:  "expanded destination path is empty",
		},
		{
			name:     "directory expanded path",
			content:  "---\nclient: archive\n---\n# Project\n",
			template: "{client}/",
			wantErr:  "expanded destination path must be a file path",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vault := newMoveVault(t, map[string]string{
				"Project.md": tt.content,
			})

			_, err := PlanMoveTemplate(vault, MoveTemplateOptions{
				From:     "Project.md",
				Template: tt.template,
			})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestPlanMoveTemplate_RejectsInvalidOptions(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"Project.md": "# Project\n",
	})
	tests := []struct {
		name    string
		options MoveTemplateOptions
		wantErr string
	}{
		{
			name:    "empty template",
			options: MoveTemplateOptions{From: "Project.md"},
			wantErr: "--to-template is required",
		},
		{
			name:    "absolute source",
			options: MoveTemplateOptions{From: filepath.Join(vault, "Project.md"), Template: "archive/{basename}"},
			wantErr: "source path must be vault-relative",
		},
		{
			name:    "source escapes vault",
			options: MoveTemplateOptions{From: "../outside.md", Template: "archive/{basename}"},
			wantErr: "source path escapes vault",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := PlanMoveTemplate(vault, tt.options)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestMoveTemplate_DirectoryModeRejectsDuplicateDestination(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"src/A.md": "---\nclient: Acme\n---\n# A\n",
		"src/B.md": "---\nclient: Acme\n---\n# B\n",
	})

	_, err := runMutationMoveTemplate(t, vault, MoveTemplateOptions{
		From:      "src/",
		Template:  "archive/{client}/Project.md",
		Directory: true,
	})
	if err == nil || !strings.Contains(err.Error(), "duplicate expanded destination path") {
		t.Fatalf("error = %v, want duplicate destination", err)
	}
	if _, err := os.Stat(filepath.Join(vault, "src", "A.md")); err != nil {
		t.Fatalf("src/A.md should remain: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vault, "src", "B.md")); err != nil {
		t.Fatalf("src/B.md should remain: %v", err)
	}
}

func TestMoveTemplate_DirectoryModeMovesAllNotes(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"src/A.md": "---\nclient: Acme\nupdated: 2026-07-04\n---\n# A\n",
		"src/B.md": "---\nclient: Beta\nupdated: 2026-08-05\n---\n# B\n",
	})

	result, err := runMutationMoveTemplate(t, vault, MoveTemplateOptions{
		From:      "src/",
		Template:  "archive/{client}/{updated:year}/{basename}",
		Directory: true,
	})
	if err != nil {
		t.Fatalf("move template dir: %v", err)
	}
	wantMoved := []MovedFile{
		{From: "src/A.md", To: "archive/Acme/2026/A.md"},
		{From: "src/B.md", To: "archive/Beta/2026/B.md"},
	}
	if len(result.Moved) != len(wantMoved) {
		t.Fatalf("moved = %+v, want %+v", result.Moved, wantMoved)
	}
	for i := range wantMoved {
		if result.Moved[i] != wantMoved[i] {
			t.Fatalf("moved[%d] = %+v, want %+v", i, result.Moved[i], wantMoved[i])
		}
		if _, err := os.Stat(filepath.Join(vault, wantMoved[i].To)); err != nil {
			t.Fatalf("%s should exist: %v", wantMoved[i].To, err)
		}
	}
}

func TestMoveTemplate_DirectoryModePrevalidatesAllNotes(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"src/A.md": "---\nclient: Acme\n---\n# A\n",
		"src/B.md": "---\n---\n# B\n",
	})

	_, err := runMutationMoveTemplate(t, vault, MoveTemplateOptions{
		From:      "src/",
		Template:  "archive/{client}/{basename}",
		Directory: true,
	})
	if err == nil || !strings.Contains(err.Error(), "template field missing: client") {
		t.Fatalf("error = %v, want missing field", err)
	}
	if _, err := os.Stat(filepath.Join(vault, "src", "A.md")); err != nil {
		t.Fatalf("src/A.md should remain after failed prevalidation: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vault, "archive", "Acme", "A.md")); !os.IsNotExist(err) {
		t.Fatalf("archive/Acme/A.md should not be created, err=%v", err)
	}
}

func TestMoveTemplateRejectsNewAmbiguousWikilink(t *testing.T) {
	tests := []struct {
		name, source, content string
	}{
		{"outside body", "Outside.md", "[[Meeting]]\n"},
		{"outside table", "Outside.md", "[[missing/Meeting]]\n\n| Link |\n| --- |\n| [[MEETING.md\\|agenda]] |\n"},
		{"moved frontmatter", "src/A.md", "---\nfolder: one\nref: '[[Meeting#Agenda]]'\n---\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{
				"src/A.md": "---\nfolder: one\n---\n",
				"src/B.md": "---\nfolder: two\n---\n",
			}
			files[tt.source] = tt.content
			vault := newStrictMoveVault(t, files)
			before := snapshotAssetMoveVault(t, vault)
			record := dbPath(vault) + mutationRecordSuffix
			opts := MoveTemplateOptions{From: "src/", Template: "{folder}/Meeting.md", Directory: true}

			if _, err := PlanMoveTemplate(vault, opts); !errors.Is(err, ErrAmbiguousLink) {
				t.Fatalf("plan error = %v, want ErrAmbiguousLink", err)
			}
			if after := snapshotAssetMoveVault(t, vault); !reflect.DeepEqual(after, before) {
				t.Fatal("vault or index changed after rejected plan")
			}
			assertPathAbsent(t, record)
			if _, err := runMutationMoveTemplate(t, vault, opts); !errors.Is(err, ErrAmbiguousLink) {
				t.Fatalf("move error = %v, want ErrAmbiguousLink", err)
			}
			if after := snapshotAssetMoveVault(t, vault); !reflect.DeepEqual(after, before) {
				t.Fatal("vault or index changed after rejected move")
			}
			assertPathAbsent(t, record)
		})
	}
}

func TestMoveTemplateAllowsUnambiguousWikilinks(t *testing.T) {
	tests := []struct {
		name, folder, link, targetKey string
	}{
		{"path-only phantom", "two", "[[missing/Meeting]]", vaultpath.PhantomName("Meeting").String()},
		{"root priority", ".", "[[Meeting]]", vaultpath.Normalize("Meeting.md").NoteKey().String()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vault := newMoveVault(t, map[string]string{
				"src/A.md":   "---\nfolder: one\n---\n",
				"src/B.md":   "---\nfolder: " + tt.folder + "\n---\n",
				"Outside.md": tt.link + "\n",
			})
			opts := MoveTemplateOptions{From: "src/", Template: "{folder}/Meeting.md", Directory: true}
			if _, err := PlanMoveTemplate(vault, opts); err != nil {
				t.Fatalf("plan: %v", err)
			}
			if _, err := runMutationMoveTemplate(t, vault, opts); err != nil {
				t.Fatalf("move: %v", err)
			}
			edges := queryEdges(t, dbPath(vault), "Outside.md")
			if len(edges) != 1 || edges[0].targetKey != tt.targetKey || edges[0].rawLink != tt.link {
				t.Fatalf("Outside.md edges = %+v, want %s pointing to %s", edges, tt.link, tt.targetKey)
			}
		})
	}
}

func TestPlanMoveTemplate_DoesNotChangeDiskOrDB(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"Project.md": "---\nclient: Acme\n---\n# Project\n",
	})

	plan, err := PlanMoveTemplate(vault, MoveTemplateOptions{
		From:     "Project.md",
		Template: "archive/{client}/{basename}",
	})
	if err != nil {
		t.Fatalf("plan move template: %v", err)
	}
	if len(plan.Moved) != 1 || plan.Moved[0].To != "archive/Acme/Project.md" {
		t.Fatalf("plan = %+v", plan)
	}
	if _, err := os.Stat(filepath.Join(vault, "Project.md")); err != nil {
		t.Fatalf("Project.md should remain after planning: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vault, "archive", "Acme", "Project.md")); !os.IsNotExist(err) {
		t.Fatalf("archive/Acme/Project.md should not exist after planning, err=%v", err)
	}
	if _, err := Query(vault, EntrySpec{File: "Project.md"}, QueryOptions{}); err != nil {
		t.Fatalf("Project.md should remain in DB after planning: %v", err)
	}
}

func TestPlanMoveTemplate_PreflightsRewriteCandidatesLikeExecution(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
	}{
		{
			name: "unsafe external incoming rewrite",
			files: map[string]string{
				"B.md":     "# B\n",
				"Other.md": "---\nref: \"\\u005b\\u005bB\\u005d\\u005d\"\n---\n",
			},
		},
		{
			name: "unsafe moved note outgoing rewrite",
			files: map[string]string{
				"B.md":      "---\nref: \"\\u005b\\u005b./Target\\u005d\\u005d\"\n---\n",
				"Target.md": "# Target\n",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vault := newStrictMoveVault(t, tt.files)
			originalB := readVaultFile(t, vault, "B.md")
			originalDB := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote)
			opts := MoveTemplateOptions{From: "B.md", Template: "archive/Renamed.md"}

			if _, err := PlanMoveTemplate(vault, opts); err == nil || !strings.Contains(err.Error(), "correspondence") {
				t.Fatalf("plan error = %v, want correspondence rejection", err)
			}
			if got := readVaultFile(t, vault, "B.md"); got != originalB {
				t.Fatalf("B.md changed during rejected plan:\n%s", got)
			}
			if _, err := os.Stat(filepath.Join(vault, "archive")); !os.IsNotExist(err) {
				t.Fatalf("archive directory exists after rejected plan, err=%v", err)
			}
			if got := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote); !reflect.DeepEqual(got, originalDB) {
				t.Fatalf("DB changed during rejected plan: got %+v, want %+v", got, originalDB)
			}

			if _, err := runMutationMoveTemplate(t, vault, opts); err == nil || !strings.Contains(err.Error(), "correspondence") {
				t.Fatalf("execution error = %v, want correspondence rejection", err)
			}
			if got := readVaultFile(t, vault, "B.md"); got != originalB {
				t.Fatalf("B.md changed during rejected execution:\n%s", got)
			}
		})
	}
}

func TestPlanMoveTemplate_AllowsSafeRewriteCandidate(t *testing.T) {
	vault := newStrictMoveVault(t, map[string]string{
		"B.md":     "# B\n",
		"Other.md": "---\nref: \"[[B]]\"\n---\n",
	})
	opts := MoveTemplateOptions{From: "B.md", Template: "archive/Renamed.md"}

	plan, err := PlanMoveTemplate(vault, opts)
	if err != nil {
		t.Fatalf("plan move template: %v", err)
	}
	if len(plan.Moved) != 1 || plan.Moved[0] != (MovedFile{From: "B.md", To: "archive/Renamed.md"}) {
		t.Fatalf("planned moves = %+v, want B.md → archive/Renamed.md", plan.Moved)
	}
	result, err := runMutationMoveTemplate(t, vault, opts)
	if err != nil {
		t.Fatalf("move template: %v", err)
	}
	if len(result.Moved) != 1 || result.Moved[0] != plan.Moved[0] {
		t.Fatalf("executed moves = %+v, want %+v", result.Moved, plan.Moved)
	}
	if _, err := os.Stat(filepath.Join(vault, "B.md")); !os.IsNotExist(err) {
		t.Errorf("source B.md should be gone, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(vault, "archive", "Renamed.md")); err != nil {
		t.Fatalf("destination note missing: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(vault, "Other.md"))
	if err != nil {
		t.Fatalf("read Other.md: %v", err)
	}
	if !strings.Contains(string(content), `ref: "[[archive/Renamed]]"`) {
		t.Errorf("quoted link was not rewritten: %s", content)
	}
	var foundDestination, foundSource bool
	for _, note := range queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote) {
		foundDestination = foundDestination || note.path == "archive/Renamed.md"
		foundSource = foundSource || note.path == "B.md"
	}
	if !foundDestination || foundSource {
		t.Errorf("DB paths: destination=%v source=%v", foundDestination, foundSource)
	}
	edges := queryEdges(t, dbPath(vault), "Other.md")
	if len(edges) != 1 || edges[0].targetKey != vaultpath.Normalize("archive/Renamed.md").NoteKey().String() || edges[0].rawLink != "[[archive/Renamed]]" {
		t.Errorf("Other.md edge = %+v, want rewritten quoted-link target", edges)
	}
}

func TestPlanMoveTemplate_RequiresRegisteredNote(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"Project.md": "# Project\n",
		"image.png":  "not really a png\n",
	})

	_, err := PlanMoveTemplate(vault, MoveTemplateOptions{
		From:     "image.png",
		Template: "archive/{basename}",
	})
	if err == nil || !strings.Contains(err.Error(), "registered note") {
		t.Fatalf("error = %v, want registered note error", err)
	}
}

func TestMoveTemplate_NormalizedNewParents(t *testing.T) {
	const nfd, nfc = "Cafe\u0301", "Café"
	files := map[string]string{
		"src/A.md":    "---\nfolder: " + nfd + "\n---\n# A\n",
		"src/B.md":    "---\nfolder: " + nfc + "\n---\n# B\n",
		"Incoming.md": "[[src/A]]\n[[src/B]]\n",
	}
	vault := newMoveVault(t, files)
	aliases := filesystemAliasesNormalizedNames(t, vault, nfd, nfc)
	before := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote)
	opts := MoveTemplateOptions{From: "src", Template: "archive/{folder}/deep/{basename}", Directory: true}
	result, err := runMutationWithoutOracle(t, "The batch uses two input spellings for one physical directory; a normal full scan has only one spelling.", func() (*MoveDirResult, error) { return MoveTemplate(vault, opts) })
	if !aliases {
		if result != nil || err == nil || !strings.Contains(err.Error(), "ambiguous normalized disk path") {
			t.Fatalf("result %v, error %v, want ambiguous normalized parent", result, err)
		}
		if _, err := os.Lstat(filepath.Join(vault, "archive")); !os.IsNotExist(err) {
			t.Errorf("destination directories remained after rollback: %v", err)
		}
		for path, want := range files {
			if got := readVaultFile(t, vault, path); got != want {
				t.Errorf("%s changed: %q", path, got)
			}
		}
		if after := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote); !reflect.DeepEqual(after, before) {
			t.Errorf("index changed: %v", after)
		}
		return
	}

	if err != nil {
		t.Fatal(err)
	}
	parents, err := os.ReadDir(filepath.Join(vault, "archive"))
	if err != nil || len(parents) != 1 {
		t.Fatalf("want a single physical parent, got %v, %v", parents, err)
	}
	want := []MovedFile{
		{From: "src/A.md", To: "archive/" + nfc + "/deep/A.md"},
		{From: "src/B.md", To: "archive/" + nfc + "/deep/B.md"},
	}
	if !reflect.DeepEqual(result.Moved, want) {
		t.Fatalf("move result = %v, want %v", result.Moved, want)
	}
	expected := map[string]string{"Incoming.md": "[[archive/Café/deep/A]]\n[[archive/Café/deep/B]]\n"}
	for _, moved := range want {
		expected[moved.To] = files[moved.From]
		if _, err := os.Lstat(filepath.Join(vault, moved.From)); !os.IsNotExist(err) {
			t.Errorf("source %s remains: %v", moved.From, err)
		}
	}
	for path, content := range expected {
		if got := readVaultFile(t, vault, path); got != content {
			t.Errorf("%s = %q, want %q", path, got, content)
		}
	}
	assertMutationNotePaths(t, vault, expected)
}

func TestMoveTemplate_RejectsFileAndParentConflict(t *testing.T) {
	for _, tc := range []struct {
		name, filename, folder string
		caseAlias              bool
	}{
		{"ASCII", "A.md", "A.md", false},
		{"Unicode normalization", "Café.md", "Cafe\u0301.md", false},
		{"case alias", "A.md", "a.md", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.caseAlias && !filesystemAliasesNormalizedNames(t, t.TempDir(), tc.filename, tc.folder) {
				t.Skip("filesystem distinguishes case variants")
			}
			vault := newMoveVault(t, map[string]string{
				"src/B.md":           "---\nfolder: " + tc.folder + "\n---\n# B\n",
				"src/" + tc.filename: "---\nfolder: '.'\n---\n",
				"Incoming.md":        "[[src/B]]\n[[src/" + strings.TrimSuffix(tc.filename, ".md") + "]]\n",
			})
			opts := MoveTemplateOptions{From: "src", Template: "archive/{folder}/{basename}", Directory: true}
			before := snapshotAssetMoveVault(t, vault)
			for _, operation := range []struct {
				name string
				run  func(string, MoveTemplateOptions, ...Locations) (*MoveDirResult, error)
			}{
				{"preview", PlanMoveTemplate},
				{"execute", func(vault string, options MoveTemplateOptions, locations ...Locations) (*MoveDirResult, error) {
					return runMutationMoveTemplate(t, vault, options, locations...)
				}},
			} {
				t.Run(operation.name, func(t *testing.T) {
					result, err := operation.run(vault, opts)
					if result != nil || !errors.Is(err, ErrAlreadyExistsOnDisk) {
						t.Fatalf("result = %v, error = %v, want destination collision", result, err)
					}
					if after := snapshotAssetMoveVault(t, vault); !reflect.DeepEqual(after, before) {
						t.Error("rejected move changed the vault or index")
					}
					if _, err := os.Stat(dbPath(vault) + ".mutation.json"); !os.IsNotExist(err) {
						t.Fatalf("unexpected mutation record: %v", err)
					}
				})
			}
		})
	}
}

func filesystemAliasesNormalizedNames(t *testing.T, vault, nfd, nfc string) bool {
	t.Helper()
	probe := filepath.Join(vault, ".probe")
	if err := os.MkdirAll(filepath.Join(probe, nfd), 0o755); err != nil {
		t.Fatal(err)
	}
	_, probeErr := os.Stat(filepath.Join(probe, nfc))
	if probeErr != nil && !os.IsNotExist(probeErr) {
		t.Fatal(probeErr)
	}
	if err := os.RemoveAll(probe); err != nil {
		t.Fatal(err)
	}
	return probeErr == nil
}

func TestMoveTemplate_NormalizedParentsThroughSymlinks(t *testing.T) {
	const nfd, nfc = "Cafe\u0301", "Café"
	for _, test := range []struct {
		name, first, second string
		commonSymlink       bool
		terminalSymlink     bool
		twoSymlinks         bool
	}{
		{name: "alias-first", first: "alias", second: "real"},
		{name: "direct-first", first: "real", second: "alias"},
		{name: "two-aliases", first: "alias", second: "other", twoSymlinks: true},
		{name: "shared-symlink", first: "alias", second: "real", commonSymlink: true},
		{name: "shared-terminal-symlink", first: "alias", second: "real", terminalSymlink: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := map[string]string{
				"src/A.md":    "---\nroute: " + test.first + "\nfolder: " + nfd + "\n---\n# A\n",
				"src/B.md":    "---\nroute: " + test.second + "\nfolder: " + nfc + "\n---\n# B\n",
				"Incoming.md": "[[src/A]]\n[[src/B]]\n",
			}
			vault := newMoveVault(t, files)
			aliases := filesystemAliasesNormalizedNames(t, vault, nfd, nfc)
			prefix, physicalPrefix := "archive", "archive"
			if test.commonSymlink {
				prefix, physicalPrefix = "archive/shared", "archive/physical"
			}
			physical := filepath.Join(vault, physicalPrefix)
			real := filepath.Join(physical, "real")
			if err := os.MkdirAll(real, 0o755); err != nil {
				t.Fatal(err)
			}
			if test.commonSymlink {
				if err := os.Symlink("physical", filepath.Join(vault, prefix)); err != nil {
					t.Fatal(err)
				}
			}
			for _, alias := range []string{"alias", "other"} {
				if err := os.Symlink("real", filepath.Join(physical, alias)); err != nil {
					t.Fatal(err)
				}
			}

			suffix := ""
			target := real
			if test.terminalSymlink {
				suffix = "/link"
				target = filepath.Join(physical, "target")
				if err := os.Mkdir(target, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("../target", filepath.Join(real, "link")); err != nil {
					t.Fatal(err)
				}
			}
			first := disk.Path(filepath.Join(vault, prefix, test.first+suffix, nfd))
			second := disk.Path(filepath.Join(vault, prefix, test.second+suffix, nfc))
			destinations := mutation.NewMoveDestinations(disk.Path(vault))
			firstRoute, err := destinations.ParentRoute(disk.Dir(first))
			if err != nil {
				t.Fatal(err)
			}
			secondRoute, err := destinations.ParentRoute(disk.Dir(second))
			if err != nil {
				t.Fatal(err)
			}
			if !firstRoute.SameParent(secondRoute) {
				t.Fatal("routes should lead to the same physical parent")
			}
			destinations.RecordEntry(first, firstRoute)
			wantPrevious := first
			if test.twoSymlinks {
				wantPrevious = ""
			}
			if previous := destinations.PreviousEntry(second, secondRoute); previous != wantPrevious {
				t.Errorf("previous normalized destination = %q, want %q", previous, wantPrevious)
			}

			before := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote)
			result, err := runMutationWithoutOracle(t, "The expected registered aliases include a path through a symbolic directory that a normal scan does not traverse.", func() (*MoveDirResult, error) {
				return MoveTemplate(vault, MoveTemplateOptions{
					From: "src", Template: prefix + "/{route}" + suffix + "/{folder}/{basename}", Directory: true,
				})
			})
			parents, readErr := os.ReadDir(target)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if !aliases && !test.twoSymlinks {
				if result != nil || err == nil || !strings.Contains(err.Error(), "ambiguous normalized disk path") {
					t.Fatalf("result %v, error %v, want ambiguous normalized parent", result, err)
				}
				if len(parents) != 0 {
					t.Errorf("destination directories remained after rollback: %v", parents)
				}
				for path, want := range files {
					if got := readVaultFile(t, vault, path); got != want {
						t.Errorf("%s changed: %q", path, got)
					}
				}
				if after := queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote); !reflect.DeepEqual(after, before) {
					t.Errorf("index changed: %v", after)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantParents := 1
			if !aliases {
				wantParents = 2
			}
			if len(parents) != wantParents {
				t.Errorf("got %v, want %d physical parents", parents, wantParents)
			}
			want := []MovedFile{
				{From: "src/A.md", To: prefix + "/" + test.first + suffix + "/" + nfc + "/A.md"},
				{From: "src/B.md", To: prefix + "/" + test.second + suffix + "/" + nfc + "/B.md"},
			}
			if !reflect.DeepEqual(result.Moved, want) {
				t.Fatalf("move result = %v, want %v", result.Moved, want)
			}
			for i, path := range []disk.Path{first, second} {
				moved := want[i]
				relative, err := disk.Rel(disk.Path(vault), disk.Join(path, filepath.Base(moved.To)))
				if err != nil {
					t.Fatal(err)
				}
				if got := readVaultFile(t, vault, relative); got != files[moved.From] {
					t.Errorf("%s = %q, want %q", relative, got, files[moved.From])
				}
			}
			assertMutationNotePaths(t, vault, map[string]string{
				"Incoming.md": "", want[0].To: "", want[1].To: "",
			})
		})
	}
}

func TestMoveTemplate_CaseVariantNewParents(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"src/a.md":    "---\nkind: Dir\n---\n",
		"src/b.md":    "---\nkind: dir\n---\n",
		"Incoming.md": "[[src/b]]\n",
	})
	aliases := filesystemAliasesNormalizedNames(t, vault, "Dir", "dir")
	opts := MoveTemplateOptions{From: "src", Template: "archive/{kind}/deep/{basename}", Directory: true}
	plan, err := PlanMoveTemplate(vault, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(vault, "archive")); !os.IsNotExist(err) {
		t.Fatalf("destination created by planning: %v", err)
	}
	result, err := runMutationMoveTemplate(t, vault, opts)
	if err != nil {
		t.Fatal(err)
	}
	parents, err := os.ReadDir(filepath.Join(vault, "archive"))
	if err != nil {
		t.Fatal(err)
	}
	wantParents := 2
	if aliases {
		wantParents = 1
	}
	if len(parents) != wantParents {
		t.Fatalf("parent entries = %v, want %d entries", parents, wantParents)
	}
	expected := map[string]string{"Incoming.md": ""}
	wantMoved := make([]MovedFile, 0, 2)
	for _, parent := range parents {
		files, err := os.ReadDir(filepath.Join(vault, "archive", parent.Name(), "deep"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			to := "archive/" + parent.Name() + "/deep/" + file.Name()
			expected[to] = ""
			wantMoved = append(wantMoved, MovedFile{From: "src/" + file.Name(), To: to})
			if file.Name() == "b.md" {
				expected["Incoming.md"] = "[[" + strings.TrimSuffix(to, ".md") + "]]\n"
			}
		}
	}
	if len(wantMoved) != 2 {
		t.Fatalf("moved directory entries = %v, want two notes", wantMoved)
	}
	sort.Slice(wantMoved, func(i, j int) bool { return wantMoved[i].From < wantMoved[j].From })
	status, err := Status(vault)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Untracked)+len(status.Modified)+len(status.Deleted) != 0 {
		t.Errorf("status after move = %+v, want no differences", status)
	}
	assertMutationNotePaths(t, vault, expected)
	if !reflect.DeepEqual(plan.Moved, wantMoved) || !reflect.DeepEqual(result.Moved, wantMoved) {
		t.Errorf("plan = %v, result = %v, want %v", plan.Moved, result.Moved, wantMoved)
	}
	if got := readVaultFile(t, vault, "Incoming.md"); got != expected["Incoming.md"] {
		t.Errorf("incoming link = %q, want %q", got, expected["Incoming.md"])
	}
}

func TestMoveTemplateRejectsDuplicatePhysicalDestination(t *testing.T) {
	for _, alias := range []string{"alias", "real"} {
		t.Run(alias, func(t *testing.T) {
			vault := t.TempDir()
			writeVaultFile(t, vault, "src/p/X.md", "---\nfolder: real\n---\n")
			writeVaultFile(t, vault, "src/q/X.md", "---\nfolder: "+alias+"\n---\n")
			real := filepath.Join(vault, "archive", "real")
			if err := os.MkdirAll(real, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("real", filepath.Join(vault, "archive", "alias")); err != nil {
				t.Fatal(err)
			}
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			opts := MoveTemplateOptions{From: "src", Template: "archive/{folder}/{basename}", Directory: true}
			before := mustReadFile(t, dbPath(vault))
			for _, run := range []func(string, MoveTemplateOptions, ...Locations) (*MoveDirResult, error){PlanMoveTemplate, func(vault string, options MoveTemplateOptions, locations ...Locations) (*MoveDirResult, error) {
				return runMutationMoveTemplate(t, vault, options, locations...)
			}} {
				result, err := run(vault, opts)
				if result != nil || err == nil {
					t.Fatalf("result = %+v, error = %v, want destination collision", result, err)
				}
				if alias == "alias" && !errors.Is(err, ErrAlreadyExistsOnDisk) {
					t.Fatalf("error = %v, want %s", err, ErrAlreadyExistsOnDisk)
				}
				if after := mustReadFile(t, dbPath(vault)); !reflect.DeepEqual(after, before) {
					t.Error("rejected move changed the index")
				}
				if got := readVaultFile(t, vault, "src/p/X.md"); got != "---\nfolder: real\n---\n" {
					t.Errorf("source p/X.md changed to %q", got)
				}
				if got := readVaultFile(t, vault, "src/q/X.md"); got != "---\nfolder: "+alias+"\n---\n" {
					t.Errorf("source q/X.md changed to %q", got)
				}
				assertPathAbsent(t, dbPath(vault)+mutationRecordSuffix)
				assertPathAbsent(t, filepath.Join(real, "X.md"))
			}
		})
	}
}

func TestMoveTemplateRejectsNormalizedPhysicalDestination(t *testing.T) {
	const nfc, nfd = "Café.md", "Cafe\u0301.md"
	for _, tc := range []struct {
		first, second string
		mode          linkmodel.WikilinkMode
	}{
		{"real", "alias", linkmodel.WikilinkNearest},
		{"other", "alias", linkmodel.WikilinkNearest},
		{"real", "alias", linkmodel.WikilinkStrict},
		{"other", "alias", linkmodel.WikilinkStrict},
	} {
		t.Run(string(tc.mode)+"/"+tc.first+"-"+tc.second, func(t *testing.T) {
			vault := t.TempDir()
			real := filepath.Join(vault, "archive", "real")
			if err := os.MkdirAll(real, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, alias := range []string{"alias", "other"} {
				if err := os.Symlink("real", filepath.Join(vault, "archive", alias)); err != nil {
					t.Fatal(err)
				}
			}
			aliasedNames := filesystemAliasesNormalizedNames(t, real, nfc, nfd)
			bodyA := "---\nfolder: " + tc.first + "\ntitle: Café\n---\n"
			bodyB := "---\nfolder: " + tc.second + "\ntitle: Cafe\u0301\n---\n"
			writeVaultFile(t, vault, "src/A.md", bodyA)
			writeVaultFile(t, vault, "src/B.md", bodyB)
			mode := tc.mode
			if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
				t.Fatal(err)
			}
			opts := MoveTemplateOptions{From: "src", Template: "archive/{folder}/{title}.md", Directory: true}
			before := mustReadFile(t, dbPath(vault))
			preview, previewErr := PlanMoveTemplate(vault, opts)
			if got := readVaultFile(t, vault, "src/A.md"); got != bodyA {
				t.Fatalf("preview changed source A.md to %q", got)
			}
			if got := readVaultFile(t, vault, "src/B.md"); got != bodyB {
				t.Fatalf("preview changed source B.md to %q", got)
			}
			if after := mustReadFile(t, dbPath(vault)); !reflect.DeepEqual(after, before) {
				t.Fatal("preview changed index")
			}
			assertPathAbsent(t, filepath.Join(real, nfc))
			assertPathAbsent(t, filepath.Join(real, nfd))
			execution, executionErr := runMutationWithoutOracle(t, "Both symlink routes expose distinct disk names that normalize to the same filename, so the full build cannot resolve either registered path unambiguously.", func() (*MoveDirResult, error) {
				return MoveTemplate(vault, opts)
			})
			if aliasedNames || tc.mode == linkmodel.WikilinkNearest || tc.first == "real" {
				if preview != nil || execution != nil || !errors.Is(previewErr, ErrAlreadyExistsOnDisk) || !errors.Is(executionErr, ErrAlreadyExistsOnDisk) {
					t.Fatalf("preview = %+v (%v), execution = %+v (%v), want destination collision", preview, previewErr, execution, executionErr)
				}
				if got := readVaultFile(t, vault, "src/A.md"); got != bodyA {
					t.Fatalf("rejection changed source A.md to %q", got)
				}
				if got := readVaultFile(t, vault, "src/B.md"); got != bodyB {
					t.Fatalf("rejection changed source B.md to %q", got)
				}
				if after := mustReadFile(t, dbPath(vault)); !reflect.DeepEqual(after, before) {
					t.Fatal("rejection changed index")
				}
				assertPathAbsent(t, filepath.Join(real, nfc))
				assertPathAbsent(t, filepath.Join(real, nfd))
				assertPathAbsent(t, dbPath(vault)+mutationRecordSuffix)
				return
			}

			want := []MovedFile{
				{From: "src/A.md", To: "archive/other/" + nfc},
				{From: "src/B.md", To: "archive/alias/" + nfc},
			}
			if previewErr != nil || executionErr != nil || preview == nil || execution == nil ||
				!reflect.DeepEqual(preview.Moved, want) || !reflect.DeepEqual(execution.Moved, want) {
				t.Fatalf("preview = %+v (%v), execution = %+v (%v), want moves %v", preview, previewErr, execution, executionErr, want)
			}
			if got := readVaultFile(t, real, nfc); got != bodyA {
				t.Errorf("physical NFC destination %q = %q, want %q", nfc, got, bodyA)
			}
			if got := readVaultFile(t, real, nfd); got != bodyB {
				t.Errorf("physical NFD destination %q = %q, want %q", nfd, got, bodyB)
			}
			assertPathAbsent(t, filepath.Join(vault, want[0].From))
			assertPathAbsent(t, filepath.Join(vault, want[1].From))
			var indexed []string
			for _, node := range queryNodes(t, dbPath(vault), linkmodel.NodeTypeNote) {
				if node.existsFlag != 1 {
					t.Errorf("indexed note %s does not exist", node.path)
				}
				indexed = append(indexed, node.path)
			}
			sort.Strings(indexed)
			if wantPaths := []string{want[1].To, want[0].To}; !reflect.DeepEqual(indexed, wantPaths) {
				t.Errorf("indexed note paths = %q, want %q", indexed, wantPaths)
			}
		})
	}
}
