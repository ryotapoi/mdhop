package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/indexdb"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/testutil"
)

const (
	replayProbe      = "journal_mode=delete busy_timeout=5000"
	replayChildEnv   = "MDHOP_CONCURRENT_INDEX_CHILD"
	replayPointEnv   = "MDHOP_CONCURRENT_INDEX_POINT"
	replayBarrierEnv = "MDHOP_CONCURRENT_INDEX_BARRIER"
)

func runConcurrentIndexReplayChild() {
	point := os.Getenv(replayPointEnv)
	marker := os.Getenv(replayBarrierEnv)
	if point != "" {
		core.ConcurrentIndexReplayPoint = func(name string) {
			if name == point {
				waitAtReplayBarrier(name, marker)
			}
		}
		if point == "mentions-linked" {
			core.ConcurrentIndexReplayMentionsLinked = func(tx *indexdb.Reader) error {
				var mode string
				var timeout int
				if err := tx.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
					return err
				}
				if err := tx.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil {
					return err
				}
				fmt.Fprintf(os.Stderr, "journal_mode=%s busy_timeout=%d\n", mode, timeout)
				waitAtReplayBarrier(point, marker)
				return nil
			}
		}
	}
	main()
}

func waitAtReplayBarrier(point, marker string) {
	if err := os.WriteFile(marker+".ready", nil, 0600); err != nil {
		panic(err)
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(marker + ".go"); err == nil {
			return
		} else if !os.IsNotExist(err) {
			panic(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	panic("replay barrier timed out: " + point)
}

type concurrentReplayVault struct {
	t               *testing.T
	root, db, cache string
}

func newConcurrentReplayVault(t *testing.T) concurrentReplayVault {
	t.Helper()
	work := t.TempDir()
	v := concurrentReplayVault{t: t, root: filepath.Join(work, "vault"), db: filepath.Join(work, "index.sqlite"), cache: filepath.Join(work, "cache")}
	if err := os.Mkdir(v.root, 0o700); err != nil {
		t.Fatal(err)
	}
	return v
}

func (v concurrentReplayVault) write(name, body string) {
	v.t.Helper()
	if err := os.WriteFile(filepath.Join(v.root, name), []byte(body), 0o600); err != nil {
		v.t.Fatal(err)
	}
}

func (v concurrentReplayVault) setup(ref string) {
	v.t.Helper()
	v.write("A.md", "---\nstatus: draft\n---\nA\n")
	v.write("Ref.md", ref)
	v.run("build", "--wikilink-mode", "strict")
	v.write("Extra.md", "Extra\n")
}

func (v concurrentReplayVault) command(ctx context.Context, point, marker, name string, args ...string) *exec.Cmd {
	argv := []string{name, "--vault", v.root}
	if name != "migrate" {
		argv = append(argv, "--db", v.db)
	}
	if name != "build" && name != "migrate" {
		argv = append(argv, "--format", "json")
	}
	cmd := testutil.ChildCommand(ctx, append(argv, args...)...)
	cmd.Env = append(os.Environ(), replayChildEnv+"=1", replayPointEnv+"="+point, replayBarrierEnv+"="+marker,
		"XDG_CACHE_HOME="+v.cache, "GORACE="+os.Getenv("GORACE")+" atexit_sleep_ms=0")
	return cmd
}

func (v concurrentReplayVault) run(name string, args ...string) []byte {
	v.t.Helper()
	return v.runExpecting("", name, args...)
}

func (v concurrentReplayVault) runExpecting(wantError, name string, args ...string) []byte {
	v.t.Helper()
	out, stderr, cmd, err := v.execute(name, args...)
	return v.checkResult(cmd, out, stderr, err, wantError, "")
}

func (v concurrentReplayVault) execute(name string, args ...string) ([]byte, string, *exec.Cmd, error) {
	v.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := v.command(ctx, "", "", name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	return out, stderr.String(), cmd, err
}

func (v concurrentReplayVault) lockError() string {
	return "index is being updated by another mdhop process (lock: " + v.db + ".lock); retry after it finishes"
}

func (v concurrentReplayVault) checkResult(cmd *exec.Cmd, stdout []byte, stderr string, err error, wantError, probe string) []byte {
	v.t.Helper()
	stderr = strings.TrimSpace(stderr)
	if wantError != "" {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(stderr, wantError) || len(stdout) != 0 {
			v.t.Fatalf("%v: exit %v, stdout=%q stderr=%q, want error %q", cmd.Args, err, stdout, stderr, wantError)
		}
		if wantError == "SQLITE_BUSY" && strings.Contains(stderr, "requires rebuild") {
			v.t.Fatalf("lock contention reported as a rebuild requirement: %s", stderr)
		}
		v.t.Log(stderr)
		return nil
	}
	if err != nil || stderr != probe {
		v.t.Fatalf("%v: exit %v, stdout=%q stderr=%q, want stderr %q", cmd.Args, err, stdout, stderr, probe)
	}
	switch cmd.Args[1] {
	case "build", "migrate":
		if len(stdout) != 0 {
			v.t.Fatalf("%s emitted stdout: %q", cmd.Args[1], stdout)
		}
	default:
		if !json.Valid(stdout) {
			v.t.Fatalf("invalid JSON: %q", stdout)
		}
	}
	return stdout
}

type pausedReplayCommand struct {
	resume func()
	result func(wantError, probe string) []byte
	finish func(wantError, probe string) []byte
	done   <-chan struct{}
	kill   func()
}

func (v concurrentReplayVault) pause(point, name string, args ...string) pausedReplayCommand {
	v.t.Helper()
	marker := filepath.Join(v.t.TempDir(), "barrier")
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	cmd := v.command(ctx, point, marker, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		cancel()
		v.t.Fatal(err)
	}
	done := make(chan struct{})
	var childErr error
	go func() {
		childErr = cmd.Wait()
		close(done)
	}()
	v.t.Cleanup(func() {
		cancel()
		<-done
	})

	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	for {
		if _, err := os.Stat(marker + ".ready"); err == nil {
			break
		} else if !os.IsNotExist(err) {
			v.t.Fatal(err)
		}
		select {
		case <-done:
			v.t.Fatalf("child exited before %s: %v, stdout=%q stderr=%q", point, childErr, &stdout, &stderr)
		case <-poll.C:
		case <-ctx.Done():
			v.t.Fatalf("waiting for %s: %v", point, ctx.Err())
		}
	}
	resume := func() {
		v.t.Helper()
		if err := os.WriteFile(marker+".go", nil, 0o600); err != nil {
			v.t.Fatal(err)
		}
	}
	result := func(wantError, probe string) []byte {
		v.t.Helper()
		<-done
		return v.checkResult(cmd, stdout.Bytes(), stderr.String(), childErr, wantError, probe)
	}
	finish := func(wantError, probe string) []byte {
		v.t.Helper()
		resume()
		return result(wantError, probe)
	}
	kill := func() {
		v.t.Helper()
		if err := cmd.Process.Kill(); err != nil {
			v.t.Fatal(err)
		}
		<-done
		if childErr == nil {
			v.t.Fatal("killed writer reported success")
		}
	}
	return pausedReplayCommand{resume: resume, result: result, finish: finish, done: done, kill: kill}
}

type concurrentReplayState struct {
	notes    []string
	status   string
	reusable bool
}

func (v concurrentReplayVault) state() concurrentReplayState {
	v.t.Helper()
	db := openTestDB(v.t, v.db)
	defer db.Close()
	rows, err := db.Query("SELECT path FROM nodes WHERE type='note' ORDER BY path")
	if err != nil {
		v.t.Fatal(err)
	}
	defer rows.Close()
	var state concurrentReplayState
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			v.t.Fatal(err)
		}
		state.notes = append(state.notes, path)
	}
	if err := rows.Err(); err != nil {
		v.t.Fatal(err)
	}
	if err := db.QueryRow("SELECT COALESCE((SELECT value FROM meta WHERE key='status'), '')").Scan(&state.status); err != nil {
		v.t.Fatal(err)
	}
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM build_state)").Scan(&state.reusable); err != nil {
		v.t.Fatal(err)
	}
	return state
}

