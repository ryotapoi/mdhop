package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/testutil"
)

func TestFormatCommandError(t *testing.T) {
	cases := []struct {
		name    string
		command string
		message string
		want    string
	}{
		{
			name: "ordinary diagnostic", command: "search", message: "limit must be >= 0",
			want: "error: search: limit must be >= 0\n",
		},
		{
			name: "reported escape sequence", command: "inspect", message: "file not found: missing\x1b[31m.md",
			want: "error: inspect: file not found: missing\\x1b[31m.md\n",
		},
		{
			name: "all controls", command: "inspect",
			message: "\x00\x01\x02\x03\x04\x05\x06\x07\x08\t\n\x0b\x0c\r\x0e\x0f" +
				"\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f\x7f" +
				"\u0080\u0081\u0082\u0083\u0084\u0085\u0086\u0087\u0088\u0089\u008a\u008b\u008c\u008d\u008e\u008f" +
				"\u0090\u0091\u0092\u0093\u0094\u0095\u0096\u0097\u0098\u0099\u009a\u009b\u009c\u009d\u009e\u009f",
			want: "error: inspect: " +
				"\\x00\\x01\\x02\\x03\\x04\\x05\\x06\\x07\\x08\\t\n\\x0b\\x0c\\r\\x0e\\x0f" +
				"\\x10\\x11\\x12\\x13\\x14\\x15\\x16\\x17\\x18\\x19\\x1a\\x1b\\x1c\\x1d\\x1e\\x1f\\x7f" +
				"\\x80\\x81\\x82\\x83\\x84\\x85\\x86\\x87\\x88\\x89\\x8a\\x8b\\x8c\\x8d\\x8e\\x8f" +
				"\\x90\\x91\\x92\\x93\\x94\\x95\\x96\\x97\\x98\\x99\\x9a\\x9b\\x9c\\x9d\\x9e\\x9f\n",
		},
		{
			name: "unicode and preformatted multiline diagnostic", command: "inspect",
			message: "日本語 😀 é: \"missing\\x1b.md\"\n  C:\\notes\\t.md\n",
			want:    "error: inspect: 日本語 😀 é: \"missing\\x1b.md\"\n  C:\\notes\\t.md\n\n",
		},
		{
			name: "command controls", command: "inspect\t\x1b", message: "failure",
			want: "error: inspect\\t\\x1b: failure\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatCommandError(tc.command, errors.New(tc.message)); got != tc.want {
				t.Errorf("formatCommandError() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCommandsRejectInvalidFormat(t *testing.T) {
	cases := []struct {
		name string
		run  func([]string) error
		args []string
	}{
		{"resolve", runResolve, []string{"--from", "A.md", "--link", "[[X]]"}},
		{"query", runQuery, []string{"--file", "A.md"}},
		{"stats", runStats, nil},
		{"delete", runDelete, []string{"--file", "A.md"}},
		{"update", runUpdate, []string{"--file", "A.md"}},
		{"add", runAdd, []string{"--file", "A.md"}},
		{"move", runMove, []string{"--from", "A.md", "--to", "B.md"}},
		{"diagnose", runDiagnose, nil},
		{"disambiguate", runDisambiguate, []string{"--name", "A"}},
		{"convert", runConvert, []string{"--to", "wikilink"}},
		{"repair", runRepair, nil},
		{"simplify", runSimplify, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append(append([]string{}, tc.args...), "--format", "yaml")
			if err := tc.run(args); err == nil || !strings.Contains(err.Error(), "invalid format") {
				t.Fatalf("expected invalid format error, got: %v", err)
			}
		})
	}
}

func TestRunBuild_InvalidFlag(t *testing.T) {
	err := runBuild([]string{"--invalid"})
	if err == nil {
		t.Error("expected error for invalid flag")
	}
}

func TestRunResolve_MissingFrom(t *testing.T) {
	err := runResolve([]string{"--link", "[[X]]"})
	if err == nil || !strings.Contains(err.Error(), "--from is required") {
		t.Errorf("expected --from required error, got: %v", err)
	}
}

func TestRunResolve_MissingLink(t *testing.T) {
	err := runResolve([]string{"--from", "A.md"})
	if err == nil || !strings.Contains(err.Error(), "--link is required") {
		t.Errorf("expected --link required error, got: %v", err)
	}
}

func TestRunResolve_InvalidField(t *testing.T) {
	err := runResolve([]string{"--from", "A.md", "--link", "[[X]]", "--fields", "type,invalid"})
	if err == nil || !strings.Contains(err.Error(), "unknown resolve field") {
		t.Errorf("expected unknown field error, got: %v", err)
	}
}

func TestRunQuery_InvalidRelations(t *testing.T) {
	// Validate before opening the index.
	err := runQuery([]string{"--vault", t.TempDir(), "--file", "A.md", "--relations", "bad"})
	if err == nil || !strings.Contains(err.Error(), "relation") {
		t.Errorf("expected invalid relation error, got: %v", err)
	}
}

// --- Stats CLI tests ---

func TestRunStats_InvalidField(t *testing.T) {
	err := runStats([]string{"--fields", "invalid"})
	if err == nil || !strings.Contains(err.Error(), "unknown stats field") {
		t.Errorf("expected unknown stats field error, got: %v", err)
	}
}

func setupVaultForCLI(t *testing.T, name string) string {
	t.Helper()
	root := filepath.Join("..", "..", "testdata", name)
	dst := filepath.Join(t.TempDir(), "vault")
	if err := testutil.CopyDir(root, dst); err != nil {
		t.Fatalf("copy vault: %v", err)
	}
	if _, err := core.Build(dst); err != nil {
		t.Fatalf("build: %v", err)
	}
	return dst
}

func TestRunStats_TextOutput(t *testing.T) {
	result := &core.StatsResult{NotesTotal: 3, NotesExists: 3, EdgesTotal: 20, TagsTotal: 6, PhantomsTotal: 2}

	var buf bytes.Buffer
	if err := printStatsText(&buf, result, nil); err != nil {
		t.Fatalf("printStatsText: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "notes_total: 3") {
		t.Errorf("text output missing notes_total: 3, got:\n%s", out)
	}
	if !strings.Contains(out, "notes_exists: 3") {
		t.Errorf("text output missing notes_exists: 3, got:\n%s", out)
	}
	if !strings.Contains(out, "tags_total: 6") {
		t.Errorf("text output missing tags_total: 6, got:\n%s", out)
	}
	if !strings.Contains(out, "phantoms_total: 2") {
		t.Errorf("text output missing phantoms_total: 2, got:\n%s", out)
	}
	if !strings.Contains(out, "edges_total: 20") {
		t.Errorf("text output missing edges_total: 20, got:\n%s", out)
	}
	if !strings.Contains(out, "assets_total: 0") {
		t.Errorf("text output missing assets_total: 0, got:\n%s", out)
	}
}

func TestRunStats_JSONOutput(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_build_full")
	out := captureStdout(t, func() error { return runStats([]string{"--vault", vault, "--format", "json"}) })

	var m map[string]int
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v", err)
	}

	if m["notes_total"] != 3 {
		t.Errorf("notes_total = %d, want 3", m["notes_total"])
	}
	if m["notes_exists"] != 3 {
		t.Errorf("notes_exists = %d, want 3", m["notes_exists"])
	}
	if m["tags_total"] != 6 {
		t.Errorf("tags_total = %d, want 6", m["tags_total"])
	}
	if m["phantoms_total"] != 2 {
		t.Errorf("phantoms_total = %d, want 2", m["phantoms_total"])
	}
	if _, ok := m["edges_total"]; !ok {
		t.Error("JSON output missing edges_total field")
	}
	if _, ok := m["assets_total"]; !ok {
		t.Error("JSON output missing assets_total field")
	}
}

func TestPrintStatsText_FieldsFilter(t *testing.T) {
	result := &core.StatsResult{NotesTotal: 3, NotesExists: 3, EdgesTotal: 20, TagsTotal: 6, PhantomsTotal: 2}

	var buf bytes.Buffer
	if err := printStatsText(&buf, result, []string{"notes_total", "tags_total"}); err != nil {
		t.Fatalf("printStatsText: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "notes_total:") {
		t.Errorf("expected notes_total in output, got:\n%s", out)
	}
	if !strings.Contains(out, "tags_total:") {
		t.Errorf("expected tags_total in output, got:\n%s", out)
	}
	if strings.Contains(out, "notes_exists:") {
		t.Errorf("unexpected notes_exists in output, got:\n%s", out)
	}
	if strings.Contains(out, "edges_total:") {
		t.Errorf("unexpected edges_total in output, got:\n%s", out)
	}
	if strings.Contains(out, "phantoms_total:") {
		t.Errorf("unexpected phantoms_total in output, got:\n%s", out)
	}
}

func TestPrintStatsJSON_FieldsFilter(t *testing.T) {
	result := &core.StatsResult{NotesTotal: 3, NotesExists: 3, EdgesTotal: 20, TagsTotal: 6, PhantomsTotal: 2}

	var buf bytes.Buffer
	if err := printStatsJSON(&buf, result, []string{"notes_total"}); err != nil {
		t.Fatalf("printStatsJSON: %v", err)
	}

	var m map[string]int
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatalf("json unmarshal: %v", err)
	}

	if _, ok := m["notes_total"]; !ok {
		t.Error("expected notes_total in JSON output")
	}
	if _, ok := m["notes_exists"]; ok {
		t.Error("unexpected notes_exists in JSON output")
	}
	if _, ok := m["edges_total"]; ok {
		t.Error("unexpected edges_total in JSON output")
	}
	if _, ok := m["tags_total"]; ok {
		t.Error("unexpected tags_total in JSON output")
	}
	if _, ok := m["phantoms_total"]; ok {
		t.Error("unexpected phantoms_total in JSON output")
	}
}

// --- Delete CLI tests ---

func TestRunDelete_MissingFile(t *testing.T) {
	err := runDelete([]string{})
	if err == nil || !strings.Contains(err.Error(), "--file is required") {
		t.Errorf("expected --file required error, got: %v", err)
	}
}

func TestRunDelete_Integration(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_delete")

	// Remove file from disk first (delete reflects file removal).
	if err := os.Remove(filepath.Join(vault, "C.md")); err != nil {
		t.Fatalf("remove C.md: %v", err)
	}

	// Delete C.md (unreferenced)
	err := runDelete([]string{"--vault", vault, "--file", "C.md"})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}

	result, err := core.Stats(vault, core.StatsOptions{Fields: []string{"notes_total"}})
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if result.NotesTotal != 2 {
		t.Errorf("notes_total = %d, want 2 after deleting C.md", result.NotesTotal)
	}
}

func TestRunDelete_Rm_FileExists(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_delete")

	// C.md still exists on disk; --rm should remove it and update index.
	if _, err := os.Stat(filepath.Join(vault, "C.md")); err != nil {
		t.Fatalf("C.md should exist before --rm: %v", err)
	}

	err := runDelete([]string{"--vault", vault, "--file", "C.md", "--rm"})
	if err != nil {
		t.Fatalf("delete --rm: %v", err)
	}

	if _, err := os.Stat(filepath.Join(vault, "C.md")); !os.IsNotExist(err) {
		t.Error("C.md should not exist on disk after --rm")
	}

	result, err := core.Stats(vault, core.StatsOptions{Fields: []string{"notes_total"}})
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if result.NotesTotal != 2 {
		t.Errorf("notes_total = %d, want 2", result.NotesTotal)
	}
}

func TestRunDelete_Rm_FileAlreadyGone(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_delete")

	// Remove file first, then --rm should still succeed (idempotent).
	os.Remove(filepath.Join(vault, "C.md"))

	err := runDelete([]string{"--vault", vault, "--file", "C.md", "--rm"})
	if err != nil {
		t.Fatalf("delete --rm with already-removed file: %v", err)
	}

	result, err := core.Stats(vault, core.StatsOptions{Fields: []string{"notes_total"}})
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if result.NotesTotal != 2 {
		t.Errorf("notes_total = %d, want 2", result.NotesTotal)
	}
}

func TestRunDelete_Rm_UnregisteredFile(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_delete")

	unregistered := filepath.Join(vault, "unregistered.md")
	if err := os.WriteFile(unregistered, []byte("test"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	// --rm should fail for unregistered file and not delete it.
	err := runDelete([]string{"--vault", vault, "--file", "unregistered.md", "--rm"})
	if err == nil || !strings.Contains(err.Error(), "file not registered") {
		t.Errorf("expected 'file not registered' error, got: %v", err)
	}

	if _, err := os.Stat(unregistered); err != nil {
		t.Error("unregistered file should still exist after failed --rm")
	}
}

// --- Update CLI tests ---

func TestRunUpdate_MissingFile(t *testing.T) {
	err := runUpdate([]string{})
	if err == nil || !strings.Contains(err.Error(), "--file is required") {
		t.Errorf("expected --file required error, got: %v", err)
	}
}

func TestRunUpdate_Integration(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_update")

	before, err := core.Stats(vault, core.StatsOptions{Fields: []string{"edges_total"}})
	if err != nil {
		t.Fatalf("stats before: %v", err)
	}

	aPath := filepath.Join(vault, "A.md")
	content, err := os.ReadFile(aPath)
	if err != nil {
		t.Fatalf("read A.md: %v", err)
	}
	if err := os.WriteFile(aPath, append(content, []byte("\n[[C]]\n")...), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}

	if err := runUpdate([]string{"--vault", vault, "--file", "A.md"}); err != nil {
		t.Fatalf("update: %v", err)
	}

	after, err := core.Stats(vault, core.StatsOptions{Fields: []string{"edges_total"}})
	if err != nil {
		t.Fatalf("stats after: %v", err)
	}
	if after.EdgesTotal <= before.EdgesTotal {
		t.Errorf("edges_total did not increase: before=%d, after=%d", before.EdgesTotal, after.EdgesTotal)
	}
}

// --- Set CLI tests ---

func TestRunSet_MissingFile(t *testing.T) {
	err := runSet([]string{"--key", "reviewed", "--value", "done"})
	if err == nil || !strings.Contains(err.Error(), "--file is required") {
		t.Errorf("expected --file required error, got: %v", err)
	}
}

func TestRunSet_MissingKey(t *testing.T) {
	err := runSet([]string{"--file", "A.md", "--value", "done"})
	if err == nil || !strings.Contains(err.Error(), "--key is required") {
		t.Errorf("expected --key required error, got: %v", err)
	}
}

func TestRunSet_MissingValue(t *testing.T) {
	err := runSet([]string{"--file", "A.md", "--key", "reviewed"})
	if err == nil || !strings.Contains(err.Error(), "exactly one of --value, --date, or --list is required") {
		t.Errorf("expected value/date/list required error, got: %v", err)
	}
}

func TestRunSet_ValueAndDateMutuallyExclusive(t *testing.T) {
	err := runSet([]string{"--file", "A.md", "--key", "reviewed", "--value", "done", "--date", "today"})
	if err == nil || !strings.Contains(err.Error(), "exactly one of --value, --date, or --list is required") {
		t.Errorf("expected value/date/list mutually exclusive error, got: %v", err)
	}
}

func TestRunSet_InvalidDate(t *testing.T) {
	err := runSet([]string{"--file", "A.md", "--key", "reviewed", "--date", "yesterday"})
	if err == nil || !strings.Contains(err.Error(), "--date must use relative date syntax") {
		t.Errorf("expected invalid date error, got: %v", err)
	}
}

func TestRunSet_ListValidation(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		contains string
	}{
		{"value and list", []string{"--file", "A.md", "--key", "aliases", "--value", "one", "--list", "[\"one\"]"}, "exactly one of --value, --date, or --list is required"},
		{"date and list", []string{"--file", "A.md", "--key", "aliases", "--date", "today", "--list", "[\"one\"]"}, "exactly one of --value, --date, or --list is required"},
		{"not json", []string{"--file", "A.md", "--key", "aliases", "--list", "not-json"}, "--list must be a JSON string array"},
		{"top-level object", []string{"--file", "A.md", "--key", "aliases", "--list", "{\"alias\":\"one\"}"}, "--list must be a JSON string array"},
		{"null element", []string{"--file", "A.md", "--key", "aliases", "--list", "[null]"}, "--list must be a JSON string array"},
		{"boolean element", []string{"--file", "A.md", "--key", "aliases", "--list", "[true]"}, "--list must be a JSON string array"},
		{"number element", []string{"--file", "A.md", "--key", "aliases", "--list", "[1]"}, "--list must be a JSON string array"},
		{"object element", []string{"--file", "A.md", "--key", "aliases", "--list", "[{}]"}, "--list must be a JSON string array"},
		{"nested array element", []string{"--file", "A.md", "--key", "aliases", "--list", "[[\"one\"]]"}, "--list must be a JSON string array"},
		{"null", []string{"--file", "A.md", "--key", "aliases", "--list", "null"}, "--list must be a JSON string array"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := runSet(tt.args)
			if err == nil {
				t.Fatal("runSet succeeded, want validation error")
			}
			if !strings.Contains(err.Error(), tt.contains) {
				t.Fatalf("error = %v, want validation error containing %q", err, tt.contains)
			}
		})
	}
}

func TestRunSet_JSONOutput(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("---\ntitle: A\n---\n# A\n"), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}
	if _, err := core.Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	out := captureStdout(t, func() error {
		return runSet([]string{
			"--vault", vault,
			"--file", "A.md",
			"--key", "reviewed",
			"--value", "2026-07-04",
			"--format", "json",
		})
	})

	var got struct {
		File    string `json:"file"`
		Key     string `json:"key"`
		Value   string `json:"value"`
		Created bool   `json:"created"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json unmarshal: %v\n%s", err, out)
	}
	if got.File != "A.md" || got.Key != "reviewed" || got.Value != "2026-07-04" || !got.Created {
		t.Fatalf("json = %+v, want A.md reviewed=2026-07-04 created=true", got)
	}
}

func TestRunSet_ListOutput(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("---\ntitle: A\n---\n# A\n"), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}
	if _, err := core.Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	out := captureStdout(t, func() error {
		return runSet([]string{"--vault", vault, "--file", "A.md", "--key", "aliases", "--list", "[\"one\",\"\",\"one\"]", "--format", "json"})
	})
	var got struct {
		Value []string `json:"value"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json unmarshal: %v\n%s", err, out)
	}
	if !reflect.DeepEqual(got.Value, []string{"one", "", "one"}) {
		t.Fatalf("value = %#v, want ordered list", got.Value)
	}
	if content := readCLIFile(t, filepath.Join(vault, "A.md")); !strings.Contains(content, "aliases:\n  - \"one\"\n  - \"\"\n  - \"one\"\n") {
		t.Fatalf("file content missing list:\n%s", content)
	}

	out = captureStdout(t, func() error {
		return runSet([]string{"--vault", vault, "--file", "A.md", "--key", "aliases", "--list", "[\"two\",\"\"]"})
	})
	if !strings.Contains(out, "aliases=[\"two\",\"\"]") {
		t.Fatalf("text output = %q, want compact JSON list", out)
	}

	out = captureStdout(t, func() error {
		return runSet([]string{"--vault", vault, "--file", "A.md", "--key", "aliases", "--list", "[]"})
	})
	if !strings.Contains(out, "aliases=[]") {
		t.Fatalf("text output = %q, want compact JSON list", out)
	}
}

