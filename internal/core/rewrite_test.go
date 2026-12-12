package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func assertRollbackFailureReported(t *testing.T, err error, primary, rollback string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected operation to fail")
	}
	for _, want := range []string{primary, "rollback failed", "could not restore", rollback, "mdhop build"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error missing %q:\n%s", want, err)
		}
	}
}

func TestApplyFileRewritesPreservesPermission(t *testing.T) {
	vault := t.TempDir()

	filePath := "source.md"
	fullPath := filepath.Join(vault, filePath)
	original := []byte("[[OldTarget]]\n")
	if err := os.WriteFile(fullPath, original, 0o640); err != nil {
		t.Fatal(err)
	}
	// Ensure permission is exactly 0o640 (not masked by umask).
	if err := os.Chmod(fullPath, 0o640); err != nil {
		t.Fatal(err)
	}

	rewrites := []rewriteEntry{{
		edgeID:     1,
		rawLink:    "[[OldTarget]]",
		linkType:   linkmodel.Wikilink,
		lineStart:  1,
		sourcePath: vaultpath.Normalize(filePath),
		sourceID:   100,
		newRawLink: "[[NewTarget]]",
	}}

	_, _, rollbackFailures, err := applyPreparedFileRewrites(mustPrepareFileRewrites(t, vault, rewrites))
	if err != nil {
		t.Fatalf("applyPreparedFileRewrites: %v", err)
	}
	if len(rollbackFailures) != 0 {
		t.Fatalf("unexpected rollback failures: %#v", rollbackFailures)
	}

	content, err := os.ReadFile(fullPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "[[NewTarget]]\n" {
		t.Errorf("content = %q, want %q", string(content), "[[NewTarget]]\n")
	}

	info, err := os.Stat(fullPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o640 {
		t.Errorf("perm = %o, want %o", perm, 0o640)
	}
}

func TestApplyFileRewritesRollbackFailuresHaveDeterministicPathOrder(t *testing.T) {
	vault := t.TempDir()
	var rewrites []rewriteEntry
	for i, path := range []string{"Two.md", "Three.md", "One.md"} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte("[[Old]]\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		rewrites = append(rewrites, rewriteEntry{
			rawLink:    "[[Old]]",
			linkType:   linkmodel.Wikilink,
			lineStart:  1,
			sourcePath: vaultpath.Normalize(path),
			sourceID:   int64(i + 1),
			newRawLink: "[[New]]",
		})
	}

	oldRewriteWriteFile := mutation.TestHooks.Write
	writeCalls := 0
	primaryErr := errors.New("primary rewrite blocked")
	mutation.TestHooks.Write = func(diskPath disk.Path, data []byte, perm os.FileMode) error {
		writeCalls++
		if writeCalls == 3 {
			if err := oldRewriteWriteFile(diskPath, data, perm); err != nil {
				return err
			}
			return primaryErr
		}
		return oldRewriteWriteFile(diskPath, data, perm)
	}
	t.Cleanup(func() { mutation.TestHooks.Write = oldRewriteWriteFile })

	oldRollbackWriteFile := mutation.TestHooks.Restore
	mutation.TestHooks.Restore = func(diskPath disk.Path, _ []byte, _ os.FileMode) error {
		path := string(diskPath)
		return fmt.Errorf("restore blocked for %s", filepath.Base(path))
	}
	t.Cleanup(func() { mutation.TestHooks.Restore = oldRollbackWriteFile })

	_, _, failures, err := applyPreparedFileRewrites(mustPrepareFileRewrites(t, vault, rewrites))
	if err == nil || !strings.Contains(err.Error(), "primary rewrite blocked") {
		t.Fatalf("primary error = %v", err)
	}
	if len(failures) != 3 {
		t.Fatalf("rollback failures = %#v, want 3", failures)
	}
	if failures[0].Path != "Two.md" || failures[1].Path != "Three.md" || failures[2].Path != "One.md" {
		t.Fatalf("rollback failure paths = [%s, %s, %s], want [Two.md, Three.md, One.md]", failures[0].Path, failures[1].Path, failures[2].Path)
	}

	wrappedErr := mutation.WrapRollbackFailures(err, failures)
	if !errors.Is(wrappedErr, primaryErr) {
		t.Fatalf("wrapped error does not retain primary error: %v", wrappedErr)
	}
	wrapped := wrappedErr.Error()
	oneIndex := strings.Index(wrapped, "could not restore One.md")
	threeIndex := strings.Index(wrapped, "could not restore Three.md")
	twoIndex := strings.Index(wrapped, "could not restore Two.md")
	if oneIndex < 0 || threeIndex < 0 || twoIndex < 0 || twoIndex >= threeIndex || threeIndex >= oneIndex {
		t.Fatalf("rollback detail order is not deterministic:\n%s", wrapped)
	}
}

