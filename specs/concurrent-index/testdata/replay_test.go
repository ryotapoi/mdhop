package core

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
)

const replayProbe = "journal_mode=delete busy_timeout=0"

type concurrentReplayVault struct {
	t                *testing.T
	binary, root, db string
}

func newConcurrentReplayVault(t *testing.T, binary string) concurrentReplayVault {
	t.Helper()
	work := t.TempDir()
	v := concurrentReplayVault{t: t, binary: binary, root: filepath.Join(work, "vault"), db: filepath.Join(work, "index.sqlite")}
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
	v.run("build")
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
	cmd := exec.CommandContext(ctx, v.binary, append(argv, args...)...)
	cmd.Env = append(os.Environ(), "MDHOP_CONCURRENT_INDEX_POINT="+point, "MDHOP_CONCURRENT_INDEX_BARRIER="+marker)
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
	finish func(wantError, probe string) []byte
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
	finish := func(wantError, probe string) []byte {
		v.t.Helper()
		if err := os.WriteFile(marker+".go", nil, 0o600); err != nil {
			v.t.Fatal(err)
		}
		<-done
		return v.checkResult(cmd, stdout.Bytes(), stderr.String(), childErr, wantError, probe)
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
	return pausedReplayCommand{finish: finish, kill: kill}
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
	// Exhausting rows releases the sole connection for these subsequent queries.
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

func TestReplayConcurrentIndex(t *testing.T) {
	binary := os.Getenv("MDHOP_CONCURRENT_INDEX_BINARY")
	if binary == "" {
		t.Fatal("run specs/concurrent-index/replay-current.sh")
	}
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
			v := newConcurrentReplayVault(t, binary)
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
			v := newConcurrentReplayVault(t, binary)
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
		v := newConcurrentReplayVault(t, binary)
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
			v := newConcurrentReplayVault(t, binary)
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
			v := newConcurrentReplayVault(t, binary)
			v.setup("[A](/A.md)\n")
			pending := v.pause(point, "build")
			v.runExpecting(v.lockError(), "move", "--from", "A.md", "--to", "Moved.md")
			v.want(concurrentReplayState{initialNotes, "draft", true})
			v.wantBody("Ref.md", "[A](/A.md)\n")
			v.wantBody("A.md", "---\nstatus: draft\n---\nA\n")
			v.wantMissing("Moved.md")
			assertPathAbsent(t, v.db+mutationRecordSuffix)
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
		v := newConcurrentReplayVault(t, binary)
		v.write("Topic.md", "Topic\n")
		v.write("Ref.md", "---\nstatus: draft\n---\nTopic\n")
		v.run("build")
		v.write("Ref.md", "---\nstatus: ready\n---\nTopic\n\n[[Topic]]\n")
		wantIncoming(t, v.run("mentions", mentionArgs...))
		finish := v.pause("mentions-linked", "mentions", mentionArgs...)
		v.run("update", "--file", "Ref.md")
		wantIncoming(t, finish.finish("", replayProbe), "Ref.md")
		wantIncoming(t, v.run("mentions", mentionArgs...))
	})
	t.Run("reader-across-rename", func(t *testing.T) {
		v := newConcurrentReplayVault(t, binary)
		v.write("Topic.md", "Topic\n")
		v.write("Ref.md", "---\nstatus: ready\n---\nTopic\n")
		v.run("build")
		v.write("Ref.md", "---\nstatus: draft\n---\nTopic\n")
		publish := v.pause("before-rename", "build")
		wantIncoming(t, v.run("mentions", mentionArgs...), "Ref.md")
		finish := v.pause("mentions-linked", "mentions", mentionArgs...)
		publish.finish("", "")
		wantIncoming(t, v.run("mentions", mentionArgs...))
		wantIncoming(t, finish.finish("", replayProbe), "Ref.md")
	})
	t.Run("older-build-publishes-last", func(t *testing.T) {
		v := newConcurrentReplayVault(t, binary)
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
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			v := newConcurrentReplayVault(t, binary)
			var err error
			if v.db, err = resolveDBPath(v.root); err != nil {
				t.Fatal(err)
			}
			v.write("Stable.md", "Stable\n")
			v.setup("[A](/A.md)\n")
			pending := v.pause("move-after-disk", "move", "--from", "A.md", "--to", "Moved.md")
			recordPath := v.db + mutationRecordSuffix
			record := mustReadFile(t, recordPath)
			index := mustReadFile(t, v.db)
			lockPath := v.db + indexLockSuffix
			lock, err := os.Stat(lockPath)
			if err != nil {
				t.Fatal(err)
			}

			v.run("inspect", "--file", "Stable.md")
			v.run("move", "--from", "Stable.md", "--to-template", "planned/{basename}", "--dry-run")
			v.run("disambiguate", "--name", "Stable", "--scan")
			v.write("mdhop.toml", "[invalid")
			v.write("mdhop.yaml", "{}\n")
			for _, args := range [][]string{
				{"build"}, {"build", "--full"}, {"migrate"}, {"update"}, {"delete"}, {"add"}, {"disambiguate"}, {"set"},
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
		v := newConcurrentReplayVault(t, binary)
		v.setup("Ref\n")
		v.editNote()
		db := openTestDB(t, v.db)
		defer db.Close()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		var status string
		if err := tx.QueryRow("SELECT value FROM meta WHERE key='status'").Scan(&status); err != nil || status != "draft" {
			t.Fatalf("initial read: %q, %v", status, err)
		}
		v.pause("update-commit", "update", "--file", "A.md").finish("SQLITE_BUSY", "")
		if err := tx.QueryRow("SELECT value FROM meta WHERE key='status'").Scan(&status); err != nil || status != "draft" {
			t.Fatalf("second read: %q, %v", status, err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		v.want(concurrentReplayState{initialNotes, "draft", true})
		v.run("update", "--file", "A.md")
		v.want(concurrentReplayState{initialNotes, "ready", false})
	})
}

// A busy handler with a longer timeout keeps the writer in COMMIT while
// a separate connection probes whether it can begin a read.
func TestReplayPendingWriter(t *testing.T) {
	binary := os.Getenv("MDHOP_CONCURRENT_INDEX_BINARY")
	v := newConcurrentReplayVault(t, binary)
	v.setup("Ref\n")

	reader := openTestDB(t, v.db)
	defer reader.Close()
	tx, err := reader.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	read := func(db interface{ QueryRow(string, ...any) *sql.Row }) (string, error) {
		var status string
		err := db.QueryRow("SELECT value FROM meta WHERE key='status'").Scan(&status)
		return status, err
	}
	if value, err := read(tx); err != nil || value != "draft" {
		t.Fatalf("first reader: %q, %v", value, err)
	}

	writer := openTestDB(t, v.db)
	defer writer.Close()
	for _, query := range []string{"PRAGMA busy_timeout=5000", "BEGIN IMMEDIATE", "UPDATE meta SET value='ready' WHERE key='status'"} {
		if _, err := writer.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	probe := openTestDB(t, v.db)
	defer probe.Close()
	if value, err := read(probe); err != nil || value != "draft" {
		t.Fatalf("new reader before COMMIT: %q, %v", value, err)
	}

	committed := make(chan error, 1)
	go func() {
		defer close(committed)
		_, err := writer.Exec("COMMIT")
		committed <- err
	}()
	defer func() {
		_ = tx.Rollback()
		<-committed
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, err := read(probe)
		var sqliteErr *sqlite.Error
		if errors.As(err, &sqliteErr) && sqliteErr.Code() == 5 {
			t.Logf("new reader while COMMIT waits: %v", err)
			break
		}
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("expected SQLITE_BUSY while COMMIT waits: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if value, err := read(tx); err != nil || value != "draft" {
		t.Fatalf("existing reader while COMMIT waits: %q, %v", value, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := <-committed; err != nil {
		t.Fatal(err)
	}
	if value, err := read(probe); err != nil || value != "ready" {
		t.Fatalf("new reader after COMMIT: %q, %v", value, err)
	}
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
