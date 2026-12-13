package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestIndexRebuildExitCode(t *testing.T) {
	const missingIndex = "index not found: run 'mdhop build' first"
	for _, tc := range []struct {
		name, command string
		args          []string
		setup         string
		message       string
		// The driver's error detail follows the message and is not part of the contract.
		driverDetail bool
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
			message: "index schema requires rebuild: run 'mdhop build' first: ", driverDetail: true,
		},
		{
			name: "inspect incompatible node schema", command: "inspect", args: []string{"--file", "A.md"},
			setup:   "ALTER TABLE nodes RENAME COLUMN mtime_ns TO old_mtime_ns",
			message: "index schema requires rebuild: run 'mdhop build' first: ", driverDetail: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newConcurrentReplayVault(t)
			v.write("A.md", "A\n")
			if tc.setup != "" {
				v.run("build")
				db := openTestDB(t, v.db)
				_, err := db.Exec(tc.setup)
				if err := errors.Join(err, db.Close()); err != nil {
					t.Fatal(err)
				}
			}
			if tc.driverDetail {
				assertIndexCommandFailurePrefix(t, v, 3, tc.message, tc.command, tc.args...)
			} else {
				assertIndexCommandFailure(t, v, 3, tc.message, tc.command, tc.args...)
			}
			if tc.setup == "" {
				assertPathAbsent(t, v.db)
			}
			v.run("build")
			out := v.run("inspect", "--file", "A.md")
			var result struct {
				Entry struct {
					Path string `json:"path"`
				} `json:"entry"`
			}
			if err := json.Unmarshal(out, &result); err != nil {
				t.Fatal(err)
			}
			if result.Entry.Path != "A.md" {
				t.Fatalf("inspect returned %s, want entry path A.md", out)
			}
		})
	}
}

func TestNewerIndexExitCode(t *testing.T) {
	v := newConcurrentReplayVault(t)
	v.write("A.md", "A\n")
	v.run("build")
	db := openTestDB(t, v.db)
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		db.Close()
		t.Fatal(err)
	}
	_, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", version+1))
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	message := fmt.Sprintf("index version %d exceeds the supported version %d: use a newer version of mdhop", version+1, version)
	assertIndexCommandFailure(t, v, 3, message, "build", "--full", "--wikilink-mode", "strict")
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

func TestIndexWriteFailureExitCode(t *testing.T) {
	v := newConcurrentReplayVault(t)
	v.write("A.md", "A\n")
	if err := os.Mkdir(v.db, 0o700); err != nil {
		t.Fatal(err)
	}
	assertIndexCommandFailure(t, v, 1, "index interpretation requires rebuild: run 'mdhop build' first", "update", "--file", "A.md")
	entries, err := os.ReadDir(v.db)
	if err != nil || len(entries) != 0 {
		t.Fatalf("index directory after update = %v, %v; want empty directory", entries, err)
	}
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

func assertIndexCommandFailurePrefix(t *testing.T, v concurrentReplayVault, code int, prefix, command string, args ...string) {
	t.Helper()
	out, stderr, cmd, err := v.execute(command, args...)
	wantPrefix := "error: " + command + ": " + prefix
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != code || len(out) != 0 || !strings.HasPrefix(stderr, wantPrefix) || strings.Count(stderr, "\n") != 1 {
		t.Fatalf("%v: exit %v, stdout=%q stderr=%q, want exit %d and one stderr line starting %q", cmd.Args, err, out, stderr, code, wantPrefix)
	}
}
