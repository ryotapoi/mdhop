package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

const buildHelp = `Usage: mdhop build [--vault <path>] [--db <path>] [--config <path>] [--wikilink-mode strict|nearest|off] [--full] [--format json|text] [--include-retargeted]

Build the SQLite index, automatically detecting added, changed, and deleted files.
Unchanged notes are not read or parsed. Use --full to read and regenerate everything.
Markdown destinations are source-relative; a leading / starts at the vault root.
Links that resolve outside the vault are omitted from the index without warnings.
Inline Markdown fragments retain literal backticks. Quoted or parenthesized titles are separate.
Inline code spans lines within a paragraph and closes with an equal-length
backtick run. The index skips closed spans and treats unmatched runs as text.
Run mdhop build before reading or updating an index with an older interpretation.
The rebuild also reparses unchanged notes. Build retains the saved mode from
supported indexes at version 21 or later. It uses strict for version 20 and
earlier indexes.

Select the first available wikilink mode from --wikilink-mode, TOML
[build] wikilink_mode, and the selected DB. The default is nearest.
If you delete the default cache or move the vault to an uncached path, a new
index uses nearest unless a mode is specified. The same explicit DB can still
supply its saved mode after a vault move. To keep strict when creating a new
index, set wikilink_mode = "strict" under [build] in the vault's mdhop.toml.

Strict prefers root files and rejects ambiguity without a root candidate. Nearest
visits the source directory's direct entries, then subdirectories depth-first
in name order, and repeats from each parent until it finds a match. Names are
compared in NFC ignoring case, with spelling as the tiebreaker. Notes outrank
assets. Off treats wikilinks and embeds as plain text and uses the nearest
rule for bare meta.link_keys values. Path-qualified wikilinks and Markdown retain their path rules.
Mode changes trigger a full rebuild. Use --full with an explicit mode to
recover an index whose mode cannot be read. Stats JSON reports wikilink_mode.

Nearest and off skip unreadable notes or directories, broken symbolic links,
Markdown paths that resolve to non-regular files such as named pipes or
directories, and entries with colliding Unicode spellings. Build warns once per
skipped file or directory and tries again on the next build. Strict stops on
these errors. For a previously indexed note that becomes unreadable with the
same mtime and size, use --full to detect it.

Options:
  --full          Read and parse every note, using the usual mode selection.
  --format json|text  Output format. Default: text.
  --include-retargeted  Compare basename link targets with the previously published index.
  --wikilink-mode strict|nearest|off  Override the configured or indexed wikilink mode.
  --db <path>      Index DB path. Default: <cache>/mdhop/vaults/<vault-hash>/index.sqlite.
  --config <path>  Read only this config file. Default: <vault>/mdhop.toml; missing default allowed.
  --vault <path>  Optional. Vault root directory. Default: ".".

Output:
  Default text has no stdout output unless --include-retargeted is set.
  JSON includes skipped inputs from this build as path/reason objects.
  With --include-retargeted, both formats report whether comparison was possible
  and list each basename link whose target changed from a file to another file
  or a phantom (null). This also works with --full. Reports use the new link
  locations. If you move a source note without mdhop, its links are omitted.
  Warnings, if any, are written to stderr.

Detection compares each file's nanosecond mtime and size with saved values. Moves
are deletion plus addition. Same mtime and size edits/restores are not detected;
use --full, including on filesystems with coarse timestamps.
A missing/old/incomplete index, changed canonical root or index-effective
build/meta settings, or a completed index mutation causes full regeneration.
Query/search-only settings do not. A selected index's interrupted mutation
also forces full regeneration, and a warning lists affected files before the build.
Build uses the files currently on disk, including links that resolve to phantoms.
Review affected files in Git before rebuilding. Successful publication clears the
record. Errors before publication, including ambiguity, retain it and the old index.
Detected input changes during build fail and preserve the old index.
External edits after the final check and changes restored to the same
signature may go undetected.

Location paths may be absolute or relative to the current directory.
Note paths and configuration globs remain relative to the vault.
An explicit config must exist; unreadable or invalid configs are errors.
Legacy mdhop.yaml and .mdhop/ are not used or migrated; use mdhop migrate.
Default builds record the canonical vault root in origin.json beside the DB.
An explicit --db never creates or updates this record. Use cache-list to compare caches.
Rebuild after cache removal or
moving the vault; use --db for separate indexes of the same vault.

The temporary DB is built beside the selected DB and published only on success;
failure before publication preserves the old index. An external DB requires no
writes to the vault.
Alternate spellings of an existing DB use its actual directory entry name.
Hardlinks are indexed as separate assets and retain the old DB after replacement.
On local Ubuntu/macOS filesystems, readers already connected retain the old index,
and readers connecting after replacement see the new completed index.
Build and other writers of the same DB share <db>.lock. Conflicting writers
exit immediately with code 1 and can retry once the active writer finishes.
The lock file stays in place after release. Read-only commands do not take it.

` + indexReadHelp + `

Examples:
  mdhop build
  mdhop build --vault ~/Notes
  mdhop build --vault ~/Notes --full
  mdhop build --vault ./Notes --db ./indexes/notes.sqlite --config ./settings/notes.toml

`

func runBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.Usage = commandUsage(fs, buildHelp)
	vault := fs.String("vault", ".", "vault root directory")
	db := fs.String("db", "", "index database path (relative to current directory)")
	full := fs.Bool("full", false, "regenerate the full index")
	format := fs.String("format", "text", "output format (json or text)")
	retargeted := fs.Bool("include-retargeted", false, "compare basename link targets with the prior index")
	modeValue := fs.String("wikilink-mode", "", "strict, nearest, or off")
	config := fs.String("config", "", "configuration file path (relative to current directory)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if err := validateFormat(*format); err != nil {
		return err
	}
	locations := core.Locations{DBPath: *db, ConfigPath: *config}
	var explicit *linkmodel.WikilinkMode
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "wikilink-mode" {
			mode := linkmodel.WikilinkMode(*modeValue)
			explicit = &mode
		}
	})
	opts := core.BuildOptions{Full: *full, WikilinkMode: explicit, IncludeRetargeted: *retargeted}
	result, err := core.BuildWithOptions(*vault, opts, warnInterruptedMutation, locations)
	if err != nil {
		return err
	}
	printWarnings(result.Warnings)
	for _, skipped := range result.Skipped {
		fmt.Fprintf(os.Stderr, "warning: %s: not indexed: %s\n", escapeText(skipped.Path), escapeText(skipped.Reason))
	}
	if *format == "json" {
		return printBuildJSON(os.Stdout, result)
	}
	return printBuildText(newTextErrorWriter(os.Stdout), result.Comparison)
}
