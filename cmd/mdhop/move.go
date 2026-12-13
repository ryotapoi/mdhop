package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

const moveHelp = `Usage: mdhop move --from <path> (--to <path>|--to-template <template>) [--dry-run] [--vault <path>] [--format json|text]

Move a registered file or directory and update its links.

Options:
  --db <path>      Index DB path. Default: <cache>/mdhop/vaults/<vault-hash>/index.sqlite.
  --config <path>  Read only this config file. Default: <vault>/mdhop.toml; missing default allowed.
  --from <path>       Required. Vault-relative source file or directory. A trailing / or disk directory enables directory mode.
  --to <path>         Vault-relative destination file or directory. Mutually exclusive with --to-template.
  --to-template <template>
                      Destination template for note moves. Supports {field}, {field|fallback}, {dateField:year}, {dateField:month}, {dateField:day}, date-part fallback such as {dateField:year|2099}, and {basename}.
  --dry-run           Report planned moves, link rewrites, and basename target changes without changing files or the index.
  --vault <path>      Optional. Vault root directory. Default: ".".
  --format json|text  Optional. Output format. Default: text.

Behavior notes:
  In nearest mode, basename links keep their spelling and resolve from each source note after the move. Explicit path links follow moved targets using the shortest path that preserves the destination.
  In off mode, wikilink notation stays as written and Markdown links follow their targets. The dry-run retargeted list is empty.
  Moves cannot change note/asset type across the case-insensitive .md suffix boundary, including already completed disk moves and dry-runs. To change type, rename externally, then run mdhop build to rebuild the index.
  Destination notes need a nonempty filename before the .md suffix. Both --to and expanded --to-template paths reject names such as .md and Folder/.md before any file or index changes, including in dry-runs.
  If registered targets include the selected index DB or its direct auxiliary files, the entire operation fails before any changes. Unregistered index resources remain in place during directory operations.
  Each registered file being moved must match the modification time (including sub-second precision) and size recorded in the index.
  Other files can still have their links rewritten if their modification time or size differs from the index.
  If --from is missing on disk and --to already exists, the move is treated as already completed and only link rewrites plus DB updates are performed.
  Existing --to paths on disk fail when --from still exists; an already completed disk move can be reconciled.
  Directory moves fail when --from and --to contain each other, such as --from sub --to sub/inner.
  Directory moves also move unregistered non-Markdown files outside hidden paths. Unregistered Markdown files remain.
  --to-template is incompatible with --to. In directory mode it expands every registered source note under --from, prevalidates every destination, and moves notes as one batch.
  Template fields are read from indexed source-note frontmatter. Missing fields without fallback, fields with multiple values, invalid date extraction, placeholder values containing /, and empty or vault-escaping expanded destinations fail before Move changes files.
  Configured frontmatter raw paths cannot be rewritten. Move fails if their target would change. In nearest and off modes, configured values containing only a basename can resolve again.
  Rewriting a wikilink inside an inline or reference Markdown label updates that part of the label and preserves both link targets. The index records the updated label.
  Move checks existing link targets in rewritten notes that stay in place and for updated Markdown labels in notes that move. In nearest mode, unchanged basename links can choose a new target during these checks.
  In nearest and off modes, shared file contents are indexed at each registered path. Move rejects rewrites that would change an explicit target at another shared path.
  Move preserves outside destinations by rebasing source-relative links in moved notes, including used reference definitions with or without a title.
  For existing note targets, move rewrites the destination of a used reference definition with a parenthesized title when needed to preserve the target.
  Move fails before changing anything if another indexed reference would resolve differently or become ambiguous.
  Move fails before writing if note priority would change the target of an explicit asset path. In strict mode this check also covers basename links to assets.

Output fields:
  from       Source path for single-file moves.
  to         Destination path for single-file moves.
  moved      Directory-mode moves as an array of from/to pairs.
  rewritten  Link rewrites, including planned rewrites with --dry-run.
  retargeted Basename links that would resolve to a different file or a phantom (only with --dry-run).
             Each entry uses the source path, line, and raw link after the move.
             JSON includes source_path, line, raw_link, name, old_target, and new_target (null for a phantom).

Location paths may be absolute or relative to the current directory.
Note paths and configuration globs remain relative to the vault.

--dry-run can still show a plan while an index mutation is interrupted.

` + mutationRecoveryHelp + `Examples:
  mdhop move --from Notes/Old.md --to Notes/New.md --format json
  mdhop move --from Notes/Project.md --to-template "99-Archive/02-Projects/{client|others}/{updated:year}/{basename}" --format json
  mdhop move --from Notes/ --to-template "99-Archive/{client|others}/{updated:year}/{basename}" --dry-run --format json
  mdhop move --from OldDir/ --to NewDir/ --dry-run --format json

`

