package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestRunAdd_DryRunPredictsExecution(t *testing.T) {
	type link struct {
		source string
		raw    string
		before string
		after  string
	}
	for _, tc := range []struct {
		name      string
		mode      linkmodel.WikilinkMode
		files     map[string]string
		add       []string
		newNotes  map[string]string
		rewritten map[string]string
		execution string
		changes   string
		links     []link
	}{
		{
			name: "strict rewrites both collisions and promotes partial phantom",
			mode: linkmodel.WikilinkStrict,
			files: map[string]string{
				"Ref.md":   "[[B]] [[C]] [[X]] [[other/X]] [[missing/X]]\n",
				"old/B.md": "",
				"old/C.md": "",
			},
			add:       []string{"new/C.md", "B.md", "other/X.md", "X.md"},
			newNotes:  map[string]string{"B.md": "[[B]]\n"},
			rewritten: map[string]string{"Ref.md": "[[old/B]] [[old/C]] [[X]] [[other/X]] [[missing/X]]\n"},
			execution: `{"added":["new/C.md","B.md","other/X.md","X.md"],"promoted":["other/X.md","X.md"],
				"rewritten":[{"file":"Ref.md","old":"[[B]]","new":"[[old/B]]"},{"file":"Ref.md","old":"[[C]]","new":"[[old/C]]"}]}`,
			changes: `[]`,
			links: []link{
				{"Ref.md", "[[B]]", "old/B.md", ""},
				{"Ref.md", "[[old/B]]", "", "old/B.md"},
				{"Ref.md", "[[old/C]]", "", "old/C.md"},
				{"Ref.md", "[[X]]", "phantom", "X.md"},
				{"Ref.md", "[[other/X]]", "phantom", "other/X.md"},
				{"Ref.md", "[[missing/X]]", "phantom", "phantom"},
				{"B.md", "[[B]]", "", "B.md"},
			},
		},
		{
			name:      "strict existing root retains target and spelling",
			mode:      linkmodel.WikilinkStrict,
			files:     map[string]string{"Ref.md": "[[B]]\n", "B.md": ""},
			add:       []string{"new/B.md"},
			execution: `{"added":["new/B.md"],"promoted":[],"rewritten":[]}`,
			changes:   `[]`,
			links:     []link{{"Ref.md", "[[B]]", "B.md", "B.md"}},
		},
		{
			name: "nearest resolves each source independently",
			mode: linkmodel.WikilinkNearest,
			files: map[string]string{
				"east/Source.md": "---\nrelated: Topic\nwiki: \"[[Topic]]\"\n---\n![[Topic|z]] [[Topic|a]]\n[[Future]] [[missing/Future]]\n",
				"east/Other.md":  "[[Topic]]\n",
				"west/Source.md": "[[Topic]]\n",
				"west/Topic.md":  "# Old nearest\n",
				"Root.md":        "[[Topic]]\n",
			},
			add:       []string{"east/Future.md", "east/Topic.md", "north/Topic.md"},
			newNotes:  map[string]string{"east/Future.md": "[[Topic]]\n"},
			execution: `{"added":["east/Future.md","east/Topic.md","north/Topic.md"],"promoted":["east/Future.md"],"rewritten":[]}`,
			changes: `[
				{"source_path":"Root.md","line":1,"raw_link":"[[Topic]]","name":"Topic","old_target":"west/Topic.md","new_target":"east/Topic.md"},
				{"source_path":"east/Other.md","line":1,"raw_link":"[[Topic]]","name":"Topic","old_target":"west/Topic.md","new_target":"east/Topic.md"},
				{"source_path":"east/Source.md","line":2,"raw_link":"Topic","name":"Topic","old_target":"west/Topic.md","new_target":"east/Topic.md"},
				{"source_path":"east/Source.md","line":3,"raw_link":"[[Topic]]","name":"Topic","old_target":"west/Topic.md","new_target":"east/Topic.md"},
				{"source_path":"east/Source.md","line":5,"raw_link":"[[Topic|a]]","name":"Topic","old_target":"west/Topic.md","new_target":"east/Topic.md"},
				{"source_path":"east/Source.md","line":5,"raw_link":"[[Topic|z]]","name":"Topic","old_target":"west/Topic.md","new_target":"east/Topic.md"}]`,
			links: []link{
				{"west/Source.md", "[[Topic]]", "west/Topic.md", "west/Topic.md"},
				{"east/Source.md", "[[Future]]", "phantom", "east/Future.md"},
				{"east/Source.md", "[[missing/Future]]", "phantom", "phantom"},
				{"east/Future.md", "[[Topic]]", "", "east/Topic.md"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault, indexDir := t.TempDir(), t.TempDir()
			location := core.Locations{
				DBPath:     filepath.Join(indexDir, "index #?.sqlite"),
				ConfigPath: filepath.Join(indexDir, "project.toml"),
			}
			writeCLIFile(t, location.ConfigPath, "[build]\nwikilink_mode='strict'\n[meta]\nlink_keys=['related']\n")
			for path, content := range tc.files {
				writeCLIFile(t, filepath.Join(vault, path), content)
			}
			if _, err := core.BuildWithOptions(vault, core.BuildOptions{Full: true, WikilinkMode: &tc.mode}, nil, location); err != nil {
				t.Fatal(err)
			}

			args := []string{"--vault", vault, "--db", location.DBPath, "--config", location.ConfigPath}
			for _, path := range tc.add {
				args = append(args, "--file", path)
				writeCLIFile(t, filepath.Join(vault, path), tc.newNotes[path])
			}
			for _, l := range tc.links {
				checkAddPreviewTarget(t, vault, l.source, l.raw, 0, l.before, location)
			}
			indexBefore, vaultBefore := snapshotVaultFiles(t, indexDir), snapshotVaultFiles(t, vault)
			preview := captureStdout(t, func() error {
				_, err := core.WithIndexMutation(vault, location, func(*core.IndexOperations) (struct{}, error) {
					return struct{}{}, runAdd(append(slices.Clone(args), "--dry-run", "--format", "json"))
				})
				return err
			})
			assertJSONEqual(t, []byte(preview), strings.TrimSuffix(tc.execution, "}")+`,"retargeted":`+tc.changes+"}")
			textPreview := captureStdout(t, func() error {
				return runAdd(append(slices.Clone(args), "--dry-run"))
			})
			if !strings.Contains(textPreview, "\nretargeted:") {
				t.Fatalf("no retargeting section in %q", textPreview)
			}
			if !reflect.DeepEqual(indexBefore, snapshotVaultFiles(t, indexDir)) || !reflect.DeepEqual(vaultBefore, snapshotVaultFiles(t, vault)) {
				t.Fatal("dry-run changed vault or index files")
			}
			var changes struct{ Retargeted []decodedRetargetedLink }
			if err := json.Unmarshal([]byte(preview), &changes); err != nil {
				t.Fatal(err)
			}
			for _, l := range changes.Retargeted {
				checkAddPreviewTarget(t, vault, l.SourcePath, l.RawLink, l.Line, l.OldTarget, location)
			}
			execution := captureStdout(t, func() error {
				return runAdd(append(slices.Clone(args), "--format", "json"))
			})
			assertJSONEqual(t, []byte(execution), tc.execution)
			for _, l := range changes.Retargeted {
				checkAddPreviewTarget(t, vault, l.SourcePath, l.RawLink, l.Line, *l.NewTarget, location)
			}
			for _, l := range tc.links {
				checkAddPreviewTarget(t, vault, l.source, l.raw, 0, l.after, location)
			}
			for path, before := range tc.files {
				if rewritten, ok := tc.rewritten[path]; ok {
					before = rewritten
				}
				if got := string(mustReadFile(t, filepath.Join(vault, path))); got != before {
					t.Fatalf("%s = %q, want %q", path, got, before)
				}
			}
			for _, path := range tc.add {
				if _, err := core.Inspect(vault, path, core.InspectOptions{}, location); err != nil {
					t.Errorf("inspect: %v", err)
				}
			}
		})
	}
}

func TestRunAdd_DryRunPreflightLeavesFilesIntact(t *testing.T) {
	vault, indexDir := t.TempDir(), t.TempDir()
	config := filepath.Join(indexDir, "project.toml")
	writeCLIFile(t, config, "[build]\nwikilink_mode='strict'\n")
	writeCLIFile(t, filepath.Join(vault, "old/B.md"), "")
	writeCLIFile(t, filepath.Join(vault, "Ref.md"), "[[B]]\n")
	db := filepath.Join(indexDir, "index.sqlite")
	if _, err := core.BuildWithOptions(vault, core.BuildOptions{}, nil, core.Locations{DBPath: db, ConfigPath: config}); err != nil {
		t.Fatal(err)
	}
	writeCLIFile(t, filepath.Join(vault, "new/B.md"), "")
	indexBefore, vaultBefore := snapshotVaultFiles(t, indexDir), snapshotVaultFiles(t, vault)
	args := []string{"--vault", vault, "--config", config, "--file", "new/B.md"}
	dryRun := append(slices.Clone(args), "--db", db, "--no-auto-disambiguate", "--dry-run")
	var previewErr error
	out := captureStdout(t, func() error {
		previewErr = runAdd(dryRun)
		return nil
	})
	if out != "" || !errors.Is(previewErr, core.ErrAddingMakesAmbiguous) {
		t.Fatalf("preview output=%q, err=%v", out, previewErr)
	}
	missing := filepath.Join(indexDir, "missing")
	err := runAdd(append(slices.Clone(args), "--db", filepath.Join(missing, "index.sqlite"), "--dry-run"))
	if !errors.Is(err, core.ErrIndexNotFound) {
		t.Fatalf("missing index: %v", err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("missing index parent: %v", err)
	}
	if !reflect.DeepEqual(indexBefore, snapshotVaultFiles(t, indexDir)) || !reflect.DeepEqual(vaultBefore, snapshotVaultFiles(t, vault)) {
		t.Fatal("rejected dry-run changed vault or index files")
	}
	err = runAdd(append(slices.Clone(args), "--db", db, "--no-auto-disambiguate"))
	if !errors.Is(err, core.ErrAddingMakesAmbiguous) || err.Error() != previewErr.Error() {
		t.Fatalf("add error=%v, preview error=%v", err, previewErr)
	}
}

func checkAddPreviewTarget(t *testing.T, vault, source, raw string, line int, want string, location core.Locations) {
	t.Helper()
	if want == "" {
		return
	}
	var r *core.ResolveResult
	var err error
	if line > 0 {
		r, err = core.ResolveAtLine(vault, source, raw, line, location)
	} else {
		r, err = core.Resolve(vault, source, raw, location)
	}
	if err != nil || (want == "phantom" && r.Type != linkmodel.NodeTypePhantom) || (want != "phantom" && r.Path != want) {
		t.Errorf("resolve %s:%d %s = %+v, %v, want %s", source, line, raw, r, err, want)
	}
}

func writeCLIFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
