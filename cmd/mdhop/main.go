package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"gopkg.in/yaml.v3"
)

var version = "dev"

type commandKind string

const (
	indexCommand commandKind = "Index"
	queryCommand commandKind = "Query"
	setupCommand commandKind = "Setup"
)

type command struct {
	name        string
	run         func([]string) error
	kind        commandKind
	description string
}

var commands = []command{
	{"cache-list", runCacheList, indexCommand, "List default cache folders, sizes, and original vaults"},
	{"build", runBuild, indexCommand, "Automatically detect vault changes and update the index"},
	{"add", runAdd, indexCommand, "Add new files to the index"},
	{"update", runUpdate, indexCommand, "Update specified files in the index"},
	{"set", runSet, indexCommand, "Set a single frontmatter key and update the index"},
	{"delete", runDelete, indexCommand, "Remove files from the index"},
	{"move", runMove, indexCommand, "Move a file or directory and update links"},
	{"disambiguate", runDisambiguate, indexCommand, "Rewrite basename links to full paths"},
	{"simplify", runSimplify, indexCommand, "Shorten paths while preserving targets"},
	{"repair", runRepair, indexCommand, "Repair broken paths to safe vault links"},
	{"convert", runConvert, indexCommand, "Convert between wikilink and markdown link formats"},
	{"resolve", runResolve, queryCommand, "Resolve a link from a source file"},
	{"inspect", runInspect, queryCommand, "Inspect indexed attributes of one note"},
	{"query", runQuery, queryCommand, "Query related information for a node"},
	{"search", runSearch, queryCommand, "Search notes by metadata and path conditions"},
	{"mentions", runMentions, queryCommand, "Find notes that write a name without linking to it"},
	{"reachable", runReachable, queryCommand, "Check link reachability from an entry note"},
	{"graph", runGraph, queryCommand, "Export the link graph as JSON or Graphviz dot"},
	{"stats", runStats, queryCommand, "Show vault statistics"},
	{"diagnose", runDiagnose, queryCommand, "Show basename conflicts and phantom nodes"},
	{"status", runStatus, queryCommand, "Compare the disk with the current index"},
	{"meta-check", runMetaCheck, queryCommand, "Check that frontmatter path/wikilink values resolve"},
	{"meta-validate", runMetaValidate, queryCommand, "Check frontmatter against required keys and declared types"},
	{"migrate", runMigrate, setupCommand, "Migrate legacy YAML and vault-local index to default locations"},
	{"init-meta", runInitMeta, setupCommand, "Generate meta type definitions from preset and/or vault scan"},
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	name := os.Args[1]
	switch name {
	case "--version":
		if err := printVersionText(newTextErrorWriter(os.Stdout)); err != nil {
			fmt.Fprint(os.Stderr, formatCommandError(name, err))
			os.Exit(1)
		}
		return
	case "help", "--help", "-h":
		printUsage()
		return
	}

	for _, cmd := range commands {
		if cmd.name != name {
			continue
		}
		if err := cmd.run(os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(os.Stderr, formatCommandError(name, err))
			if errors.Is(err, core.ErrIndexRequiresRebuild) || errors.Is(err, core.ErrIndexTooNew) {
				os.Exit(3)
			}
			os.Exit(1)
		}
		return
	}

	fmt.Fprintf(os.Stderr, "unknown command: %s\n", escapeText(name))
	printUsage()
	os.Exit(1)
}

func formatCommandError(command string, err error) string {
	var message string
	var record *core.InterruptedMutation
	if errors.As(err, &record) {
		message = interruptedMutationMessage(record) + "\nCheck these paths in Git, then run `mdhop build` for the same vault and index."
	} else {
		message = string(formatDiagnostic(err))
	}
	if errors.Is(err, core.ErrAmbiguousLink) {
		switch command {
		case "update", "add", "move":
			message += "\nHint: run 'mdhop build --wikilink-mode nearest' for the same vault and index to choose the closest match."
		}
	}
	return fmt.Sprintf("error: %s: %s\n", escapeText(command), message)
}

