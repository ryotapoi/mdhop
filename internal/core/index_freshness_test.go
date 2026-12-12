package core

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestIndexedFileFreshness(t *testing.T) {
	stamp := time.Unix(1700000000, 100000000)
	for _, tc := range []struct {
		name    string
		content string
		stamp   time.Time
		head    string
	}{
		{"same second link replacement", "[[F]] of [[E]]\n", stamp.Add(100 * time.Millisecond), "F of E"},
		{"mtime unchanged size changed", "[[E]] [[E]] longer\n", stamp, "E E longer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			writeVaultFile(t, vault, "E.md", "")
			writeVaultFile(t, vault, "F.md", "")
			writeVaultFile(t, vault, "X.md", "[[E]]\n")
			writeVaultFile(t, vault, "A.md", "[[E]] of [[E]]\n")
			path := filepath.Join(vault, "A.md")
			if err := os.Chtimes(path, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			buildForQuery(t, vault)

			contextLines, headLines := 0, 1
			backlinks := QueryOptions{Relations: []string{FieldQueryBacklinks}, IncludeSnippet: &contextLines, IncludeHeadLines: &headLines, IncludeLocation: true}
			twoHop := QueryOptions{Relations: []string{FieldQueryTwoHop}, IncludeSnippet: &contextLines}
			for _, check := range []struct {
				entry string
				opts  QueryOptions
			}{{"E.md", backlinks}, {"X.md", twoHop}} {
				if _, err := Query(vault, EntrySpec{File: check.entry}, check.opts); err != nil {
					t.Fatalf("query unchanged %s: %v", check.entry, err)
				}
			}
			assertBacklinkAndTwoHopLocation(t, vault, "A.md", "E.md", "[[E]]", loc(1, 1, 1, 6))

			writeVaultFile(t, vault, "A.md", tc.content)
			if err := os.Chtimes(path, tc.stamp, tc.stamp); err != nil {
				t.Fatal(err)
			}
			status, err := Status(vault)
			if err != nil || !slices.Equal(status.Modified, []string{"A.md"}) {
				t.Errorf("status = %+v, error = %v, want A.md modified", status, err)
			}
			headOnly := QueryOptions{Relations: backlinks.Relations, IncludeHeadLines: &headLines, IncludeLocation: true}
			result, err := Query(vault, EntrySpec{File: "E.md"}, headOnly)
			if err != nil {
				t.Fatal(err)
			}
			node := previewNode(t, result.Backlinks, "A.md")
			if node.Head == nil || *node.Head != tc.head {
				t.Errorf("head = %v, want %q", node.Head, tc.head)
			}
			assertLocation(t, node, "[[E]]", nil)
			for _, check := range []struct {
				entry string
				opts  QueryOptions
			}{
				{"E.md", backlinks},
				{"E.md", QueryOptions{Relations: backlinks.Relations, IncludeSnippet: &contextLines}},
				{"X.md", twoHop},
			} {
				if result, err := Query(vault, EntrySpec{File: check.entry}, check.opts); result != nil || !errors.Is(err, ErrSourceStale) {
					t.Errorf("query edited %s returned %+v, %v, want stale", check.entry, result, err)
				}
			}
			assertBacklinkAndTwoHopLocation(t, vault, "A.md", "E.md", "[[E]]", nil)
		})
	}
}

