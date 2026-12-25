package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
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
			name: "all controls", command: "inspect",
			message: "\x00\x01\x02\x03\x04\x05\x06\x07\x08\t\n\x0b\x0c\r\x0e\x0f" +
				"\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f\x7f" +
				"\u0080\u0081\u0082\u0083\u0084\u0085\u0086\u0087\u0088\u0089\u008a\u008b\u008c\u008d\u008e\u008f" +
				"\u0090\u0091\u0092\u0093\u0094\u0095\u0096\u0097\u0098\u0099\u009a\u009b\u009c\u009d\u009e\u009f",
			want: "error: inspect: " +
				"\\u0000\\u0001\\u0002\\u0003\\u0004\\u0005\\u0006\\u0007\\b\\t\\n\\u000b\\f\\r\\u000e\\u000f" +
				"\\u0010\\u0011\\u0012\\u0013\\u0014\\u0015\\u0016\\u0017\\u0018\\u0019\\u001a\\u001b\\u001c\\u001d\\u001e\\u001f\\u007f" +
				"\\u0080\\u0081\\u0082\\u0083\\u0084\\u0085\\u0086\\u0087\\u0088\\u0089\\u008a\\u008b\\u008c\\u008d\\u008e\\u008f" +
				"\\u0090\\u0091\\u0092\\u0093\\u0094\\u0095\\u0096\\u0097\\u0098\\u0099\\u009a\\u009b\\u009c\\u009d\\u009e\\u009f\n",
		},
		{
			name: "unicode and literal backslashes", command: "inspect",
			message: "日本語 😀 é: \"missing\\u001b.md\"\\n  C:\\notes\\t.md\n",
			want:    "error: inspect: 日本語 😀 é: \"missing\\\\u001b.md\"\\\\n  C:\\\\notes\\\\t.md\\n\n",
		},
		{
			name: "command controls", command: "inspect\t\x1b", message: "failure",
			want: "error: inspect\\t\\u001b: failure\n",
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
		{"search", runSearch, nil},
		{"mentions", runMentions, []string{"--file", "A.md"}},
		{"reachable", runReachable, []string{"--from", "A.md"}},
		{"inspect", runInspect, []string{"--file", "A.md"}},
		{"status", runStatus, nil},
		{"meta-check", runMetaCheck, []string{"--key", "sources"}},
		{"meta-validate", runMetaValidate, []string{"--require", "status"}},
		{"set", runSet, []string{"--file", "A.md", "--key", "reviewed", "--value", "done"}},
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

func TestCommandsRejectInvalidArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func([]string) error
		args []string
		want string
	}{
		{"add without file", runAdd, nil, "--file is required"},
		{"update without file", runUpdate, nil, "--file is required"},
		{"delete without file", runDelete, nil, "--file is required"},
		{"set without file", runSet, []string{"--key", "reviewed", "--value", "done"}, "--file is required"},
		{"set without key", runSet, []string{"--file", "A.md", "--value", "done"}, "--key is required"},
		{"set without value", runSet, []string{"--file", "A.md", "--key", "reviewed"}, "exactly one of --value, --date, or --list is required"},
		{"set value and date", runSet, []string{"--file", "A.md", "--key", "reviewed", "--value", "done", "--date", "today"}, "exactly one of --value, --date, or --list is required"},
		{"set invalid date", runSet, []string{"--file", "A.md", "--key", "reviewed", "--date", "yesterday"}, "--date must use relative date syntax"},
		{"move without from", runMove, []string{"--to", "X.md"}, "--from is required"},
		{"move without destination", runMove, []string{"--from", "A.md"}, "--to or --to-template is required"},
		{"move with both destinations", runMove, []string{"--from", "A.md", "--to", "B.md", "--to-template", "{basename}.md"}, "cannot be used together"},
		{"disambiguate without name", runDisambiguate, nil, "--name is required"},
		{"convert without format", runConvert, nil, "--to is required"},
		{"resolve without from", runResolve, []string{"--link", "[[X]]"}, "--from is required"},
		{"resolve without link", runResolve, []string{"--from", "A.md"}, "--link is required"},
		{"resolve field", runResolve, []string{"--from", "A.md", "--link", "[[X]]", "--fields", "type,invalid"}, "unknown resolve field: invalid"},
		{"stats field", runStats, []string{"--fields", "invalid"}, "unknown stats field: invalid"},
		{"diagnose field", runDiagnose, []string{"--fields", "invalid"}, "unknown diagnose field: invalid"},
		{"reachable field", runReachable, []string{"--from", "A.md", "--fields", "invalid"}, "unknown reachable field: invalid"},
		{"search field", runSearch, []string{"--fields", "line"}, "unknown search field: line"},
		{"search empty metadata key", runSearch, []string{"--fields", "meta."}, "unknown search field: meta."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--vault", t.TempDir()}, tc.args...)
			if err := tc.run(args); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func setupVaultForCLI(t *testing.T, name string) string {
	t.Helper()
	root := filepath.Join("..", "..", "testdata", name)
	dst := filepath.Join(t.TempDir(), "vault")
	if err := testutil.CopyDir(root, dst); err != nil {
		t.Fatalf("copy vault: %v", err)
	}
	if _, err := core.BuildWithOptions(dst, core.BuildOptions{}, nil); err != nil {
		t.Fatalf("build: %v", err)
	}
	return dst
}

func buildStrict(vault string, locations ...core.Locations) (*core.BuildResult, error) {
	mode := linkmodel.WikilinkStrict
	return core.BuildWithOptions(vault, core.BuildOptions{WikilinkMode: &mode}, nil, locations...)
}

func TestRunDelete_Rm_FileExists(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_delete")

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

func TestRunSet_RelativeDateOutOfRange(t *testing.T) {
	err := runSet([]string{"--vault", t.TempDir(), "--file", "A.md", "--key", "reviewed", "--date", "today+9223372036854775807y"})
	if !errors.Is(err, core.ErrRelativeDateOutOfRange) {
		t.Errorf("got %v, want an out-of-range error", err)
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
		{"number element", []string{"--file", "A.md", "--key", "aliases", "--list", "[1]"}, "--list must be a JSON string array"},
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

func TestRunSet_ListOutput(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("---\ntitle: A\n---\n# A\n"), 0o644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}
	if _, err := core.BuildWithOptions(vault, core.BuildOptions{}, nil); err != nil {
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
		return runSet([]string{"--vault", vault, "--file", "A.md", "--key", "aliases", "--list",
			`["a\u001bb","c\u009bd","\\u009b","日本語"]`})
	})
	_, list, ok := strings.Cut(out, "aliases=")
	if !ok || strings.TrimSuffix(list, "\n") != `["a\u001bb","c\u009bd","\\u009b","日本語"]` {
		t.Fatalf("text output = %q, want compact JSON with escaped controls", out)
	}
	var items []string
	if err := json.Unmarshal([]byte(list), &items); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(items, []string{"a\x1bb", "c\u009bd", `\u009b`, "日本語"}) {
		t.Fatalf("text list decoded as %q", items)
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
	if _, err := core.BuildWithOptions(vault, core.BuildOptions{}, nil); err != nil {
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

	var output struct {
		Added []string `json:"added"`
	}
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

func TestRunDiagnose_RuleResolvedLinks(t *testing.T) {
	vault := t.TempDir()
	for path, content := range map[string]string{"Spec.md": "", "a/Spec.md": "", "a/Note.md": "![[Spec|label]]\n"} {
		file := filepath.Join(vault, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	db := filepath.Join(t.TempDir(), "index.sqlite")
	if _, err := buildStrict(vault, core.Locations{DBPath: db}); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		return captureStdout(t, func() error {
			return runDiagnose(append([]string{"--vault", vault, "--db", db}, args...))
		})
	}

	const field = "rule_resolved_links"
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"selected", []string{"--fields", field}, `[{"source_path":"a/Note.md","line":1,"raw_link":"[[Spec|label]]","name":"Spec","target":"Spec.md","candidates":["Spec.md","a/Spec.md"],"rule":"root"}]`},
		{"empty", []string{"--fields", field, "--exclude", "a/Note.md"}, "[]"},
		{"default", nil, ""},
		{"other field", []string{"--fields", "phantoms"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out map[string]json.RawMessage
			if err := json.Unmarshal([]byte(run(append([]string{"--format", "json"}, tc.args...)...)), &out); err != nil {
				t.Fatal(err)
			}
			raw, present := out[field]
			if present != (tc.want != "") {
				t.Fatalf("JSON field present = %t, output = %v", present, out)
			}
			if present {
				var got, want any
				if err := json.Unmarshal(raw, &got); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("JSON field = %s, want %s", raw, tc.want)
				}
			}
		})
	}

	wantText := "rule_resolved_links:\n- source_path: a/Note.md\n  line: 1\n" +
		"  raw_link: \"[[Spec|label]]\"\n  name: Spec\n  target: Spec.md\n" +
		"  candidates:\n  - Spec.md\n  - a/Spec.md\n  rule: root\n"
	if got := run("--fields", field); got != wantText {
		t.Fatalf("text output = %q, want %q", got, wantText)
	}
	if got := run(); strings.Contains(got, field) {
		t.Fatalf("default text contains optional field: %q", got)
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
	if _, err := core.BuildWithOptions(vault, core.BuildOptions{}, nil); err != nil {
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
}

func TestRunDiagnose_PathAndExcludeFlags(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_diagnose_path")
	for _, tc := range []struct {
		name      string
		flags     []string
		conflicts []string
		phantoms  []string
	}{
		{"path", []string{"--path", "docs/*"}, []string{"Conflict"}, []string{"MissingDoc"}},
		{"exclude", []string{"--exclude", "docs/*"}, nil, []string{"MissingOther"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--vault", vault, "--format", "json"}, tc.flags...)
			out := captureStdout(t, func() error { return runDiagnose(args) })
			var m struct {
				BasenameConflicts []struct {
					Name string `json:"name"`
				} `json:"basename_conflicts"`
				Phantoms []string `json:"phantoms"`
			}
			if err := json.Unmarshal([]byte(out), &m); err != nil {
				t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
			}
			var conflicts []string
			for _, c := range m.BasenameConflicts {
				conflicts = append(conflicts, c.Name)
			}
			if !reflect.DeepEqual(conflicts, tc.conflicts) || !reflect.DeepEqual(m.Phantoms, tc.phantoms) {
				t.Errorf("conflicts = %v, phantoms = %v, want %v, %v", conflicts, m.Phantoms, tc.conflicts, tc.phantoms)
			}
		})
	}
}

func TestVersionOutput(t *testing.T) {
	var buf bytes.Buffer
	if err := printVersionText(newTextErrorWriter(&buf)); err != nil {
		t.Fatalf("printVersionText error = %v", err)
	}
	out := buf.String()
	if out != "mdhop version dev\n" {
		t.Errorf("version output = %q, want %q", out, "mdhop version dev\n")
	}
	if err := printVersionText(newTextErrorWriter(&failingWriter{failAt: 1})); !errors.Is(err, errOutputWrite) {
		t.Errorf("printVersionText error = %v, want %v", err, errOutputWrite)
	}
	if err := printVersionText(newTextErrorWriter(&shortTextWriter{})); !errors.Is(err, io.ErrShortWrite) {
		t.Errorf("printVersionText short write error = %v, want %v", err, io.ErrShortWrite)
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

func TestRunQuery_WhereWithNoConfigHideAndVia(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_query_where")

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
	if got := a.Meta["status"]; len(got) != 1 || got[0] != "active" {
		t.Errorf("A meta.status = %v, want [active]", got)
	}
	if _, ok := a.Meta["priority"]; ok {
		t.Errorf("meta.priority should not be present when only meta.status requested: %v", a.Meta)
	}

	d := byPath["D.md"]
	if len(d.Meta) != 0 {
		t.Errorf("D meta = %v, want empty", d.Meta)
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

func captureStdout(t *testing.T, fn func() error) string {
	t.Helper()
	return captureOutput(t, testutil.Stdout, fn)
}

func captureStderr(t *testing.T, fn func() error) string {
	t.Helper()
	return captureOutput(t, testutil.Stderr, fn)
}

func captureOutput(t *testing.T, stream testutil.ProcessStream, fn func() error) string {
	t.Helper()
	captured, err := testutil.CaptureProcessOutput(t, stream, fn)
	if err != nil {
		t.Fatalf("captured command failed: %v\noutput: %s", err, captured)
	}
	return captured
}

func readCLIFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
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

func TestRunSearch_SampleZeroError(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_search")

	err := runSearch([]string{"--vault", vault, "--sample", "0"})
	if err == nil || !strings.Contains(err.Error(), "sample must be > 0") {
		t.Fatalf("expected sample > 0 error, got: %v", err)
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

	afterNote, err := os.ReadFile(filepath.Join(vault, "Note.md"))
	if err != nil {
		t.Fatalf("read Note.md after: %v", err)
	}
	if string(origNote) != string(afterNote) {
		t.Error("dry-run modified Note.md")
	}
}

func TestRunRepair_PathFilterDryRunJSON(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_repair")
	before := snapshotVaultFiles(t, vault)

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
	if after := snapshotVaultFiles(t, vault); !reflect.DeepEqual(before, after) {
		t.Fatal("dry-run changed vault files")
	}
}

func TestRunSimplify_DryRunJSON(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_simplify")
	before := snapshotVaultFiles(t, vault)

	out := captureStdout(t, func() error {
		return runSimplify([]string{
			"--vault", vault,
			"--file", "A.md",
			"--dry-run",
			"--format", "json",
		})
	})

	type skip struct {
		File    string `json:"file"`
		RawLink string `json:"raw_link"`
	}
	var m struct {
		Rewritten []rewrittenJSON `json:"rewritten"`
		Skipped   []skip          `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	if !slices.Contains(m.Rewritten, rewrittenJSON{File: "A.md", Old: "[[sub/B]]", New: "[[B]]"}) {
		t.Errorf("missing [[sub/B]] rewrite in: %s", out)
	}
	if !slices.ContainsFunc(m.Skipped, func(s skip) bool { return s.File == "A.md" && s.RawLink == "[[dir1/M]]" }) {
		t.Errorf("missing [[dir1/M]] skip in: %s", out)
	}
	if after := snapshotVaultFiles(t, vault); !reflect.DeepEqual(before, after) {
		t.Fatal("dry-run changed vault files")
	}
}

func TestRunInitMeta_WritePreservesConfigAndReportsSkipped(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_init_meta")
	configPath := filepath.Join(vault, "mdhop.toml")
	existing := "[build]\nexclude_paths = ['templates/*']\n\n[exclude]\npaths = ['private/*']\n\n[meta]\n[meta.types]\npriority = 'string'\n"
	if err := os.WriteFile(configPath, []byte(existing), 0o644); err != nil {
		t.Fatalf("write existing config: %v", err)
	}

	stderr := captureStderr(t, func() error {
		return runInitMeta([]string{
			"--vault", vault,
			"--preset",
			"--no-comment",
			"--write",
		})
	})

	if !strings.Contains(stderr, "added 14 type(s)") {
		t.Errorf("stderr = %q, want added report for the first --write", stderr)
	}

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

	stderr = captureStderr(t, func() error {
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
	vault := t.TempDir()
	for path, content := range map[string]string{
		"Start.md":         "[[Alpha -> Beta]]\n",
		"Alpha -> Beta.md": "[[Finish]]\n",
		"Finish.md":        "# Finish\n",
		"Orphan.md":        "# Orphan\n",
	} {
		if err := os.WriteFile(filepath.Join(vault, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := core.BuildWithOptions(vault, core.BuildOptions{}, nil); err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() error {
		return runReachable([]string{"--vault", vault, "--from", "Start.md", "--route"})
	})
	const want = "reachable:\n- Alpha -> Beta.md\n- Finish.md\n- Start.md\nunreachable:\n- Orphan.md\nroutes:\n" +
		"- \"Alpha -> Beta.md\": Start.md -> \"Alpha -> Beta.md\"\n- Finish.md: Start.md -> \"Alpha -> Beta.md\" -> Finish.md\n- Start.md: Start.md\n"
	if out != want {
		t.Errorf("got %q, want %q", out, want)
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
	if string(m["from"]) != `"docs/index.md"` {
		t.Errorf("from = %s, want \"docs/index.md\" even with --fields:\n%s", m["from"], out)
	}
}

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

func TestRunMetaValidate_Required(t *testing.T) {
	vault := setupVaultForCLI(t, "vault_meta_validate")

	out := captureStdout(t, func() error {
		return runMetaValidate([]string{"--vault", vault, "--require", "status", "--format", "json"})
	})

	var m struct {
		Violations []struct {
			SourcePath string `json:"source_path"`
			Key        string `json:"key"`
			Reason     string `json:"reason"`
		} `json:"violations"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json unmarshal: %v\noutput: %s", err, out)
	}
	var missing []string
	for _, v := range m.Violations {
		if v.Reason == "missing" && v.Key == "status" {
			missing = append(missing, v.SourcePath)
		}
	}
	if !reflect.DeepEqual(missing, []string{"missing.md"}) {
		t.Errorf("missing status = %v, want [missing.md]", missing)
	}
}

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

func TestCommandsEscapeTerminalControlsInText(t *testing.T) {
	vault := t.TempDir()
	path := "A\u009bB.md"
	for name, content := range map[string]string{
		path:                 "# Entry\n\n[[Target]]\n",
		"Target.md":          "# Target\n",
		"Mentioned\u0085.md": "Plain A\u009bB here.\n",
	} {
		if err := os.WriteFile(filepath.Join(vault, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	base := []string{"--vault", vault, "--db", filepath.Join(vault, "index.sqlite")}
	if err := runBuild(base); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		run        func([]string) error
		args       []string
	}{
		{"query", `note "A\u009bB.md"`, runQuery, []string{"--file", "Target.md", "--relations", "backlinks"}},
		{"mentions", `note "A\u009bB.md"`, runMentions, []string{"--file", path, "--relations", "incoming"}},
		{"search", `note: A\u009bB.md`, runSearch, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append(slices.Clone(base), tc.args...)
			out := captureStdout(t, func() error { return tc.run(append(args, "--format", "text")) })
			if !strings.Contains(out, tc.want) {
				t.Errorf("text = %q, want %q", out, tc.want)
			}
			for _, r := range out {
				if (r < 0x20 && r != '\n') || (r >= 0x7f && r <= 0x9f) {
					t.Errorf("raw control U+%04X in text %q", r, out)
				}
			}
			out = captureStdout(t, func() error { return tc.run(append(args, "--format", "json")) })
			type nodePath struct {
				Path string `json:"path"`
			}
			var result struct {
				Entry            nodePath
				Backlinks, Items []nodePath
			}
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatal(err)
			}
			nodes := append(append(result.Backlinks, result.Items...), result.Entry)
			if !slices.ContainsFunc(nodes, func(n nodePath) bool { return n.Path == path }) {
				t.Errorf("JSON lost the original path %q: %q", path, out)
			}
		})
	}
}

func TestFormatCommandErrorPreservesDiagnosticLayout(t *testing.T) {
	err := errors.Join(errors.New("first path\nwith \u009b"), errors.New("second path"))
	got := formatCommandError("build\t", fmt.Errorf("rebuild failed: %w", err))
	want := "error: build\\t: rebuild failed: first path\\nwith \\u009b\nsecond path\n"
	if got != want {
		t.Fatalf("diagnostic = %q, want %q", got, want)
	}
}

func TestFormatCommandErrorPreservesParserSyntax(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(root, "cache\x1b")
	t.Setenv("XDG_CACHE_HOME", cache)
	origin := filepath.Join(cache, "mdhop", "vaults", strings.Repeat("a", 64), "origin.json")
	if err := os.MkdirAll(filepath.Dir(origin), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{
		"{\"vault\":\"/a\x1bb\"}",
		`{"vault":"/\u00zz"}`,
		"{\"vault\":\"/\\u00\x1bz\"}",
		"{\"vault\":\"/\\u00\tz\"}",
	} {
		if err := os.WriteFile(origin, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		var value any
		parseErr := json.Unmarshal([]byte(source), &value)
		if parseErr == nil {
			t.Fatalf("expected invalid JSON fixture %q", source)
		}
		want := strings.ReplaceAll(parseErr.Error(), `\x1b`, `\u001b`)
		err := runCacheList(nil)
		if err == nil {
			t.Fatalf("expected invalid JSON origin %q to be rejected", source)
		}
		got := formatCommandError("cache-list", err)
		if !strings.Contains(got, `cache\u001b/mdhop/vaults/`) ||
			!strings.HasSuffix(got, "origin.json: "+want+"\n") {
			t.Errorf("cache diagnostic = %q, want %q", got, want)
		}
	}

	config := filepath.Join(root, "broken\x1b.toml")
	db := filepath.Join(root, "index.sqlite")
	for _, tc := range []struct{ source, diagnostic string }{
		{"key = \"\"\"\ra\"\"\"", `need a \n after \r`},
		{"key = \"a\"\rkey = \"b\"\n", `windows new line should be \r\n`},
		{"key = \"abc\\", `need a character after \`},
		{"\x1b = 1\n", `invalid character at start of key: \u001b`},
	} {
		if err := os.WriteFile(config, []byte(tc.source), 0o600); err != nil {
			t.Fatal(err)
		}
		err := runBuild([]string{"--vault", root, "--db", db, "--config", config})
		if err == nil {
			t.Fatalf("expected invalid TOML %q to be rejected", tc.source)
		}
		suffix := `broken\u001b.toml: toml: ` + tc.diagnostic + "\n"
		if got := formatCommandError("build", err); !strings.HasSuffix(got, suffix) {
			t.Errorf("build diagnostic = %q, want suffix %q", got, suffix)
		}
	}
}

func TestFormatCommandErrorPreservesDistinctUnicodePathSpellings(t *testing.T) {
	nfc := "Café\x1b.md"
	nfd := "Cafe\u0301\x1b.md"
	const shape = "ambiguous normalized disk path: %s (disk entries: %+q and %+q)"
	err := diagnostic.Errorf(shape, nfc, nfc, nfd)
	if got, want := err.Error(), fmt.Sprintf(shape, nfc, nfc, nfd); got != want {
		t.Fatalf("raw diagnostic = %q, want %q", got, want)
	}
	want := `error: build: ambiguous normalized disk path: Café\u001b.md (disk entries: "Caf\u00e9\u001b.md" and "Cafe\u0301\u001b.md")` + "\n"
	if got := formatCommandError("build", err); got != want {
		t.Fatalf("terminal diagnostic = %q, want %q", got, want)
	}
}

func TestCommandDiagnosticsEscapeValues(t *testing.T) {
	vault := t.TempDir()
	base := []string{"--vault", vault, "--db", filepath.Join(vault, "index.sqlite")}
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte("[meta.types]\nreviewed = 'date'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	note := "A\".md"
	if err := os.WriteFile(filepath.Join(vault, note), []byte("---\nreviewed: \"a\\u001bb\"\n---\nline\xff\u2028\u202e\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, build := range []string{"full", "no-op"} {
		stderr := captureStderr(t, func() error { return runBuild(base) })
		want := `warning: A".md:2: cannot parse "a\u001bb" as date (key=reviewed)` + "\n"
		if stderr != want {
			t.Fatalf("%s build stderr = %q, want %q", build, stderr, want)
		}
	}

	usage := captureStderr(t, func() error {
		if err := runSearch([]string{"--help"}); !errors.Is(err, flag.ErrHelp) {
			t.Fatalf("search --help returned %v, want flag.ErrHelp", err)
		}
		return nil
	})
	if !strings.HasPrefix(usage, "Usage: mdhop search ") {
		t.Fatalf("search --help stderr = %q, want search usage", usage)
	}
	for _, tc := range []struct {
		label, value, want string
	}{
		{"control", "a\x1bb", `"a\u001bb"`},
		{"literal", `a\u001bb`, `"a\\u001bb"`},
		{"invalid byte", "a\xffb", `"a\xffb"`},
	} {
		t.Run(tc.label, func(t *testing.T) {
			var err error
			stderr := captureStderr(t, func() error {
				err = runSearch(append(slices.Clone(base), "--limit", tc.value))
				return nil
			})
			if err == nil {
				t.Fatal("invalid --limit succeeded")
			}
			if stderr != usage {
				t.Fatalf("stderr before final diagnostic = %q, want help text only", stderr)
			}
			want := "error: search: invalid value " + tc.want + " for flag -limit: parse error\n"
			if got := formatCommandError("search", err); got != want {
				t.Fatalf("final diagnostic = %q, want %q", got, want)
			}
		})
	}

	out := captureStdout(t, func() error {
		return runInspect(append(slices.Clone(base), "--file", note, "--include-head", "1"))
	})
	if !strings.Contains(out, `"line\xff\u2028\u202e"`) {
		t.Fatalf("nonprinting body data was not shown with visible escapes: %q", out)
	}
}
