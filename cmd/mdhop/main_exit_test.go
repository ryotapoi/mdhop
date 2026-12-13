package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

// runMainProcess runs main in a child process, so exit codes and the stderr
// prefix added by main are observed as a user sees them.
func runMainProcess(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := testutil.ChildCommand(ctx, args...)
	cmd.Env = append(os.Environ(), replayChildEnv+"=1", replayPointEnv+"=", "XDG_CACHE_HOME="+t.TempDir())
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		code = exit.ExitCode()
	default:
		t.Fatalf("%v: %v", cmd.Args, err)
	}
	return out.String(), errOut.String(), code
}

func TestMainExitCodes(t *testing.T) {
	for _, tc := range []struct {
		name         string
		args         []string
		code         int
		stderrPrefix string
	}{
		{name: "no command", code: 1, stderrPrefix: "Usage: mdhop <command>"},
		{name: "unknown command", args: []string{"nope"}, code: 1, stderrPrefix: "unknown command: nope\nUsage: mdhop <command>"},
		{name: "help", args: []string{"help"}, code: 0, stderrPrefix: "Usage: mdhop <command>"},
		{name: "command help", args: []string{"query", "--help"}, code: 0},
		{name: "flag error", args: []string{"query", "--no-such-flag"}, code: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runMainProcess(t, tc.args...)
			if code != tc.code || !strings.HasPrefix(stderr, tc.stderrPrefix) {
				t.Fatalf("exit %d, stderr %q; want exit %d and stderr prefix %q", code, stderr, tc.code, tc.stderrPrefix)
			}
			if tc.code != 0 && stdout != "" {
				t.Fatalf("stdout = %q, want empty on failure", stdout)
			}
		})
	}
}

func TestAmbiguousLinkErrorsSuggestNearestMode(t *testing.T) {
	const hint = "\nHint: run 'mdhop build --wikilink-mode nearest' for the same vault and index to choose the closest match.\n"
	files := map[string]string{
		"x/A.md":   "A\n",
		"y/A.md":   "A\n",
		"Ref.md":   "Ref\n",
		"src/C.md": "---\nfolder: one\n---\n",
		"src/D.md": "---\nfolder: two\n---\n",
		"Out.md":   "[[Meeting]]\n",
	}
	for _, tc := range []struct {
		command string
		edit    map[string]string
		args    []string
	}{
		{command: "update", edit: map[string]string{"Ref.md": "[[A]]\n"}, args: []string{"--file", "Ref.md"}},
		{command: "add", edit: map[string]string{"New.md": "[[A]]\n"}, args: []string{"--file", "New.md"}},
		{command: "move", args: []string{"--from", "src/", "--to-template", "{folder}/Meeting.md"}},
	} {
		t.Run(tc.command, func(t *testing.T) {
			vault := t.TempDir()
			write := func(files map[string]string) {
				for name, body := range files {
					path := filepath.Join(vault, name)
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			write(files)
			db := filepath.Join(t.TempDir(), "index.sqlite")
			if _, stderr, code := runMainProcess(t, "build", "--vault", vault, "--db", db, "--wikilink-mode", "strict"); code != 0 {
				t.Fatalf("build exit %d: %s", code, stderr)
			}
			write(tc.edit)
			args := append([]string{tc.command, "--vault", vault, "--db", db}, tc.args...)
			_, stderr, code := runMainProcess(t, args...)
			if code != 1 || !strings.HasPrefix(stderr, "error: "+tc.command+": ambiguous link: ") || !strings.HasSuffix(stderr, hint) {
				t.Fatalf("exit %d, stderr %q; want exit 1, an ambiguous link error, and the nearest-mode hint", code, stderr)
			}
		})
	}
}

func TestMoveRejectsForceAsUnknownFlag(t *testing.T) {
	stdout, stderr, code := runMainProcess(t, "move", "--from", "Old.md", "--to", "New.md", "--force")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "flag provided but not defined: -force") {
		t.Fatalf("move --force should fail in argument parsing as an unknown flag; exit = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}
}
