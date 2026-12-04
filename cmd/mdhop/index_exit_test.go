package main

import (
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestIndexRebuildExitCode(t *testing.T) {
	const missingIndex = "index not found: run 'mdhop build' first"
	for _, tc := range []struct {
		name, command string
		args          []string
		setup         string
		message       string
	}{
		{name: "query missing index", command: "query", args: []string{"--file", "A.md"}, message: missingIndex},
		{name: "mentions missing index", command: "mentions", args: []string{"--file", "A.md"}, message: missingIndex},
		{name: "update missing index", command: "update", args: []string{"--file", "A.md"}, message: missingIndex},
		{
			name: "inspect incompatible version", command: "inspect", args: []string{"--file", "A.md"},
			setup:   "PRAGMA user_version = 0",
			message: "index interpretation requires rebuild: run 'mdhop build' first",
		},
		{
			name: "resolve incompatible schema", command: "resolve", args: []string{"--from", "A.md", "--link", "[[A]]"},
			setup:   "ALTER TABLE edges DROP COLUMN reference_target",
			message: "index schema requires rebuild: run 'mdhop build' first: SQL logic error: no such column: reference_target (1)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newConcurrentReplayVault(t)
			v.write("A.md", "A\n")
			if tc.setup != "" {
				v.run("build")
				db := openTestDB(t, v.db)
				t.Cleanup(func() { db.Close() })
				if _, err := db.Exec(tc.setup); err != nil {
					t.Fatal(err)
				}
			}
			assertIndexCommandFailure(t, v, 3, tc.message, tc.command, tc.args...)
			if tc.setup == "" {
				assertPathAbsent(t, v.db)
			}
		})
	}
}

func TestIndexReadFailureExitCode(t *testing.T) {
	t.Run("unreadable index version", func(t *testing.T) {
		v := newConcurrentReplayVault(t)
		v.write("A.md", "A\n")
		if err := os.WriteFile(v.db, []byte("invalid sqlite data content\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		assertIndexCommandFailure(t, v, 1, "index interpretation requires rebuild: run 'mdhop build' first", "inspect", "--file", "A.md")
	})
	t.Run("unregistered note", func(t *testing.T) {
		v := newConcurrentReplayVault(t)
		v.write("A.md", "A\n")
		v.run("build")
		assertIndexCommandFailure(t, v, 1, "file not registered: Missing.md", "inspect", "--file", "Missing.md")
	})
}

func assertIndexCommandFailure(t *testing.T, v concurrentReplayVault, code int, message, command string, args ...string) {
	t.Helper()
	out, stderr, cmd, err := v.execute(command, args...)
	wantStderr := "error: " + command + ": " + message + "\n"
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != code || len(out) != 0 || stderr != wantStderr {
		t.Fatalf("%v: exit %v, stdout=%q stderr=%q, want exit %d and stderr %q", cmd.Args, err, out, stderr, code, wantStderr)
	}
}