func TestRunSet_DateOutput(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("---\ntitle: A\n---\n# A\n"), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}
	if _, err := core.Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	startDate := time.Now().Format("2006-01-02")
	out := captureStdout(t, func() error {
		return runSet([]string{
			"--vault", vault,
			"--file", "A.md",
			"--key", "reviewed",
			"--date", "today",
			"--format", "json",
		})
	})
	endDate := time.Now().Format("2006-01-02")

	var got struct {
		File    string `json:"file"`
		Key     string `json:"key"`
		Value   string `json:"value"`
		Created bool   `json:"created"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json unmarshal: %v\n%s", err, out)
	}
	if got.File != "A.md" || got.Key != "reviewed" || !got.Created {
		t.Fatalf("json = %+v, want A.md reviewed date created=true", got)
	}
	if got.Value != startDate && got.Value != endDate {
		t.Fatalf("value = %q, want %q or %q", got.Value, startDate, endDate)
	}
	if content := readCLIFile(t, filepath.Join(vault, "A.md")); !strings.Contains(content, "reviewed: "+got.Value+"\n") {
		t.Fatalf("file content missing reviewed date %s:\n%s", got.Value, content)
	}
}

func TestRunSet_DateCreatesFrontmatter(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("# A\n"), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}
	if _, err := core.Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	startDate := time.Now().Format("2006-01-02")
	if err := runSet([]string{
		"--vault", vault,
		"--file", "A.md",
		"--key", "reviewed",
		"--date", "today",
	}); err != nil {
		t.Fatalf("set date: %v", err)
	}
	endDate := time.Now().Format("2006-01-02")

	content := readCLIFile(t, filepath.Join(vault, "A.md"))
	if !strings.HasPrefix(content, "---\nreviewed: ") {
		t.Fatalf("file content missing new frontmatter block:\n%s", content)
	}
	dateValue := strings.TrimPrefix(strings.Split(content, "\n")[1], "reviewed: ")
	if dateValue != startDate && dateValue != endDate {
		t.Fatalf("date = %q, want %q or %q", dateValue, startDate, endDate)
	}
}

// --- Add CLI tests ---

func TestRunAdd_MissingFile(t *testing.T) {
	err := runAdd([]string{})
	if err == nil || !strings.Contains(err.Error(), "--file is required") {
		t.Errorf("expected --file required error, got: %v", err)
	}
}

func TestRunAdd_Integration(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_add")
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"),
		[]byte("[meta]\n[meta.types]\ndate = 'date'\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	before, err := core.Stats(vault, core.StatsOptions{Fields: []string{"notes_total"}})
	if err != nil {
		t.Fatalf("stats before: %v", err)
	}

	newFile := filepath.Join(vault, "C.md")
	if err := os.WriteFile(newFile, []byte("---\ndate: not-a-date\n---\n[[A]]\n"), 0o644); err != nil {
		t.Fatalf("write C.md: %v", err)
	}

	var addErr error
	var stderr string
	stdout := captureStdout(t, func() error {
		stderr = captureStderr(t, func() error {
			addErr = runAdd([]string{"--vault", vault, "--file", "C.md", "--format", "json"})
			return nil
		})
		return nil
	})
	if addErr != nil {
		t.Fatalf("add: %v", addErr)
	}

	var output addJSONOutput
	if err := json.Unmarshal([]byte(stdout), &output); err != nil {
		t.Fatalf("stdout is not JSON: %v\nstdout: %s", err, stdout)
	}
	if !reflect.DeepEqual(output.Added, []string{"C.md"}) {
		t.Errorf("added = %v, want [C.md]", output.Added)
	}
	if strings.Contains(stdout, "warning:") {
		t.Errorf("stdout contains warning: %s", stdout)
	}
	if !strings.Contains(stderr, "warning:") || !strings.Contains(stderr, "C.md") || !strings.Contains(stderr, "not-a-date") {
		t.Errorf("stderr missing C.md invalid date warning: %s", stderr)
	}
	if strings.Contains(stderr, `"added"`) {
		t.Errorf("stderr contains JSON result: %s", stderr)
	}

	after, err := core.Stats(vault, core.StatsOptions{Fields: []string{"notes_total"}})
	if err != nil {
		t.Fatalf("stats after: %v", err)
	}
	if after.NotesTotal != before.NotesTotal+1 {
		t.Errorf("notes_total = %d, want %d", after.NotesTotal, before.NotesTotal+1)
	}
}

// --- Move CLI tests ---

func TestRunMove_MissingFrom(t *testing.T) {
	err := runMove([]string{"--to", "X.md"})
	if err == nil || !strings.Contains(err.Error(), "--from is required") {
		t.Errorf("expected --from required error, got: %v", err)
	}
}

func TestRunMove_MissingTo(t *testing.T) {
	err := runMove([]string{"--from", "A.md"})
	if err == nil || !strings.Contains(err.Error(), "--to or --to-template is required") {
		t.Errorf("expected destination required error, got: %v", err)
	}
}

func TestRunMove_ToTemplateFlagConflicts(t *testing.T) {
	err := runMove([]string{"--from", "A.md", "--to", "B.md", "--to-template", "{basename}.md"})
	if err == nil || !strings.Contains(err.Error(), "cannot be used together") {
		t.Errorf("expected mutually exclusive error, got: %v", err)
	}
}

func TestRunMove_DryRunRequiresToTemplate(t *testing.T) {
	err := runMove([]string{"--from", "A.md", "--to", "B.md", "--dry-run"})
	if err == nil || !strings.Contains(err.Error(), "only supported with --to-template") {
		t.Errorf("expected dry-run to-template error, got: %v", err)
	}
}

func TestRunMove_RejectsEmptyDestinationBasename(t *testing.T) {
	cases := []struct {
		name string
		args []string
		to   string
	}{
		{"direct root", []string{"--from", "src/old.md", "--to", ".md"}, ".md"},
		{"direct nested", []string{"--from", "src/old.md", "--to", "nested/.md"}, "nested/.md"},
		{"direct uppercase", []string{"--from", "src/old.md", "--to", "nested/.MD"}, "nested/.MD"},
		{"template root", []string{"--from", "src/old.md", "--to-template", "{target}"}, ".md"},
		{"template nested", []string{"--from", "src/old.md", "--to-template", "nested/{target}"}, "nested/.md"},
		{"template dry-run root", []string{"--from", "src/old.md", "--to-template", "{target}", "--dry-run"}, ".md"},
		{"template dry-run nested", []string{"--from", "src/old.md", "--to-template", "nested/{target}", "--dry-run"}, "nested/.md"},
		{"template batch", []string{"--from", "src/", "--to-template", "nested/{target}"}, "nested/.md"},
		{"template batch dry-run", []string{"--from", "src/", "--to-template", "nested/{target}", "--dry-run"}, "nested/.md"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			dbPath := filepath.Join(t.TempDir(), "index.sqlite")
			files := map[string]string{
				"src/old.md":   "---\ntarget: .md\n---\n# Old\n",
				"src/first.md": "---\ntarget: valid.md\n---\n# First\n",
				"Source.md":    "[[old]] and [move](./src/old.md)\n",
			}
			if err := os.Mkdir(filepath.Join(vault, "src"), 0o755); err != nil {
				t.Fatal(err)
			}
			for path, content := range files {
				if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := core.Build(vault, core.Locations{DBPath: dbPath}); err != nil {
				t.Fatalf("build: %v", err)
			}
			before, err := os.ReadFile(dbPath)
			if err != nil {
				t.Fatal(err)
			}

			args := append([]string{"--vault", vault, "--db", dbPath}, tc.args...)
			want := "move destination note has an empty basename: " + tc.to
			if err := runMove(args); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("move error = %v, want %q", err, want)
			}
			for path, content := range files {
				got, err := os.ReadFile(filepath.Join(vault, path))
				if err != nil || string(got) != content {
					t.Errorf("%s = %q, %v, want %q", path, got, err, content)
				}
			}
			for _, path := range []string{tc.to, "nested"} {
				if _, err := os.Lstat(filepath.Join(vault, path)); !os.IsNotExist(err) {
					t.Errorf("%s should not exist after rejection, stat error = %v", path, err)
				}
			}
			after, err := os.ReadFile(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Error("index changed after rejection")
			}
		})
	}
}

func TestRunMove_Integration(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_move_basic")

	err := runMove([]string{"--vault", vault, "--from", "A.md", "--to", "sub/A.md"})
	if err != nil {
		t.Fatalf("move: %v", err)
	}

	if _, err := os.Stat(filepath.Join(vault, "A.md")); err == nil {
		t.Error("A.md should not exist on disk after move")
	}
	if _, err := os.Stat(filepath.Join(vault, "sub", "A.md")); err != nil {
		t.Error("sub/A.md should exist on disk after move")
	}

	_, err = core.Query(vault, core.EntrySpec{File: "A.md"}, core.QueryOptions{})
	if err == nil {
		t.Error("querying A.md should fail after move")
	}
	qr, err := core.Query(vault, core.EntrySpec{File: "sub/A.md"}, core.QueryOptions{})
	if err != nil {
		t.Fatalf("querying sub/A.md: %v", err)
	}
	if qr.Entry.Type != core.NodeTypeNote {
		t.Errorf("sub/A.md type = %q, want note", qr.Entry.Type)
	}
}

func TestRunMove_ToTemplateIntegration(t *testing.T) {
	vault := t.TempDir()
	projectPath := filepath.Join(vault, "Projects", "Alpha.v1.md")
	if err := os.MkdirAll(filepath.Dir(projectPath), 0o755); err != nil {
		t.Fatalf("mkdir project dir: %v", err)
	}
	if err := os.WriteFile(projectPath, []byte("---\nclient: Acme\nupdated: 2026-07-04\n---\n# Alpha\n"), 0o644); err != nil {
		t.Fatalf("write project note: %v", err)
	}
	if _, err := core.Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	out := captureStdout(t, func() error {
		return runMove([]string{
			"--vault", vault,
			"--from", "Projects/Alpha.v1.md",
			"--to-template", "99-Archive/02-Projects/{client|others}/{updated:year}/{basename}",
			"--format", "json",
		})
	})

	wantTo := "99-Archive/02-Projects/Acme/2026/Alpha.v1.md"
	if _, err := os.Stat(filepath.Join(vault, wantTo)); err != nil {
		t.Fatalf("expanded destination should exist: %v", err)
	}
	var got struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal move output: %v\n%s", err, out)
	}
	if got.From != "Projects/Alpha.v1.md" || got.To != wantTo {
		t.Fatalf("output = %+v, want from Projects/Alpha.v1.md to %s", got, wantTo)
	}
}

func TestRunMove_ToTemplateDryRun(t *testing.T) {
	vault := t.TempDir()
	projectPath := filepath.Join(vault, "Projects", "Alpha.v1.md")
	if err := os.MkdirAll(filepath.Dir(projectPath), 0o755); err != nil {
		t.Fatalf("mkdir project dir: %v", err)
	}
	if err := os.WriteFile(projectPath, []byte("---\nclient: Acme\nupdated: 2026-07-04\n---\n# Alpha\n"), 0o644); err != nil {
		t.Fatalf("write project note: %v", err)
	}
	if _, err := core.Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	out := captureStdout(t, func() error {
		return runMove([]string{
			"--vault", vault,
			"--from", "Projects/Alpha.v1.md",
			"--to-template", "99-Archive/{updated:year}/{basename}",
			"--dry-run",
			"--format", "json",
		})
	})

	wantTo := "99-Archive/2026/Alpha.v1.md"
	var got struct {
		From      string `json:"from"`
		To        string `json:"to"`
		Rewritten []any  `json:"rewritten"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal move output: %v\n%s", err, out)
	}
	if got.From != "Projects/Alpha.v1.md" || got.To != wantTo || got.Rewritten == nil {
		t.Fatalf("output = %+v, want dry-run plan to %s with rewritten []", got, wantTo)
	}
	if _, err := os.Stat(projectPath); err != nil {
		t.Fatalf("source should remain after dry-run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(vault, wantTo)); !os.IsNotExist(err) {
		t.Fatalf("destination should not exist after dry-run, err=%v", err)
	}
	if _, err := core.Query(vault, core.EntrySpec{File: "Projects/Alpha.v1.md"}, core.QueryOptions{}); err != nil {
		t.Fatalf("source should remain in DB after dry-run: %v", err)
	}
}

