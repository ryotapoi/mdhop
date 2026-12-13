package main

import (
	"flag"
	"os"

	"github.com/ryotapoi/mdhop/internal/core"
)

const metaCheckHelp = `Usage: mdhop meta-check --key <name> [--key <name>...] [--kind path|wikilink|auto] [--path <glob>...] [--exclude <glob>...] [--vault <path>] [--format json|text]

Check whether frontmatter values resolve to real vault paths or wikilinks.
URLs and file or directory references outside the vault are skipped.
Wikilink values must be exactly one [[target]]; array elements are checked separately.
Auto skips ordinary strings containing complete wikilinks; explicit wikilink
reports not_wikilink for multiple links, prose, or surrounding whitespace.
Auto and wikilink skip values containing complete wikilinks in YAML block scalars
(| or >) when the saved note matches the indexed source. If the scalar style
cannot be confirmed, the check uses the decoded value from the index.

In off mode, --kind wikilink is unavailable and auto skips wikilink-shaped values.

When the check completes successfully, the exit code is 0 whether or not
issues are reported. Use the output to determine the number of issues.

Options:
  --db <path>      Index DB path. Default: <cache>/mdhop/vaults/<vault-hash>/index.sqlite.
  --config <path>  Read only this config file. Default: <vault>/mdhop.toml; missing default allowed.
  --key <name>               Required, repeatable. Frontmatter key to inspect.
  --kind path|wikilink|auto  Optional. Interpret values as raw paths, wikilinks, or auto-detect per value. Default: path.
  --path <glob>         Optional, repeatable. Include source notes whose paths match any glob.
  --exclude <glob>      Optional, repeatable. Exclude source notes whose paths match the glob.
  --vault <path>        Optional. Vault root directory. Default: ".".
  --format json|text    Optional. Output format. Default: text.

Output fields:
  issues[]     One item per unresolved value.
  source_path  Note containing the frontmatter value.
  key          Frontmatter key.
  value        Unresolved value.
  line         1-based source line where the value starts, from the index snapshot.
  reason       not_found, ambiguous, or not_wikilink.

Text output also includes location: <source_path>:<line>. Rebuild with
mdhop build after upgrading an existing index to store line information.

Location paths may be absolute or relative to the current directory.
Note paths and configuration globs remain relative to the vault.

Examples:
  mdhop meta-check --key sources --kind path --format json
  mdhop meta-check --key related --kind wikilink --format json
  mdhop meta-check --key sources --kind auto --format json
  mdhop meta-check --key sources --path "docs/*" --format json

`

func runMetaCheck(args []string) error {
	fs := flag.NewFlagSet("meta-check", flag.ContinueOnError)
	fs.Usage = commandUsage(fs, metaCheckHelp+indexReadHelp)
	vault := fs.String("vault", ".", "vault root directory")
	db := fs.String("db", "", "index database path (relative to current directory)")
	config := fs.String("config", "", "configuration file path (relative to current directory)")
	format := fs.String("format", "text", "output format (json or text)")
	kind := fs.String("kind", "path", "value interpretation (path, wikilink, or auto)")
	var keys multiString
	var pathPatterns multiString
	var excludePaths multiString
	fs.Var(&keys, "key", "frontmatter key to check (repeatable, required)")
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

	result, err := configured.MetaCheck(core.MetaCheckOptions{
		Keys:    keys,
		Kind:    core.MetaValueKind(*kind),
		Path:    pathPatterns,
		Exclude: excludePaths,
	})
	if err != nil {
		return err
	}

	switch *format {
	case "json":
		return printMetaCheckJSON(os.Stdout, result)
	default:
		return printMetaCheckText(newTextErrorWriter(os.Stdout), result)
	}
}
