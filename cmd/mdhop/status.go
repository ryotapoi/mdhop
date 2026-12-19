package main

import (
	"flag"
	"os"

	"github.com/ryotapoi/mdhop/internal/core"
)

const statusHelp = `Usage: mdhop status [--vault <path>] [--format json|text]

List untracked, modified, and deleted files without changing the vault or index.
Modified lists indexed notes and assets whose nanosecond modification time or
size in bytes differs from the index. Build uses the same file comparison.
Run build --full to pick up edits that preserve both values.
Status omits the contents of directories it cannot scan.
Inputs that a nearest or off build skips with a warning, such as broken
symlinks, non-regular files, unreadable notes, and paths with colliding Unicode
spellings, are omitted when untracked and listed as deleted when indexed. This
also applies to strict indexes.

Options:
  --db <path>      Index DB path. Default: <cache>/mdhop/vaults/<vault-hash>/index.sqlite.
  --config <path>  Read only this config file. Default: <vault>/mdhop.toml; missing default allowed.
  --vault <path>      Optional. Vault root directory. Default: ".".
  --format json|text  Optional. Output format. Default: text.

Location paths may be absolute or relative to the current directory.
Note paths and configuration globs remain relative to the vault.

Examples:
  mdhop status
  mdhop status --format json

`

func runStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.Usage = commandUsage(fs, statusHelp+indexReadHelp)
	vault := fs.String("vault", ".", "vault root directory")
	db := fs.String("db", "", "index database path (relative to current directory)")
	config := fs.String("config", "", "configuration file path (relative to current directory)")
	format := fs.String("format", "text", "output format (json or text)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	locations := core.Locations{DBPath: *db, ConfigPath: *config}
	configured, err := core.LoadVaultConfig(*vault, locations)
	if err != nil {
		return err
	}
	if err := validateFormat(*format); err != nil {
		return err
	}

	result, err := configured.Status()
	if err != nil {
		return err
	}
	if *format == "json" {
		return printStatusJSON(os.Stdout, result)
	}
	return printStatusText(newTextErrorWriter(os.Stdout), result)
}
