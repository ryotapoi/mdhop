package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/core"
)

const updateHelp = `Usage: mdhop update --file <path> [--file <path>...] [--vault <path>] [--format json|text]

Re-index registered files after editing them. If a registered file is missing on disk, it is handled like delete.
In nearest mode, basename links to missing files may resolve to another candidate.
Update also refreshes registered paths that share a selected file in nearest mode.
Rebuild a nearest index after a case-only external rename on a case-insensitive filesystem.
Links that resolve outside the vault are omitted from the index without warnings.
Use build to automatically detect additions, changes, and deletions across the vault.
After update, the next build regenerates the full index.
Conflicting mdhop writers for the same index are rejected immediately.
If a reader blocks the SQLite commit, update waits for up to 5 seconds.
On timeout it reports SQLITE_BUSY and leaves the indexed data unchanged.

Options:
  --db <path>      Index DB path. Default: <cache>/mdhop/vaults/<vault-hash>/index.sqlite.
  --config <path>  Read only this config file. Default: <vault>/mdhop.toml; missing default allowed.
  --file <path>       Required, repeatable. Vault-relative registered file path to update.
  --vault <path>      Optional. Vault root directory. Default: ".".
  --format json|text  Optional. Output format. Default: text.

Output fields:
  updated    Files re-indexed from disk.
  deleted    Registered nodes removed because no references remain.
  phantomed  Missing files kept as phantom nodes because references remain.

Location paths may be absolute or relative to the current directory.
Note paths and configuration globs remain relative to the vault.

` + mutationRecoveryHelp + `Examples:
  mdhop update --file Notes/Design.md --format json
  mdhop update --file Notes/A.md --file Notes/B.md --format json

`

func runUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.Usage = commandUsage(fs, updateHelp)
	vault := fs.String("vault", ".", "vault root directory")
	db := fs.String("db", "", "index database path (relative to current directory)")
	config := fs.String("config", "", "configuration file path (relative to current directory)")
	format := fs.String("format", "text", "output format (json or text)")
	var files multiString
	fs.Var(&files, "file", "file to update (can be specified multiple times)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	locations := core.Locations{DBPath: *db, ConfigPath: *config}
	result, err := func() (*core.UpdateResult, error) {
		mutation, err := core.BeginIndexWrite(*vault, core.IndexWritePolicy{}, locations)
		if err != nil {
			return nil, err
		}
		defer mutation.Close()
		configured, err := mutation.LoadConfig()
		if err != nil {
			return nil, err
		}
		if err := validateFormat(*format); err != nil {
			return nil, err
		}
		if len(files) == 0 {
			return nil, fmt.Errorf("--file is required")
		}
		return configured.Update(core.UpdateOptions{Files: files})
	}()
	if err != nil {
		return err
	}
	printWarnings(result.Warnings)
	return printMutationResult(true, func() error {
		switch *format {
		case "json":
			return printUpdateJSON(os.Stdout, result)
		default:
			return printUpdateText(os.Stdout, result)
		}
	})
}
