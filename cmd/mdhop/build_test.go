package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestRunBuildOutput(t *testing.T) {
	vault := t.TempDir()
	db := filepath.Join(t.TempDir(), "index.sqlite")
	base := []string{"--vault", vault, "--db", db, "--wikilink-mode", "nearest"}
	if err := os.Symlink("absent.md", filepath.Join(vault, "broken.md")); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{"Source.md": "[[X]]\n", "X.md": ""} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) string {
		t.Helper()
		var stdout string
		stderr := captureStderr(t, func() error {
			stdout = captureStdout(t, func() error { return runBuild(append(base, args...)) })
			return nil
		})
		if !strings.Contains(stderr, "warning: broken.md: not indexed:") {
			t.Fatalf("build stderr = %q", stderr)
		}
		return stdout
	}
	requireJSON := func(stdout string, compared *bool, retargeted []map[string]any) {
		t.Helper()
		var result map[string]json.RawMessage
		if err := json.Unmarshal([]byte(stdout), &result); err != nil {
			t.Fatalf("build JSON: %v (%q)", err, stdout)
		}
		var skipped []map[string]string
		if err := json.Unmarshal(result["skipped"], &skipped); err != nil || len(skipped) != 1 ||
			len(skipped[0]) != 2 || skipped[0]["path"] != "broken.md" || skipped[0]["reason"] == "" {
			t.Fatalf("skipped = %s, error %v", result["skipped"], err)
		}
		if compared == nil {
			if len(result) != 1 {
				t.Fatalf("comparison keys leaked into plain build JSON: %s", stdout)
			}
			return
		}
		var links []map[string]any
		err := json.Unmarshal(result["retargeted"], &links)
		if len(result) != 3 || string(result["compared"]) != strconv.FormatBool(*compared) ||
			err != nil || !reflect.DeepEqual(links, retargeted) {
			t.Fatalf("build JSON = %s, want compared %t and retargeted %#v", stdout, *compared, retargeted)
		}
	}
	no, yes := false, true
	requireJSON(run("--format", "json", "--include-retargeted"), &no, []map[string]any{})
	requireJSON(run("--format", "json"), nil, nil)
	requireJSON(run("--format", "json", "--include-retargeted"), &yes, []map[string]any{})
	if got := run(); got != "" {
		t.Fatalf("default stdout = %q, want empty", got)
	}

	if err := os.Remove(filepath.Join(vault, "X.md")); err != nil {
		t.Fatal(err)
	}
	requireJSON(run("--format", "json", "--include-retargeted"), &yes, []map[string]any{
		{"source_path": "Source.md", "line": float64(1), "raw_link": "[[X]]", "name": "X", "old_target": "X.md", "new_target": nil},
	})
	if err := os.Remove(filepath.Join(vault, "broken.md")); err != nil {
		t.Fatal(err)
	}
	stdout := captureStdout(t, func() error { return runBuild(append(base, "--format", "json")) })
	var result map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &result); err != nil || len(result) != 1 || string(result["skipped"]) != "[]" {
		t.Fatalf("build JSON without skips = %q, error = %v", stdout, err)
	}
}

func TestRunBuildRetargetedTextAndInvalidFormat(t *testing.T) {
	vault := t.TempDir()
	db := filepath.Join(t.TempDir(), "index.sqlite")
	base := []string{"--vault", vault, "--db", db, "--include-retargeted"}
	for path, body := range map[string]string{"Source.md": "[[X|raw\x1b]]\n", "X.md": ""} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := captureStdout(t, func() error { return runBuild(base) })
	if out != "compared: false\n" {
		t.Fatalf("initial text = %q", out)
	}
	old, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(vault, "X.md")); err != nil {
		t.Fatal(err)
	}
	var buildErr error
	out = captureStdout(t, func() error {
		buildErr = runBuild(append(base, "--format", "yaml"))
		return nil
	})
	if out != "" || buildErr == nil || !strings.Contains(buildErr.Error(), "invalid format") {
		t.Fatalf("invalid format build stdout = %q, error = %v", out, buildErr)
	}
	current, err := os.ReadFile(db)
	if err != nil || !bytes.Equal(current, old) {
		t.Fatalf("invalid format changed index, read error = %v", err)
	}
	out = captureStdout(t, func() error { return runBuild(base) })
	want := "compared: true\n- Source.md:1 \"[[X|raw\\u001b]]\" (name=\"X\"): \"X.md\" -> null\n"
	if out != want {
		t.Fatalf("retargeted text = %q, want %q", out, want)
	}
}

func TestReplayBuildRetargetedPublicationFailure(t *testing.T) {
	v := newConcurrentReplayVault(t)
	v.setup("[[A]]\n")
	old, err := os.ReadFile(v.db)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(v.root, "A.md")); err != nil {
		t.Fatal(err)
	}
	pending := v.pause("before-rename", "build", "--format", "json", "--include-retargeted")
	staged, err := filepath.Glob(v.db + ".tmp-*")
	if err != nil || len(staged) != 1 {
		t.Fatalf("staged index = %v, error = %v", staged, err)
	}
	if err := os.Remove(staged[0]); err != nil {
		t.Fatal(err)
	}
	pending.finish("rename", "")
	after, err := os.ReadFile(v.db)
	if err != nil || !bytes.Equal(old, after) {
		t.Fatalf("failed publication changed the index, read error = %v", err)
	}
}
