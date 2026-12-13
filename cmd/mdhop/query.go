package main

import (
	"flag"
	"os"
	"strings"

	"github.com/ryotapoi/mdhop/internal/core"
)

const queryHelp = `Usage: mdhop query (--file <path>|--tag <name>|--phantom <name>|--name <name>) [options]

Return backlinks, outgoing links, and notes sharing an outgoing target with one entry.

Entry options:
  --file <path>             Note or asset entry by vault-relative path.
  --tag <name>              Tag entry. Leading # is optional.
  --phantom <name>          Phantom entry.
  --name <name>             Auto-detect note, asset, phantom, or tag. Ambiguous names fail.

Options:
  --db <path>      Index DB path. Default: <cache>/mdhop/vaults/<vault-hash>/index.sqlite.
  --config <path>  Read only this config file. Default: <vault>/mdhop.toml; missing default allowed.
  --relations <list>        Comma-separated backlinks,outgoing,twohop. Default: all three.
  --limit <N>               Return at most N targets (N > 0); requires one explicit relation.
  --offset <N>              Skip N targets (N >= 0); requires one explicit relation.
  --via <type:value>        Select one two-hop via node by exact type and identifier.
  --via-path <glob>         Include via paths matching a glob (repeatable).
  --via-tag <tag>           Include via tags (repeatable).
  --exclude-via-path <glob> Exclude via paths matching a glob (repeatable).
  --exclude-via-tag <tag>   Exclude via tags (repeatable).
  --hide-path <glob>        Hide matching note targets and note via nodes (repeatable).
  --hide-tag <tag>          Hide matching tag targets and via nodes (repeatable).
  --no-config-hide          Ignore configured query hide conditions.
  --no-config-via           Ignore configured query via conditions and legacy exclude fallback.
  --link-key <key>          Restrict direct backlinks and outgoing links to a frontmatter key.
  --path <glob>             Include result target paths matching any glob (repeatable).
  --where <expr>            Metadata filter (repeatable; expressions are ANDed).
  --include-title           Include the display title of returned notes.
  --include-head-lines <N> Include the first N plain-text lines of returned notes (N > 0).
  --include-head-chars <N> Include the first N plain-text grapheme clusters of returned notes (N > 0).
  --include-snippet <N>     Include source link lines with N lines of context (N >= 0).
  --include-location        Include the first link's raw text and location for backlinks
                            and two-hop relations.
  --vault <path>            Vault root directory. Default: ".".
  --format json|text        Output format. Default: text.

Relations select output sections. Via conditions select two-hop paths; hide conditions
remove visible note/tag targets and via identifiers. Hidden via nodes can still
discover targets. --via accepts note/asset vault-relative paths, phantom names,
or tag names (with optional #); it does not restrict backlinks or outgoing.
Via include/exclude paths apply to note/asset nodes, and tags to tag nodes.
Repeatable patterns combine with configured patterns; excludes take precedence.
When query.via.exclude is absent, top-level exclude supplies via exclusions.
Globs are case-sensitive, * crosses /, and [] character classes are unsupported.
Quote globs to prevent shell expansion. --path and --where filter targets only;
--link-key filters direct links only. With --path, tags and phantoms without
paths remain in the results and are included in pagination and result counts.

The JSON fields are entry, selected backlinks/outgoing/2hoplink arrays, and page.
Unselected relation fields are absent; selected empty relations are []. Page
next_offset is null at the end. A missing limit returns all remaining targets.

--include-title reads the current files of returned note targets. It returns
title from a nonblank frontmatter string, then from a level-one ATX heading
on the first nonblank body line, then from the filename without its extension.

Choose one of --include-head-lines and --include-head-chars. Both return head as
a string from the current files of returned notes, skipping frontmatter and
leading headings and removing Markdown formatting. Empty previews are "".
The line limit counts blank lines. The character limit replaces consecutive
line breaks with a single space before counting Unicode grapheme clusters.

--include-snippet <N> includes each link's indexed start through end lines,
with up to N context lines before and after. Use 0 for the indexed link lines
alone. Outgoing snippets come from the entry, backlink snippets from the target,
and two-hop snippets from the target's link to each visible via node.
Snippets fail if the source nanosecond modification time or size in bytes differs
from the index. Lines over 65,536 bytes, excluding the line ending, appear as
[line omitted].

--include-location adds raw_link and, when available, location to each backlink
(its first link to the entry) and each two-hop relation (the target's first link
to that via). Outgoing links get neither. On the first indexed linking line,
raw_link comes from the leftmost matching body occurrence or the leftmost
indexed frontmatter link. Frontmatter links omit location.

location is {"start":{"line":L,"column":C},"end":{"line":L,"column":C}}:
1-based physical lines including frontmatter (CRLF is one line break), 1-based
Unicode code point columns, and an exclusive end. A body location requires a
matching nanosecond modification time and size in bytes, and a current
occurrence with the indexed link type, starting physical line, and raw_link. For a reference
link, the definition destination must also match, including its fragment.
The same check applies immediately after an index mutation. If the source is
missing or the check fails, the query keeps the indexed relation and raw_link
and omits location. Text output prints raw_link and location as L:C-L:C.

Body tags keep empty levels between slashes. #a//b indexes #a, #a/, and #a//b.
Use --tag 'a/' for the empty-level ancestor or --tag 'a//b' for the leaf.
Slashes at the end of a source tag are trimmed. A leaf's raw_link is its
recognized spelling in the note, and an ancestor's raw_link is its indexed
prefix. Locations cover the corresponding text.

Run mdhop build before querying an index with an older interpretation.

Location paths may be absolute or relative to the current directory.
Note paths and configuration globs remain relative to the vault.

Examples:
  mdhop query --file Plan.md --format json
  mdhop query --file Plan.md --relations twohop --via note:topics/Design.md
  mdhop query --file Plan.md --relations backlinks --limit 20 --offset 20
  mdhop query --file Plan.md --hide-path 'archive/*' --exclude-via-tag '#private'

`

