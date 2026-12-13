package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/linkmodel"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

var errOutputWrite = errors.New("output write failed")

type failingWriter struct {
	failAt int
	writes int
}

func (w *failingWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes == w.failAt {
		return 0, errOutputWrite
	}
	return len(p), nil
}

func TestTextFormattersReturnWriterError(t *testing.T) {
	t.Run("shared helper after an earlier write", func(t *testing.T) {
		writer := &failingWriter{failAt: 2}
		err := printAddText(newTextErrorWriter(writer), &core.AddResult{
			Added:    []string{"A.md"},
			Promoted: []string{"B.md"},
		})
		if !errors.Is(err, errOutputWrite) {
			t.Fatalf("printAddText error = %v, want %v", err, errOutputWrite)
		}
	})

	t.Run("dot after an earlier write", func(t *testing.T) {
		writer := &failingWriter{failAt: 3}
		err := printGraphDot(newTextErrorWriter(writer), &core.GraphResult{
			Nodes: []core.GraphNode{{ID: 1, Type: linkmodel.NodeTypeNote, Path: "A.md"}},
			Edges: []core.GraphEdge{{Source: 1, Target: 1}},
		})
		if !errors.Is(err, errOutputWrite) {
			t.Fatalf("printGraphDot error = %v, want %v", err, errOutputWrite)
		}
	})
}

type shortTextWriter struct {
	writes int
}

func (w *shortTextWriter) Write(p []byte) (int, error) {
	w.writes++
	return len(p) - 1, nil
}

func TestTextFormatterStopsAfterShortWrite(t *testing.T) {
	writer := &shortTextWriter{}
	result := &core.AddResult{Added: []string{"A.md"}, Promoted: []string{"B.md"}}
	if err := printAddText(newTextErrorWriter(writer), result); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("printAddText error = %v, want io.ErrShortWrite", err)
	}
	if writer.writes != 1 {
		t.Fatalf("write calls = %d, want 1", writer.writes)
	}
}

func TestMutationResultOutputError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		run     func([]string) error
		args    []string
		source  string
		applied bool
		scanned bool
	}{
		{"set", runSet, []string{"--file", "A.md", "--key", "status", "--value", "done"}, "", true, false},
		{"set no-op", runSet, []string{"--file", "A.md", "--key", "status", "--value", "draft"}, "", false, false},
		{"move file", runMove, []string{"--from", "A.md", "--to", "B.md"}, "", true, false},
		{"move directory", runMove, []string{"--from", "sub/", "--to", "other/"}, "", true, false},
		{"move template", runMove, []string{"--from", "A.md", "--to-template", "archive/{basename}"}, "", true, false},
		{"move preview", runMove, []string{"--from", "A.md", "--to", "B.md", "--dry-run"}, "", false, false},
		{"add", runAdd, []string{"--file", "Extra.md"}, "", true, false},
		{"add preview", runAdd, []string{"--file", "Extra.md", "--dry-run"}, "", false, false},
		{"delete", runDelete, []string{"--file", "A.md"}, "", true, false},
		{"delete disk", runDelete, []string{"--file", "A.md", "--rm"}, "", true, false},
		{"update", runUpdate, []string{"--file", "A.md"}, "", true, false},
		{"disambiguate indexed", runDisambiguate, []string{"--name", "Target"}, "[[Target]]\n", true, false},
		{"disambiguate scan", runDisambiguate, []string{"--name", "Target", "--scan"}, "[[Target]]\n", true, true},
		{"disambiguate indexed no-op", runDisambiguate, []string{"--name", "Target"}, "", false, false},
		{"disambiguate scan no-op", runDisambiguate, []string{"--name", "Target", "--scan"}, "", false, false},
		{"simplify", runSimplify, nil, "[[sub/Target]]\n", true, true},
		{"simplify preview", runSimplify, []string{"--dry-run"}, "[[sub/Target]]\n", false, false},
		{"repair", runRepair, nil, "[[old/Target]]\n", true, true},
		{"repair preview", runRepair, []string{"--dry-run"}, "[[old/Target]]\n", false, false},
		{"convert", runConvert, []string{"--to", "wikilink"}, "[Target](sub/Target.md)\n", true, true},
		{"convert preview", runConvert, []string{"--to", "wikilink", "--dry-run"}, "[Target](sub/Target.md)\n", false, false},
	} {
		for _, format := range []string{"text", "json"} {
			t.Run(tc.name+"/"+format, func(t *testing.T) {
				v := newConcurrentReplayVault(t)
				if err := os.Mkdir(filepath.Join(v.root, "sub"), 0o755); err != nil {
					t.Fatal(err)
				}
				v.write("sub/Target.md", "# Target\n")
				v.write("A.md", "---\nstatus: draft\n---\n"+tc.source)
				v.run("build")
				v.write("Extra.md", "# Extra\n")
				if tc.name == "delete" {
					if err := os.Remove(filepath.Join(v.root, "A.md")); err != nil {
						t.Fatal(err)
					}
				}
				args := append([]string{"--vault", v.root, "--db", v.db, "--format", format}, tc.args...)

				var err error
				stderr := captureStderr(t, func() error {
					err = withClosedStdout(t, func() error { return tc.run(args) })
					return nil
				})
				if format == "text" && strings.HasPrefix(tc.name, "disambiguate") && tc.source == "" {
					if err != nil {
						t.Fatalf("no rewrites should produce no text output, got %v", err)
					}
				} else if !errors.Is(err, os.ErrClosed) {
					t.Fatalf("error = %v, want closed stdout error", err)
				}
				if got := err != nil && strings.Contains(err.Error(), "changes applied"); got != tc.applied {
					t.Fatalf("applied-change diagnostic = %t, want %t (error %v)", got, tc.applied, err)
				}
				if got := strings.Contains(stderr, buildIndexHint); got != tc.scanned {
					t.Fatalf("build hint = %t, want %t (stderr %q)", got, tc.scanned, stderr)
				}
			})
		}
	}
}

func TestBrokenStdoutPipe(t *testing.T) {
	v := newConcurrentReplayVault(t)
	v.setup("Ref\n")
	for _, name := range []string{"set", "query"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			args := []string{"--file", "A.md"}
			if name == "set" {
				args = append(args, "--key", "status", "--value", "done")
			}
			cmd := v.command(ctx, "", "", name, args...)
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = writer, &stderr
			err = cmd.Run()
			if name == "set" {
				if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 ||
					!strings.Contains(stderr.String(), "changes applied") || !strings.Contains(stderr.String(), "broken pipe") {
					t.Fatalf("set error = %v, stderr = %q", err, &stderr)
				}
				v.wantBody("A.md", "---\nstatus: done\n---\nA\n")
				assertPathAbsent(t, v.db+".mutation.json")
				return
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGPIPE || stderr.Len() != 0 {
				t.Fatalf("query error = %v, stderr = %q, want SIGPIPE", err, &stderr)
			}
		})
	}
}

func TestRunGraphReturnsDotOutputError(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_graph")
	err := withClosedStdout(t, func() error {
		return runGraph([]string{"--vault", vault, "--format", "dot"})
	})
	if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("runGraph error = %v, want closed stdout error", err)
	}
}

func withClosedStdout(t *testing.T, run func() error) error {
	t.Helper()
	closedStdout, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatalf("create stdout: %v", err)
	}
	if err := closedStdout.Close(); err != nil {
		t.Fatalf("close stdout: %v", err)
	}
	return testutil.WithProcessOutput(t, testutil.Stdout, closedStdout, run)
}
