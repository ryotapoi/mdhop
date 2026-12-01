package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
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

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	var err error
	switch os.Args[1] {
	case "migrate":
		err = runMigrate(os.Args[2:])
	case "cache-list":
		err = runCacheList(os.Args[2:])
	case "build":
		err = runBuild(os.Args[2:])
	case "resolve":
		err = runResolve(os.Args[2:])
	case "inspect":
		err = runInspect(os.Args[2:])
	case "query":
		err = runQuery(os.Args[2:])
	case "stats":
		err = runStats(os.Args[2:])
	case "diagnose":
		err = runDiagnose(os.Args[2:])
	case "status":
		err = runStatus(os.Args[2:])
	case "meta-check":
		err = runMetaCheck(os.Args[2:])
	case "meta-validate":
		err = runMetaValidate(os.Args[2:])
	case "delete":
		err = runDelete(os.Args[2:])
	case "update":
		err = runUpdate(os.Args[2:])
	case "set":
		err = runSet(os.Args[2:])
	case "add":
		err = runAdd(os.Args[2:])
	case "move":
		err = runMove(os.Args[2:])
	case "disambiguate":
		err = runDisambiguate(os.Args[2:])
	case "simplify":
		err = runSimplify(os.Args[2:])
	case "repair":
		err = runRepair(os.Args[2:])
	case "convert":
		err = runConvert(os.Args[2:])
	case "search":
		err = runSearch(os.Args[2:])
	case "mentions":
		err = runMentions(os.Args[2:])
	case "reachable":
		err = runReachable(os.Args[2:])
	case "graph":
		err = runGraph(os.Args[2:])
	case "init-meta":
		err = runInitMeta(os.Args[2:])
	case "--version":
		printVersion(os.Stdout)
		return
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", escapeText(os.Args[1]))
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprint(os.Stderr, formatCommandError(os.Args[1], err))
		os.Exit(1)
	}
}

func formatCommandError(command string, err error) string {
	var message string
	var record *core.InterruptedMutation
	if errors.As(err, &record) {
		message = interruptedMutationMessage(record) + "\nCheck these paths in Git, then run `mdhop build` for the same vault and index."
	} else {
		message = formatDiagnostic(err)
	}
	return fmt.Sprintf("error: %s: %s\n", escapeText(command), message)
}

func formatDiagnostic(err error) string {
	switch group := err.(type) {
	case *diagnostic.Error:
		return group.Render(escapeText, normalizeTextQuote, formatDiagnostic)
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
		// These parser messages describe syntax without interpolating input.
		switch message {
		case `toml: need a \n after \r`, `toml: windows new line should be \r\n`, `toml: need a character after \`:
			return message
		}
		return escapeText(message)
	case *yaml.TypeError:
		var b strings.Builder
		b.WriteString("yaml: unmarshal errors:")
		for _, line := range group.Errors {
			b.WriteString("\n  ")
			b.WriteString(escapeText(line))
		}
		return b.String()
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

func formatJSONSyntaxError(err *json.SyntaxError) string {
	message := err.Error()
	// The scanners surround an offending token with fixed syntax text.
	for _, prefix := range []string{"invalid character ", "invalid escape sequence ", "invalid surrogate pair "} {
		if suffix, ok := strings.CutPrefix(message, prefix); ok {
			if quoted, err := strconv.QuotedPrefix(suffix); err == nil {
				context := replaceText(suffix[len(quoted):], textControls)
				if quoted[0] == '`' {
					quoted = replaceText(quoted, textControls)
				} else {
					quoted = normalizeTextQuote(quoted)
				}
				return prefix + quoted + context
			}
		}
	}
	return replaceText(message, textControls)
}

func formatDiagnostics(errs []error) string {
	lines := make([]string, len(errs))
	for i, err := range errs {
		lines[i] = formatDiagnostic(err)
	}
	return strings.Join(lines, "\n")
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

func printVersion(w io.Writer) {
	v := version
	if v == "dev" {
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
			v = info.Main.Version
		}
	}
	fmt.Fprintf(w, "mdhop version %s\n", escapeText(v))
}

func printUsage() {
	fmt.Fprint(os.Stderr, `Usage: mdhop <command> [options]

Index Commands:
  cache-list    List default cache folders, sizes, and original vaults
  build         Automatically detect vault changes and update the index
  add           Add new files to the index
  update        Update specified files in the index
  set           Set a single frontmatter key and update the index
  delete        Remove files from the index
  move          Move a file or directory and update links
  disambiguate  Rewrite basename links to full paths
  simplify      Shorten paths while preserving targets
  repair        Repair broken paths to safe vault links
  convert       Convert between wikilink and markdown link formats

Query Commands:
  resolve    Resolve a link from a source file
  inspect    Inspect indexed attributes of one note
  query      Query related information for a node
  search     Search notes by metadata and path conditions
  mentions   Find notes that write a name without linking to it
  reachable  Check link reachability from an entry note
  graph      Export the link graph as JSON or Graphviz dot
  stats      Show vault statistics
  diagnose   Show basename conflicts and phantom nodes
  status     Compare the disk with the current index
  meta-check Check that frontmatter path/wikilink values resolve
  meta-validate Check frontmatter against required keys and declared types

Setup Commands:
  migrate    Migrate legacy YAML and vault-local index to default locations
  init-meta  Generate meta type definitions from preset and/or vault scan

`+indexReadHelp+`
Run 'mdhop <command> --help' for command-specific help.
Commands do not accept positional arguments.
Use 'mdhop --version' for version information.
`)
}
