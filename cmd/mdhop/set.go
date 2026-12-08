package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/diagnostic"
)

const setHelp = `Usage: mdhop set --file <path> --key <name> (--value <value>|--date <expr>|--list <json-array>) [--vault <path>] [--format json|text]

Set one frontmatter document key and update the index.

Options:
  --db <path>      Index DB path. Default: <cache>/mdhop/vaults/<vault-hash>/index.sqlite.
  --config <path>  Read only this config file. Default: <vault>/mdhop.toml; missing default allowed.
  --file <path>       Required. Vault-relative Markdown file to edit.
  --key <name>        Required. Frontmatter key to set.
  --value <value>     YAML scalar value to write exactly as provided.
  --date <expr>       Relative date expression to expand and write as YYYY-MM-DD. Mutually exclusive with --value.
  --list <json-array> JSON string array to write as a YAML sequence. Mutually exclusive with --value and --date.
  --vault <path>      Optional. Vault root directory. Default: ".".
  --format json|text  Optional. Output format. Default: text.

Behavior notes:
  Exactly one of --value, --date, or --list is required.
  --date supports today, today-90d, today+1d, today-2w, today+3m, and today+1y.
  Files without frontmatter get a new frontmatter block at the start of the file.
  Missing keys are inserted before the closing ---.
  --list replaces the whole value, including an existing scalar or sequence.
  It keeps order, duplicates, and empty strings. [] writes an empty sequence.
  Scalar writes reject existing list values. Duplicate keys are rejected.
  Writes involving anchors or aliases in the target key/value, an anchored root,
  or alias keys are unsupported and rejected before saving. Independent keys
  can still be updated in documents containing anchors and aliases.
  Before saving, set reads the edited frontmatter back. It rejects the write
  if the key does not read back as the requested value or other entries change
  meaning. Examples: frontmatter whose keys are all indented, and frontmatter
  that holds only null or ~.
  Atomic replacement requires write permission on the target's parent directory.
  Files with multiple hard links are rejected.
  In nearest mode, rebuild the index after a case-only external rename before editing the note.
  After a nearest edit, the index also refreshes registered aliases of the saved file.

Output fields:
  file     Edited file path.
  key      Updated key.
  value    JSON string for --value/--date; JSON string array for --list (including []). Text output prints lists as compact JSON arrays.
  created  Whether the key was newly inserted.

Location paths may be absolute or relative to the current directory.
Note paths and configuration globs remain relative to the vault.

` + mutationRecoveryHelp + `Examples:
  mdhop set --file Notes/Design.md --key reviewed --value 2026-07-04 --format json
  mdhop set --file Notes/Design.md --key reviewed --date today-90d
  mdhop set --file Notes/Design.md --key status --value active
  mdhop set --file Notes/Design.md --key aliases --list '["design","proposal"]'

`

func runSet(args []string) error {
	fs := flag.NewFlagSet("set", flag.ContinueOnError)
	fs.Usage = commandUsage(fs, setHelp)
	vault := fs.String("vault", ".", "vault root directory")
	db := fs.String("db", "", "index database path (relative to current directory)")
	config := fs.String("config", "", "configuration file path (relative to current directory)")
	format := fs.String("format", "text", "output format (json or text)")
	file := fs.String("file", "", "file to update")
	key := fs.String("key", "", "frontmatter key to set")
	value := fs.String("value", "", "frontmatter value to write")
	date := fs.String("date", "", "relative date expression to write as YYYY-MM-DD")
	list := fs.String("list", "", "JSON string array to write as a YAML sequence")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	locations := core.Locations{DBPath: *db, ConfigPath: *config}
	result, err := func() (*core.SetResult, error) {
		mutation, err := core.BeginSetWrite(*vault, *file, locations)
		if err != nil {
			return nil, err
		}
		defer mutation.Close()
		if _, err := core.LoadConfig(*vault, locations); err != nil {
			return nil, err
		}
		if err := validateFormat(*format); err != nil {
			return nil, err
		}
		if *file == "" {
			return nil, fmt.Errorf("--file is required")
		}
		if *key == "" {
			return nil, fmt.Errorf("--key is required")
		}
		valueSpecified := false
		dateSpecified := false
		listSpecified := false
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "value":
				valueSpecified = true
			case "date":
				dateSpecified = true
			case "list":
				listSpecified = true
			}
		})
		if (boolToInt(valueSpecified) + boolToInt(dateSpecified) + boolToInt(listSpecified)) != 1 {
			return nil, fmt.Errorf("exactly one of --value, --date, or --list is required")
		}
		writeValue := *value
		var writeList []string
		if valueSpecified {
			if writeValue == "" {
				return nil, fmt.Errorf("--value cannot be empty")
			}
		} else if dateSpecified {
			if *date == "" {
				return nil, fmt.Errorf("--date cannot be empty")
			}
			expanded, err := core.ExpandRelativeDate(*date, time.Now())
			if err != nil {
				return nil, diagnostic.Errorf("--date: %w (value=%s)", err, *date)
			}
			if expanded == "" {
				return nil, fmt.Errorf("--date must use relative date syntax such as today, today-90d, or today+1y")
			}
			writeValue = expanded
		} else {
			var values []any
			if err := json.Unmarshal([]byte(*list), &values); err != nil || values == nil {
				return nil, fmt.Errorf("--list must be a JSON string array")
			}
			writeList = make([]string, len(values))
			for i, item := range values {
				stringValue, ok := item.(string)
				if !ok {
					return nil, fmt.Errorf("--list must be a JSON string array")
				}
				writeList[i] = stringValue
			}
		}
		return mutation.Set(core.SetOptions{
			File:  *file,
			Key:   *key,
			Value: writeValue,
			List:  writeList,
		})
	}()
	if err != nil {
		return err
	}
	printWarnings(result.Warnings)
	return printMutationResult(result.Changed, func() error {
		switch *format {
		case "json":
			return printSetJSON(os.Stdout, result)
		default:
			return printSetText(os.Stdout, result)
		}
	})
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