func TestRunMove_ToTemplateDirModeDryRun(t *testing.T) {
	vault := t.TempDir()
	files := map[string]string{
		"src/A.md": "---\nclient: Acme\n---\n# A\n",
		"src/B.md": "---\nclient: Beta\n---\n# B\n",
	}
	for name, content := range files {
		full := filepath.Join(vault, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if _, err := core.Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	out := captureStdout(t, func() error {
		return runMove([]string{
			"--vault", vault,
			"--from", "src/",
			"--to-template", "archive/{client}/{basename}",
			"--dry-run",
			"--format", "json",
		})
	})

	var got struct {
		Moved []struct {
			From string `json:"from"`
			To   string `json:"to"`
		} `json:"moved"`
		Rewritten []any `json:"rewritten"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal move output: %v\n%s", err, out)
	}
	wantMoved := []struct {
		From string `json:"from"`
		To   string `json:"to"`
	}{
		{From: "src/A.md", To: "archive/Acme/A.md"},
		{From: "src/B.md", To: "archive/Beta/B.md"},
	}
	if !reflect.DeepEqual(got.Moved, wantMoved) || got.Rewritten == nil {
		t.Fatalf("output moved = %+v, rewritten=%v", got.Moved, got.Rewritten)
	}
	for name := range files {
		if _, err := os.Stat(filepath.Join(vault, filepath.FromSlash(name))); err != nil {
			t.Fatalf("%s should remain after dry-run: %v", name, err)
		}
	}
}

func TestRunMove_ToTemplateDirModeIntegration(t *testing.T) {
	vault := t.TempDir()
	files := map[string]string{
		"src/A.md": "---\nclient: Acme\n---\n# A\n",
		"src/B.md": "---\nclient: Beta\n---\n# B\n",
	}
	for name, content := range files {
		full := filepath.Join(vault, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if _, err := core.Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	out := captureStdout(t, func() error {
		return runMove([]string{
			"--vault", vault,
			"--from", "src/",
			"--to-template", "archive/{client}/{basename}",
			"--format", "json",
		})
	})

	var got struct {
		Moved []struct {
			From string `json:"from"`
			To   string `json:"to"`
		} `json:"moved"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal move output: %v\n%s", err, out)
	}
	wantMoved := []struct {
		From string `json:"from"`
		To   string `json:"to"`
	}{
		{From: "src/A.md", To: "archive/Acme/A.md"},
		{From: "src/B.md", To: "archive/Beta/B.md"},
	}
	if !reflect.DeepEqual(got.Moved, wantMoved) {
		t.Fatalf("output moved = %+v, want %+v", got.Moved, wantMoved)
	}
	for _, path := range []string{"archive/Acme/A.md", "archive/Beta/B.md"} {
		if _, err := os.Stat(filepath.Join(vault, filepath.FromSlash(path))); err != nil {
			t.Fatalf("%s should exist after move: %v", path, err)
		}
	}
	if _, err := core.Query(vault, core.EntrySpec{File: "src/A.md"}, core.QueryOptions{}); err == nil {
		t.Fatal("src/A.md should no longer be registered after move")
	}
}

// --- Diagnose CLI tests ---

func TestRunDiagnose_InvalidField(t *testing.T) {
	err := runDiagnose([]string{"--fields", "invalid"})
	if err == nil || !strings.Contains(err.Error(), "unknown diagnose field") {
		t.Errorf("expected unknown diagnose field error, got: %v", err)
	}
}

func TestRunDiagnose_TextOutput(t *testing.T) {
	result := &core.DiagnoseResult{BasenameConflicts: []core.BasenameConflict{{Name: "A", Paths: []string{"sub1/A.md", "sub2/A.md"}}}}

	var buf bytes.Buffer
	if err := printDiagnoseText(&buf, result, nil); err != nil {
		t.Fatalf("printDiagnoseText: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "basename_conflicts:") {
		t.Errorf("text output missing basename_conflicts:, got:\n%s", out)
	}
	if !strings.Contains(out, "- name: A") {
		t.Errorf("text output missing conflict name A, got:\n%s", out)
	}
	if !strings.Contains(out, "sub1/A.md") {
		t.Errorf("text output missing sub1/A.md, got:\n%s", out)
	}
	if !strings.Contains(out, "sub2/A.md") {
		t.Errorf("text output missing sub2/A.md, got:\n%s", out)
	}
	if strings.Contains(out, "phantoms:") {
		t.Errorf("expected no phantoms section for empty list, got:\n%s", out)
	}
}

func TestRunDiagnose_JSONOutput(t *testing.T) {
	result := &core.DiagnoseResult{BasenameConflicts: []core.BasenameConflict{{Name: "A", Paths: []string{"sub1/A.md", "sub2/A.md"}}}}

	var buf bytes.Buffer
	if err := printDiagnoseJSON(&buf, result, nil); err != nil {
		t.Fatalf("printDiagnoseJSON: %v", err)
	}

	var m map[string]json.RawMessage
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatalf("json unmarshal: %v", err)
	}

	if _, ok := m["basename_conflicts"]; !ok {
		t.Fatal("JSON output missing basename_conflicts field")
	}

	var conflicts []struct {
		Name  string   `json:"name"`
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(m["basename_conflicts"], &conflicts); err != nil {
		t.Fatalf("unmarshal basename_conflicts: %v", err)
	}
	if len(conflicts) != 1 {
		t.Fatalf("basename_conflicts count = %d, want 1", len(conflicts))
	}
	if conflicts[0].Name != "A" {
		t.Errorf("conflict name = %q, want A", conflicts[0].Name)
	}
	if len(conflicts[0].Paths) != 2 {
		t.Fatalf("conflict paths count = %d, want 2", len(conflicts[0].Paths))
	}
}

func TestRunQuery_PathFilter(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_query_exclude")

	out := captureStdout(t, func() error {
		return runQuery([]string{"--vault", vault, "--file", "A.md", "--path", "daily/*", "--relations", "outgoing", "--format", "json"})
	})

	var m struct {
		Outgoing []struct {
			Type string `json:"type"`
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"outgoing"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	var names []string
	for _, og := range m.Outgoing {
		names = append(names, og.Name)
		if og.Path == "B.md" || og.Path == "C.md" {
			t.Errorf("outgoing should not contain %s with --path daily/*", og.Path)
		}
	}
	if want := []string{"D", "Missing", "#project"}; !reflect.DeepEqual(names, want) {
		t.Errorf("outgoing names = %v, want %v", names, want)
	}
}

func TestRunQuery_LinkKey(t *testing.T) {
	vault := t.TempDir()
	for path, content := range map[string]string{
		"Source.md": "---\nquoted: \"[[Quoted]]\"\n---\n[[Body]]\n",
		"Quoted.md": "# Quoted\n",
		"Body.md":   "# Body\n",
	} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	if _, err := core.Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	out := captureStdout(t, func() error {
		return runQuery([]string{"--vault", vault, "--file", "Source.md", "--link-key", "quoted", "--relations", "outgoing", "--format", "json"})
	})
	var result struct {
		Outgoing []struct {
			Path string `json:"path"`
		} `json:"outgoing"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if len(result.Outgoing) != 1 || result.Outgoing[0].Path != "Quoted.md" {
		t.Errorf("outgoing = %#v, want Quoted.md only", result.Outgoing)
	}

	out = captureStdout(t, func() error {
		return runQuery([]string{"--vault", vault, "--file", "Source.md", "--link-key", "", "--relations", "outgoing", "--format", "json"})
	})
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("json unmarshal empty link key: %v\noutput: %s", err, out)
	}
	if len(result.Outgoing) != 2 {
		t.Errorf("empty link key outgoing = %#v, want unfiltered results", result.Outgoing)
	}
}

func TestRunDiagnose_BrokenAnchors(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_anchor_check")

	out := captureStdout(t, func() error {
		return runDiagnose([]string{"--vault", vault, "--fields", "anchors", "--format", "json"})
	})

	var m struct {
		BrokenAnchors []struct {
			SourcePath string `json:"source_path"`
			RawLink    string `json:"raw_link"`
			TargetPath string `json:"target_path"`
			Fragment   string `json:"fragment"`
		} `json:"broken_anchors"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if len(m.BrokenAnchors) != 2 {
		t.Fatalf("broken_anchors = %+v, want 2", m.BrokenAnchors)
	}
	frags := map[string]bool{}
	for _, a := range m.BrokenAnchors {
		frags[a.Fragment] = true
	}
	if !frags["Missing"] || !frags["Nonexistent"] {
		t.Errorf("expected Missing and Nonexistent broken, got %v", frags)
	}
}

func TestRunDiagnose_AnchorsOptIn(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_anchor_check")

	// Without --fields anchors, broken_anchors must be absent from JSON.
	out := captureStdout(t, func() error {
		return runDiagnose([]string{"--vault", vault, "--format", "json"})
	})
	if strings.Contains(out, "broken_anchors") {
		t.Errorf("broken_anchors should not appear without --fields anchors: %s", out)
	}
}

func TestRunDiagnose_PathFilter(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_diagnose_path")

	out := captureStdout(t, func() error {
		return runDiagnose([]string{"--vault", vault, "--path", "docs/*", "--format", "json"})
	})

	var m struct {
		BasenameConflicts []struct {
			Name  string   `json:"name"`
			Paths []string `json:"paths"`
		} `json:"basename_conflicts"`
		Phantoms []string `json:"phantoms"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if len(m.BasenameConflicts) != 1 || m.BasenameConflicts[0].Name != "Conflict" {
		t.Errorf("basename_conflicts = %+v, want single Conflict group", m.BasenameConflicts)
	}
	if len(m.Phantoms) != 1 || m.Phantoms[0] != "MissingDoc" {
		t.Errorf("phantoms = %v, want [MissingDoc]", m.Phantoms)
	}
}

func TestRunDiagnose_ExcludeFilter(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_diagnose_path")

	out := captureStdout(t, func() error {
		return runDiagnose([]string{"--vault", vault, "--exclude", "docs/*", "--format", "json"})
	})

	var m struct {
		Phantoms []string `json:"phantoms"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if len(m.Phantoms) != 1 || m.Phantoms[0] != "MissingOther" {
		t.Errorf("phantoms = %v, want [MissingOther]", m.Phantoms)
	}
}

func TestRunDiagnose_InvalidGlob(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_diagnose_path")

	err := runDiagnose([]string{"--vault", vault, "--path", "[abc]/*"})
	if err == nil || !strings.Contains(err.Error(), "unsupported glob pattern") {
		t.Errorf("expected unsupported glob pattern error, got: %v", err)
	}
}

func TestPrintDiagnoseText_FieldsFilter(t *testing.T) {
	result := &core.DiagnoseResult{
		BasenameConflicts: []core.BasenameConflict{{Name: "A", Paths: []string{"sub1/A.md", "sub2/A.md"}}},
		Phantoms:          []string{"Missing"},
	}

	var buf bytes.Buffer
	if err := printDiagnoseText(&buf, result, []string{"phantoms"}); err != nil {
		t.Fatalf("printDiagnoseText: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "phantoms:") {
		t.Errorf("expected phantoms in output, got:\n%s", out)
	}
	if strings.Contains(out, "basename_conflicts:") {
		t.Errorf("unexpected basename_conflicts in output, got:\n%s", out)
	}
}

func TestPrintDiagnoseJSON_FieldsFilter(t *testing.T) {
	result := &core.DiagnoseResult{
		BasenameConflicts: []core.BasenameConflict{{Name: "A", Paths: []string{"sub1/A.md", "sub2/A.md"}}},
		Phantoms:          []string{"Missing"},
	}

	var buf bytes.Buffer
	if err := printDiagnoseJSON(&buf, result, []string{"basename_conflicts"}); err != nil {
		t.Fatalf("printDiagnoseJSON: %v", err)
	}

	var m map[string]json.RawMessage
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatalf("json unmarshal: %v", err)
	}

	if _, ok := m["basename_conflicts"]; !ok {
		t.Error("expected basename_conflicts in JSON output")
	}
	if _, ok := m["phantoms"]; ok {
		t.Error("unexpected phantoms in JSON output")
	}
}

// --- Disambiguate CLI tests ---

func TestRunDisambiguate_MissingName(t *testing.T) {
	err := runDisambiguate([]string{})
	if err == nil || !strings.Contains(err.Error(), "--name is required") {
		t.Errorf("expected --name required error, got: %v", err)
	}
}

func TestRunDisambiguate_Integration(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_disambiguate")

	err := runDisambiguate([]string{"--vault", vault, "--name", "A"})
	if err != nil {
		t.Fatalf("disambiguate: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(vault, "B.md"))
	if err != nil {
		t.Fatalf("read B.md: %v", err)
	}
	if !strings.Contains(string(content), "[[sub/A]]") {
		t.Errorf("B.md should contain [[sub/A]], got:\n%s", content)
	}
}

// --- Version tests ---

func TestVersionOutput(t *testing.T) {
	var buf bytes.Buffer
	printVersion(&buf)
	out := buf.String()
	if out != "mdhop version dev\n" {
		t.Errorf("version output = %q, want %q", out, "mdhop version dev\n")
	}
}

// --- Add auto-disambiguate default tests ---

func TestRunAdd_AutoDisambiguateDefault(t *testing.T) {
	// Default behavior (no flag) should auto-disambiguate: rewrite links on collision.
	vault := setupVaultForCLI(t, "vault_add_disambiguate")

	// Create B.md at root to cause basename collision with sub/B.md.
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("# B root\n"), 0o644); err != nil {
		t.Fatalf("write B.md: %v", err)
	}

	// Run add without --no-auto-disambiguate (default = auto-disambiguate ON).
	err := runAdd([]string{"--vault", vault, "--file", "B.md"})
	if err != nil {
		t.Fatalf("add should succeed with default auto-disambiguate, got: %v", err)
	}

	// Verify A.md was rewritten (links to sub/B).
	content, err := os.ReadFile(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatalf("read A.md: %v", err)
	}
	if !strings.Contains(string(content), "[[sub/B]]") {
		t.Errorf("A.md should contain [[sub/B]] after auto-disambiguate, got:\n%s", content)
	}
}

func TestRunAdd_NoAutoDisambiguate(t *testing.T) {
	// --no-auto-disambiguate should cause error on collision.
	vault := setupVaultForCLI(t, "vault_add_disambiguate")

	// Create B.md at root to cause basename collision with sub/B.md.
	if err := os.WriteFile(filepath.Join(vault, "B.md"), []byte("# B root\n"), 0o644); err != nil {
		t.Fatalf("write B.md: %v", err)
	}

	err := runAdd([]string{"--vault", vault, "--file", "B.md", "--no-auto-disambiguate"})
	if err == nil {
		t.Fatal("expected error with --no-auto-disambiguate on collision")
	}
	if !strings.Contains(err.Error(), "adding files would make existing links ambiguous") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestRunDisambiguate_ScanIntegration(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "vault_disambiguate")
	vault := filepath.Join(t.TempDir(), "vault")
	if err := testutil.CopyDir(root, vault); err != nil {
		t.Fatalf("copy vault: %v", err)
	}

	err := runDisambiguate([]string{"--vault", vault, "--name", "A", "--scan"})
	if err != nil {
		t.Fatalf("disambiguate scan: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(vault, "B.md"))
	if err != nil {
		t.Fatalf("read B.md: %v", err)
	}
	if !strings.Contains(string(content), "[[sub/A]]") {
		t.Errorf("B.md should contain [[sub/A]], got:\n%s", content)
	}
}

// --- Directory delete CLI tests ---

func TestRunDelete_DirExpansion(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_delete_dir")

	err := runDelete([]string{"--vault", vault, "--file", "sub/", "--rm"})
	if err != nil {
		t.Fatalf("delete dir: %v", err)
	}

	if _, err := os.Stat(filepath.Join(vault, "sub", "A.md")); !os.IsNotExist(err) {
		t.Error("sub/A.md should be gone")
	}
	if _, err := os.Stat(filepath.Join(vault, "sub", "B.md")); !os.IsNotExist(err) {
		t.Error("sub/B.md should be gone")
	}
}

func TestRunDelete_DirEmpty(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_delete_dir")

	var err error
	stdout := captureStdout(t, func() error {
		err = runDelete([]string{"--vault", vault, "--file", "nonexist/"})
		return nil
	})

	if err == nil || !strings.Contains(err.Error(), "no files registered under directory") {
		t.Errorf("expected 'no files registered' error, got: %v", err)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want no success output", stdout)
	}
}

// --- Directory move CLI tests ---

func TestRunMove_DirMode(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_delete_dir")

	err := runMove([]string{"--vault", vault, "--from", "sub/", "--to", "newdir/"})
	if err != nil {
		t.Fatalf("move dir: %v", err)
	}

	if _, err := os.Stat(filepath.Join(vault, "newdir", "A.md")); err != nil {
		t.Error("newdir/A.md should exist")
	}
	if _, err := os.Stat(filepath.Join(vault, "newdir", "B.md")); err != nil {
		t.Error("newdir/B.md should exist")
	}
}

func TestRunMove_DirToMdError(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_delete_dir")

	err := runMove([]string{"--vault", vault, "--from", "sub/", "--to", "newdir.md"})
	if err == nil || !strings.Contains(err.Error(), "looks like a file path") {
		t.Errorf("expected file path error, got: %v", err)
	}
}

func TestRunMove_FileToDirError(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_delete_dir")

	err := runMove([]string{"--vault", vault, "--from", "Root.md", "--to", "newdir/"})
	if err == nil || !strings.Contains(err.Error(), "cannot use directory destination for single file move") {
		t.Errorf("expected directory destination error, got: %v", err)
	}
}

// --- Query --where CLI tests ---

func TestRunQuery_WhereInvalidExpr(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_query_where")

	err := runQuery([]string{
		"--vault", vault, "--file", "A.md",
		"--where", "=value",
	})
	if err == nil || !strings.Contains(err.Error(), "empty key") {
		t.Errorf("expected empty key error, got: %v", err)
	}
}

func TestRunQuery_WhereWithNoConfigHideAndVia(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_query_where")

	// --where still loads metadata definitions when query config conditions are disabled.
	out := captureStdout(t, func() error {
		return runQuery([]string{
			"--vault", vault, "--file", "A.md",
			"--relations", "backlinks", "--format", "json",
			"--where", "status=active", "--no-config-hide", "--no-config-via",
		})
	})

	var result struct {
		Backlinks []struct {
			Name string `json:"name"`
		} `json:"backlinks"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode query JSON: %v\noutput: %s", err, out)
	}
	names := make(map[string]int)
	for _, backlink := range result.Backlinks {
		names[backlink.Name]++
	}
	if want := (map[string]int{"B": 1, "E": 1}); !reflect.DeepEqual(names, want) {
		t.Errorf("backlink names = %v, want %v; output: %s", names, want, out)
	}
}

func TestRunQuery_WhereE2E(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_query_where")

	output := captureStdout(t, func() error {
		return runQuery([]string{
			"--vault", vault, "--file", "A.md",
			"--relations", "backlinks",
			"--format", "json",
			"--where", "status=active",
		})
	})

	var m map[string]any
	if err := json.Unmarshal([]byte(output), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, output)
	}

	// Backlinks should be filtered to status=active notes: B and E
	backlinks, ok := m["backlinks"].([]any)
	if !ok {
		t.Fatalf("expected backlinks array, got: %v", m["backlinks"])
	}
	names := make(map[string]bool)
	for _, bl := range backlinks {
		blMap := bl.(map[string]any)
		names[blMap["name"].(string)] = true
	}
	if !names["B"] {
		t.Error("expected B in filtered backlinks")
	}
	if !names["E"] {
		t.Error("expected E in filtered backlinks")
	}
	if names["C"] {
		t.Error("C (status=done) should be filtered out")
	}
	if names["D"] {
		t.Error("D (no meta) should be filtered out")
	}
	if len(backlinks) != 2 {
		t.Errorf("expected 2 backlinks, got %d: %v", len(backlinks), names)
	}

	if _, ok := m["meta"]; ok {
		t.Error("query should not return entry metadata")
	}
}

func TestRunSearch_MultipleWhereFlagsAreAND(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_query_where")

	out := captureStdout(t, func() error {
		return runSearch([]string{
			"--vault", vault,
			"--format", "json",
			"--where", "status=active",
			"--where", "status=done",
		})
	})

	var m struct {
		Total int `json:"total"`
		Items []struct {
			Path string `json:"path"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if m.Total != 0 || len(m.Items) != 0 {
		t.Fatalf("search repeated --where total/items = %d/%d, want 0/0; output: %s", m.Total, len(m.Items), out)
	}
}

func TestRunSearch_WhereOrExpression(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_query_where")

	out := captureStdout(t, func() error {
		return runSearch([]string{
			"--vault", vault,
			"--format", "json",
			"--where", "status=active || status=done",
		})
	})

	var m struct {
		Total int `json:"total"`
		Items []struct {
			Path string `json:"path"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if m.Total != 4 {
		t.Fatalf("search OR expression total = %d, want 4; output: %s", m.Total, out)
	}
}

func TestRunSearch_ComputedFieldsAndMetaKey(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_query_where")

	out := captureStdout(t, func() error {
		return runSearch([]string{
			"--vault", vault,
			"--format", "json",
			"--no-exclude",
			"--fields", "lines,outgoing_count,incoming_count,meta.status",
		})
	})

	var m struct {
		Items []struct {
			Path          string              `json:"path"`
			Lines         *int                `json:"lines"`
			OutgoingCount *int                `json:"outgoing_count"`
			IncomingCount *int                `json:"incoming_count"`
			Meta          map[string][]string `json:"meta"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}

	byPath := map[string]struct {
		Path          string              `json:"path"`
		Lines         *int                `json:"lines"`
		OutgoingCount *int                `json:"outgoing_count"`
		IncomingCount *int                `json:"incoming_count"`
		Meta          map[string][]string `json:"meta"`
	}{}
	for _, it := range m.Items {
		byPath[it.Path] = it
	}

	a := byPath["A.md"]
	if a.OutgoingCount == nil || *a.OutgoingCount != 4 {
		t.Errorf("A outgoing_count = %v, want 4", a.OutgoingCount)
	}
	if a.IncomingCount == nil || *a.IncomingCount != 4 {
		t.Errorf("A incoming_count = %v, want 4", a.IncomingCount)
	}
	if a.Lines == nil || *a.Lines <= 0 {
		t.Errorf("A lines = %v, want > 0", a.Lines)
	}
	// Only meta.status was requested, so meta must contain status and not priority.
	if got := a.Meta["status"]; len(got) != 1 || got[0] != "active" {
		t.Errorf("A meta.status = %v, want [active]", got)
	}
	if _, ok := a.Meta["priority"]; ok {
		t.Errorf("meta.priority should not be present when only meta.status requested: %v", a.Meta)
	}

	// D has no frontmatter → no meta map.
	d := byPath["D.md"]
	if len(d.Meta) != 0 {
		t.Errorf("D meta = %v, want empty", d.Meta)
	}
}

func TestRunSearch_UnknownField(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_query_where")
	err := runSearch([]string{"--vault", vault, "--fields", "bogus"})
	if err == nil || !strings.Contains(err.Error(), "unknown search field") {
		t.Fatalf("expected unknown search field error, got: %v", err)
	}
}

func TestRunSearch_SortFlag(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_search")
	args := []string{"--vault", vault}
	out := captureStdout(t, func() error { return runSearch(args) })
	want := "total: 4\nitems:\n- note: A.md\n- note: D.md\n- note: sub/B.md\n- note: sub/C.md\n"
	if out != want {
		t.Fatalf("default order: got %q, want %q", out, want)
	}
	if err := runSearch(append(args, "--sort", "")); err == nil || err.Error() != "empty sort key" {
		t.Fatalf("empty --sort: got %v, want empty sort key error", err)
	}
}

func TestRunSearch_IsolationFlags(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_search_isolation")

	tests := []struct {
		name  string
		flag  string
		paths []string
	}{
		{name: "no tags", flag: "--no-tags", paths: []string{"B.md", "D.md"}},
		{name: "no outgoing", flag: "--no-outgoing", paths: []string{"D.md"}},
		{name: "no incoming", flag: "--no-incoming", paths: []string{"C.md", "D.md"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := captureStdout(t, func() error {
				return runSearch([]string{
					"--vault", vault,
					"--format", "json",
					tt.flag,
				})
			})

			var m map[string]any
			if err := json.Unmarshal([]byte(output), &m); err != nil {
				t.Fatalf("json unmarshal: %v\noutput: %s", err, output)
			}
			items, ok := m["items"].([]any)
			if !ok {
				t.Fatalf("expected items array, got: %v", m["items"])
			}
			if len(items) != len(tt.paths) {
				t.Fatalf("items len = %d, want %d; output: %s", len(items), len(tt.paths), output)
			}
			for i, item := range items {
				itemMap := item.(map[string]any)
				if got := itemMap["path"].(string); got != tt.paths[i] {
					t.Fatalf("paths mismatch at %d: got %q, want %q; output: %s", i, got, tt.paths[i], output)
				}
			}
		})
	}
}

func TestCaptureOutput_LargeNestedStreams(t *testing.T) {
	oldStdout, oldStderr := os.Stdout, os.Stderr
	wantStdout := strings.Repeat("stdout\n", 1<<18)
	wantStderr := strings.Repeat("stderr\n", 1<<18)
	var stderr string
	stdout := captureStdout(t, func() error {
		stderr = captureStderr(t, func() error {
			if _, err := os.Stdout.WriteString(wantStdout); err != nil {
				return err
			}
			_, err := os.Stderr.WriteString(wantStderr)
			return err
		})
		if os.Stderr != oldStderr {
			t.Error("stderr was not restored after inner capture")
		}
		return nil
	})
	if stdout != wantStdout {
		t.Errorf("captured stdout differs from expected output (got %d bytes, want %d)", len(stdout), len(wantStdout))
	}
	if stderr != wantStderr {
		t.Errorf("captured stderr differs from expected output (got %d bytes, want %d)", len(stderr), len(wantStderr))
	}
	if os.Stdout != oldStdout || os.Stderr != oldStderr {
		t.Error("stdout or stderr was not restored after capture")
	}
}

// captureStdout runs fn while capturing everything written to os.Stdout.
func captureStdout(t *testing.T, fn func() error) string {
	t.Helper()
	return captureOutput(t, &os.Stdout, fn)
}

// captureStderr runs fn while capturing everything written to os.Stderr.
func captureStderr(t *testing.T, fn func() error) string {
	t.Helper()
	return captureOutput(t, &os.Stderr, fn)
}

func captureOutput(t *testing.T, stream **os.File, fn func() error) (captured string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("create capture pipe: %v", err)
	}
	oldStream := *stream
	*stream = w

	var output bytes.Buffer
	readDone := make(chan error, 1)
	go func() {
		_, err := output.ReadFrom(r)
		readDone <- err
	}()

	var commandErr error
	// Restore and drain even when fn panics or calls t.Fatal.
	defer func() {
		*stream = oldStream
		writeCloseErr := w.Close()
		readErr := <-readDone
		readCloseErr := r.Close()
		captured = output.String()
		if writeCloseErr != nil {
			t.Fatalf("close capture writer: %v", writeCloseErr)
		}
		if readErr != nil {
			t.Fatalf("read capture pipe: %v", readErr)
		}
		if readCloseErr != nil {
			t.Fatalf("close capture reader: %v", readCloseErr)
		}
		if commandErr != nil {
			t.Fatalf("command failed: %v\noutput: %s", commandErr, captured)
		}
	}()
	commandErr = fn()
	return
}

func readCLIFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

// --- Search text CLI tests ---

func TestRunSearch_TextOutput(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_search")

	out := captureStdout(t, func() error {
		return runSearch([]string{
			"--vault", vault,
			"--format", "text",
			"--where", "status=active",
			"--fields", "meta",
		})
	})

	if !strings.Contains(out, "total: 2\n") {
		t.Errorf("missing total: 2 in output:\n%s", out)
	}
	if !strings.Contains(out, "- note: A.md\n") {
		t.Errorf("missing A.md item in output:\n%s", out)
	}
	if !strings.Contains(out, "- note: sub/B.md\n") {
		t.Errorf("missing sub/B.md item in output:\n%s", out)
	}
	if !strings.Contains(out, "  - status: active\n") {
		t.Errorf("missing status meta in output:\n%s", out)
	}
	if !strings.Contains(out, "  - priority: 1\n") {
		t.Errorf("missing priority meta in output:\n%s", out)
	}
}

func TestRunSearch_SampleTextOutput(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_search")

	out := captureStdout(t, func() error {
		return runSearch([]string{
			"--vault", vault,
			"--format", "text",
			"--sample", "2",
		})
	})

	if !strings.Contains(out, "total: 4\n") {
		t.Errorf("missing total: 4 in output:\n%s", out)
	}
	if got := strings.Count(out, "- note: "); got != 2 {
		t.Errorf("sample item count = %d, want 2; output:\n%s", got, out)
	}
}

func TestRunSearch_SampleJSONOutput(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_search")

	out := captureStdout(t, func() error {
		return runSearch([]string{
			"--vault", vault,
			"--format", "json",
			"--sample", "2",
		})
	})

	var m struct {
		Total int `json:"total"`
		Items []struct {
			Path string `json:"path"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if m.Total != 4 {
		t.Errorf("total = %d, want 4", m.Total)
	}
	if len(m.Items) != 2 {
		t.Fatalf("items = %d, want 2; output: %s", len(m.Items), out)
	}
	seen := map[string]bool{}
	candidates := map[string]bool{"A.md": true, "D.md": true, "sub/B.md": true, "sub/C.md": true}
	for _, item := range m.Items {
		if !candidates[item.Path] {
			t.Fatalf("sample path %q outside candidates; output: %s", item.Path, out)
		}
		if seen[item.Path] {
			t.Fatalf("duplicate sample path %q; output: %s", item.Path, out)
		}
		seen[item.Path] = true
	}
}

func TestRunSearch_CountTextOutput(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_search")

	out := captureStdout(t, func() error {
		return runSearch([]string{
			"--vault", vault,
			"--format", "text",
			"--count",
			"--path", "sub/*",
		})
	})

	if out != "count: 2\n" {
		t.Errorf("output = %q, want count: 2", out)
	}
}

func TestRunSearch_CountJSONOutput(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_search")

	out := captureStdout(t, func() error {
		return runSearch([]string{
			"--vault", vault,
			"--format", "json",
			"--count",
			"--where", "status=active",
		})
	})

	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if got := m["count"]; got != float64(2) {
		t.Errorf("count = %v, want 2; output: %s", got, out)
	}
	if _, ok := m["items"]; ok {
		t.Errorf("count JSON should not contain items: %s", out)
	}
}

func TestRunSearch_SampleWithLimitError(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_search")

	err := runSearch([]string{"--vault", vault, "--sample", "2", "--limit", "1"})
	if err == nil || !strings.Contains(err.Error(), "sample cannot be used with limit or offset") {
		t.Fatalf("expected sample/limit conflict error, got: %v", err)
	}
}

func TestRunSearch_SampleZeroError(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_search")

	err := runSearch([]string{"--vault", vault, "--sample", "0"})
	if err == nil || !strings.Contains(err.Error(), "sample must be > 0") {
		t.Fatalf("expected sample > 0 error, got: %v", err)
	}
}

func TestRunSearch_CountWithFieldsError(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_search")

	err := runSearch([]string{"--vault", vault, "--count", "--fields", "meta"})
	if err == nil || !strings.Contains(err.Error(), "count cannot be used with fields") {
		t.Fatalf("expected count/fields conflict error, got: %v", err)
	}
}

// --- Convert CLI tests ---

func TestRunConvert_MissingTo(t *testing.T) {
	err := runConvert([]string{"--vault", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "--to is required") {
		t.Errorf("expected --to required error, got: %v", err)
	}
}

func TestRunConvert_ToWikilinkDryRunJSON(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_convert")

	origNote, err := os.ReadFile(filepath.Join(vault, "Note.md"))
	if err != nil {
		t.Fatalf("read Note.md: %v", err)
	}

	out := captureStdout(t, func() error {
		return runConvert([]string{
			"--vault", vault,
			"--to", "wikilink",
			"--file", "Note.md",
			"--dry-run",
			"--format", "json",
		})
	})

	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	rewritten, ok := m["rewritten"].([]any)
	if !ok || len(rewritten) == 0 {
		t.Fatalf("expected non-empty rewritten array, got: %v", m["rewritten"])
	}
	found := false
	for _, rw := range rewritten {
		rwMap := rw.(map[string]any)
		if rwMap["old"] == "[Target](Target.md)" {
			found = true
			if rwMap["file"] != "Note.md" {
				t.Errorf("file = %v, want Note.md", rwMap["file"])
			}
			if rwMap["new"] != "[[./Target]]" {
				t.Errorf("new = %v, want [[./Target]]", rwMap["new"])
			}
		}
	}
	if !found {
		t.Errorf("missing [Target](Target.md) rewrite in: %s", out)
	}

	// Dry-run must not modify files.
	afterNote, err := os.ReadFile(filepath.Join(vault, "Note.md"))
	if err != nil {
		t.Fatalf("read Note.md after: %v", err)
	}
	if string(origNote) != string(afterNote) {
		t.Error("dry-run modified Note.md")
	}
}

// --- Repair CLI tests ---

func TestRunRepair_DryRunJSON(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_repair")

	out := captureStdout(t, func() error {
		return runRepair([]string{
			"--vault", vault,
			"--dry-run",
			"--format", "json",
		})
	})

	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}

	// X has 1 candidate → 3 rewrites, Y has 0 candidates → 1 rewrite (see core TestRepairBasic).
	rewritten, ok := m["rewritten"].([]any)
	if !ok || len(rewritten) != 4 {
		t.Fatalf("rewritten len = %d, want 4; output: %s", len(rewritten), out)
	}
	found := false
	for _, rw := range rewritten {
		rwMap := rw.(map[string]any)
		if rwMap["old"] == "[[old/path/X]]" {
			found = true
			if rwMap["file"] != "A.md" {
				t.Errorf("file = %v, want A.md", rwMap["file"])
			}
			if rwMap["new"] != "[[X]]" {
				t.Errorf("new = %v, want [[X]]", rwMap["new"])
			}
		}
	}
	if !found {
		t.Errorf("missing [[old/path/X]] rewrite in: %s", out)
	}

	// M has 2 candidates → skipped.
	skipped, ok := m["skipped"].([]any)
	if !ok || len(skipped) != 1 {
		t.Fatalf("skipped len = %d, want 1; output: %s", len(skipped), out)
	}
	sk := skipped[0].(map[string]any)
	if sk["file"] != "A.md" || sk["raw_link"] != "[[old/M]]" || sk["basename"] != "M" {
		t.Errorf("skipped[0] = %v", sk)
	}
	candidates, ok := sk["candidates"].([]any)
	if !ok || len(candidates) != 2 {
		t.Fatalf("candidates = %v, want 2 entries", sk["candidates"])
	}
	if candidates[0] != "dir1/M.md" || candidates[1] != "dir2/M.md" {
		t.Errorf("candidates = %v, want [dir1/M.md dir2/M.md]", candidates)
	}
}

func TestRunRepair_PathFilterDryRunJSON(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_repair")

	out := captureStdout(t, func() error {
		return runRepair([]string{
			"--vault", vault,
			"--path", "sub/*",
			"--dry-run",
			"--format", "json",
		})
	})

	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	rewritten, ok := m["rewritten"].([]any)
	if !ok || len(rewritten) != 1 {
		t.Fatalf("rewritten len = %d, want 1; output: %s", len(rewritten), out)
	}
	rw := rewritten[0].(map[string]any)
	if rw["file"] != "sub/B.md" || rw["old"] != "[[broken/path/X#Heading]]" || rw["new"] != "[[X#Heading]]" {
		t.Fatalf("rewrite = %v, want sub/B.md broken/path/X#Heading repair", rw)
	}
	skipped, ok := m["skipped"].([]any)
	if !ok || len(skipped) != 0 {
		t.Fatalf("skipped = %v, want none", m["skipped"])
	}
}

// --- Simplify CLI tests ---

func TestRunSimplify_DryRunJSON(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_simplify")

	out := captureStdout(t, func() error {
		return runSimplify([]string{
			"--vault", vault,
			"--file", "A.md",
			"--dry-run",
			"--format", "json",
		})
	})

	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}

	rewritten, ok := m["rewritten"].([]any)
	if !ok || len(rewritten) == 0 {
		t.Fatalf("expected non-empty rewritten array, got: %v", m["rewritten"])
	}
	found := false
	for _, rw := range rewritten {
		rwMap := rw.(map[string]any)
		if rwMap["old"] == "[[sub/B]]" {
			found = true
			if rwMap["file"] != "A.md" {
				t.Errorf("file = %v, want A.md", rwMap["file"])
			}
			if rwMap["new"] != "[[B]]" {
				t.Errorf("new = %v, want [[B]]", rwMap["new"])
			}
		}
	}
	if !found {
		t.Errorf("missing [[sub/B]] rewrite in: %s", out)
	}

	// dir1/M is ambiguous (dir1/M.md, dir2/M.md) → skipped.
	skipped, ok := m["skipped"].([]any)
	if !ok || len(skipped) == 0 {
		t.Fatalf("expected non-empty skipped array, got: %v", m["skipped"])
	}
	foundSkip := false
	for _, sk := range skipped {
		skMap := sk.(map[string]any)
		if skMap["raw_link"] == "[[dir1/M]]" {
			foundSkip = true
			if skMap["basename"] != "M" {
				t.Errorf("basename = %v, want M", skMap["basename"])
			}
			candidates, ok := skMap["candidates"].([]any)
			if !ok || len(candidates) != 2 {
				t.Errorf("candidates = %v, want 2 entries", skMap["candidates"])
			}
		}
	}
	if !foundSkip {
		t.Errorf("missing [[dir1/M]] skip in: %s", out)
	}
}

// --- InitMeta CLI tests ---

func TestRunInitMeta_RequiresPresetOrScan(t *testing.T) {
	err := runInitMeta([]string{"--vault", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "--preset or --scan") {
		t.Errorf("expected preset/scan required error, got: %v", err)
	}
}

func TestRunInitMeta_ScanStdout(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_init_meta")

	out := captureStdout(t, func() error {
		return runInitMeta([]string{
			"--vault", vault,
			"--scan",
			"--no-comment",
		})
	})

	if !strings.Contains(out, "[meta.types]") {
		t.Errorf("missing meta: section in output:\n%s", out)
	}
	// priority is a number in all fixture notes → inferred as number.
	if !strings.Contains(out, "priority = 'number'") {
		t.Errorf("missing inferred priority type in output:\n%s", out)
	}

	// Without --write, mdhop.toml must not be created.
	if _, err := os.Stat(filepath.Join(vault, "mdhop.toml")); !os.IsNotExist(err) {
		t.Errorf("mdhop.toml should not be created without --write (stat err: %v)", err)
	}
}

func TestRunInitMeta_Write(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_init_meta")

	stderr := captureStderr(t, func() error {
		return runInitMeta([]string{
			"--vault", vault,
			"--scan",
			"--no-comment",
			"--write",
		})
	})
	if !strings.Contains(stderr, "added 5 type(s)") {
		t.Errorf("stderr = %q, want added report", stderr)
	}

	configPath := filepath.Join(vault, "mdhop.toml")
	config := readCLIFile(t, configPath)
	if !strings.Contains(config, "[meta.types]") || !strings.Contains(config, "priority = 'number'") {
		t.Errorf("generated config missing scanned meta types:\n%s", config)
	}
}

func TestRunInitMeta_WritePreservesConfigAndReportsSkipped(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_init_meta")
	configPath := filepath.Join(vault, "mdhop.toml")
	existing := "[build]\nexclude_paths = ['templates/*']\n\n[exclude]\npaths = ['private/*']\n\n[meta]\n[meta.types]\npriority = 'string'\n"
	if err := os.WriteFile(configPath, []byte(existing), 0o644); err != nil {
		t.Fatalf("write existing config: %v", err)
	}

	captureStderr(t, func() error {
		return runInitMeta([]string{
			"--vault", vault,
			"--preset",
			"--no-comment",
			"--write",
		})
	})

	merged := readCLIFile(t, configPath)
	for _, want := range []string{
		"exclude_paths =",
		"templates/*",
		"[exclude]",
		"paths =",
		"private/*",
		"priority = 'string'",
		"created = 'date'",
	} {
		if !strings.Contains(merged, want) {
			t.Errorf("merged config missing %q:\n%s", want, merged)
		}
	}

	stderr := captureStderr(t, func() error {
		return runInitMeta([]string{
			"--vault", vault,
			"--preset",
			"--no-comment",
			"--write",
		})
	})
	if !strings.Contains(stderr, "skipped 15 existing type(s)") {
		t.Errorf("stderr = %q, want skipped report for the second --write", stderr)
	}
}

// --- Reachable CLI tests ---

func TestRunReachable_JSONOutput(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_reachable")

	out := captureStdout(t, func() error {
		return runReachable([]string{
			"--vault", vault,
			"--from", "docs/index.md",
			"--path", "docs/*",
			"--format", "json",
		})
	})

	var m struct {
		From        string   `json:"from"`
		Reachable   []string `json:"reachable"`
		Unreachable []string `json:"unreachable"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if m.From != "docs/index.md" {
		t.Errorf("from = %q, want docs/index.md", m.From)
	}
	wantReachable := []string{"docs/fp.md", "docs/fw.md", "docs/index.md", "docs/leaf.md", "docs/md.md", "docs/sub.md"}
	if !reflect.DeepEqual(m.Reachable, wantReachable) {
		t.Errorf("reachable = %v, want %v", m.Reachable, wantReachable)
	}
	if len(m.Unreachable) != 1 || m.Unreachable[0] != "docs/orphan.md" {
		t.Errorf("unreachable = %v, want [docs/orphan.md]", m.Unreachable)
	}
	if strings.Contains(out, "routes") {
		t.Errorf("routes must not appear without --route:\n%s", out)
	}
}

func TestRunReachable_TextRouteOutput(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_reachable")

	out := captureStdout(t, func() error {
		return runReachable([]string{
			"--vault", vault,
			"--from", "docs/index.md",
			"--path", "docs/*",
			"--route",
		})
	})

	if !strings.Contains(out, "unreachable:") || !strings.Contains(out, "- docs/orphan.md") {
		t.Errorf("missing unreachable section:\n%s", out)
	}
	if !strings.Contains(out, "- docs/leaf.md: docs/index.md -> docs/sub.md -> docs/leaf.md") {
		t.Errorf("missing leaf route:\n%s", out)
	}
}

func TestRunReachable_FieldsFilter(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_reachable")

	out := captureStdout(t, func() error {
		return runReachable([]string{
			"--vault", vault,
			"--from", "docs/index.md",
			"--fields", "unreachable",
			"--format", "json",
		})
	})

	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if _, ok := m["reachable"]; ok {
		t.Errorf("reachable must be omitted with --fields unreachable:\n%s", out)
	}
	if _, ok := m["unreachable"]; !ok {
		t.Errorf("unreachable missing:\n%s", out)
	}
	// from is always included regardless of --fields.
	if string(m["from"]) != `"docs/index.md"` {
		t.Errorf("from = %s, want \"docs/index.md\" even with --fields:\n%s", m["from"], out)
	}
}

func TestRunReachable_InvalidField(t *testing.T) {
	err := runReachable([]string{"--from", "a.md", "--fields", "invalid"})
	if err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Errorf("error = %v, want invalid field error", err)
	}
}

func TestRunReachable_MissingFrom(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_reachable")
	err := runReachable([]string{"--vault", vault})
	if err == nil || !strings.Contains(err.Error(), "--from") {
		t.Errorf("error = %v, want missing --from error", err)
	}
}

// --- meta-check CLI tests ---

func TestRunMetaCheck_PathKind(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_meta_check")

	out := captureStdout(t, func() error {
		return runMetaCheck([]string{"--vault", vault, "--key", "sources", "--kind", "path", "--format", "json"})
	})

	var m struct {
		Issues []struct {
			SourcePath string `json:"source_path"`
			Key        string `json:"key"`
			Value      string `json:"value"`
			Line       int    `json:"line"`
			Reason     string `json:"reason"`
		} `json:"issues"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if len(m.Issues) != 1 {
		t.Fatalf("issues = %+v, want 1", m.Issues)
	}
	if m.Issues[0].Value != "./missing.md" || m.Issues[0].Reason != "not_found" {
		t.Errorf("issue = %+v, want ./missing.md not_found", m.Issues[0])
	}
	if m.Issues[0].Line != 4 {
		t.Errorf("issue line = %d, want 4", m.Issues[0].Line)
	}
}

func TestRunMetaCheck_InvalidKind(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_meta_check")
	err := runMetaCheck([]string{"--vault", vault, "--key", "sources", "--kind", "bogus"})
	if err == nil || !strings.Contains(err.Error(), "invalid kind") {
		t.Fatalf("expected invalid kind error, got: %v", err)
	}
}

func TestRunMetaCheck_AutoKind(t *testing.T) {
	vault := t.TempDir()
	dirs := []string{
		"docs/assets",
		"docs/a",
		"docs/b",
	}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(vault, d), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	for _, p := range []string{"docs/guide.md", "docs/a/Ambig.md", "docs/b/Ambig.md"} {
		if err := os.WriteFile(filepath.Join(vault, p), []byte("# note\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	note := `---
sources:
  - "./guide.md"
  - "[[guide]]"
  - https://example.com/external
  - "[[broken"
  - "[[Missing]]"
  - "./missing-path.md"
  - "../../outside/"
  - Ambig
  - "./missing-dir/"
bare_wikilink:
  - [[BareNote]]
---
`
	if err := os.WriteFile(filepath.Join(vault, "docs/index.md"), []byte(note), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	if _, err := core.Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	out := captureStdout(t, func() error {
		return runMetaCheck([]string{"--vault", vault, "--key", "sources", "--kind", "auto", "--format", "json"})
	})

	var m struct {
		Issues []struct {
			SourcePath string `json:"source_path"`
			Key        string `json:"key"`
			Value      string `json:"value"`
			Reason     string `json:"reason"`
		} `json:"issues"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}

	want := map[string]string{
		"[[broken":          "not_wikilink",
		"[[Missing]]":       "not_found",
		"./missing-path.md": "not_found",
		"../../outside/":    "vault_escape",
		"Ambig":             "ambiguous",
		"./missing-dir/":    "not_found",
	}
	if len(m.Issues) != len(want) {
		t.Fatalf("issues = %+v, want %d", m.Issues, len(want))
	}
	got := map[string]string{}
	for _, issue := range m.Issues {
		got[issue.Value] = issue.Reason
	}
	for value, reason := range want {
		if got[value] != reason {
			t.Errorf("issue for %q = %q, want %q", value, got[value], reason)
		}
	}

	bareOut := captureStdout(t, func() error {
		return runMetaCheck([]string{"--vault", vault, "--key", "bare_wikilink", "--kind", "auto", "--format", "json"})
	})
	var bare struct {
		Issues []any `json:"issues"`
	}
	if err := json.Unmarshal([]byte(bareOut), &bare); err != nil {
		t.Fatalf("json unmarshal bare: %v\noutput: %s", err, bareOut)
	}
	if len(bare.Issues) != 0 {
		t.Fatalf("bare wikilink issues = %+v, want none", bare.Issues)
	}
}

func TestRunMetaValidate_TypeAndEnum(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_meta_validate")

	out := captureStdout(t, func() error {
		return runMetaValidate([]string{"--vault", vault, "--format", "json"})
	})

	type violation struct {
		SourcePath string `json:"source_path"`
		Key        string `json:"key"`
		Value      string `json:"value"`
		Line       int    `json:"line"`
		Reason     string `json:"reason"`
	}
	var m struct {
		Violations []violation `json:"violations"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if len(m.Violations) != 2 {
		t.Fatalf("violations = %+v, want 2", m.Violations)
	}
	byReason := map[string]violation{}
	for _, v := range m.Violations {
		byReason[v.Reason] = v
	}
	tv, ok := byReason["type"]
	if !ok {
		t.Fatalf("no type violation in %+v", m.Violations)
	}
	if tv.SourcePath != "bad_date.md" || tv.Key != "updated" || tv.Value != "someday" {
		t.Errorf("type violation = %+v, want bad_date.md/updated/someday", tv)
	}
	if tv.Line != 3 {
		t.Errorf("type violation line = %d, want 3", tv.Line)
	}
	ev, ok := byReason["enum"]
	if !ok {
		t.Fatalf("no enum violation in %+v", m.Violations)
	}
	if ev.SourcePath != "bad_enum.md" || ev.Key != "severity" || ev.Value != "urgent" {
		t.Errorf("enum violation = %+v, want bad_enum.md/severity/urgent", ev)
	}
	if ev.Line != 3 {
		t.Errorf("enum violation line = %d, want 3", ev.Line)
	}
}

func TestRunMetaValidate_Required(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_meta_validate")

	out := captureStdout(t, func() error {
		return runMetaValidate([]string{"--vault", vault, "--require", "status", "--format", "json"})
	})

	var m struct {
		Violations []struct {
			SourcePath string `json:"source_path"`
			Key        string `json:"key"`
			Value      string `json:"value"`
			Line       int    `json:"line"`
			Reason     string `json:"reason"`
		} `json:"violations"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	var missing []string
	for _, v := range m.Violations {
		if v.Reason != "missing" {
			continue
		}
		if v.Key != "status" {
			t.Errorf("missing key = %s, want status", v.Key)
		}
		if v.Value != "" {
			t.Errorf("missing value = %q, want empty", v.Value)
		}
		if v.Line != 1 {
			t.Errorf("missing line = %d, want 1", v.Line)
		}
		missing = append(missing, v.SourcePath)
	}
	if len(missing) != 1 || missing[0] != "missing.md" {
		t.Errorf("missing = %v, want [missing.md]", missing)
	}
}

func TestRunMetaValidate_NothingToCheck(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_build_basic")
	err := runMetaValidate([]string{"--vault", vault})
	if err == nil || !strings.Contains(err.Error(), "nothing to check") {
		t.Fatalf("expected nothing-to-check error, got: %v", err)
	}
}

func TestRunMetaValidate_Profiles(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_meta_validate")
	configPath := filepath.Join(vault, "mdhop.toml")
	config := "[meta]\n[[meta.profiles]]\npath = 'media/*'\nrequire = ['isbn']\n"
	if err := os.WriteFile(configPath, []byte(config), 0o644); err != nil {
		t.Fatalf("write mdhop.toml: %v", err)
	}
	if _, err := core.Build(vault); err != nil {
		t.Fatalf("rebuild: %v", err)
	}

	out := captureStdout(t, func() error {
		return runMetaValidate([]string{"--vault", vault, "--format", "json"})
	})

	var m struct {
		Violations []struct {
			SourcePath string `json:"source_path"`
			Key        string `json:"key"`
			Value      string `json:"value"`
			Reason     string `json:"reason"`
		} `json:"violations"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	var missingISBN []string
	for _, v := range m.Violations {
		if v.Reason == "missing" && v.Key == "isbn" {
			missingISBN = append(missingISBN, v.SourcePath)
		}
	}
	if len(missingISBN) != 1 || missingISBN[0] != "media/book.md" {
		t.Errorf("missing isbn = %v, want [media/book.md]", missingISBN)
	}
}

// --- Graph CLI tests ---

func TestRunGraph_JSONOutput(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_graph")

	out := captureStdout(t, func() error {
		return runGraph([]string{"--vault", vault, "--path", "docs/*"})
	})

	var m struct {
		Nodes []struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"nodes"`
		Edges []struct {
			Source   int64  `json:"source"`
			Target   int64  `json:"target"`
			LinkType string `json:"link_type"`
		} `json:"edges"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if len(m.Nodes) != 3 {
		t.Fatalf("nodes = %v, want 3 docs notes", m.Nodes)
	}
	paths := make(map[int64]string)
	for _, n := range m.Nodes {
		if n.Type != "note" {
			t.Errorf("node type = %q, want note", n.Type)
		}
		paths[n.ID] = n.Path
	}
	gotEdges := make(map[string]bool)
	for _, e := range m.Edges {
		gotEdges[paths[e.Source]+" -> "+paths[e.Target]+" ("+e.LinkType+")"] = true
	}
	for _, w := range []string{
		"docs/a.md -> docs/b.md (wikilink)",
		"docs/a.md -> docs/c.md (frontmatter_path)",
	} {
		if !gotEdges[w] {
			t.Errorf("missing edge %q in %v", w, gotEdges)
		}
	}
	if len(m.Edges) != 2 {
		t.Errorf("edges = %v, want 2 induced edges", m.Edges)
	}
}

func TestRunGraph_JSONPhantomPathEmpty(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_graph")

	out := captureStdout(t, func() error {
		return runGraph([]string{"--vault", vault, "--include-phantoms"})
	})

	var m struct {
		Nodes []struct {
			Type string `json:"type"`
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	found := false
	for _, n := range m.Nodes {
		if n.Type == "phantom" {
			found = true
			if n.Name != "Ghost" {
				t.Errorf("phantom name = %q, want Ghost", n.Name)
			}
			if n.Path != "" {
				t.Errorf("phantom path = %q, want empty string", n.Path)
			}
		}
	}
	if !found {
		t.Errorf("no phantom node in JSON output:\n%s", out)
	}
}

func TestRunGraph_DotOutput(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_graph")

	out := captureStdout(t, func() error {
		return runGraph([]string{"--vault", vault, "--format", "dot", "--include-phantoms"})
	})

	if !strings.HasPrefix(out, "digraph mdhop {") || !strings.HasSuffix(strings.TrimRight(out, "\n"), "}") {
		t.Errorf("not a digraph block:\n%s", out)
	}
	if !strings.Contains(out, `[label="docs/a.md"]`) {
		t.Errorf("missing node label for docs/a.md:\n%s", out)
	}
	if !strings.Contains(out, `[label="(phantom) Ghost"]`) {
		t.Errorf("missing phantom label:\n%s", out)
	}
	if !strings.Contains(out, " -> ") {
		t.Errorf("missing edges:\n%s", out)
	}
}

func TestRunGraph_InvalidFormat(t *testing.T) {
	err := runGraph([]string{"--format", "text"})
	if err == nil || !strings.Contains(err.Error(), "invalid format") {
		t.Errorf("error = %v, want invalid format error", err)
	}
}
