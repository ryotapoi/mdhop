package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestRunMove_DryRunPredictsExecution(t *testing.T) {
	const config = "[build]\nwikilink_mode = 'nearest'\n[meta]\nlink_keys = ['related']\n"
	const renameRewritten = `"rewritten":[{"file":"Ref.md","old":"[path](src/Topic.md)","new":"[path](src/Renamed.md)"}]`
	const renameRetargeted = `"retargeted":[
		{"source_path":"Ref.md","line":2,"raw_link":"Topic","name":"Topic","old_target":"src/Topic.md","new_target":null},
		{"source_path":"Ref.md","line":3,"raw_link":"[[Topic]]","name":"Topic","old_target":"src/Topic.md","new_target":null},
		{"source_path":"Ref.md","line":5,"raw_link":"[[Topic|a]]","name":"Topic","old_target":"src/Topic.md","new_target":null},
		{"source_path":"Ref.md","line":5,"raw_link":"[[Topic|z]]","name":"Topic","old_target":"src/Topic.md","new_target":null},
		{"source_path":"Stable.md","line":1,"raw_link":"[[Topic]]","name":"Topic","old_target":"src/Topic.md","new_target":null}]`
	const renamedRef = "---\nrelated: Topic\nwiki: \"[[Topic]]\"\n---\n![[Topic|z]] [[Topic|a]] [path](src/Renamed.md)\n"
	renameFiles := map[string]string{
		"src/Topic.md": "# Topic\n",
		"Ref.md":       strings.ReplaceAll(renamedRef, "Renamed.md", "Topic.md"),
		"Stable.md":    "[[Topic]]\n",
	}
	for _, tc := range []struct {
		name      string
		args      []string
		files     map[string]string
		diskOnly  string
		priorMove bool
		strict    bool
		execution string
		changes   string
		saved     map[string]string
	}{
		{
			name: "single", args: []string{"--from", "src/Topic.md", "--to", "src/Renamed.md"},
			files:     renameFiles,
			execution: `{"from":"src/Topic.md","to":"src/Renamed.md",` + renameRewritten + `}`,
			changes:   renameRetargeted,
			saved:     map[string]string{"Ref.md": renamedRef, "src/Renamed.md": "# Topic\n"},
		},
		{
			name: "already moved", args: []string{"--from", "src/Topic.md", "--to", "src/Renamed.md"},
			priorMove: true,
			files:     renameFiles,
			execution: `{"from":"src/Topic.md","to":"src/Renamed.md",` + renameRewritten + `}`,
			changes:   renameRetargeted,
			saved:     map[string]string{"Ref.md": renamedRef, "src/Renamed.md": "# Topic\n"},
		},
		{
			name: "strict", args: []string{"--from", "src/Topic.md", "--to", "Topic.md"},
			strict:    true,
			files:     map[string]string{"src/Topic.md": "# Topic\n", "Ref.md": "[[Topic]]\n"},
			execution: `{"from":"src/Topic.md","to":"Topic.md","rewritten":[]}`,
			changes:   `"retargeted":[]`,
			saved:     map[string]string{"Ref.md": "[[Topic]]\n", "Topic.md": "# Topic\n"},
		},
		{
			name: "template single", args: []string{"--from", "src/Topic.md", "--to-template", "src/Renamed.md"},
			files:     renameFiles,
			execution: `{"from":"src/Topic.md","to":"src/Renamed.md",` + renameRewritten + `}`,
			changes:   renameRetargeted,
			saved:     map[string]string{"Ref.md": renamedRef, "src/Renamed.md": "# Topic\n"},
		},
		{
			name: "directory", args: []string{"--from", "old/sub/", "--to", "new/sub"},
			files: map[string]string{
				"old/sub/Note.md":  "[[Choice]] [[Same]]\n[home](../Choice.md)\n",
				"old/sub/Same.md":  "# Same\n",
				"old/Choice.md":    "# Old\n",
				"new/Choice.md":    "# New\n",
				"new/sub/Index.md": "[explicit](/old/sub/Note.md)\n",
			},
			diskOnly: "old/sub/unregistered.bin",
			execution: `{"moved":[{"from":"old/sub/Note.md","to":"new/sub/Note.md"},
				{"from":"old/sub/Same.md","to":"new/sub/Same.md"},{"from":"old/sub/unregistered.bin","to":"new/sub/unregistered.bin"}],
				"rewritten":[{"file":"new/sub/Index.md","old":"[explicit](/old/sub/Note.md)","new":"[explicit](Note.md)"},
				{"file":"new/sub/Note.md","old":"[home](../Choice.md)","new":"[home](/old/Choice.md)"}]}`,
			changes: `"retargeted":[{"source_path":"new/sub/Note.md","line":1,"raw_link":"[[Choice]]","name":"Choice",
				"old_target":"old/Choice.md","new_target":"new/Choice.md"}]`,
			saved: map[string]string{"new/sub/Note.md": "[[Choice]] [[Same]]\n[home](/old/Choice.md)\n", "new/sub/unregistered.bin": "unregistered"},
		},
		{
			name: "template batch", args: []string{"--from", "src/", "--to-template", "archive/{title}.md"},
			files:     map[string]string{"src/A.md": "---\ntitle: Renamed\n---\n", "src/B.md": "---\ntitle: B\n---\n[[A]] [[B]] [[Renamed]]\n"},
			execution: `{"moved":[{"from":"src/A.md","to":"archive/Renamed.md"},{"from":"src/B.md","to":"archive/B.md"}],"rewritten":[]}`,
			changes: `"retargeted":[{"source_path":"archive/B.md","line":4,"raw_link":"[[A]]","name":"A",
				"old_target":"src/A.md","new_target":null}]`,
			saved: map[string]string{"archive/B.md": "---\ntitle: B\n---\n[[A]] [[B]] [[Renamed]]\n"},
		},
		{
			name: "asset", args: []string{"--from", "src/pic.png", "--to", "archive/pic.png"},
			files:     map[string]string{"src/pic.png": "pic", "Ref.md": "![[pic.png]]\n"},
			execution: `{"from":"src/pic.png","to":"archive/pic.png","rewritten":[]}`,
			changes:   `"retargeted":[]`,
			saved:     map[string]string{"archive/pic.png": "pic"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			dir := t.TempDir()
			locations := core.Locations{DBPath: filepath.Join(dir, "index.sqlite"), ConfigPath: filepath.Join(dir, "project.toml")}
			write := func(path, content string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			conf := config
			if tc.strict {
				conf = strings.Replace(config, "'nearest'", "'strict'", 1)
			}
			write(locations.ConfigPath, conf)
			for path, content := range tc.files {
				write(filepath.Join(vault, path), content)
			}
			if _, err := core.BuildWithOptions(vault, core.BuildOptions{}, nil, locations); err != nil {
				t.Fatal(err)
			}
			if tc.diskOnly != "" {
				write(filepath.Join(vault, tc.diskOnly), "unregistered")
			}
			if tc.priorMove {
				if err := os.Rename(filepath.Join(vault, "src/Topic.md"), filepath.Join(vault, "src/Renamed.md")); err != nil {
					t.Fatal(err)
				}
			}
			indexBefore := snapshotVaultFiles(t, dir)
			vaultBefore := snapshotVaultFiles(t, vault)

			args := append([]string{"--vault", vault, "--db", locations.DBPath, "--config", locations.ConfigPath}, tc.args...)
			preview := captureStdout(t, func() error {
				return runMove(append(slices.Clone(args), "--format", "json", "--dry-run"))
			})
			assertJSONEqual(t, []byte(preview), strings.TrimSuffix(tc.execution, "}")+","+tc.changes+"}")
			if tc.name == "single" {
				text := captureStdout(t, func() error {
					return runMove(append(slices.Clone(args), "--dry-run"))
				})
				for _, part := range []string{"from: src/Topic.md", "to: src/Renamed.md", "\nrewritten:", "\nretargeted:", "\"src/Topic.md\" -> null"} {
					if !strings.Contains(text, part) {
						t.Fatalf("text preview lacks %q: %s", part, text)
					}
				}
			}
			if !reflect.DeepEqual(indexBefore, snapshotVaultFiles(t, dir)) || !reflect.DeepEqual(vaultBefore, snapshotVaultFiles(t, vault)) {
				t.Fatal("preview changed the vault or index resources")
			}

			execution := captureStdout(t, func() error {
				return runMove(append(slices.Clone(args), "--format", "json"))
			})
			assertJSONEqual(t, []byte(execution), tc.execution)
			for path, content := range tc.saved {
				if got := mustReadFile(t, filepath.Join(vault, path)); !bytes.Equal(got, []byte(content)) {
					t.Errorf("saved %s contains %q, want %q", path, got, content)
				}
			}
			var result struct{ Retargeted []decodedRetargetedLink }
			if err := json.Unmarshal([]byte(preview), &result); err != nil {
				t.Fatal(err)
			}
			for _, link := range result.Retargeted {
				resolved, err := core.ResolveAtLine(vault, link.SourcePath, link.RawLink, link.Line, locations)
				if err != nil {
					t.Fatalf("resolve %s:%d %s after move: %v", link.SourcePath, link.Line, link.RawLink, err)
				}
				if link.NewTarget == nil {
					if resolved.Type != linkmodel.NodeTypePhantom {
						t.Errorf("resolve %s:%d %s = %+v, want phantom", link.SourcePath, link.Line, link.RawLink, resolved)
					}
				} else if resolved.Path != *link.NewTarget {
					t.Errorf("resolve %s:%d %s = %q, want %q", link.SourcePath, link.Line, link.RawLink, resolved.Path, *link.NewTarget)
				}
			}
		})
	}
}

type decodedRetargetedLink struct {
	SourcePath string  `json:"source_path"`
	Line       int     `json:"line"`
	RawLink    string  `json:"raw_link"`
	OldTarget  string  `json:"old_target"`
	NewTarget  *string `json:"new_target"`
}
