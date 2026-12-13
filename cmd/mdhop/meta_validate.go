package main

import (
	"flag"
	"os"

	"github.com/ryotapoi/mdhop/internal/core"
)

const metaValidateHelp = `Usage: mdhop meta-validate [--require <key>...] [--path <glob>...] [--exclude <glob>...] [--vault <path>] [--format json|text]

Validate frontmatter against required keys and mdhop.toml meta type declarations.

When the check completes successfully, the exit code is 0 whether or not
violations are reported. Use the output to determine the number of violations.

Options:
  --db <path>      Index DB path. Default: <cache>/mdhop/vaults/<vault-hash>/index.sqlite.
  --config <path>  Read only this config file. Default: <vault>/mdhop.toml; missing default allowed.
  --require <key>     Optional, repeatable. Require a non-empty value for this key; overrides mdhop.toml meta.profiles for this run only.
  --path <glob>       Optional, repeatable. Include source notes whose paths match any glob.
  --exclude <glob>    Optional, repeatable. Exclude source notes whose paths match the glob.
  --vault <path>      Optional. Vault root directory. Default: ".".
  --format json|text  Optional. Output format. Default: text.

Behavior notes:
  Fails if there is no --require, no mdhop.toml meta.profiles, and no non-string meta.types declaration.

Output fields:
  violations[]  One item per schema violation.
  source_path   Note containing the violation.
  key           Frontmatter key.
  value         Invalid value when applicable.
  line          1-based source line where the value starts, from the index snapshot.
  reason        missing, type, or enum.

Missing values use line 1 as the note editing start point. Text output also includes
location: <source_path>:<line>. Rebuild with mdhop build after upgrading an existing
index to store line information.

Location paths may be absolute or relative to the current directory.
Note paths and configuration globs remain relative to the vault.

Examples:
  mdhop meta-validate --require type --require status --format json
  mdhop meta-validate --format json

`

func runMetaValidate(args []string) error {
	fs := flag.NewFlagSet("meta-validate", flag.ContinueOnError)
	fs.Usage = commandUsage(fs, metaValidateHelp+indexReadHelp)
	vault := fs.String("vault", ".", "vault root directory")
	db := fs.String("db", "", "index database path (relative to current directory)")
	config := fs.String("config", "", "configuration file path (relative to current directory)")
	format := fs.String("format", "text", "output format (json or text)")
	var require multiString
	var pathPatterns multiString
	var excludePaths multiString
	fs.Var(&require, "require", "frontmatter key that must hold a non-empty value; overrides mdhop.toml meta.profiles for this run only, not persisted (repeatable)")
	fs.Var(&pathPatterns, "path", "restrict source notes to paths matching glob (repeatable)")
	fs.Var(&excludePaths, "exclude", "exclude source notes matching glob (repeatable)")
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

	result, err := configured.MetaValidate(core.MetaValidateOptions{
		Require: require,
		Path:    pathPatterns,
		Exclude: excludePaths,
	})
	if err != nil {
		return err
	}

	switch *format {
	case "json":
		return printMetaValidateJSON(os.Stdout, result)
	default:
		return printMetaValidateText(newTextErrorWriter(os.Stdout), result)
	}
}