func TestApplyFileRewritesRestoresCurrentFileAfterPartialWriteError(t *testing.T) {
	vault := t.TempDir()
	filePath := "Source.md"
	fullPath := filepath.Join(vault, filePath)
	original := []byte("[[Old]]\n")
	if err := os.WriteFile(fullPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(fullPath, 0o600); err != nil {
		t.Fatal(err)
	}

	originalMtime := setRollbackTestMtime(t, fullPath)

	primaryErr := errors.New("partial rewrite blocked")
	oldRewriteWriteFile := mutation.TestHooks.Write
	mutation.TestHooks.Write = func(diskPath disk.Path, data []byte, perm os.FileMode) error {
		if err := oldRewriteWriteFile(diskPath, data, perm); err != nil {
			return err
		}
		return primaryErr
	}
	t.Cleanup(func() { mutation.TestHooks.Write = oldRewriteWriteFile })

	_, _, failures, err := applyPreparedFileRewrites(mustPrepareFileRewrites(t, vault, []rewriteEntry{{
		edgeID: 1, rawLink: "[[Old]]", linkType: linkmodel.Wikilink, lineStart: 1,
		sourcePath: vaultpath.Normalize(filePath), sourceID: 1, newRawLink: "[[New]]",
	}}))
	if !errors.Is(err, primaryErr) {
		t.Fatalf("error = %v, want primary error", err)
	}
	if len(failures) != 0 {
		t.Fatalf("rollback failures = %#v, want none", failures)
	}
	if got := mustReadFile(t, fullPath); string(got) != string(original) {
		t.Fatalf("content after rollback = %q, want %q", got, original)
	}
	info, statErr := os.Stat(fullPath)
	if statErr != nil {
		t.Fatal(statErr)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("permission after rollback = %o, want %o", got, 0o600)
	}
	if !info.ModTime().Equal(originalMtime) {
		t.Fatalf("mtime after rollback = %v, want %v", info.ModTime(), originalMtime)
	}
}

func TestApplyFileRewritesKeepsUnverifiedPartialWrite(t *testing.T) {
	vault := t.TempDir()
	var rewrites []rewriteEntry
	for _, path := range []string{"First.md", "Second.md"} {
		buildTestWrite(t, vault, path, "[[Old]]\n")
		rewrites = append(rewrites, rewriteEntry{sourcePath: vaultpath.Normalize(path), rawLink: "[[Old]]", newRawLink: "[[New]]", linkType: linkmodel.Wikilink, lineStart: 1})
	}
	primaryErr := errors.New("partial write failed")
	normalWrite := mutation.TestHooks.Write
	t.Cleanup(func() { mutation.TestHooks.Write = normalWrite })
	const partial = "[[Ne"
	mutation.TestHooks.Write = func(diskPath disk.Path, content []byte, perm os.FileMode) error {
		path := string(diskPath)
		if filepath.Base(path) == "First.md" {
			return normalWrite(diskPath, content, perm)
		}
		if err := os.WriteFile(path, []byte(partial), perm); err != nil {
			t.Fatal(err)
		}
		return primaryErr
	}

	_, _, failures, err := applyPreparedFileRewrites(mustPrepareFileRewrites(t, vault, rewrites))
	if !errors.Is(err, primaryErr) || len(failures) != 1 || failures[0].Path != "Second.md" {
		t.Fatalf("write error = %v, rollback failures = %+v", err, failures)
	}
	if got := readVaultFile(t, vault, "Second.md"); got != partial {
		t.Fatalf("partial body after rollback = %q", got)
	}
	if got := readVaultFile(t, vault, "First.md"); got != "[[New]]\n" {
		t.Fatalf("rollback continued past the conflict: %q", got)
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func TestReplaceOutsideInlineCodeEscapedBackticks(t *testing.T) {
	for _, tt := range []struct {
		name string
		line string
		want string
	}{
		{"no backslash", "`[[A]]` [[A]]", "`[[A]]` [[B]]"},
		{"one backslash", "\\`[[A]]", "\\`[[B]]"},
		{"two backslashes", "\\\\`[[A]]` [[A]]", "\\\\`[[A]]` [[B]]"},
		{"three backslashes", "\\\\\\`[[A]]", "\\\\\\`[[B]]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			re := rewriteEntry{rawLink: "[[A]]", newRawLink: "[[B]]", linkType: linkmodel.Wikilink, lineStart: 1}
			got, err := rewriteContentCandidate([]byte(tt.line), []rewriteEntry{re}, linkmodel.WikilinkStrict)
			if err != nil || string(got.content) != tt.want {
				t.Errorf("got %q, %v; want %q", got.content, err, tt.want)
			}
		})
	}
}

func TestReplaceOutsideInlineCodeDelimiterRuns(t *testing.T) {
	const old, new = "[[LINK]]", "[[NEW]]"
	for _, code := range []string{
		"`[[LINK]]`", "``[[LINK]]``", "```[[LINK]] ` [[LINK]] `` [[LINK]]```",
		"``[[LINK]] ` [[LINK]] ``` [[LINK]]``", "``[[LINK]] ` [[LINK]]",
	} {
		t.Run(code, func(t *testing.T) {
			line, want := old+" "+code, new+" "+code
			re := rewriteEntry{rawLink: old, newRawLink: new, linkType: linkmodel.Wikilink, lineStart: 1}
			rewrites := []rewriteEntry{re}
			if code[len(code)-1] == '`' {
				line += " " + old
				want += " " + new
				rewrites = append(rewrites, re)
			}
			got, err := rewriteContentCandidate([]byte(line), rewrites, linkmodel.WikilinkStrict)
			if err != nil || string(got.content) != want {
				t.Errorf("got %q, %v; want %q", got.content, err, want)
			}
		})
	}
}

// setRollbackTestMtime uses an old timestamp so a fresh rollback write cannot
// accidentally satisfy the stale check's second precision.
func setRollbackTestMtime(t *testing.T, path string) time.Time {
	t.Helper()
	old := time.Unix(1234567890, 123456789)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime()
}

func TestRollbackReportsMtimeRestoreFailure(t *testing.T) {
	vault := t.TempDir()
	full := filepath.Join(vault, "Source.md")
	if err := os.WriteFile(full, []byte("[[Old]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setRollbackTestMtime(t, full)
	primary := errors.New("primary rewrite blocked")
	oldRestore := mutation.TestHooks.Restore
	mutation.TestHooks.Restore = func(diskPath disk.Path, data []byte, perm os.FileMode) error {
		path := string(diskPath)
		if err := oldRestore(diskPath, data, perm); err != nil {
			return err
		}
		// The write succeeds, but the subsequent timestamp restore cannot.
		return os.Remove(path)
	}
	t.Cleanup(func() { mutation.TestHooks.Restore = oldRestore })
	oldWrite := mutation.TestHooks.Write
	mutation.TestHooks.Write = func(diskPath disk.Path, data []byte, perm os.FileMode) error {
		if err := oldWrite(diskPath, data, perm); err != nil {
			return err
		}
		return primary
	}
	t.Cleanup(func() { mutation.TestHooks.Write = oldWrite })
	_, _, failures, err := applyPreparedFileRewrites(mustPrepareFileRewrites(t, vault, []rewriteEntry{{sourcePath: vaultpath.Normalize("Source.md"), rawLink: "[[Old]]", newRawLink: "[[New]]", linkType: linkmodel.Wikilink, lineStart: 1}}))
	if len(failures) != 1 || !os.IsNotExist(failures[0].Err) {
		t.Fatalf("mtime failures = %#v", failures)
	}
	wrapped := mutation.WrapRollbackFailures(err, failures)
	if !errors.Is(wrapped, primary) {
		t.Fatalf("lost primary error: %v", wrapped)
	}
	assertRollbackFailureReported(t, wrapped, primary.Error(), "Source.md")
}

func TestRewriteContentCandidateAppliesOriginalSpansOnce(t *testing.T) {
	for _, tt := range []struct {
		name, content, want string
		rewrites            []rewriteEntry
	}{
		{
			name:    "wikilink chain and duplicate occurrences",
			content: "[[A]] [[B]] [[A]] `[[A]] [[B]]`",
			want:    "[[B]] [[sub/B]] [[B]] `[[A]] [[B]]`",
			rewrites: []rewriteEntry{
				{rawLink: "[[A]]", newRawLink: "[[B]]", linkType: linkmodel.Wikilink, lineStart: 1},
				{rawLink: "[[B]]", newRawLink: "[[sub/B]]", linkType: linkmodel.Wikilink, lineStart: 1},
				{rawLink: "[[A]]", newRawLink: "[[B]]", linkType: linkmodel.Wikilink, lineStart: 1},
			},
		},
		{
			name:    "independent wikilinks in Markdown label",
			content: "[outer [[A]] [[B]]](A.md) [[A]]",
			want:    "[outer [[B]] [[sub/B]]](/B.md) [[B]]",
			rewrites: []rewriteEntry{
				{rawLink: "[outer [[A]] [[B]]](A.md)", newRawLink: "[outer [[A]] [[B]]](/B.md)", linkType: linkmodel.Markdown, lineStart: 1},
				{rawLink: "[[A]]", newRawLink: "[[B]]", linkType: linkmodel.Wikilink, lineStart: 1},
				{rawLink: "[[A]]", newRawLink: "[[B]]", linkType: linkmodel.Wikilink, lineStart: 1},
				{rawLink: "[[B]]", newRawLink: "[[sub/B]]", linkType: linkmodel.Wikilink, lineStart: 1},
			},
		},
		{
			name:    "generated syntax and original Markdown boundaries",
			content: "[shown](A.md) [[B]] [shown](A.md) [[Target|[shown](A.md)]] [outer [shown](A.md)](other.md) `[shown](A.md)`",
			want:    "[[B]] [[sub/B]] [[B]] [[Target|[shown](A.md)]] [outer [shown](A.md)](other.md) `[shown](A.md)`",
			rewrites: []rewriteEntry{
				{rawLink: "[shown](A.md)", newRawLink: "[[B]]", linkType: linkmodel.Markdown, lineStart: 1},
				{rawLink: "[shown](A.md)", newRawLink: "[[B]]", linkType: linkmodel.Markdown, lineStart: 1},
				{rawLink: "[[B]]", newRawLink: "[[sub/B]]", linkType: linkmodel.Wikilink, lineStart: 1},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, reverse := range []bool{false, true} {
				rewrites := append([]rewriteEntry(nil), tt.rewrites...)
				if reverse {
					for i, j := 0, len(rewrites)-1; i < j; i, j = i+1, j-1 {
						rewrites[i], rewrites[j] = rewrites[j], rewrites[i]
					}
				}
				got, err := rewriteContentCandidate([]byte(tt.content), rewrites, linkmodel.WikilinkStrict)
				if err != nil || string(got.content) != tt.want {
					t.Fatalf("reverse=%v: got %q, %v; want %q", reverse, got.content, err, tt.want)
				}
			}
		})
	}
}

func TestRewriteContentCandidateMarkdownBoundaries(t *testing.T) {
	for _, prefix := range []string{
		"[[Target|[shown](Old.md)]]",
		"[outer [shown](Old.md)](https://example.com)",
		"`[shown](Old.md)`",
	} {
		t.Run(prefix, func(t *testing.T) {
			content := prefix + " ![shown](Old.md) [shown](Old.md)\n"
			re := rewriteEntry{rawLink: "[shown](Old.md)", newRawLink: "[[Old|shown]]", linkType: linkmodel.Markdown, lineStart: 1}
			got, err := rewriteContentCandidate([]byte(content), []rewriteEntry{re, re}, linkmodel.WikilinkStrict)
			want := prefix + " ![[Old|shown]] [[Old|shown]]\n"
			if err != nil || string(got.content) != want {
				t.Fatalf("got %q, %v; want %q", got.content, err, want)
			}
		})
	}
}

func TestRewriteContentCandidatePreservesOriginalLabels(t *testing.T) {
	for _, tt := range []struct{ line, want string }{
		{"[`shown`](Old.md)", "[[./Old|`shown`]]"},
		{"[outer [[Target]]](Old.md)", "[outer [[Target]]](Old.md)"},
	} {
		line := tt.line
		t.Run(line, func(t *testing.T) {
			var rewrites []rewriteEntry
			for _, link := range linkparse.ParseStrict(line).Links {
				if link.LinkType().String() == "markdown" {
					rewrites = append(rewrites, rewriteEntry{rawLink: link.RawLink(), newRawLink: convertInlineMarkdown(t, link.RawLink(), false), linkType: link.LinkType(), lineStart: link.LineStart()})
				}
			}
			if len(rewrites) != 1 || rewrites[0].rawLink != line {
				t.Fatalf("expected original Markdown raw, got %+v", rewrites)
			}
			got, err := rewriteContentCandidate([]byte(line), rewrites, linkmodel.WikilinkStrict)
			if err != nil || string(got.content) != tt.want {
				t.Fatalf("got %q, %v; want %q", got.content, err, tt.want)
			}
		})
	}
}

func TestRewriteRawLinkBackticksByContext(t *testing.T) {
	for _, tt := range []struct{ raw, target, want string }{
		{"[[A|shown]]", "Z`Q.md", "[[Z`Q|shown]]"},
		{"[[A#H`I|shown]]", "B.md", "[[B#H`I|shown]]"},
	} {
		if got := rewriteRawLink(tt.raw, "", linkmodel.Wikilink, tt.target, linkmodel.WikilinkStrict, nil); got != "" {
			t.Fatalf("body rewrite = %q, want rejection", got)
		}
		if got := rewriteRawLink(tt.raw, "", linkmodel.FrontmatterWikilink, tt.target, linkmodel.WikilinkStrict, nil); got != tt.want {
			t.Fatalf("frontmatter rewrite = %q, want %q", got, tt.want)
		}
	}
	for _, target := range []string{"A#B.md", "A|B.md", "A]]B.md", "A\nB.md"} {
		if got := rewriteRawLink("[[A]]", "", linkmodel.FrontmatterWikilink, target, linkmodel.WikilinkStrict, nil); got != "" {
			t.Fatalf("unsafe rewrite = %q", got)
		}
	}
}

func TestRewriteRawLinkClosingBracketBoundary(t *testing.T) {
	for _, tt := range []struct {
		name, raw, path, want, target, subpath string
		table                                  bool
	}{
		{"bare trailing bracket", "[[A]]", "B].md", "", "", "", false},
		{"internal single bracket", "[[A]]", "B]C.md", "[[B]C]]", "B]C", "", false},
		{"target separated by subpath", "[[A#H]]", "B].md", "[[B]#H]]", "B]", "#H", false},
		{"target separated by alias", "[[A|shown]]", "B].md", "[[B]|shown]]", "B]", "", false},
		{"subpath trailing bracket", "[[A#H]|shown]]", "B.md", "[[B#H]|shown]]", "B", "#H]", false},
		{"table alias", `[[A#H]\|shown]]`, "B].md", `[[B]#H]\|shown]]`, "B]", "#H]", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, kind := range []linkmodel.LinkType{linkmodel.Wikilink, linkmodel.FrontmatterWikilink} {
				got := rewriteRawLink(tt.raw, "", kind, tt.path, linkmodel.WikilinkStrict, nil, tt.table)
				if got != tt.want {
					t.Fatalf("rewrite = %q, want %q", got, tt.want)
				}
				if got == "" {
					continue
				}
				links := linkparse.ParseWikiLinks(got, "", 1, tt.table)
				if len(links) != 1 || links[0].RawLink() != got || links[0].Target() != tt.target || links[0].Subpath() != tt.subpath {
					t.Fatalf("reparse = %+v", links)
				}
			}
		})
	}
	// A synthetic candidate is needed: the existing parser cannot index a
	// subpath ending in ] without an alias in the first place.
	if got := rewriteRawLink("[[A#H]]]", "", linkmodel.Wikilink, "B.md", linkmodel.WikilinkStrict, nil); got != "" {
		t.Fatalf("trailing subpath = %q", got)
	}
}

func mustPrepareFileRewrites(t *testing.T, vaultPath string, rewrites []rewriteEntry) []preparedFileRewrite {
	t.Helper()
	prepared, err := prepareFileRewrites(newVaultDiskPathResolver(vaultPath), rewrites, linkmodel.WikilinkStrict, nil)
	if err != nil {
		t.Fatal(err)
	}
	return prepared
}
