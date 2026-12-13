package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/core"
)

const disambiguateHelp = `Usage: mdhop disambiguate --name <basename> [--target <path>] [--file <path>] [--scan] [--vault <path>] [--format json|text]

Rewrite basename wikilinks to explicit paths. In off mode, the command still
requires --name and validates any --file. It succeeds without changes even if
--name and --target do not select a note. Text output is empty and JSON returns
an empty rewritten array.
Unresolved explicit path links and links outside the vault keep their destinations.
Without --file, the index selects only basename links that already point to
the target. In nearest mode, --file pins matching basename links in the
specified files to --target regardless of where they currently resolve.
With the index, rewriting a wikilink inside an inline or reference Markdown
label updates that part of the label in the file and index and preserves both
link targets. The operation fails before writing if a link in a rewritten note
would lose its existing target.

Options:
  --db <path>      Index DB path. Default: <cache>/mdhop/vaults/<vault-hash>/index.sqlite.
  --config <path>  Read only this config file. Default: <vault>/mdhop.toml; missing default allowed.
  --name <basename>   Required. Basename link name to rewrite.
  --target <path>     Required for multiple candidates in strict and nearest modes.
  --file <path>       Optional. Limit rewriting to one vault-relative file.
  --scan              Optional. Scan files without requiring an existing DB; useful before build.
  --vault <path>      Optional. Vault root directory. Default: ".".
  --format json|text  Optional. Output format. Default: text.

Output fields:
  rewritten  Files whose links were rewritten.

Location paths may be absolute or relative to the current directory.
Note paths and configuration globs remain relative to the vault.

--scan can repair ambiguity before build. It uses the selected DB mode when
available, otherwise the configured mode or nearest. It rewrites matching
basename links in the selected files, or throughout the vault without --file,
to the selected target. The index is unchanged.

` + mutationRecoveryHelp + `Examples:
  mdhop disambiguate --name a --target Notes/a.md --format json
  mdhop disambiguate --name a --scan --format json
  mdhop disambiguate --name a --file Notes/Design.md --target Notes/a.md
  mdhop disambiguate --name a --file Notes/Design.md --target a.md

`

func runDisambiguate(args []string) error {
	fs := flag.NewFlagSet("disambiguate", flag.ContinueOnError)
	fs.Usage = commandUsage(fs, disambiguateHelp)
	vault := fs.String("vault", ".", "vault root directory")
	db := fs.String("db", "", "index database path (relative to current directory)")
	config := fs.String("config", "", "configuration file path (relative to current directory)")
	format := fs.String("format", "text", "output format (json or text)")
	name := fs.String("name", "", "basename to disambiguate")
	target := fs.String("target", "", "target file path (required for multiple candidates in strict and nearest modes)")
	scan := fs.Bool("scan", false, "scan files without requiring an index")
	var files multiString
	fs.Var(&files, "file", "limit rewriting to these source files")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	locations := core.Locations{DBPath: *db, ConfigPath: *config}
	execution := func(configured core.ConfiguredVault, mutation *core.IndexOperations) (*core.DisambiguateResult, error) {
		if err := validateFormat(*format); err != nil {
			return nil, err
		}
		if *name == "" {
			return nil, fmt.Errorf("--name is required")
		}
		opts := core.DisambiguateOptions{Name: *name, Target: *target, Files: files}
		if *scan {
			return configured.DisambiguateScan(opts)
		}
		return mutation.Disambiguate(opts)

	}
	var result *core.DisambiguateResult
	var err error
	if *scan {
		configured, configErr := core.LoadVaultConfig(*vault, locations)
		if configErr != nil {
			return configErr
		}
		result, err = execution(configured, nil)
	} else {
		result, err = core.WithIndexMutation(*vault, locations, func(writer *core.IndexOperations) (*core.DisambiguateResult, error) {
			return execution(core.ConfiguredVault{}, writer)
		})
	}
	if err != nil {
		return err
	}
	printResult := func() error {
		if *format == "json" {
			return printRewrittenJSON(os.Stdout, result.Rewritten)
		}
		return printRewrittenText(newTextErrorWriter(os.Stdout), result.Rewritten)
	}
	applied := len(result.Rewritten) > 0
	if *scan {
		return printScanMutationResult(applied, printResult)
	}
	return printMutationResult(applied, printResult)
}
