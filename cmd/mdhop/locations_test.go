package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/core"
)

func hasLocationFlags(name string) bool {
	return name != "migrate" && name != "cache-list"
}

func TestCommandsSelectConfigAndAcceptDB(t *testing.T) {
	vault := t.TempDir()
	config := filepath.Join(t.TempDir(), "chosen.toml")
	if err := os.WriteFile(config, []byte("invalid = ["), 0600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range commands {
		if !hasLocationFlags(cmd.name) {
			continue
		}
		t.Run(cmd.name, func(t *testing.T) {
			args := []string{"--vault", vault, "--db", filepath.Join(t.TempDir(), "external.sqlite"), "--config", config}
			if cmd.name == "query" {
				args = append(args, "--no-config-hide", "--no-config-via")
			}
			if cmd.name == "search" {
				args = append(args, "--no-exclude")
			}
			err := cmd.run(args)
			if err == nil || !strings.Contains(err.Error(), config) {
				t.Fatalf("selected configuration not validated: %v", err)
			}
		})
	}
}

func TestInitMetaWritesSelectedConfig(t *testing.T) {
	vault := t.TempDir()
	config := filepath.Join(t.TempDir(), "chosen.toml")
	original := []byte("[build]\nexclude_paths=['private/**']\n")
	if err := os.WriteFile(config, original, 0600); err != nil {
		t.Fatal(err)
	}
	defaultPath := filepath.Join(vault, "mdhop.toml")
	if err := os.WriteFile(defaultPath, []byte("broken = ["), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runInitMeta([]string{"--vault", vault, "--config", config, "--db", filepath.Join(vault, "never.sqlite"), "--preset", "--write"}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(config)
	if !strings.Contains(string(got), "private/**") || !strings.Contains(string(got), "[meta.types]") {
		t.Fatalf("selected config=%s", got)
	}
	unchanged, _ := os.ReadFile(defaultPath)
	if string(unchanged) != "broken = [" {
		t.Fatal("default config changed")
	}
	if _, err := os.Stat(filepath.Join(vault, "never.sqlite")); !os.IsNotExist(err) {
		t.Fatal("init-meta created DB")
	}
}

func TestSetRechecksConfigWhenTheNoteIsTheConfig(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		symlink    bool
		readOnly   bool
		denyRename bool
	}{
		{name: "direct"},
		{name: "symlink", symlink: true},
		{name: "direct/read-only-parent", readOnly: true},
		{name: "symlink/read-only-parent", symlink: true, readOnly: true},
		{name: "direct/deny-rename", denyRename: true},
		{name: "symlink/deny-rename", symlink: true, denyRename: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			if scenario.denyRename && runtime.GOOS != "darwin" {
				t.Skip("deny-delete ACL fixture requires macOS")
			}
			vault := t.TempDir()
			index := filepath.Join(t.TempDir(), "index.sqlite")
			note := filepath.Join(vault, "Note.md")
			const content = "generation = 'original'\n"
			writeCLIFile(t, note, content)
			originalNote, err := os.Stat(note)
			if err != nil {
				t.Fatal(err)
			}
			if err := runBuild([]string{"--vault", vault, "--db", index}); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(index)
			if err != nil {
				t.Fatal(err)
			}
			config := note
			if scenario.symlink {
				config = filepath.Join(t.TempDir(), "selected.toml")
				if err := os.Symlink(note, config); err != nil {
					t.Fatal(err)
				}
			}

			wantDiagnostic := config + ": toml:"
			if scenario.readOnly {
				if err := os.Chmod(vault, 0o500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := os.Chmod(vault, 0o700); err != nil {
						t.Error(err)
					}
				})
				probe, err := os.CreateTemp(vault, "permission-probe-*")
				if err == nil {
					probe.Close()
					os.Remove(probe.Name())
					t.Skip("test credentials can write to the read-only directory")
				}
				if !errors.Is(err, os.ErrPermission) {
					t.Fatal(err)
				}
				wantDiagnostic = "atomic replacement requires write permission on the target's parent directory"
			}
			if scenario.denyRename {
				if output, err := exec.Command("/bin/chmod", "+a", "group:everyone deny delete", note).CombinedOutput(); err != nil {
					t.Fatalf("add deny-delete ACL: %v, %s", err, output)
				}
				t.Cleanup(func() {
					if output, err := exec.Command("/bin/chmod", "-N", note).CombinedOutput(); err != nil {
						t.Errorf("remove deny-delete ACL: %v, %s", err, output)
					}
				})
				wantDiagnostic = "atomic replacement requires write permission on the target's parent directory"
			}
			err = runSet([]string{"--vault", vault, "--db", index, "--config", config, "--file", "Note.md", "--key", "status", "--value", "draft"})
			permissionDenied := scenario.readOnly || scenario.denyRename
			if err == nil || !strings.Contains(err.Error(), wantDiagnostic) || permissionDenied && !errors.Is(err, os.ErrPermission) {
				t.Fatalf("set error = %v, want %q", err, wantDiagnostic)
			}
			if scenario.denyRename {
				var renameErr *os.LinkError
				if !errors.As(err, &renameErr) || renameErr.Op != "rename" {
					t.Fatalf("set error = %v, want a rename permission error", err)
				}
			}
			got, err := os.ReadFile(note)
			if err != nil || string(got) != content {
				t.Fatalf("set changed the note: content=%q, error=%v", got, err)
			}
			info, err := os.Stat(note)
			if err != nil || info.Mode() != originalNote.Mode() || !info.ModTime().Equal(originalNote.ModTime()) {
				t.Fatalf("set changed the note metadata: %v, error %v", info, err)
			}
			if permissionDenied && !os.SameFile(originalNote, info) {
				t.Fatal("set replaced the note after a permission failure")
			}
			if entries, err := os.ReadDir(vault); err != nil || len(entries) != 1 || entries[0].Name() != "Note.md" {
				t.Fatalf("vault after failed set contains %v, read error %v", entries, err)
			}
			after, err := os.ReadFile(index)
			if err != nil || !bytes.Equal(after, before) {
				t.Fatalf("set changed the index: %v", err)
			}
			if _, err := os.Stat(index + ".mutation.json"); !os.IsNotExist(err) {
				t.Fatalf("set left an interruption record: %v", err)
			}
		})
	}
}