func TestIndexedFileFreshnessAfterMutation(t *testing.T) {
	stamp := time.Unix(1700000000, 100000000)
	for _, operation := range []string{"update", "add", "set", "move"} {
		t.Run(operation, func(t *testing.T) {
			vault := t.TempDir()
			writeVaultFile(t, vault, "E.md", "")
			writeVaultFile(t, vault, "X.md", "[[E]]\n")
			writeVaultFile(t, vault, "Other.md", "before\n")
			otherPath := filepath.Join(vault, "Other.md")
			if err := os.Chtimes(otherPath, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			if operation != "add" {
				writeVaultFile(t, vault, "A.md", "[[E]] before\n")
				if err := os.Chtimes(filepath.Join(vault, "A.md"), stamp, stamp); err != nil {
					t.Fatal(err)
				}
			}
			buildForQuery(t, vault)
			// Leave a same-second external edit that the mutation does not process.
			if err := os.Chtimes(otherPath, stamp, stamp.Add(100*time.Millisecond)); err != nil {
				t.Fatal(err)
			}

			source := "A.md"
			linkLine := 1
			var err error
			switch operation {
			case "update":
				writeVaultFile(t, vault, source, "[[E]] after!\n")
				err = os.Chtimes(filepath.Join(vault, source), stamp, stamp.Add(100*time.Millisecond))
				if err != nil {
					t.Fatal(err)
				}
				_, err = runMutationWithoutOracle(t, "Other.md is deliberately changed outside the mutation to verify that its stale signature remains.", func() (*UpdateResult, error) { return Update(vault, UpdateOptions{Files: []string{source}}) })
			case "add":
				writeVaultFile(t, vault, source, "[[E]] after!\n")
				_, err = runMutationWithoutOracle(t, "Other.md is deliberately changed outside the mutation to verify that its stale signature remains.", func() (*AddResult, error) { return Add(vault, AddOptions{Files: []string{source}}) })
			case "set":
				_, err = runMutationWithoutOracle(t, "Other.md is deliberately changed outside the mutation to verify that its stale signature remains.", func() (*SetResult, error) { return Set(vault, SetOptions{File: source, Key: "title", Value: "after"}) })
				linkLine = 4
			case "move":
				source = "sub/A.md"
				_, err = runMutationWithoutOracle(t, "Other.md is deliberately changed outside the mutation to verify that its stale signature remains.", func() (*MoveResult, error) { return Move(vault, MoveOptions{From: "A.md", To: source}) })
			}
			if err != nil {
				t.Fatal(err)
			}
			status, err := Status(vault)
			if err != nil || !slices.Equal(status.Modified, []string{"Other.md"}) || len(status.Untracked) != 0 || len(status.Deleted) != 0 {
				t.Fatalf("status after %s = %+v, error = %v", operation, status, err)
			}
			assertBacklinkAndTwoHopLocation(t, vault, source, "E.md", "[[E]]", loc(linkLine, 1, linkLine, 6))
			contextLines := 0
			opts := QueryOptions{Relations: []string{FieldQueryBacklinks}, IncludeSnippet: &contextLines}
			if _, err := Query(vault, EntrySpec{File: "E.md"}, opts); err != nil {
				t.Fatalf("snippet immediately after mutation: %v", err)
			}
			path := filepath.Join(vault, source)
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			edited := time.Unix(info.ModTime().Unix(), (int64(info.ModTime().Nanosecond())+100000000)%1000000000)
			if err := os.Chtimes(path, edited, edited); err != nil {
				t.Fatal(err)
			}
			status, err = Status(vault)
			wantModified := []string{source, "Other.md"}
			slices.Sort(wantModified)
			if err != nil || !slices.Equal(status.Modified, wantModified) {
				t.Errorf("status after subsequent edit = %+v, error = %v", status, err)
			}
			if _, err := Query(vault, EntrySpec{File: "E.md"}, opts); !errors.Is(err, ErrSourceStale) {
				t.Errorf("snippet after subsequent edit: %v, want stale", err)
			}
			assertBacklinkAndTwoHopLocation(t, vault, source, "E.md", "[[E]]", nil)
		})
	}
}

func TestMoveAndSetRejectStaleSignatures(t *testing.T) {
	const source = "old/A.md"
	const destination = "new/A.md"
	const original = "# A\n"
	stamp := time.Unix(1700000000, 200000000)
	for _, operation := range []struct {
		name string
		run  func(string) error
	}{
		{"move", func(vault string) error {
			_, err := runMutationMove(t, vault, MoveOptions{From: source, To: destination})
			return err
		}},
		{"move dir", func(vault string) error {
			_, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "old", ToDir: "new"})
			return err
		}},
		{"move template", func(vault string) error {
			_, err := runMutationMoveTemplate(t, vault, MoveTemplateOptions{From: source, Template: "new/{basename}"})
			return err
		}},
		{"set", func(vault string) error {
			_, err := runMutationSet(t, vault, SetOptions{File: source, Key: "reviewed", Value: "done"})
			return err
		}},
	} {
		for _, edit := range []struct {
			name    string
			content string
			stamp   time.Time
		}{
			{"same second earlier mtime", "# B\n", stamp.Add(-100 * time.Millisecond)},
			{"same mtime different size", original + "[[Target]]\n", stamp},
		} {
			t.Run(operation.name+"/"+edit.name, func(t *testing.T) {
				vault := t.TempDir()
				writeVaultFile(t, vault, "Target.md", "")
				writeVaultFile(t, vault, source, original)
				path := filepath.Join(vault, source)
				if err := os.Chtimes(path, stamp, stamp); err != nil {
					t.Fatal(err)
				}
				buildStrictVault(t, vault)
				index := dbPath(vault)
				before := mustReadFile(t, index)

				writeVaultFile(t, vault, source, edit.content)
				if err := os.Chtimes(path, edit.stamp, edit.stamp); err != nil {
					t.Fatal(err)
				}
				if err := operation.run(vault); !errors.Is(err, ErrSourceStale) {
					t.Fatalf("error = %v, want ErrSourceStale", err)
				}
				if got := readVaultFile(t, vault, source); got != edit.content {
					t.Fatalf("source changed on rejection: %q", got)
				}
				assertPathAbsent(t, filepath.Join(vault, "new"))
				assertPathAbsent(t, index+mutationRecordSuffix)
				assertUnchangedRewriteIndex(t, index, before)
			})
		}
	}
}