func isDirArg(vaultPath, arg string) (bool, error) {
	if strings.HasSuffix(arg, "/") {
		return true, nil
	}
	return core.IsDirectory(vaultPath, arg)
}

func runMove(args []string) error {
	fs := flag.NewFlagSet("move", flag.ContinueOnError)
	fs.Usage = commandUsage(fs, moveHelp)
	vault := fs.String("vault", ".", "vault root directory")
	db := fs.String("db", "", "index database path (relative to current directory)")
	config := fs.String("config", "", "configuration file path (relative to current directory)")
	format := fs.String("format", "text", "output format (json or text)")
	from := fs.String("from", "", "source file path (vault-relative)")
	to := fs.String("to", "", "destination file path (vault-relative)")
	toTemplate := fs.String("to-template", "", "destination template expanded from source frontmatter")
	dryRun := fs.Bool("dry-run", false, "show the move plan without making changes")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	locations := core.Locations{DBPath: *db, ConfigPath: *config}
	execution := func(configured core.ConfiguredVault, mutation *core.IndexOperations) (func() error, error) {
		if err := validateFormat(*format); err != nil {
			return nil, err
		}
		if *from == "" {
			return nil, fmt.Errorf("--from is required")
		}
		if *to == "" && *toTemplate == "" {
			return nil, fmt.Errorf("--to or --to-template is required")
		}
		if *to != "" && *toTemplate != "" {
			return nil, fmt.Errorf("--to and --to-template cannot be used together")
		}

		fromIsDir, err := isDirArg(*vault, *from)
		if err != nil {
			return nil, err
		}
		if *toTemplate != "" {
			opts := core.MoveTemplateOptions{
				From:      *from,
				Template:  *toTemplate,
				Directory: fromIsDir,
			}
			var result *core.MoveDirResult
			if *dryRun {
				result, err = configured.PlanMoveTemplate(opts)
			} else {
				result, err = mutation.MoveTemplate(opts)
			}
			if err != nil {
				return nil, err
			}
			return func() error {
				return printMoveTemplateResult(*format, fromIsDir, result)
			}, nil
		}

		if fromIsDir {
			toIsFile := strings.HasSuffix(strings.ToLower(*to), ".md")
			if toIsFile {
				return nil, fmt.Errorf("--to looks like a file path, use trailing / for directory move")
			}
			fromDir := vaultpath.Normalize(*from).String()
			opts := core.MoveDirOptions{FromDir: fromDir, ToDir: *to}
			var result *core.MoveDirResult
			if *dryRun {
				result, err = configured.PlanMoveDir(opts)
			} else {
				result, err = mutation.MoveDir(opts)
			}
			if err != nil {
				return nil, err
			}
			return func() error {
				return printMoveDirResult(*format, result)
			}, nil
		}

		toIsDir := strings.HasSuffix(*to, "/")
		if toIsDir {
			return nil, fmt.Errorf("cannot use directory destination for single file move")
		}

		opts := core.MoveOptions{From: *from, To: *to}
		var result *core.MoveResult
		if *dryRun {
			result, err = configured.PlanMove(opts)
		} else {
			result, err = mutation.Move(opts)
		}
		if err != nil {
			return nil, err
		}
		return func() error {
			return printMoveFileResult(*format, vaultpath.Normalize(*from).String(), vaultpath.Normalize(*to).String(), result)
		}, nil

	}
	var printResult func() error
	var err error
	if *dryRun {
		configured, configErr := core.LoadVaultConfig(*vault, locations)
		if configErr != nil {
			return configErr
		}
		printResult, err = execution(configured, nil)
	} else {
		printResult, err = core.WithIndexMutation(*vault, locations, func(writer *core.IndexOperations) (func() error, error) {
			return execution(core.ConfiguredVault{}, writer)
		})
	}
	if err != nil {
		return err
	}
	return printMutationResult(!*dryRun, printResult)
}

func printMoveTemplateResult(format string, isDir bool, result *core.MoveDirResult) error {
	if isDir {
		return printMoveDirResult(format, result)
	}
	if len(result.Moved) != 1 {
		return fmt.Errorf("expected one --to-template move, got %d", len(result.Moved))
	}
	moved := result.Moved[0]
	return printMoveFileResult(format, moved.From, moved.To, &core.MoveResult{Rewritten: result.Rewritten, Retargeted: result.Retargeted})
}

func printMoveDirResult(format string, result *core.MoveDirResult) error {
	if format == "json" {
		return printMoveDirJSON(os.Stdout, result)
	}
	return printMoveDirText(newTextErrorWriter(os.Stdout), result)
}

func printMoveFileResult(format, from, to string, result *core.MoveResult) error {
	if format == "json" {
		return printMoveJSON(os.Stdout, from, to, result)
	}
	return printMoveText(newTextErrorWriter(os.Stdout), from, to, result)
}