func formatDiagnostic(err error) terminalText {
	switch group := err.(type) {
	case *diagnostic.Error:
		return terminalText(group.Render(
			func(value string) string { return string(escapeText(value)) },
			func(value string) string { return string(normalizeTextQuote(value)) },
			func(err error) string { return string(formatDiagnostic(err)) },
		))
	case interface{ DiagnosticError() error }:
		return formatDiagnostic(group.DiagnosticError())
	case interface{ DiagnosticErrors() []error }:
		return formatDiagnostics(group.DiagnosticErrors())
	case interface{ Unwrap() []error }:
		return formatDiagnostics(group.Unwrap())
	case *json.SyntaxError:
		return formatJSONSyntaxError(group)
	case *toml.DecodeError:
		message := group.Error()
		switch message {
		case `toml: need a \n after \r`, `toml: windows new line should be \r\n`, `toml: need a character after \`:
			return terminalText(message)
		}
		return escapeText(message)
	case *yaml.TypeError:
		var b strings.Builder
		b.WriteString("yaml: unmarshal errors:")
		for _, line := range group.Errors {
			b.WriteString("\n  ")
			b.WriteString(string(escapeText(line)))
		}
		return terminalText(b.String())
	}

	message := err.Error()
	if cause := errors.Unwrap(err); cause != nil {
		original := cause.Error()
		if display := formatDiagnostic(cause); original != "" && display != escapeText(original) {
			if at := strings.LastIndex(message, original); at >= 0 {
				return escapeText(message[:at]) + display + escapeText(message[at+len(original):])
			}
		}
	}
	return escapeText(message)
}

func formatJSONSyntaxError(err *json.SyntaxError) terminalText {
	message := err.Error()
	for _, prefix := range []string{"invalid character ", "invalid escape sequence ", "invalid surrogate pair "} {
		if suffix, ok := strings.CutPrefix(message, prefix); ok {
			if quoted, err := strconv.QuotedPrefix(suffix); err == nil {
				context := replaceText(suffix[len(quoted):], textControls)
				if quoted[0] == '`' {
					quoted = string(replaceText(quoted, textControls))
				} else {
					quoted = string(normalizeTextQuote(quoted))
				}
				return terminalText(prefix+quoted) + context
			}
		}
	}
	return replaceText(message, textControls)
}

func formatDiagnostics(errs []error) terminalText {
	lines := make([]string, len(errs))
	for i, err := range errs {
		lines[i] = string(formatDiagnostic(err))
	}
	return terminalText(strings.Join(lines, "\n"))
}

func warnInterruptedMutation(record *core.InterruptedMutation) {
	fmt.Fprintf(os.Stderr, "warning: %s\n", interruptedMutationMessage(record))
}

func interruptedMutationMessage(record *core.InterruptedMutation) string {
	var message strings.Builder
	fmt.Fprintf(&message, "interrupted mutation %s", quoteText(record.Op))
	message.WriteString("; files that may have changed:")
	for _, path := range record.Files {
		fmt.Fprintf(&message, "\n  %s", quoteText(path))
	}
	return message.String()
}

func printVersionText(w *textErrorWriter) error {
	v := version
	if v == "dev" {
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
			v = info.Main.Version
		}
	}
	fmt.Fprintf(w, "mdhop version %s\n", escapeText(v))
	return w.err
}

func printUsage() {
	fmt.Fprint(os.Stderr, "Usage: mdhop <command> [options]\n\n")
	for _, group := range []struct {
		kind      commandKind
		nameWidth int
	}{
		{indexCommand, 13},
		{queryCommand, 10},
		{setupCommand, 10},
	} {
		fmt.Fprintf(os.Stderr, "%s Commands:\n", group.kind)
		for _, cmd := range commands {
			if cmd.kind == group.kind {
				fmt.Fprintf(os.Stderr, "  %-*s %s\n", group.nameWidth, cmd.name, cmd.description)
			}
		}
		fmt.Fprintln(os.Stderr)
	}
	fmt.Fprint(os.Stderr, indexReadHelp+`
Run 'mdhop <command> --help' for command-specific help.
Commands do not accept positional arguments.
Use 'mdhop --version' for version information.
`)
}