func TestMoveFreshnessAfterRefreshingEditedFiles(t *testing.T) {
	vault := t.TempDir()
	stamp := time.Unix(1700000000, 100000000)
	files := map[string]string{
		"edited.png":    "before",
		"unchanged.png": "before",
		"A.md":          "[[F]]\n",
		"E.md":          "",
		"F.md":          "",
	}
	for path, content := range files {
		writeVaultFile(t, vault, path, content)
		if err := os.Chtimes(filepath.Join(vault, path), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	buildStrictVault(t, vault)
	edited := stamp.Add(100 * time.Millisecond)
	for path, content := range map[string]string{"edited.png": "after!", "A.md": "[[E]]\n"} {
		writeVaultFile(t, vault, path, content)
		if err := os.Chtimes(filepath.Join(vault, path), edited, edited); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runMutationMove(t, vault, MoveOptions{From: "edited.png", To: "sub/edited.png"}); !errors.Is(err, ErrSourceStale) {
		t.Fatalf("move edited asset: %v, want ErrSourceStale", err)
	}
	buildStrictVault(t, vault)
	for _, path := range []string{"edited.png", "unchanged.png", "A.md"} {
		if _, err := runMutationMove(t, vault, MoveOptions{From: path, To: "sub/" + path}); err != nil {
			t.Fatal(err)
		}
	}
	status, err := Status(vault)
	if err != nil || len(status.Modified) != 0 || len(status.Untracked) != 0 || len(status.Deleted) != 0 {
		t.Fatalf("status after moves = %+v, error = %v", status, err)
	}
	contextLines := 0
	opts := QueryOptions{Relations: []string{FieldQueryBacklinks}, IncludeSnippet: &contextLines, IncludeLocation: true}
	result, err := Query(vault, EntrySpec{File: "E.md"}, opts)
	if err != nil {
		t.Fatal(err)
	}
	note := previewNode(t, result.Backlinks, "sub/A.md")
	assertLocation(t, note, "[[E]]", loc(1, 1, 1, 6))
	if len(note.Snippet) != 1 || !slices.Equal(note.Snippet[0].Lines, []string{"[[E]]"}) {
		t.Errorf("snippet after moving edited note = %+v, want [[E]]", note.Snippet)
	}
}

func TestBuildRegeneratesIndexWithoutFileSignatures(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "A.md", "[[E]]\n")
	writeVaultFile(t, vault, "E.md", "")
	path := dbPath(vault)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, path)
	if _, err := db.Exec(`CREATE TABLE nodes (id INTEGER PRIMARY KEY, path TEXT, mtime INTEGER);
		INSERT INTO nodes (path, mtime) VALUES ('A.md', 1700000000);
		PRAGMA user_version=16`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := Status(vault); err == nil || !strings.Contains(err.Error(), "requires rebuild") {
		t.Fatalf("status before rebuild = %v", err)
	}
	if _, err := runMutationWithoutOracle(t, "The selected database has a deliberately incomplete legacy schema.", func() (*UpdateResult, error) { return Update(vault, UpdateOptions{Files: []string{"A.md"}}) }); err == nil || !strings.Contains(err.Error(), "requires rebuild") {
		t.Fatalf("update before rebuild = %v", err)
	}
	buildForQuery(t, vault)
	status, err := Status(vault)
	if err != nil || len(status.Untracked) != 0 || len(status.Modified) != 0 || len(status.Deleted) != 0 {
		t.Fatalf("status after rebuild = %+v, error = %v", status, err)
	}
}