func TestCommandsUseSelectedDB(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("A\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// A usable default index means dropping --db would produce a different result.
	if err := runBuild([]string{"--vault", vault}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		run  func([]string) error
		args []string
	}{
		{"resolve", runResolve, []string{"--from", "A.md", "--link", "[[A]]"}},
		{"inspect", runInspect, []string{"--file", "A.md"}},
		{"query", runQuery, []string{"--file", "A.md"}},
		{"stats", runStats, nil}, {"diagnose", runDiagnose, nil}, {"status", runStatus, nil},
		{"meta-check", runMetaCheck, []string{"--key", "related"}}, {"meta-validate", runMetaValidate, []string{"--require", "rank"}},
		{"delete", runDelete, []string{"--file", "A.md"}}, {"update", runUpdate, []string{"--file", "A.md"}},
		{"set", runSet, []string{"--file", "A.md", "--key", "rank", "--value", "2"}},
		{"add", runAdd, []string{"--file", "New.md"}},
		{"move", runMove, []string{"--from", "A.md", "--to", "B.md"}},
		{"move directory", runMove, []string{"--from", "sub/", "--to", "dest/"}},
		{"move template", runMove, []string{"--from", "A.md", "--to-template", "{basename}.md"}},
		{"disambiguate", runDisambiguate, []string{"--name", "A"}},
		{"search", runSearch, nil}, {"reachable", runReachable, []string{"--from", "A.md"}}, {"graph", runGraph, nil},
		{"mentions", runMentions, []string{"--file", "A.md"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--vault", vault, "--db", filepath.Join(t.TempDir(), "missing.sqlite")}, tc.args...)
			err := tc.run(args)
			if !errors.Is(err, core.ErrIndexNotFound) {
				t.Fatalf("selected DB not used: %v", err)
			}
		})
	}
}

func TestReadRequestsPreserveConfigErrorPriority(t *testing.T) {
	vault := t.TempDir()
	for _, test := range []struct {
		name string
		run  func([]string) error
		args []string
		want string
	}{
		{"search", runSearch, []string{"--limit", "-1"}, "limit must be >= 0"},
		{"query", runQuery, []string{"--file", "Note.md", "--relations", "bad"}, "unknown relation"},
		{"mentions", runMentions, []string{"--file", "Note.md", "--phantom", "missing"}, "multiple entry specs"},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := filepath.Join(vault, "absent.toml")
			args := append([]string{"--vault", vault, "--config", config}, test.args...)
			if err := test.run(args); err == nil || !strings.Contains(err.Error(), config) {
				t.Fatalf("error = %v, want missing configuration %s", err, config)
			}
			args = append([]string{"--vault", vault}, test.args...)
			if err := test.run(args); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error before reading the index = %v, want %q", err, test.want)
			}
		})
	}
}

func TestQueryEntryDiagnosticsFollowIndexValidation(t *testing.T) {
	for _, test := range []struct {
		name  string
		entry []string
		want  string
	}{
		{"missing entry", nil, "no entry specified"},
		{"multiple entries", []string{"--file", "Note.md", "--tag", "tag"}, "multiple entry specs"},
	} {
		t.Run(test.name, func(t *testing.T) {
			vault := t.TempDir()
			db := filepath.Join(t.TempDir(), "index.sqlite")
			args := append([]string{"--vault", vault, "--db", db}, test.entry...)
			if err := runQuery(args); !errors.Is(err, core.ErrIndexNotFound) {
				t.Fatalf("query with missing index = %v", err)
			}
			writeCLIFile(t, filepath.Join(vault, "Note.md"), "# Note\n")
			if err := runBuild([]string{"--vault", vault, "--db", db}); err != nil {
				t.Fatal(err)
			}
			if err := runQuery(args); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("query with valid index = %v, want %q", err, test.want)
			}
		})
	}
}
