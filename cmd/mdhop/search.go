package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/core"
)

const searchHelp = `Usage: mdhop search [--where <expr>...] [--path <glob>...] [options]

Search existing notes without an entry node.

Options:
  --db <path>      Index DB path. Default: <cache>/mdhop/vaults/<vault-hash>/index.sqlite.
  --config <path>  Read only this config file. Default: <vault>/mdhop.toml; missing default allowed.
  --where <expr>       Optional, repeatable. Metadata filter using the same syntax as query. Multiple --where flags are ANDed; use " || " inside one expression for OR.
  --path <glob>        Optional, repeatable. Include note paths matching any glob.
  --exclude <glob>     Optional, repeatable. Exclude note paths matching the glob.
  --no-exclude         Ignore mdhop.toml exclude settings.
  --sort <key|-key>    Sort by meta.<key> or a computed field. Prefix - for descending.
                       Computed fields: lines, outgoing_count, incoming_count, mtime.
                       mtime is the file modification time (seconds) recorded at
                       the last build/update; files are not reread.
  --limit <N>          Limit result count.
  --offset <N>         Skip result rows before returning results.
  --sample <N>         Randomly sample N matches; cannot be combined with --limit, --offset, or --sort.
  --count              Return only the match count; cannot be combined with --fields, --include-head, --sample, --sort, --limit, or --offset.
  --no-tags            Only notes with no tag edges.
  --no-outgoing        Only notes with no outgoing edges.
  --no-incoming        Only notes with no incoming edges.
  --include-head <N>   Include the first N content lines.
  --fields <list>      Optional. meta, meta.<key>, lines, outgoing_count, incoming_count.
  --vault <path>       Optional. Vault root directory. Default: ".".
  --format json|text   Optional. Output format. Default: text.

Fields:
  meta            All frontmatter metadata.
  meta.<key>      One frontmatter key.
  lines           File line count recorded at build/update time.
  outgoing_count  Count of outgoing edges, including tag edges.
  incoming_count  Count of incoming edges.

In head previews, lines over 65,536 bytes, excluding the line ending,
appear as [line omitted].

Text metadata keys and values escape backslash as \\, backspace/tab/LF/form feed/CR as \b/\t/\n/\f/\r,
and other C0/DEL/C1 controls (U+0000–001F, U+007F–009F) as lowercase \u00hh.
The four hex digits represent a Unicode code point, including C1 controls.
Normal Unicode, spaces, and quotes are preserved; no outer quotes are added.
Decode escapes once from left to right to recover the original key or value:
  actual ESC + [2J -> \u001b[2J; literal \u001b -> \\u001b
JSON values and stored metadata are unchanged.

Location paths may be absolute or relative to the current directory.
Note paths and configuration globs remain relative to the vault.

Examples:
  mdhop search --where "status=active" --sort "-meta.priority" --fields meta --format json
  mdhop search --where "status=active || status=review" --format json
  mdhop search --where "updated<today-90d" --count --format json
  mdhop search --where "status=active" --sample 10 --format json

`

func runSearch(args []string) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.Usage = commandUsage(fs, searchHelp+indexReadHelp)
	vault := fs.String("vault", ".", "vault root directory")
	db := fs.String("db", "", "index database path (relative to current directory)")
	config := fs.String("config", "", "configuration file path (relative to current directory)")
	format := fs.String("format", "text", "output format (json or text)")
	fields := fs.String("fields", "", "comma-separated fields to output (meta, meta.<key>, lines, outgoing_count, incoming_count)")
	sortKey := fs.String("sort", "", "sort by meta.<key> or a computed field (lines, outgoing_count, incoming_count, mtime). Prefix - for descending")
	includeHead := decimalIntFlag(fs, "include-head", 0, "include first N lines of each note")
	limit := decimalIntFlag(fs, "limit", 0, "max results (0 = unlimited)")
	offset := decimalIntFlag(fs, "offset", 0, "skip first N results")
	sample := decimalIntFlag(fs, "sample", 0, "randomly return N results from filtered candidates")
	count := fs.Bool("count", false, "return only the filtered result count")
	noTags := fs.Bool("no-tags", false, "only notes with no tag edges")
	noOutgoing := fs.Bool("no-outgoing", false, "only notes with no outgoing edges")
	noIncoming := fs.Bool("no-incoming", false, "only notes with no incoming edges")
	var whereExprs multiString
	var pathPatterns multiString
	var excludePaths multiString
	fs.Var(&whereExprs, "where", "frontmatter filter (repeatable)")
	fs.Var(&pathPatterns, "path", "include paths matching glob (repeatable)")
	fs.Var(&excludePaths, "exclude", "exclude paths matching glob (repeatable)")
	noExclude := fs.Bool("no-exclude", false, "disable config file exclusions")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	locations := core.Locations{DBPath: *db, ConfigPath: *config}
	cfg, err := core.LoadConfig(*vault, locations)
	if err != nil {
		return err
	}
	if err := validateFormat(*format); err != nil {
		return err
	}
	sampleSet, sortSet := false, false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "sample":
			sampleSet = true
		case "sort":
			sortSet = true
		}
	})
	if sampleSet && *sample <= 0 {
		return fmt.Errorf("sample must be > 0")
	}
	if sortSet && *sortKey == "" {
		return fmt.Errorf("empty sort key")
	}

	fieldList := parseFields(*fields)
	if err := validateSearchFields(fieldList); err != nil {
		return err
	}

	var cfgExclude core.ExcludeConfig
	if !*noExclude {
		cfgExclude = cfg.Exclude
	}
	ef, err := core.NewExcludeFilter(cfgExclude, excludePaths, nil)
	if err != nil {
		return err
	}

	wc, err := core.ParseWhere(whereExprs, cfg.Meta)
	if err != nil {
		return err
	}

	opts := core.SearchOptions{
		Fields:      fieldList,
		Path:        pathPatterns,
		Sort:        *sortKey,
		Limit:       *limit,
		Offset:      *offset,
		Sample:      *sample,
		Count:       *count,
		IncludeHead: *includeHead,
		NoTags:      *noTags,
		NoOutgoing:  *noOutgoing,
		NoIncoming:  *noIncoming,
	}

	request, err := core.NewSearchRequest(opts)
	if err != nil {
		return err
	}
	result, err := request.Run(*vault, wc, ef, locations)
	if err != nil {
		return err
	}

	switch *format {
	case "json":
		if *count {
			return printSearchCountJSON(os.Stdout, result.Total)
		}
		return printSearchJSON(os.Stdout, result, fieldList)
	default:
		if *count {
			return printSearchCountText(newTextErrorWriter(os.Stdout), result.Total)
		}
		return printSearchText(newTextErrorWriter(os.Stdout), result, fieldList)
	}
}
