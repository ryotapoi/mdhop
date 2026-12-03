package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type documentedExample struct {
	line int
	text string
}

func TestDocumentedExamples(t *testing.T) {
	runners := make(map[string]func([]string) error)
	for _, cmd := range commands {
		runners[cmd.name] = cmd.run
	}
	helpSections := 0
	for _, cmd := range commands {
		source := "mdhop " + cmd.name + " --help"
		t.Run(source, func(t *testing.T) {
			var err error
			help := captureStderr(t, func() error {
				err = probeDocumentedFlags(cmd.run, []string{"--help"})
				return nil
			})
			if !errors.Is(err, flag.ErrHelp) {
				t.Fatalf("%s returned %v", source, err)
			}
			if examples, found := helpExamples(help); found {
				helpSections++
				checkDocumentedExamples(t, source, examples, runners)
			}
		})
	}
	if helpSections == 0 {
		t.Error("no Example or Examples sections in command help")
	}

	docs := []string{"README.md", "README.ja.md"}
	repo := os.DirFS("../..")
	if err := fs.WalkDir(repo, "examples/skills", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && strings.EqualFold(filepath.Ext(path), ".md") {
			docs = append(docs, path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(docs) == 2 {
		t.Fatal("no Markdown documents under examples/skills")
	}
	for _, path := range docs {
		t.Run(path, func(t *testing.T) {
			data, err := fs.ReadFile(repo, path)
			if err != nil {
				t.Fatal(err)
			}
			checkDocumentedExamples(t, path, markdownExamples(string(data)), runners)
		})
	}
}

func checkDocumentedExamples(t *testing.T, source string, examples []documentedExample, runners map[string]func([]string) error) {
	t.Helper()
	checked := 0
	for _, example := range examples {
		if slices.Equal(strings.Fields(example.text), []string{"mdhop", "<command>", "--help"}) {
			continue
		}
		checked++
		if err := checkDocumentedExample(t, example.text, runners); err != nil {
			t.Errorf("%s:%d: %s\n  %v", source, example.line, example.text, err)
		}
	}
	if checked == 0 {
		t.Errorf("%s: no concrete mdhop examples", source)
	}
}

func checkDocumentedExample(t *testing.T, invocation string, runners map[string]func([]string) error) error {
	t.Helper()
	words, err := splitDocumentedArgs(invocation)
	if err != nil {
		return err
	}
	if len(words) < 2 {
		return errors.New("missing mdhop command")
	}
	name, args := words[1], words[2:]
	switch name {
	case "--version", "help", "--help", "-h":
		if len(args) != 0 {
			return fmt.Errorf("unexpected argument after %s: %q", name, args[0])
		}
		return nil
	}

	run, ok := runners[name]
	if !ok {
		return fmt.Errorf("unknown command: %q", name)
	}
	captureStderr(t, func() error {
		err = probeDocumentedFlags(run, args)
		if errors.Is(err, flag.ErrHelp) {
			if len(args) != 0 && probeDocumentedFlags(run, args[:len(args)-1]) == nil {
				err = nil
			} else {
				err = errors.New("help must come after all other arguments")
			}
		}
		return nil
	})
	return err
}

func probeDocumentedFlags(run func([]string) error, args []string) error {
	marker := "mdhop-documentation-test"
	for slices.Contains(args, marker+"-first") || slices.Contains(args, marker+"-second") {
		marker += "_"
	}
	first, second := marker+"-first", marker+"-second"

	// Go's flag parser can consume one stop argument as a missing value.
	// The remaining positional argument still makes parseFlags return before any operation.
	err := run(append(slices.Clone(args), first, second))
	switch {
	case err == nil:
		return errors.New("command did not stop at flag parsing")
	case err.Error() == fmt.Sprintf("unexpected positional argument: %q", first):
		return nil
	case err.Error() == fmt.Sprintf("unexpected positional argument: %q", second):
		return fmt.Errorf("missing value for %q", args[len(args)-1])
	default:
		return err
	}
}

func helpExamples(help string) ([]documentedExample, bool) {
	var examples []documentedExample
	found := false
	inExamples := false
	for i, raw := range strings.Split(help, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "Example:" || line == "Examples:":
			found = true
			inExamples = true
		case inExamples && isDocumentedInvocation(line):
			examples = append(examples, documentedExample{i + 1, line})
		case line != "":
			inExamples = false
		}
	}
	return examples, found
}

var (
	documentedFence = regexp.MustCompile("^(?:\x60{3,}|~{3,})")
	documentedTicks = regexp.MustCompile("\x60+")
)

func markdownExamples(markdown string) []documentedExample {
	var examples []documentedExample
	var fence string
	var shell bool
	for i, raw := range strings.Split(markdown, "\n") {
		line := strings.TrimSpace(raw)
		if fence != "" {
			if strings.HasPrefix(line, fence) && strings.Trim(line, fence[:1]) == "" {
				fence = ""
			} else if shell && (line == "mdhop" || isDocumentedInvocation(line)) {
				examples = append(examples, documentedExample{i + 1, line})
			}
			continue
		}
		if marker := documentedFence.FindString(line); marker != "" &&
			(marker[0] == '~' || !strings.ContainsRune(line[len(marker):], '\x60')) {
			fence = marker
			switch strings.TrimSpace(line[len(marker):]) {
			case "", "bash", "sh", "shell", "zsh":
				shell = true
			default:
				shell = false
			}
			continue
		}
		if (strings.HasPrefix(raw, "    ") || strings.HasPrefix(raw, "\t")) && isDocumentedInvocation(line) {
			examples = append(examples, documentedExample{i + 1, line})
		}
		ticks := documentedTicks.FindAllStringIndex(line, -1)
		for start := 0; start < len(ticks); start++ {
			open := ticks[start]
			for end := start + 1; end < len(ticks); end++ {
				close := ticks[end]
				if close[1]-close[0] != open[1]-open[0] {
					continue
				}
				span := strings.TrimSpace(line[open[1]:close[0]])
				if isDocumentedInvocation(span) {
					examples = append(examples, documentedExample{i + 1, span})
				}
				start = end
				break
			}
		}
	}
	return examples
}

func isDocumentedInvocation(text string) bool {
	return strings.HasPrefix(text, "mdhop ") || strings.HasPrefix(text, "mdhop\t")
}

func splitDocumentedArgs(line string) ([]string, error) {
	var args []string
	for line = strings.TrimLeft(line, " \t"); line != ""; line = strings.TrimLeft(line, " \t") {
		var value strings.Builder
		var quote byte
		for len(line) != 0 {
			char := line[0]
			if quote == 0 && (char == ' ' || char == '\t') {
				break
			}
			line = line[1:]
			switch {
			case quote == 0 && (char == '\'' || char == '"'):
				quote = char
			case char == quote && quote != 0:
				quote = 0
			case char == '\\' && quote != '\'':
				if len(line) == 0 {
					return nil, errors.New("unfinished escape")
				}
				if quote == 0 || strings.ContainsRune("$\x60\"\\", rune(line[0])) {
					char, line = line[0], line[1:]
				}
				value.WriteByte(char)
			default:
				value.WriteByte(char)
			}
		}
		if quote != 0 {
			return nil, errors.New("unclosed quote")
		}
		args = append(args, value.String())
	}
	return args, nil
}

func TestDocumentedExampleParsing(t *testing.T) {
	vault := t.TempDir()
	db := filepath.Join(vault, "index.sqlite")
	build := fmt.Sprintf("mdhop build --vault %q --db %q", vault, db)
	runners := map[string]func([]string) error{"build": runBuild, "query": runQuery}
	for _, test := range []struct {
		invocation, wantError string
	}{
		{build, ""},
		{build + " --", ""},
		{build + " --vault", "missing value"},
		{build + " -- other", "unexpected positional argument"},
		{build + " other --help", "unexpected positional argument"},
		{build + " --help --unknown", "help must come after"},
		{build + " --help --help", "help must come after"},
		{build + " --help", ""},
		{"mdhop query --file --help --help", ""},
		{"mdhop query --limit many", "invalid value"},
		{"mdhop --version", ""},
		{"mdhop missing --help", "unknown command"},
	} {
		err := checkDocumentedExample(t, test.invocation, runners)
		if test.wantError == "" {
			if err != nil {
				t.Errorf("%s: %v", test.invocation, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), test.wantError) {
			t.Errorf("%s: got %v, want error containing %q", test.invocation, err, test.wantError)
		}
	}
	if _, err := os.Stat(db); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("example created a database or checking for one failed: %v", err)
	}
}

func TestDocumentedExampleExtraction(t *testing.T) {
	markdown := strings.Join([]string{
		"mdhop query is discussed in prose, and \x60--fields\x60 is a flag.",
		"Run \x60mdhop help\x60 or \x60\x60mdhop --version\x60\x60.",
		"\x60\x60\x60bash",
		"mdhop search --where \"status=active || status=review\" --path 'docs/*'",
		"mdhop set --list '[\"design idea\", \"proposal\"]'",
		"\x60\x60\x60",
		"\x60\x60\x60toml",
		"value = \"\x60mdhop stale\x60\"",
		"\x60\x60\x60",
	}, "\n")
	want := []documentedExample{
		{2, "mdhop help"},
		{2, "mdhop --version"},
		{4, "mdhop search --where \"status=active || status=review\" --path 'docs/*'"},
		{5, "mdhop set --list '[\"design idea\", \"proposal\"]'"},
	}
	if got := markdownExamples(markdown); !slices.Equal(got, want) {
		t.Fatalf("got examples %+v, want %+v", got, want)
	}
	for _, test := range []struct {
		example documentedExample
		want    []string
	}{
		{want[2], []string{"mdhop", "search", "--where", "status=active || status=review", "--path", "docs/*"}},
		{want[3], []string{"mdhop", "set", "--list", "[\"design idea\", \"proposal\"]"}},
	} {
		args, err := splitDocumentedArgs(test.example.text)
		if err != nil || !slices.Equal(args, test.want) {
			t.Errorf("%s: got %q and %v, want %q", test.example.text, args, err, test.want)
		}
	}
}