func runQuery(args []string) error {
	fs := flag.NewFlagSet("query", flag.ContinueOnError)
	fs.Usage = commandUsage(fs, queryHelp+indexReadHelp)
	vault := fs.String("vault", ".", "vault root directory")
	db := fs.String("db", "", "index database path (relative to current directory)")
	config := fs.String("config", "", "configuration file path (relative to current directory)")
	file := fs.String("file", "", "note entry (vault-relative path)")
	tag := fs.String("tag", "", "tag entry")
	phantom := fs.String("phantom", "", "phantom entry")
	name := fs.String("name", "", "auto-detect entry")
	format := fs.String("format", "text", "output format (json or text)")
	relations := fs.String("relations", "", "comma-separated relations")
	includeTitle := fs.Bool("include-title", false, "returned note display title")
	headLines := decimalIntFlag(fs, "include-head-lines", 0, "returned note plain-text lines")
	headChars := decimalIntFlag(fs, "include-head-chars", 0, "returned note plain-text grapheme clusters")
	snippet := decimalIntFlag(fs, "include-snippet", 0, "link context lines")
	limit := decimalIntFlag(fs, "limit", 0, "max targets for one relation")
	offset := decimalIntFlag(fs, "offset", 0, "targets to skip for one relation")
	linkKey := fs.String("link-key", "", "frontmatter key for direct link results")
	includeLocation := fs.Bool("include-location", false, "first link raw text and location")
	noConfigHide := fs.Bool("no-config-hide", false, "ignore configured query hide")
	noConfigVia := fs.Bool("no-config-via", false, "ignore configured query via")
	var via, viaPaths, viaTags, excludeViaPaths, excludeViaTags multiString
	var hidePaths, hideTags, pathPatterns, whereExprs multiString
	fs.Var(&via, "via", "typed two-hop via node")
	fs.Var(&viaPaths, "via-path", "include via path glob (repeatable)")
	fs.Var(&viaTags, "via-tag", "include via tag (repeatable)")
	fs.Var(&excludeViaPaths, "exclude-via-path", "exclude via path glob (repeatable)")
	fs.Var(&excludeViaTags, "exclude-via-tag", "exclude via tag (repeatable)")
	fs.Var(&hidePaths, "hide-path", "hide note path glob (repeatable)")
	fs.Var(&hideTags, "hide-tag", "hide tag (repeatable)")
	fs.Var(&pathPatterns, "path", "include result path glob (repeatable)")
	fs.Var(&whereExprs, "where", "frontmatter filter (repeatable)")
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

	var selected []string
	var pageLimit, pageOffset, includeHeadLines, includeHeadChars, includeSnippet *int
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "relations":
			selected = splitRelations(*relations)
		case "include-head-lines":
			includeHeadLines = headLines
		case "include-head-chars":
			includeHeadChars = headChars
		case "include-snippet":
			includeSnippet = snippet
		case "limit":
			pageLimit = limit
		case "offset":
			pageOffset = offset
		}
	})

	filter, err := core.NewQueryFilter(cfg, core.QueryFilterOptions{
		Hide:         core.ExcludeConfig{Paths: hidePaths, Tags: hideTags},
		ViaInclude:   core.ExcludeConfig{Paths: viaPaths, Tags: viaTags},
		ViaExclude:   core.ExcludeConfig{Paths: excludeViaPaths, Tags: excludeViaTags},
		NoConfigHide: *noConfigHide,
		NoConfigVia:  *noConfigVia,
		Via:          via,
	})
	if err != nil {
		return err
	}
	wc, err := core.ParseWhere(whereExprs, cfg.Meta)
	if err != nil {
		return err
	}

	request, err := core.NewQueryRequest(core.EntrySpec{
		File: *file, Tag: *tag, Phantom: *phantom, Name: *name,
	}, core.QueryOptions{
		Relations:        selected,
		IncludeTitle:     *includeTitle,
		IncludeHeadLines: includeHeadLines,
		IncludeHeadChars: includeHeadChars,
		IncludeSnippet:   includeSnippet,
		IncludeLocation:  *includeLocation,
		Limit:            pageLimit,
		Offset:           pageOffset,
		LinkKey:          *linkKey,
		Path:             pathPatterns,
	})
	if err != nil {
		return err
	}
	result, err := request.Run(*vault, wc, filter, locations)
	if err != nil {
		return err
	}
	if *format == "json" {
		return printQueryJSON(os.Stdout, result)
	}
	return printQueryText(newTextErrorWriter(os.Stdout), result)
}

func splitRelations(raw string) []string {
	if raw == "" {
		return []string{}
	}
	relations := strings.Split(raw, ",")
	for i := range relations {
		relations[i] = strings.TrimSpace(relations[i])
	}
	return relations
}
