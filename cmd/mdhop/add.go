package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/core"
)

const addHelp = `Usage: mdhop add --file <path> [--file <path>...] [--no-auto-disambiguate] [--dry-run] [--vault <path>] [--format json|text]

Add newly created Markdown notes (.md, case-insensitive) to the index. Use this after writing the notes.
Links that resolve outside the vault are omitted from the index without warnings.

Options:
  --db <path>      Index DB path. Default: <cache>/mdhop/vaults/<vault-hash>/index.sqlite.
  --config <path>  Read only this config file. Default: <vault>/mdhop.toml; missing default allowed.
  --file <path>              Required, repeatable. Vault-relative Markdown note path to add.
  --no-auto-disambiguate     Optional. In strict mode, disable automatic rewriting on a new basename collision.
  --dry-run                  Optional. Preview additions, promotions, rewrites, and changed basename targets.
  --vault <path>             Optional. Vault root directory. Default: ".".
  --format json|text         Optional. Output format. Default: text.

Behavior notes:
  Non-Markdown inputs fail the entire add before any changes. Use build to register assets.
  The selected index DB and its direct auxiliary files cannot be added. The entire add fails before any changes.
  Registered files passed to --file fail, including alternate casing that reaches the same filesystem entry.
  Alternate casing of the same filesystem entry within one add also fails before any changes.
  In nearest mode, existing basename links keep their spelling and resolve again from each source note.
  In strict mode, files being added fail when they contain ambiguous basename links.
  In strict mode, when basename collisions occur, existing basename links are automatically rewritten to full paths where their meaning can be preserved; --no-auto-disambiguate disables this.
  In strict mode, existing basename links to phantom nodes fail even with auto-disambiguation when the added files contain multiple files with that basename, because there is no safe rewrite target.
  Configured frontmatter raw paths cannot be rewritten. Add fails if their target would change. In nearest mode, configured values containing only a basename can resolve again.
  Rewriting a wikilink inside an inline or reference Markdown label updates that part of the label and preserves both link targets. The index records the updated label.
  Add fails before writing if a link in a rewritten note would lose its existing target.
  Reference definitions cannot be rewritten; add fails before changing anything if an indexed reference would resolve differently or become ambiguous.

Output fields:
  added      Files added as real nodes.
  promoted   Phantom nodes promoted to real files.
  rewritten  Links rewritten during automatic disambiguation.
  retargeted With --dry-run only, existing basename links whose real target would change.
             Includes source_path, line, raw_link, name, old_target, and new_target (null for a phantom).

Dry-run uses the selected index without changing the vault or index.

Location paths may be absolute or relative to the current directory.
Note paths and configuration globs remain relative to the vault.

` + mutationRecoveryHelp + `Examples:
  mdhop add --file Notes/NewNote.md --format json
  mdhop add --file Notes/A.md --file Notes/B.md --format json
  mdhop add --file Notes/NewNote.md --dry-run --format json
  mdhop add --file Notes/NewNote.md --no-auto-disambiguate

`

func runAdd(args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	fs.Usage = commandUsage(fs, addHelp)
	vault := fs.String("vault", ".", "vault root directory")
	db := fs.String("db", "", "index database path (relative to current directory)")
	config := fs.String("config", "", "configuration file path (relative to current directory)")
	format := fs.String("format", "text", "output format (json or text)")
	dryRun := fs.Bool("dry-run", false, "preview without changing notes or the index")
	var files multiString
	fs.Var(&files, "file", "Markdown note to add (can be specified multiple times)")
	noAutoDisambiguate := fs.Bool("no-auto-disambiguate", false,
		"disable automatic link rewriting when basename collision occurs")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	locations := core.Locations{DBPath: *db, ConfigPath: *config}
	execution := func(configured core.ConfiguredVault, mutation *core.IndexOperations) (*core.AddResult, error) {
		if err := validateFormat(*format); err != nil {
			return nil, err
		}
		if len(files) == 0 {
			return nil, fmt.Errorf("--file is required")
		}
		opts := core.AddOptions{
			Files:            files,
			AutoDisambiguate: !*noAutoDisambiguate,
		}
		if *dryRun {
			return configured.PlanAdd(opts)
		}
		return mutation.Add(opts)

	}
	var result *core.AddResult
	var err error
	if *dryRun {
		configured, configErr := core.LoadVaultConfig(*vault, locations)
		if configErr != nil {
			return configErr
		}
		result, err = execution(configured, nil)
	} else {
		result, err = core.WithIndexMutation(*vault, locations, func(writer *core.IndexOperations) (*core.AddResult, error) {
			return execution(core.ConfiguredVault{}, writer)
		})
	}
	if err != nil {
		return err
	}
	printWarnings(result.Warnings)
	return printMutationResult(!*dryRun, func() error {
		switch *format {
		case "json":
			return printAddJSON(os.Stdout, result)
		default:
			return printAddText(newTextErrorWriter(os.Stdout), result)
		}
	})
}
