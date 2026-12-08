package main

import (
	"flag"

	"github.com/ryotapoi/mdhop/internal/core"
)

const migrateHelp = `Usage: mdhop migrate [--vault <path>]

Migrate <vault>/mdhop.yaml to mdhop.toml and rebuild the default cache index.
Inherit the old index mode from <vault>/.mdhop/index.sqlite when present.
An old index without a mode is strict. Otherwise use normal build mode selection.
After a successful rebuild, remove the old YAML and <vault>/.mdhop/.
With TOML only, use that file unchanged; without either config, use defaults.

Options:
  --vault <path>  Vault root directory. Default: current directory.

--db, --config, and positional arguments are not accepted.
Both YAML and TOML present is an error; neither file is changed.
Unknown or unconvertible YAML settings are errors. YAML merge keys are unsupported.
All path globs, including query/search filters, are validated before publication.
Converted TOML preserves the legacy YAML file permissions.
In nearest or off mode, build skips affected inputs and warns when it detects
unreadable notes or directories, broken symbolic links, Markdown paths that
resolve to non-regular files such as named pipes or directories, or colliding
Unicode spellings. Migrate stops on these errors in every mode with exit code 1.
Fix the reported cause, then rerun migrate.
Conversion, save, or rebuild failure retains the old YAML, .mdhop/, and any
existing cache index.
A new TOML is rolled back on rebuild failure. Rollback or cleanup failure reports
remaining paths; inspect them before retrying. After cleanup failure, the new
cache index is already published. No stdout output on success; warnings use stderr.
Migrate warns if it finds an interrupted mutation. Publishing the rebuilt default
index clears the record. A rebuild failure preserves it.
Migrate shares <db>.lock with build and other writers of the default index.
A conflict exits immediately with code 1 before migration. Retry when the writer finishes.

Examples:
  mdhop migrate
  mdhop migrate --vault ~/Notes

`

func runMigrate(args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	fs.Usage = commandUsage(fs, migrateHelp)
	vault := fs.String("vault", ".", "vault root directory")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	result, err := core.MigrateWithRecovery(*vault, warnInterruptedMutation)
	if err != nil {
		return err
	}
	printWarnings(result.Warnings)
	return nil
}