func (v concurrentReplayVault) want(state concurrentReplayState) {
	v.t.Helper()
	if got := v.state(); !reflect.DeepEqual(got, state) {
		v.t.Fatalf("index = %+v, want %+v", got, state)
	}
	v.t.Logf("index notes=%v status=%q reusable=%t", state.notes, state.status, state.reusable)
}

func (v concurrentReplayVault) editNote() {
	v.write("A.md", "---\nstatus: ready\n---\nA has changed\n")
}

func (v concurrentReplayVault) editNoteAtSameSignature(status string) {
	v.t.Helper()
	path := filepath.Join(v.root, "A.md")
	old, err := os.Stat(path)
	if err != nil {
		v.t.Fatal(err)
	}
	v.write("A.md", "---\nstatus: "+status+"\n---\nA\n")
	if err := os.Chtimes(path, old.ModTime(), old.ModTime()); err != nil {
		v.t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() != old.Size() || !info.ModTime().Equal(old.ModTime()) {
		v.t.Fatalf("mtime and size were not restored: %v, %v", info, err)
	}
}

func (v concurrentReplayVault) unlinkNote() {
	v.t.Helper()
	if err := os.Remove(filepath.Join(v.root, "A.md")); err != nil {
		v.t.Fatal(err)
	}
}

func (v concurrentReplayVault) wantBody(name, want string) {
	v.t.Helper()
	got, err := os.ReadFile(filepath.Join(v.root, name))
	if err != nil || string(got) != want {
		v.t.Fatalf("%s = %q, error %v, want %q", name, got, err, want)
	}
}

func (v concurrentReplayVault) wantMoveEdge(wantPath, wantRaw string) {
	v.t.Helper()
	db := openTestDB(v.t, v.db)
	defer db.Close()
	var path, raw string
	err := db.QueryRow("SELECT n.path, e.raw_link FROM edges e JOIN nodes n ON n.id=e.target_id").Scan(&path, &raw)
	if err != nil || path != wantPath || raw != wantRaw {
		v.t.Fatalf("published edge = %q %q, error %v, want %q %q", path, raw, err, wantPath, wantRaw)
	}
}

func (v concurrentReplayVault) wantMissing(name string) {
	v.t.Helper()
	if _, err := os.Stat(filepath.Join(v.root, name)); !os.IsNotExist(err) {
		v.t.Fatalf("%s should be absent, got %v", name, err)
	}
}

func TestMutationReleasesIndexBeforeWarningOutput(t *testing.T) {
	for _, operation := range []string{"add", "set"} {
		t.Run(operation, func(t *testing.T) {
			testMutationReleasesIndexBeforeWarningOutput(t, operation)
		})
	}
}

func testMutationReleasesIndexBeforeWarningOutput(t *testing.T, operation string) {
	t.Helper()
	v := newConcurrentReplayVault(t)
	v.write("mdhop.toml", "[meta.types]\ndate = 'date'\n")
	invalidDate := strings.Repeat("x", 1<<20)
	firstBody := "---\ndate: " + invalidDate + "\n---\nFirst\n"
	firstArgs := []string{"--file", "First.md"}
	if operation == "set" {
		v.write("First.md", firstBody)
		if _, _, _, err := v.execute("build"); err != nil {
			t.Fatal(err)
		}
		firstArgs = append(firstArgs, "--key", "reviewed", "--value", "done")
		firstBody = "---\ndate: " + invalidDate + "\nreviewed: done\n---\nFirst\n"
	} else {
		v.run("build")
		v.write("First.md", firstBody)
	}
	v.write("Second.md", "Second\n")

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := reader.SetReadDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	first := v.command(ctx, "", "", operation, firstArgs...)
	var stdout bytes.Buffer
	first.Stdout, first.Stderr = &stdout, writer
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var firstErr error
	go func() {
		firstErr = first.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	warningStart := []byte("warning: First.md:2: cannot parse \"")
	prefix := make([]byte, len(warningStart))
	if _, err := io.ReadFull(reader, prefix); err != nil || !bytes.Equal(prefix, warningStart) {
		t.Fatalf("first warning prefix = %q, error %v", prefix, err)
	}
	v.want(concurrentReplayState{notes: []string{"First.md"}})
	assertPathAbsent(t, v.db+".mutation.json")
	second := v.run("add", "--file", "Second.md")
	var secondResult struct {
		Added []string `json:"added"`
	}
	if err := json.Unmarshal(second, &secondResult); err != nil || !slices.Equal(secondResult.Added, []string{"Second.md"}) {
		t.Fatalf("second add output = %q, error %v", second, err)
	}
	select {
	case <-done:
		t.Fatalf("first %s exited before its warning was drained: %v", operation, firstErr)
	default:
	}
	v.want(concurrentReplayState{notes: []string{"First.md", "Second.md"}})
	assertPathAbsent(t, v.db+".mutation.json")
	v.wantBody("First.md", firstBody)
	v.wantBody("Second.md", "Second\n")

	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if string(rest) != invalidDate+"\" as date (key=date)\n" {
		t.Fatalf("unexpected remainder of first warning (%d bytes)", len(rest))
	}
	<-done
	if firstErr != nil {
		t.Fatal(firstErr)
	}
	if operation == "set" {
		var firstResult setJSONOutput[string]
		if err := json.Unmarshal(stdout.Bytes(), &firstResult); err != nil ||
			firstResult.File != "First.md" || firstResult.Key != "reviewed" || firstResult.Value != "done" {
			t.Fatalf("first set output = %q, error %v", stdout.Bytes(), err)
		}
	} else {
		var firstResult struct {
			Added []string `json:"added"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &firstResult); err != nil || !slices.Equal(firstResult.Added, []string{"First.md"}) {
			t.Fatalf("first add output = %q, error %v", stdout.Bytes(), err)
		}
	}
}

func TestReplayConcurrentIndex(t *testing.T) {
	t.Parallel()
	initialNotes := []string{"A.md", "Ref.md"}
	builtNotes := []string{"A.md", "Extra.md", "Ref.md"}
	for _, tc := range []struct {
		name, point string
		full        bool
	}{
		{"update-after-copy", "after-copy", false},
		{"update-before-rename", "before-rename", false},
		{"update-before-full-rename", "before-rename", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newConcurrentReplayVault(t)
			v.setup("Ref\n")
			var buildArgs []string
			if tc.full {
				buildArgs = append(buildArgs, "--full")
			}
			if tc.point == "after-copy" {
				v.editNote()
			}
			pending := v.pause(tc.point, "build", buildArgs...)
			if tc.point == "before-rename" {
				v.editNote()
			}
			v.runExpecting(v.lockError(), "update", "--file", "A.md")
			v.want(concurrentReplayState{initialNotes, "draft", true})
			pending.finish("", "")
			v.wantBody("A.md", "---\nstatus: ready\n---\nA has changed\n")
			if tc.point == "after-copy" {
				v.want(concurrentReplayState{builtNotes, "ready", true})
			} else {
				v.want(concurrentReplayState{builtNotes, "draft", true})
			}
			v.run("update", "--file", "A.md")
			v.want(concurrentReplayState{builtNotes, "ready", false})
		})
	}
	for _, point := range []string{"update-first-write", "update-after-write"} {
		t.Run(point+"-across-rename", func(t *testing.T) {
			v := newConcurrentReplayVault(t)
			v.setup("Ref\n")
			v.editNoteAtSameSignature("ready")
			pending := v.pause(point, "update", "--file", "A.md")
			v.runExpecting(v.lockError(), "build")
			v.runExpecting(v.lockError(), "build", "--full")
			v.want(concurrentReplayState{initialNotes, "draft", true})
			var result struct{ Updated []string }
			out := pending.finish("", "")
			if err := json.Unmarshal(out, &result); err != nil || !reflect.DeepEqual(result.Updated, []string{"A.md"}) {
				t.Fatalf("update did not report success for A.md: %s (%v)", out, err)
			}
			v.want(concurrentReplayState{initialNotes, "ready", false})
			v.editNoteAtSameSignature("draft")
			v.run("build")
			v.want(concurrentReplayState{builtNotes, "draft", true})
		})
	}
	t.Run("update-same-signature", func(t *testing.T) {
		v := newConcurrentReplayVault(t)
		v.setup("Ref\n")
		v.editNoteAtSameSignature("ready")
		pending := v.pause("after-copy", "build")
		v.runExpecting(v.lockError(), "update", "--file", "A.md")
		v.want(concurrentReplayState{initialNotes, "draft", true})
		pending.finish("", "")
		v.want(concurrentReplayState{builtNotes, "draft", true})
		v.run("update", "--file", "A.md")
		v.want(concurrentReplayState{builtNotes, "ready", false})
		v.run("build")
		v.want(concurrentReplayState{builtNotes, "ready", true})
	})
	for _, point := range []string{"after-copy", "before-rename"} {
		t.Run("delete-"+point, func(t *testing.T) {
			v := newConcurrentReplayVault(t)
			v.setup("Ref\n")
			if point == "after-copy" {
				v.unlinkNote()
			}
			pending := v.pause(point, "build")
			if point == "before-rename" {
				v.unlinkNote()
			}
			v.runExpecting(v.lockError(), "delete", "--file", "A.md")
			v.want(concurrentReplayState{initialNotes, "draft", true})
			pending.finish("", "")
			v.wantMissing("A.md")
			if point == "after-copy" {
				v.want(concurrentReplayState{[]string{"Extra.md", "Ref.md"}, "", true})
			} else {
				v.want(concurrentReplayState{builtNotes, "draft", true})
			}
		})
		t.Run("move-"+point, func(t *testing.T) {
			v := newConcurrentReplayVault(t)
			v.setup("[A](/A.md)\n")
			pending := v.pause(point, "build")
			v.runExpecting(v.lockError(), "move", "--from", "A.md", "--to", "Moved.md")
			v.want(concurrentReplayState{initialNotes, "draft", true})
			v.wantBody("Ref.md", "[A](/A.md)\n")
			v.wantBody("A.md", "---\nstatus: draft\n---\nA\n")
			v.wantMissing("Moved.md")
			assertPathAbsent(t, v.db+".mutation.json")
			pending.finish("", "")
			v.want(concurrentReplayState{builtNotes, "draft", true})
			v.wantMoveEdge("A.md", "[A](/A.md)")
			v.run("move", "--from", "A.md", "--to", "Moved.md")
			v.want(concurrentReplayState{[]string{"Extra.md", "Moved.md", "Ref.md"}, "draft", false})
			v.wantBody("Ref.md", "[A](/Moved.md)\n")
			v.wantMissing("A.md")
			v.wantBody("Moved.md", "---\nstatus: draft\n---\nA\n")
			v.wantMoveEdge("Moved.md", "[A](/Moved.md)")
		})
	}
	mentionArgs := []string{"--file", "Topic.md", "--relations", "incoming", "--where", "status=ready"}
	t.Run("mentions-mixes-revisions", func(t *testing.T) {
		v := newConcurrentReplayVault(t)
		v.write("Topic.md", "Topic\n")
		v.write("Ref.md", "---\nstatus: draft\n---\nTopic\n")
		v.run("build")
		v.write("Ref.md", "---\nstatus: ready\n---\nTopic\n\n[[Topic]]\n")
		wantIncoming(t, v.run("mentions", mentionArgs...))
		reader := v.pause("mentions-linked", "mentions", mentionArgs...)
		writer := v.pause("update-commit", "update", "--file", "Ref.md")
		writer.resume()
		v.waitForPendingCommit()
		wantIncoming(t, reader.finish("", replayProbe))
		writer.result("", "")
		wantIncoming(t, v.run("mentions", mentionArgs...))
	})
	t.Run("mentions-releases-index-before-scan", func(t *testing.T) {
		v := newConcurrentReplayVault(t)
		v.write("Topic.md", "Topic\n")
		v.write("Ref.md", "---\nstatus: ready\n---\nTopic\n")
		v.run("build")
		v.write("Ref.md", "---\nstatus: draft\n---\nTopic\n")
		args := append(append([]string{}, mentionArgs...), "--sort", "meta.status")
		reader := v.pause("mentions-before-scan", "mentions", args...)
		v.run("update", "--file", "Ref.md")
		wantIncoming(t, reader.finish("", ""), "Ref.md")
		wantIncoming(t, v.run("mentions", args...))
	})
	t.Run("status-releases-index-before-scan", func(t *testing.T) {
		v := newConcurrentReplayVault(t)
		v.write("A.md", "A\n")
		v.run("build")
		v.write("A.md", "A changed\n")
		changed := time.Unix(1_000_000_000, 0)
		if err := os.Chtimes(filepath.Join(v.root, "A.md"), changed, changed); err != nil {
			t.Fatal(err)
		}
		reader := v.pause("status-before-scan", "status")
		v.run("update", "--file", "A.md")
		wantModified := func(output []byte, paths ...string) {
			t.Helper()
			var result core.StatusResult
			if err := json.Unmarshal(output, &result); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(result.Modified, paths) || len(result.Untracked) != 0 || len(result.Deleted) != 0 {
				t.Fatalf("status returned %s, want modified paths %v", output, paths)
			}
			t.Logf("status modified paths=%v", result.Modified)
		}
		wantModified(reader.finish("", ""), "A.md")
		wantModified(v.run("status"))
	})
	t.Run("reader-across-rename", func(t *testing.T) {
		v := newConcurrentReplayVault(t)
		v.write("Topic.md", "Topic\n")
		v.write("Ref.md", "---\nstatus: ready\n---\nTopic\n")
		v.run("build")
		v.write("Ref.md", "---\nstatus: draft\n---\nTopic\n")
		publish := v.pause("before-rename", "build")
		wantIncoming(t, v.run("mentions", mentionArgs...), "Ref.md")
		finish := v.pause("mentions-linked", "mentions", mentionArgs...)
		publish.finish("", "")
		wantIncoming(t, v.run("mentions", mentionArgs...))
		v.run("update", "--file", "Ref.md")
		wantIncoming(t, finish.finish("", replayProbe), "Ref.md")
	})
	t.Run("older-build-publishes-last", func(t *testing.T) {
		v := newConcurrentReplayVault(t)
		v.setup("Ref\n")
		finish := v.pause("before-rename", "build")
		v.editNote()
		v.runExpecting(v.lockError(), "build")
		v.runExpecting(v.lockError(), "build", "--full")
		v.want(concurrentReplayState{initialNotes, "draft", true})
		finish.finish("", "")
		v.want(concurrentReplayState{builtNotes, "draft", true})
		v.run("build")
		v.want(concurrentReplayState{builtNotes, "ready", true})
	})
	for _, recovery := range []string{"build", "migrate"} {
		t.Run("killed-writer-"+recovery, func(t *testing.T) {
			v := newConcurrentReplayVault(t)
			canonical, err := filepath.EvalSymlinks(v.root)
			if err != nil {
				t.Fatal(err)
			}
			v.db = filepath.Join(v.cache, "mdhop", "vaults", fmt.Sprintf("%x", sha256.Sum256([]byte(canonical))), "index.sqlite")
			v.write("Stable.md", "Stable\n")
			v.setup("[A](/A.md)\n")
			pending := v.pause("move-after-disk", "move", "--from", "A.md", "--to", "Moved.md")
			recordPath := v.db + ".mutation.json"
			record := mustReadFile(t, recordPath)
			index := mustReadFile(t, v.db)
			lockPath := v.db + ".lock"
			lock, err := os.Stat(lockPath)
			if err != nil {
				t.Fatal(err)
			}

			v.run("inspect", "--file", "Stable.md")
			v.run("move", "--from", "Stable.md", "--to-template", "planned/{basename}", "--dry-run")
			v.run("move", "--from", "Stable.md", "--to", "planned/Stable.md", "--dry-run")
			v.run("convert", "--to", "markdown", "--dry-run")
			v.write("mdhop.toml", "[invalid")
			v.write("mdhop.yaml", "{}\n")
			for _, args := range [][]string{
				{"build"}, {"build", "--full"}, {"migrate"}, {"update"}, {"delete"}, {"add"}, {"disambiguate"}, {"set"},
				{"convert", "--to", "markdown"}, {"repair"}, {"simplify"}, {"disambiguate", "--name", "Stable", "--scan"},
				{"move", "--from", "A.md", "--to", "Other.md"},
				{"move", "--from", "missing/", "--to", "Other/"},
				{"move", "--from", "A.md", "--to-template", "other/{basename}"},
			} {
				v.runExpecting(v.lockError(), args[0], args[1:]...)
			}
			v.wantBody("mdhop.toml", "[invalid")
			v.wantBody("mdhop.yaml", "{}\n")
			v.wantBody("Ref.md", "[A](/Moved.md)\n")
			v.wantBody("Moved.md", "---\nstatus: draft\n---\nA\n")
			v.wantMissing("A.md")
			v.wantMissing("Other.md")
			if !bytes.Equal(record, mustReadFile(t, recordPath)) || !bytes.Equal(index, mustReadFile(t, v.db)) {
				t.Fatal("refused writer changed the record or index")
			}

			pending.kill()
			v.runExpecting("interrupted mutation", "update", "--file", "A.md")
			out, stderr, cmd, err := v.execute(recovery)
			v.checkResult(cmd, out, stderr, err, "warning:", "")
			if !strings.Contains(stderr, "interrupted mutation") || !bytes.Equal(record, mustReadFile(t, recordPath)) ||
				!bytes.Equal(index, mustReadFile(t, v.db)) {
				t.Fatalf("failed %s did not report and retain the interruption: %q", recovery, stderr)
			}
			for _, file := range []string{"mdhop.toml", "mdhop.yaml"} {
				if err := os.Remove(filepath.Join(v.root, file)); err != nil {
					t.Fatal(err)
				}
			}
			out, stderr, cmd, err = v.execute(recovery)
			if err != nil || len(out) != 0 || !strings.Contains(stderr, "warning:") ||
				!strings.Contains(stderr, "interrupted mutation") || !strings.Contains(stderr, "Moved.md") {
				t.Fatalf("%v: exit %v, stdout=%q stderr=%q", cmd.Args, err, out, stderr)
			}
			assertPathAbsent(t, recordPath)
			after, err := os.Stat(lockPath)
			if err != nil || !os.SameFile(lock, after) {
				t.Fatalf("lock file replaced or removed: %v", err)
			}
			v.want(concurrentReplayState{[]string{"Extra.md", "Moved.md", "Ref.md", "Stable.md"}, "draft", recovery == "build"})
			v.wantMoveEdge("Moved.md", "[A](/Moved.md)")
			v.run("update", "--file", "Moved.md")
		})
	}
	t.Run("read-transaction-blocks-commit", func(t *testing.T) {
		for _, tc := range []struct {
			name, err, status string
			release           bool
		}{
			{name: "release", status: "ready", release: true},
			{name: "timeout", err: "SQLITE_BUSY", status: "draft"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				v := newConcurrentReplayVault(t)
				v.setup("Ref\n")
				v.editNote()
				reader := v.beginRead()
				defer reader.Rollback()
				v.wantStatus(reader, "draft")
				writer := v.pause("update-commit", "update", "--file", "A.md")
				start := time.Now()
				writer.resume()
				writer.wantWaiting(t)
				v.wantStatus(reader, "draft")
				if tc.release {
					lockStart := time.Now()
					v.runExpecting(v.lockError(), "update", "--file", "A.md")
					if elapsed := time.Since(lockStart); elapsed >= 2*time.Second {
						t.Fatalf("competing writer rejection took %s", elapsed)
					} else {
						t.Logf("competing writer rejected after %s", elapsed)
					}
					releaseRead(t, reader)
				}
				writer.result(tc.err, "")
				logSQLiteWait(t, start, tc.release)
				if !tc.release {
					v.wantStatus(reader, "draft")
					releaseRead(t, reader)
				}
				v.want(concurrentReplayState{initialNotes, tc.status, !tc.release})
				if !tc.release {
					v.run("update", "--file", "A.md")
					v.want(concurrentReplayState{initialNotes, "ready", false})
				}
			})
		}
	})
}

func (v concurrentReplayVault) beginRead() *sql.Tx {
	v.t.Helper()
	db := openTestDB(v.t, v.db)
	v.t.Cleanup(func() { db.Close() })
	tx, err := db.Begin()
	if err != nil {
		v.t.Fatal(err)
	}
	return tx
}

func (v concurrentReplayVault) wantStatus(tx *sql.Tx, want string) {
	v.t.Helper()
	var status string
	if err := tx.QueryRow("SELECT value FROM meta WHERE key='status'").Scan(&status); err != nil || status != want {
		v.t.Fatalf("status in read transaction: %q, %v, want %q", status, err, want)
	}
}

func releaseRead(t *testing.T, tx *sql.Tx) {
	t.Helper()
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
}

func (c pausedReplayCommand) wantWaiting(t *testing.T) {
	t.Helper()
	select {
	case <-c.done:
		c.result("", "")
		t.Fatal("command completed while another connection held a lock")
	case <-time.After(250 * time.Millisecond):
	}
}

func (v concurrentReplayVault) waitForPendingCommit() {
	v.t.Helper()
	probe := openTestDB(v.t, v.db)
	defer probe.Close()
	if _, err := probe.Exec("PRAGMA busy_timeout=0"); err != nil {
		v.t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		var status string
		err := probe.QueryRow("SELECT value FROM meta WHERE key='status'").Scan(&status)
		var sqliteErr *sqlite.Error
		if errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_BUSY {
			return
		}
		if err != nil || time.Now().After(deadline) {
			v.t.Fatalf("expected writer to block a new reader while waiting to commit, got status %q, err %v", status, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func logSQLiteWait(t *testing.T, start time.Time, released bool) {
	t.Helper()
	elapsed := time.Since(start)
	t.Logf("SQLite operation completed after %s (released before timeout: %t)", elapsed, released)
	if released && elapsed >= 5*time.Second {
		t.Fatalf("operation did not finish within the busy timeout: %s", elapsed)
	}
	if !released && (elapsed < 5*time.Second || elapsed >= 8*time.Second) {
		t.Fatalf("SQLite timeout took %s, want about 5s", elapsed)
	}
}

func TestReplayPendingWriter(t *testing.T) {
	t.Parallel()
	for _, release := range []bool{true, false} {
		name := "timeout"
		if release {
			name = "release"
		}
		t.Run(name, func(t *testing.T) {
			v := newConcurrentReplayVault(t)
			v.setup("Ref\n")
			reader := v.beginRead()
			defer reader.Rollback()
			v.wantStatus(reader, "draft")

			writer := openTestDB(t, v.db)
			defer writer.Close()
			for _, query := range []string{"PRAGMA busy_timeout=15000", "BEGIN IMMEDIATE", "UPDATE meta SET value='ready' WHERE key='status'"} {
				if _, err := writer.Exec(query); err != nil {
					t.Fatal(err)
				}
			}
			committed := make(chan error, 1)
			go func() {
				defer close(committed)
				_, err := writer.Exec("COMMIT")
				committed <- err
			}()
			defer func() {
				_ = reader.Rollback()
				<-committed
			}()
			v.waitForPendingCommit()
			v.wantStatus(reader, "draft")

			newReader := v.pause("index-version", "inspect", "--file", "A.md")
			start := time.Now()
			newReader.resume()
			if release {
				newReader.wantWaiting(t)
				releaseRead(t, reader)
				wantInspectedStatus(t, newReader.result("", ""), "ready")
			} else {
				newReader.result("SQLITE_BUSY", "")
			}
			logSQLiteWait(t, start, release)
			if !release {
				v.wantStatus(reader, "draft")
				releaseRead(t, reader)
			}
			if err := <-committed; err != nil {
				t.Fatal(err)
			}
			wantInspectedStatus(t, v.run("inspect", "--file", "A.md"), "ready")
		})
	}
}

func wantInspectedStatus(t *testing.T, out []byte, want string) {
	t.Helper()
	var result struct{ Meta map[string][]string }
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatal(err)
	}
	if got := result.Meta["status"]; !reflect.DeepEqual(got, []string{want}) {
		t.Fatalf("indexed status = %v, want %s", got, want)
	}
	t.Logf("indexed status from CLI = %s", want)
}

func wantIncoming(t *testing.T, output []byte, paths ...string) {
	t.Helper()
	var value struct {
		Total    struct{ Incoming int }
		Incoming []struct{ Path string }
	}
	if err := json.Unmarshal(output, &value); err != nil {
		t.Fatal(err)
	}
	var actual []string
	for _, mention := range value.Incoming {
		actual = append(actual, mention.Path)
	}
	if value.Total.Incoming != len(paths) || !reflect.DeepEqual(actual, paths) {
		t.Fatalf("mentions returned %s, want paths %v", output, paths)
	}
	t.Logf("mentions total=%d paths=%v", value.Total.Incoming, actual)
}

func openTestDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	params := url.Values{"_pragma": {"busy_timeout(5000)"}}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: params.Encode()}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func assertPathAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s should be absent, got %v", path, err)
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestReplayInterruptedIndexPublication(t *testing.T) {
	t.Parallel()
	const originalRef = "[A](/A.md)\n"
	const movedRef = "[A](/Moved.md)\n"
	const note = "---\nstatus: draft\n---\nA\n"
	for _, operation := range []string{"mutation-commit", "build-publication"} {
		t.Run(operation, func(t *testing.T) {
			v := newConcurrentReplayVault(t)
			v.setup(originalRef)
			v.wantMoveEdge("A.md", "[A](/A.md)")
			recordPath := v.db + ".mutation.json"
			assertPathAbsent(t, recordPath)

			moveArgs := []string{"--from", "A.md", "--to", "Moved.md"}
			published := concurrentReplayState{[]string{"Moved.md", "Ref.md"}, "draft", false}
			var pending pausedReplayCommand
			if operation == "mutation-commit" {
				pending = v.pause("mutation-after-commit", "move", moveArgs...)
			} else {
				v.pause("move-after-disk", "move", moveArgs...).kill()
				v.wantMoveEdge("A.md", "[A](/A.md)")
				previousRecord := mustReadFile(t, recordPath)
				pending = v.pause("build-after-publish", "build")
				if !bytes.Equal(previousRecord, mustReadFile(t, recordPath)) {
					t.Fatal("publishing the rebuilt index changed the interruption record")
				}
				published = concurrentReplayState{[]string{"Extra.md", "Moved.md", "Ref.md"}, "draft", true}
			}

			v.want(published)
			v.wantMoveEdge("Moved.md", "[A](/Moved.md)")
			recordBytes := mustReadFile(t, recordPath)
			var record core.InterruptedMutation
			if err := json.Unmarshal(recordBytes, &record); err != nil || record.Op != "move" ||
				!slices.Equal(record.Files, []string{"A.md", "Moved.md", "Ref.md"}) {
				t.Fatalf("interruption record = %s, parse error: %v", recordBytes, err)
			}
			indexBytes := mustReadFile(t, v.db)
			pending.kill()

			v.runExpecting("interrupted mutation", "move", "--from", "Moved.md", "--to", "Other.md")
			if !bytes.Equal(recordBytes, mustReadFile(t, recordPath)) || !bytes.Equal(indexBytes, mustReadFile(t, v.db)) {
				t.Fatal("the killed writer or refused rewrite changed the published index or record")
			}
			v.wantMissing("A.md")
			v.wantMissing("Other.md")
			v.wantBody("Moved.md", note)
			v.wantBody("Ref.md", movedRef)
			v.wantBody("Extra.md", "Extra\n")

			v.write("Recovered.md", "Visible after recovery\n")
			out, stderr, cmd, err := v.execute("build")
			if err != nil || len(out) != 0 || !strings.Contains(stderr, "warning:") ||
				!strings.Contains(stderr, "interrupted mutation") || !strings.Contains(stderr, "Moved.md") {
				t.Fatalf("%v: exit %v, stdout=%q stderr=%q", cmd.Args, err, out, stderr)
			}
			t.Logf("recovery stderr=%q", stderr)
			assertPathAbsent(t, recordPath)
			v.want(concurrentReplayState{[]string{"Extra.md", "Moved.md", "Recovered.md", "Ref.md"}, "draft", true})
			v.wantMoveEdge("Moved.md", "[A](/Moved.md)")
			v.wantBody("Moved.md", note)
			v.wantBody("Ref.md", movedRef)
		})
	}
}

func TestReplayInterruptedDirectoryMoveRecordsArguments(t *testing.T) {
	t.Parallel()
	v := newConcurrentReplayVault(t)
	if err := os.Mkdir(filepath.Join(v.root, "old"), 0o700); err != nil {
		t.Fatal(err)
	}
	v.write("old/A.md", "A\n")
	v.run("build")
	v.pause("move-after-disk", "move", "--from", "old/", "--to", "new/").kill()

	var record core.InterruptedMutation
	if err := json.Unmarshal(mustReadFile(t, v.db+".mutation.json"), &record); err != nil {
		t.Fatalf("parse interruption record: %v", err)
	}
	if record.Op != "move" {
		t.Fatalf("interruption operation = %q, want move", record.Op)
	}
	var args core.MoveDirOptions
	if err := json.Unmarshal(record.Args, &args); err != nil {
		t.Fatalf("parse interruption arguments: %v", err)
	}
	want := core.MoveDirOptions{FromDir: "old", ToDir: "new/"}
	if args != want {
		t.Fatalf("interruption arguments = %+v, want %+v", args, want)
	}
}

func TestReplayRecoveryBuildRecordRemovalFailure(t *testing.T) {
	t.Parallel()
	v := newConcurrentReplayVault(t)
	v.setup("[A](/A.md)\n")
	v.pause("move-after-disk", "move", "--from", "A.md", "--to", "Moved.md").kill()
	v.want(concurrentReplayState{[]string{"A.md", "Ref.md"}, "draft", true})
	v.wantMoveEdge("A.md", "[A](/A.md)")
	recordPath := v.db + ".mutation.json"
	record := mustReadFile(t, recordPath)

	indexDir := filepath.Dir(v.db)
	probe := filepath.Join(indexDir, "permission-probe")
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	pending := v.pause("build-after-publish", "build")
	if err := os.Chmod(indexDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(indexDir, 0o700); err != nil {
			t.Error(err)
		}
	})
	if err := os.Remove(probe); err == nil {
		t.Skip("test credentials can remove files from the read-only directory")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	pending.finish("index published at "+v.db+": remove mutation record:", "")

	v.want(concurrentReplayState{[]string{"Extra.md", "Moved.md", "Ref.md"}, "draft", true})
	v.wantMoveEdge("Moved.md", "[A](/Moved.md)")
	if got := mustReadFile(t, recordPath); !bytes.Equal(record, got) {
		t.Fatalf("interruption record = %q, want %q", got, record)
	}
}

func TestSetReplacementRequirements(t *testing.T) {
	const permission = "write permission on the target's parent directory"
	t.Run("help", func(t *testing.T) {
		v := newConcurrentReplayVault(t)
		out, stderr, cmd, err := v.execute("set", "--help")
		if err != nil || len(out) != 0 || !strings.Contains(stderr, permission) ||
			!strings.Contains(stderr, "Files with multiple hard links are rejected") {
			t.Fatalf("%v: exit %v, stdout=%q stderr=%q", cmd.Args, err, out, stderr)
		}
	})
	for _, tc := range []struct {
		name, errorPath string
		colocated       bool
		missingLock     bool
	}{
		{name: "parent-directory", errorPath: ".mdhop-set-"},
		{name: "parent-directory-with-index", colocated: true, errorPath: "index.sqlite.mutation.json.tmp-"},
		{name: "parent-directory-with-index-no-lock", colocated: true, missingLock: true, errorPath: ".mdhop-lock-check-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newConcurrentReplayVault(t)
			if tc.colocated && !tc.missingLock {
				v.db = filepath.Join(v.root, "index.sqlite")
			}
			const body = "---\nstatus: draft\n---\nA\n"
			v.write("A.md", body)
			v.run("build")
			if tc.missingLock {
				v = v.copyIndexIntoVault()
			}
			before := mustReadFile(t, v.db)
			beforeEntries, err := os.ReadDir(v.root)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(v.root, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Chmod(v.root, 0o700); err != nil {
					t.Error(err)
				}
			})
			probe, err := os.CreateTemp(v.root, "permission-probe-*")
			if err == nil {
				probe.Close()
				os.Remove(probe.Name())
				t.Skip("test credentials can write to the read-only directory")
			}
			if !errors.Is(err, os.ErrPermission) {
				t.Fatal(err)
			}
			out, stderr, cmd, err := v.execute("set", "--file", "A.md", "--key", "status", "--value", "ready")
			v.checkResult(cmd, out, stderr, err, permission, "")
			if !strings.Contains(stderr, "permission denied") || !strings.Contains(stderr, tc.errorPath) {
				t.Fatalf("set did not report the original permission error: %s", stderr)
			}
			v.wantBody("A.md", body)
			if !bytes.Equal(before, mustReadFile(t, v.db)) {
				t.Fatal("set with an unwritable parent directory changed the index")
			}
			assertPathAbsent(t, v.db+".mutation.json")
			entries, err := os.ReadDir(v.root)
			if err != nil || !slices.EqualFunc(beforeEntries, entries, func(a, b os.DirEntry) bool { return a.Name() == b.Name() }) {
				t.Fatalf("vault after failed set contains %v, want %v, read error %v", entries, beforeEntries, err)
			}
		})
	}
}

func (v concurrentReplayVault) copyIndexIntoVault() concurrentReplayVault {
	v.t.Helper()
	index := mustReadFile(v.t, v.db)
	v.db = filepath.Join(v.root, "index.sqlite")
	if err := os.WriteFile(v.db, index, 0o600); err != nil {
		v.t.Fatal(err)
	}
	assertPathAbsent(v.t, v.db+".lock")
	return v
}

func TestSetHardlinkRejectionDoesNotCreateIndexLock(t *testing.T) {
	v := newConcurrentReplayVault(t)
	const body = "---\nstatus: draft\n---\nA\n"
	v.write("A.md", body)
	path := filepath.Join(v.root, "A.md")
	alias := filepath.Join(v.root, "Alias.md")
	if err := os.Link(path, alias); err != nil {
		t.Fatal(err)
	}
	v.run("build")
	v = v.copyIndexIntoVault()
	before := mustReadFile(t, v.db)
	want, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	beforeEntries, err := os.ReadDir(v.root)
	if err != nil {
		t.Fatal(err)
	}
	v.runExpecting("multiple hard links", "set", "--file", "A.md", "--key", "status", "--value", "ready")
	for _, name := range []string{"A.md", "Alias.md"} {
		v.wantBody(name, body)
		info, err := os.Stat(filepath.Join(v.root, name))
		if err != nil || !os.SameFile(want, info) {
			t.Fatalf("hard link %s changed identity: %v", name, err)
		}
	}
	if !bytes.Equal(before, mustReadFile(t, v.db)) {
		t.Fatal("rejected set changed the index")
	}
	entries, err := os.ReadDir(v.root)
	if err != nil || !slices.EqualFunc(beforeEntries, entries, func(a, b os.DirEntry) bool { return a.Name() == b.Name() }) {
		t.Fatalf("vault after rejected set contains %v, want %v, read error %v", entries, beforeEntries, err)
	}
}
