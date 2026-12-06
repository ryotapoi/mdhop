package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/core"
)

const interruptedCLIMutation = `{"kind":"mdhop-mutation-v1","op":"move","args":{"From":"before.md","To":"after.md"},"started_at":"2026-11-29T00:00:00Z","files":["before.md","after.md"]}`

func TestInterruptedMutationCLI(t *testing.T) {
	vault := t.TempDir()
	index := filepath.Join(t.TempDir(), "index.sqlite")
	location := core.Locations{DBPath: index}
	file := filepath.Join(vault, "before.md")
	content := []byte("# Before\n")
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(file, content)
	if _, err := buildStrict(vault, location); err != nil {
		t.Fatal(err)
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	recordPath := index + ".mutation.json"
	record := []byte(interruptedCLIMutation)
	write(recordPath, record)
	before := read(index)
	placement := []string{"--vault", vault, "--db", index}
	commands := []struct {
		name string
		run  func([]string) error
		args []string
	}{
		{"add", runAdd, []string{"--file", "new.md"}},
		{"delete", runDelete, []string{"--file", "before.md", "--rm"}},
		{"update", runUpdate, []string{"--file", "before.md"}},
		{"move", runMove, []string{"--from", "before.md", "--to", "after.md"}},
		{"move-template", runMove, []string{"--from", "before.md", "--to-template", "after.md"}},
		{"set", runSet, []string{"--file", "before.md", "--key", "test", "--value", "value"}},
		{"disambiguate", runDisambiguate, []string{"--name", "before"}},
	}
	config := filepath.Join(vault, "mdhop.toml")
	write(config, []byte("[broken"))
	for _, tc := range commands {
		t.Run(tc.name, func(t *testing.T) {
			var commandErr error
			out := captureStdout(t, func() error {
				args := append(append([]string{}, placement...), tc.args...)
				commandErr = tc.run(args)
				return nil
			})
			var interrupted *core.InterruptedMutation
			if out != "" || !errors.As(commandErr, &interrupted) {
				t.Fatalf("stdout = %q, error = %v", out, commandErr)
			}
			stderr := formatCommandError(tc.name, commandErr)
			for _, want := range []string{`interrupted mutation "move"`, `"before.md"`, `"after.md"`, "Git", "mdhop build"} {
				if !strings.Contains(stderr, want) {
					t.Fatalf("error lacks %q: %s", want, stderr)
				}
			}
			if !bytes.Equal(before, read(index)) || !bytes.Equal(content, read(file)) || !bytes.Equal(record, read(recordPath)) {
				t.Fatal("refused mutation changed the vault, index, or record")
			}
			if _, err := os.Stat(filepath.Join(vault, "after.md")); !os.IsNotExist(err) {
				t.Fatalf("unexpected destination: %v", err)
			}
		})
	}
	if err := os.Remove(recordPath); err != nil {
		t.Fatal(err)
	}
	for _, tc := range commands {
		args := append(append([]string{}, placement...), tc.args...)
		err := tc.run(args)
		var interrupted *core.InterruptedMutation
		if err == nil || errors.As(err, &interrupted) || !strings.Contains(err.Error(), "toml") {
			t.Fatalf("%s without a record: %v", tc.name, err)
		}
	}
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	write(recordPath, record)
	_ = captureStdout(t, func() error {
		return runMove(append(placement, "--from", "before.md", "--to-template", "after.md", "--dry-run"))
	})
	_ = captureStdout(t, func() error {
		return runDisambiguate(append(placement, "--name", "before", "--scan"))
	})
	if !bytes.Equal(before, read(index)) || !bytes.Equal(content, read(file)) || !bytes.Equal(record, read(recordPath)) {
		t.Fatal("dry-run or scan changed the vault, index, or record")
	}
	stderr := captureStderr(t, func() error {
		out := captureStdout(t, func() error {
			return runStats(append(placement, "--fields", "notes_total", "--format", "json"))
		})
		var stats map[string]int
		if err := json.Unmarshal([]byte(out), &stats); err != nil || stats["notes_total"] != 1 {
			t.Fatalf("read-only command output = %q", out)
		}
		return nil
	})
	if stderr != "" {
		t.Fatalf("read-only command stderr = %q", stderr)
	}

	if err := os.Mkdir(filepath.Join(vault, "one"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(vault, "two"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"one/A.md", "two/A.md", "Ref.md"} {
		write(filepath.Join(vault, path), []byte("[[A]]\n"))
	}
	stderr = captureStderr(t, func() error {
		err := runBuild(append(placement, "--full"))
		if err == nil || !strings.Contains(err.Error(), "ambiguous link") {
			t.Fatalf("build error = %v", err)
		}
		return nil
	})
	if !strings.Contains(stderr, `warning: interrupted mutation "move"`) || !strings.Contains(stderr, "before.md") {
		t.Fatalf("build warning = %q", stderr)
	}
}
