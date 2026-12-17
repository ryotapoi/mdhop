# mdhop

[![Test](https://github.com/ryotapoi/mdhop/actions/workflows/test.yml/badge.svg)](https://github.com/ryotapoi/mdhop/actions/workflows/test.yml)

A CLI tool that indexes link relationships in Markdown repositories into SQLite. It parses wikilinks, markdown links, tags, and frontmatter in Obsidian Vault-compatible directories, enabling fast navigation to related notes without relying on grep. Designed for both Coding Agents (Claude Code, Codex, etc.) and CLI users.

English · [日本語](README.ja.md)

Frontmatter wikilinks require the entire decoded value of a quoted YAML scalar or each array string element to be a single `[[foo]]`. `related: ["[[Existing]]", "[[Missing]]"]` contains two links; `related: "[[Existing]] [[Missing]]"` and `related: "prose [[foo]]"` remain ordinary metadata strings whose embedded links are neither traversed nor rewritten. `meta-check --kind auto` skips these strings; explicit `--kind wikilink` reports `not_wikilink`. Body parsing and raw paths configured through `meta.link_keys` retain their existing behavior. Run `mdhop build` to fully regenerate old indexes, including unchanged files, and remove obsolete edges and phantoms. Old indexes cannot be read or partially updated.

## Features

- **Pre-indexed, instant responses** — Indexes the entire vault into SQLite. Queries return in milliseconds
- **Backlinks / Two-Hop Links / Tags** — Retrieve related information from any starting note in a single call
- **Wikilink / Markdown link / Tag / Frontmatter support** — Obsidian-compatible link parsing
- **Markdown reference links** — Resolve full, collapsed, and shortcut references using definitions in the same note; include them in indexed link queries
- **Fully local** — No external services required. Pure Go + SQLite
- **Optimized for Coding Agents** — `query --relations`, `inspect --fields`, and `--include-snippet` return only the minimal context needed

## Installation

```bash
go install github.com/ryotapoi/mdhop/cmd/mdhop@latest
```

mdhop supports macOS and Linux. Windows is not supported.

For v0.22.0, run `mdhop migrate` to move legacy configuration and indexes to the new locations. See [Migrating legacy locations](#migrating-legacy-locations).

After upgrading an existing vault to v0.20.0 or v0.21.0, run `mdhop build`. v0.20.0 added stored reference link destinations and refreshed the number sort format changed in v0.19.5. v0.21.0 adds stored table context and an index interpretation version; older indexes require a rebuild.

Markdown destinations `to.md` and `./to.md` point to the source note's directory. `path/to.md`, `./path/to.md`, and `../to.md` are also source-relative; `/path/to.md` starts at the vault root. Reference definitions, images, and assets follow the same rule, without vault-wide basename lookup or a root fallback. Wikilinks and raw frontmatter paths keep their existing interpretation.

Existing Markdown basename and vault-relative links change meaning. Adjust destinations to preserve your intended targets, then run `mdhop build` to rebuild the entire index. Old indexes cannot be queried or incrementally updated. No automatic conversion or compatibility mode is provided.

If mdhop reports that the index interpretation requires a rebuild, run `mdhop build` before querying or incrementally updating it. The rebuild also reparses unchanged notes.

Inline Markdown destinations preserve literal backticks in fragments. Inline code can span lines within a paragraph and closes with a run of the same number of backticks. Unmatched runs are literal text. The index and `mentions` both skip these code spans.

Semver metadata compares dot-separated nonnegative integers numerically from left to right, treating missing trailing components as zero. Integer YAML numbers and strings, arbitrary digit lengths, and arbitrary component counts are accepted: `1 = 1.0 = 1.0.0` and `1 < 1.0.0.0.5 < 1.1 < 100`. Leading zeros and `v` / `V` prefixes do not affect comparison; original values are retained. Prerelease and build metadata remain unsupported. Invalid values retain warnings and string fallback; ascending order places fallbacks before valid semver values and sorts fallbacks lexically. Run `mdhop build` to regenerate the comparison format. Old indexes cannot be queried or partially updated; a normal build regenerates them.

Date metadata retains accepted fractional seconds for comparison up to nanosecond precision (9 digits); excess digits are truncated. Exact seconds also use a fixed 9-digit comparison value, while original values are retained. Timezone-qualified datetimes normalize to UTC and remain distinct from datetimes without a timezone. Date-only values keep their existing date meaning. Run `mdhop build` to fully regenerate old indexes. Old indexes cannot be queried or partially updated; a normal build updates unchanged notes to the new comparison format too.

## Quick Start

```bash
# Navigate to your vault directory
cd /path/to/vault

# Build the index (the index is created in the user cache)
mdhop build

# Get related information for a note
mdhop query --file Notes/Design.md

# Explore by tag
mdhop query --tag '#project'

# Resolve a link
mdhop resolve --from Notes/A.md --link '[[B]]'
```

`mdhop query --include-location` selects candidates from the first line that the index records as linking to the target. For body links, the leftmost matching occurrence supplies `raw_link`. For frontmatter, the leftmost indexed link supplies `raw_link` and the result omits `location`.

For backlinks and two-hop relations, a body location requires matching nanosecond modification time and size in bytes and a current occurrence with the indexed link type, starting physical line, and `raw_link`. Reference links also require the same definition destination, including its fragment. The same check applies immediately after an index mutation. If the source is missing or the check fails, the query keeps the indexed relation and `raw_link` and omits `location`.

Body tags preserve empty levels between slashes. `#a//b` indexes `#a`, `#a/`, and `#a//b` as separate tags. Use `mdhop query --tag 'a/'` for the empty-level ancestor and `mdhop query --tag 'a//b'` for the leaf. Slashes at the end of a source tag are trimmed. With `--include-location`, a leaf's `raw_link` is its recognized source spelling, and an ancestor's `raw_link` is its indexed prefix. The location covers the corresponding text in the note.

To select a clicked indexed occurrence, use `mdhop resolve --from Notes/A.md --link '[[B]]' --line 12`. Optional `--line` accepts only positive integers and matches `line_start` exactly: physical lines start at 1 and include frontmatter, rather than display or wrapped lines. Reference links use the usage line, not the definition line. Keep the indexed raw text unchanged, including escapes, aliases, embeds, fragments, and spaces. With a line, missing matches fail without reparsing or looking at other lines; distinct targets or fragments on the same line are ambiguous. Without a line, resolve tries indexed exact text first and can fall back to normalized matching.

Use the same vault/DB and the saved source used to create the index to obtain the source path, raw text, and physical line. After saving, complete `build` or an appropriate `update`/`add` and obtain positions again. Reference-definition and table-boundary edits also require an index update; configuration or parsing-rule changes require `build`. Do not change the source or index between obtaining positions and resolving. Unsaved buffers, renderers without mapping back to source, and old indexes after line moves cannot guarantee the clicked target. Matching raw text and line does not prove the same source/index generation: resolve does not reread source, check mtime/hash, automatically update, lock, or guarantee snapshots across concurrent edits or index updates. This selection also supports inline/reference Markdown body links whose display text or use-side label spans physical lines in one paragraph. Set `--line` to the starting physical line and pass raw text with its original line endings (including CRLF).

Build, update, and add silently omit links to locations outside the vault from the index. This includes Markdown, reference links, wikilinks, and frontmatter paths. The source retains those destinations. Resolve reports `link not found` with or without `--line`. Disambiguate and repair preserve outside destinations, and meta-check skips outside file and directory references.

### Multiline Markdown link scope

Display text such as `[long description\ncontinued](B.md)` in one paragraph is indexed as one link, preserving its raw text and starting/ending physical lines. Inline destinations remain single-line. Line breaks in full/collapsed/shortcut reference use labels normalize to spaces; definitions retain the supported single-line format. Blank lines, fences, and reference-definition lines terminate the paragraph. Nested/escaped reference labels, multiline destinations/titles/definitions, and multiline wikilinks remain unsupported.

An inline link can place a single-line parenthesized title after a bare destination containing spaces. Escape parentheses inside the title. Use `%20` for spaces in a bare destination before a quoted inline title or a reference-definition title.

Moving an inline destination preserves display line endings and code text. When a used reference definition for an existing note has a parenthesized title, move rewrites only its destination as needed to preserve the target. When moving a note, move also rebases source-relative links to locations outside the vault. This includes used reference definitions with or without a title. The rewrite preserves the original destination. Move rejects changes to the meaning of other reference definitions or configured path-qualified frontmatter values before writing. For configured bare frontmatter values, `strict` protects the target and `nearest` re-resolves it. `convert --to wikilink` leaves display text containing line breaks unchanged.

When `move`, `add`, or index-based `disambiguate` rewrites a wikilink inside an inline or reference Markdown label, that part of the label changes in the file and index. The outer Markdown link keeps its target, including when the target moves. Before writing, these operations check the targets they are required to preserve in rewritten notes that stay in place. A move also checks the outer Markdown target of an affected label from the new source path.

`disambiguate --scan` reads files directly and rewrites matching basename links to the note specified by `--target`. If `--target` is omitted, it uses the sole matching note.

## Commands

| Command | Description |
|---------|-------------|
| `build` | Detect additions, changes, and deletions; use `--full` to regenerate everything |
| `add` | Add new Markdown notes to the index |
| `update` | Update existing files in the index |
| `set` | Set one frontmatter key or relative date and update the index |
| `delete` | Remove files from the index |
| `move` | Reflect file moves and update links, including frontmatter-based destination templates |
| `disambiguate` | Pin basename links to an explicit target path |
| `simplify` | Shorten paths while preserving targets (source-relative for Markdown) |
| `convert` | Convert link format between wikilink and markdown |
| `repair` | Repair broken body path links within the vault |
| `resolve` | Resolve a link to its target |
| `query` | Return backlinks / outgoing / twohop for one node |
| `inspect` | Read indexed tags / metadata and optional head for one note |
| `search` | Find notes vault-wide by frontmatter metadata, path, or isolation filters |
| `mentions` | Find notes that write a note or phantom name without linking to it (reads note bodies) |
| `reachable` | List notes reachable / unreachable from an entry note via links |
| `graph` | Export the link graph as JSON or Graphviz dot |
| `stats` | Show vault statistics (note count, link count, etc.) |
| `diagnose` | Detect basename conflicts and phantom nodes. Use `--fields anchors` for broken heading anchors or `--fields rule_resolved_links` for basename links resolved among multiple candidates. |
| `status` | Compare the disk with the current index without syncing |
| `meta-check` | Check that frontmatter path/wikilink values resolve to real targets |
| `meta-validate` | Check frontmatter against required keys, profiles, and declared `meta.types` |
| `cache-list` | List default cache folders, their disk usage, and original vaults |
| `migrate` | Migrate legacy YAML and vault-local index to default locations |
| `init-meta` | Generate frontmatter type declarations for `mdhop.toml` |

`meta-check`, `meta-validate`, and `diagnose` return exit code 0 when the check completes successfully, whether or not they report findings. Use the output to determine the number of findings.

`meta-check --kind auto` and `--kind wikilink` skip values containing complete wikilinks in YAML block scalars (`|` or `>`) when the saved note matches the indexed source. If the scalar style cannot be confirmed, the check uses the decoded value from the index.

`add` accepts only `.md` paths (case-insensitive). A batch containing any non-Markdown path fails before any changes. Use `build` to register assets.

Use `mdhop add --file Notes/NewNote.md --dry-run --format json` to preview additions, phantom promotions, and link rewrites without changing the vault or index. The preview also reports existing basename links whose real target would change in `retargeted`.

`move` rejects destination notes whose filename is only the `.md` extension (case-insensitive), such as `.md` or `Folder/.md`. This applies to `--to` and expanded `--to-template` paths, including dry-runs.

Use `move --dry-run` to preview a single file, a directory, or a template move without changing the vault or index. The preview shows the moves, planned link rewrites, and basename links whose existing target would change. With `--format json`, these target changes appear in `retargeted`, with `new_target: null` when the link would become a phantom. A moved source note is shown at its destination path.

`--vault <path>` (defaults to the current directory) is common to commands except `cache-list`, which rejects it. Output and field flags vary by command.

Run `mdhop <command> --help` for authoritative command-specific flags, output fields, and examples. Run `mdhop --version` to discover the installed version.

Head previews in `query`, `inspect`, and `search`, and snippets in `query`, read only as far as needed for display. A displayed line over 65,536 bytes, excluding its line ending, appears as one `[line omitted]` line. Head and snippet previews fail if the source differs from the indexed nanosecond modification time or file size.

## Agent Skill Example

An up-to-date Codex/Claude-style skill is available under [`examples/skills/mdhop`](examples/skills/mdhop). It is a thin agent entry point for choosing the right command and then relying on `mdhop <command> --help` for exact flags, output fields, and examples.

```bash
mdhop stats --format json
mdhop status --format json
mdhop search --where "status=active || status=review" --fields meta --format json
mdhop query --file Notes/Design.md --relations backlinks,outgoing --format json
mdhop set --file Notes/Design.md --key reviewed --date today-90d --format json
mdhop move --from Notes/ --to-template "99-Archive/{client|others}/{updated:year}/{basename}" --dry-run --format json
```

## Vault, index, and configuration paths

Except for the dedicated `migrate` command, all commands that use an index or configuration accept `--vault`, `--db`, and `--config`. `--vault` defaults to the current directory; `--db` defaults to `<cache>/mdhop/vaults/<vault-hash>/index.sqlite`. Absolute paths and paths relative to the current directory are accepted. Vault is always the base for note paths, link interpretation, previews, output paths, and configuration globs; it is never inferred from the DB or configuration location.

`<cache>` uses an absolute, nonempty `XDG_CACHE_HOME`; unset, empty, or relative values fall back to `~/.cache` on every supported OS. `<vault-hash>` is the full lowercase SHA-256 of the absolute vault root after resolving symlinks. Relative and symlink aliases of one vault share its index; moving the vault selects a new index. Configuration does not affect this hash: use separate `--db` paths to keep indexes for different configurations.

Use `mdhop cache-list` (or `mdhop cache-list --format json`) without a vault to compare the current default cache folders. It lists real 64-character lowercase hex directories under `<cache>/mdhop/vaults/`, in ascending absolute cache path order. Each entry includes the folder path, its current disk usage, and the original vault. Text uses IEC units and `unknown` for a missing origin; JSON returns an array with `cache_path`, unrounded `size_bytes`, and `vault` (null if unknown). An empty list is empty text or `[]`. Listing does not create or update directories, databases, or records; invalid or unreadable records are errors.

Disk usage sums filesystem allocated blocks × 512 bytes for the folder and every descendant file, directory, and symlink entry, including SQLite auxiliary files, temporary files, and origin records. Symlink targets are not followed; hardlinks count per entry. Measurement reflects current contents without a snapshot guarantee, and shared extents or compression can differ from space recovered by deletion.

A build with omitted `--db` records `{"vault":"/absolute/vault/path"}` in `origin.json` beside the default index, using the canonical vault root used for the hash. `migrate` also records this origin. Explicit `--db` never creates or updates it, even at the default location. Old caches without records remain unknown until a default rebuild. The recorded path is retained after the vault moves or disappears; external databases and past cache roots are not tracked. Cache folders are regenerable: remove a whole folder while mdhop is not using it, then rebuild when needed.

If the cache is deleted or the vault moves, run `mdhop build` again. Normal commands neither use nor migrate or delete the old `<vault>/.mdhop/` directory.

`--config` reads exactly the selected file, with any filename. Otherwise only `<vault>/mdhop.toml` is read; a missing default file means no configuration. Missing explicit files, read failures, TOML syntax or type errors, and invalid metadata settings are errors even when configuration filters are disabled. Files are neither discovered nor merged. `init-meta --write` updates the selected configuration file; an explicitly selected file must already exist.

`search --no-exclude` and `query --no-config-hide` / `--no-config-via` skip pattern validation for the respective disabled configuration filters; they still read and decode the configuration file. Invalid patterns in enabled filters remain errors. `migrate` validates all configuration filters, including those unused by the rebuild.

```sh
mdhop build --vault ./Notes --db ./indexes/notes.sqlite --config ./settings/notes.toml
mdhop query --vault ./Notes --db ./indexes/notes.sqlite --config ./settings/notes.toml --file Index.md
```

With an external DB, build and reference commands require no write permission on the vault and create no index or temporary files there. Builds complete a private DB beside the selected DB and publish it only after commit and close. A failed rebuild preserves the previous index. Index and status scans and directory note mutations exclude the selected DB and its auxiliary files. Hardlinks are separate assets. After a build replaces the selected DB, its hardlinks retain the old DB. Deleting or moving notes preserves the index location. `add` rejects the selected DB and its auxiliary files; delete and move reject an already indexed DB resource before changing files or the index, including template moves. File rewrite scans read only the selected DB’s wikilink mode. With an explicit `--db`, scans exclude the DB and its auxiliary and temporary files by their actual names. Configuration generation uses the same file exclusions and does not open the DB.

`build`, `build --full`, `migrate`, commands that modify the index, and link rewrites by `convert`, `repair`, `simplify`, and `disambiguate --scan` share an exclusive lock on the selected DB. Scan rewrites can create the lock before the DB exists. Dry runs do not acquire it. A competing writer exits immediately with code 1 and identifies the lock path. Retry after the active writer finishes. The lock file (`<db>.lock`) stays beside the DB after release. An explicit `--config` must point to a separate file. The operating system releases the lock when the process exits. Read commands do not acquire this lock. Concurrent changes to the same vault through different DBs are outside this guarantee. When the filesystem resolves another spelling of `--db` to the existing DB, mdhop uses the actual directory entry names of the DB and its existing auxiliary files. New auxiliary files use the DB's actual name. Index exclusions and configuration placement checks use the resolved names.

Each invocation of `status`, `stats`, `diagnose`, `query`, `search`, `mentions`, `inspect`, `graph`, `resolve`, `reachable`, `meta-check`, or `meta-validate` reads one committed snapshot of the selected index. On local Ubuntu and macOS filesystems, readers connected before publication finish reading the old index. Readers that connect after replacement see the new index. Commands read note bodies from disk and continue to check previews for stale index positions.

Index-dependent commands exit with code `3` if the selected index is missing or incompatible. For a missing or older incompatible index, run `mdhop build` for the same vault and index. If the index version is newer than mdhop supports, commands that open it, including build, migrate, and file rewrite scans, exit with code `3` and leave it intact. Use a newer version of mdhop to work with the index.

If `set`, `move`, `add`, `delete`, `update`, `disambiguate`, `simplify`, `repair`, or `convert` applies changes and then cannot write its result to stdout, including on a broken pipe, it reports `changes applied` and the write error on stderr and exits with code `1`. A direct scan that rewrites notes also prints the hint to run `mdhop build` to update the index.

Both readers and writers use a fixed 5-second SQLite busy timeout. An index commit blocked by a reader can complete when that reader finishes within the timeout. If the wait expires, the writer returns `SQLITE_BUSY` and leaves the indexed data unchanged. A new reader blocked by a pending commit also returns `SQLITE_BUSY` if its SQLite timeout expires.

## Migrating legacy locations

Run `mdhop migrate` inside the vault, or `mdhop migrate --vault ./Notes`. Targets are fixed to the vault-root `mdhop.yaml`, `mdhop.toml`, `.mdhop/`, and that vault's default cache DB. `--db`, `--config`, and positional arguments are rejected.

With YAML, migrate converts and validates all settings, saves TOML, and fully rebuilds the index using it. With TOML only, it uses that file unchanged. The rebuilt index inherits the mode of `.mdhop/index.sqlite` when present. A legacy index with no mode is strict. Without a legacy index, normal build mode selection applies. Only after a successful rebuild does it delete legacy YAML and `.mdhop/`. The new index excludes the YAML asset and resolves links against the final file set. Success produces no stdout; warnings use stderr.

If YAML and TOML both exist, migration fails and preserves both files. Preserve both, decide which configuration to use, and move one outside the vault before retrying. Unknown fields, invalid values, multiple YAML documents, and YAML merge keys are errors. Symlinks at the fixed targets and cache locations inside the directory scheduled for deletion are also rejected.

Conversion, save, or rebuild failures retain the old YAML, `.mdhop/`, and existing cache index; newly generated TOML is removed on failure. If rollback fails, the error reports the remaining TOML path: preserve the YAML, inspect and move the generated TOML aside, then retry. Cleanup failure is an error with the new cache already published and some old files possibly remaining. Inspect reported paths and fix permissions; if both configuration files remain, preserve and move the old YAML aside before retrying. Normal reference commands can use the new TOML and cache. Migrate shares the writer lock for the vault's default index.

In nearest and off modes, build warns and skips unreadable notes or directories, broken symbolic links, Markdown paths that resolve to non-regular files such as named pipes or directories, and colliding Unicode spellings. Strict build and migrate in every mode fail on these inputs. Fix the reported cause before retrying migrate.

## Automatic incremental builds

`mdhop build` compares the current file list and each file's saved nanosecond mtime and size for equality. It applies additions, changes, and deletions, treating moves as deletion plus addition, without reading or parsing unchanged notes. Existing links are also re-resolved when file additions or deletions change the result for their source and link target.

`mdhop build --full` reads and parses every note and retains the usual mode selection. Full regeneration also happens automatically for a missing/old/incomplete index, a changed canonical vault root, changed index-effective settings (the wikilink mode, `build.exclude_paths`, `meta.link_keys`, metadata types), or after a successful index mutation (`update`, `add`, `delete`, `move`, `set`, `disambiguate`, etc.). If `set` produces byte-for-byte identical content, it leaves the note and index intact, preserving any existing build reuse data. Comments, key order, a config path change alone, and query/search-only settings do not trigger regeneration. Invalid configuration fails while preserving the old DB.

Changes within one second are detected when nanosecond mtime or size changes; preserving mtime still allows a size change to be detected. Edits/restores preserving both mtime and size, or same-size changes below filesystem timestamp resolution, require `--full`. `status` uses the same comparison for indexed notes and assets, including after index mutations.

Detected input changes between pre/post-read checks or the final file-list/signature check fail and preserve the old index. External edits after the final check and restoration to an identical signature may go undetected. Unchanged builds preserve warnings and default origin behavior. See the [performance record](cache/build-incremental-performance.md) for comparison conditions and results.

`mdhop build --include-retargeted --format json` reports basename links whose old target was a file and whose new target is a different file or a phantom. It compares the previously published index with the new one, including with `--full`. Occurrences are matched by source path and name in index order. If you move a source note without mdhop, its links are omitted. Each result has `source_path`, `line`, `raw_link`, `name`, `old_target`, and `new_target`. A phantom has `new_target: null`.

JSON always contains `skipped`, an array of objects with `path` and `reason` for inputs skipped in this build. With `--include-retargeted`, JSON also contains `compared` and the `retargeted` array. `compared: false` means no usable prior index was available. Default text writes to stdout only when comparison is requested. Warnings go to stderr in both formats.

### Wikilink modes

Build selects the first available mode from `--wikilink-mode strict|nearest|off`,
`[build] wikilink_mode` in TOML, and the selected index. New indexes default to
`nearest`. Mode changes regenerate the entire index. A failed build preserves the
previous index and mode. Build retains the saved mode from supported indexes
at version 21 or later. It uses strict for version 20 and earlier indexes that
predate mode storage.
If the old mode cannot be read, use `--full` with an explicit mode.

Deleting the default cache or moving the vault to a path with no cached index
makes the next build create an index. It uses `nearest` unless you specify a
mode. If you keep using the same explicit DB, build can still read its saved
mode. To keep using `strict` when the index is recreated, add this to
`mdhop.toml` in the vault.

```toml
[build]
wikilink_mode = "strict"
```

- In `strict`, a root candidate takes precedence. A basename with multiple
  candidates and no root candidate is an error.
- In `nearest`, look in the source note's directory first, then visit
  subdirectories depth-first in name order. Repeat from each parent directory
  until a candidate is found. For example, `a/Source.md` links to `a/x/y/N.md`
  before `a/z/N.md` or `b/N.md`. An `a/N.md` candidate takes precedence over
  all three. The sort uses NFC and ignores case, using spelling to break ties.
- In `off`, `[[N]]`, `![[N]]`, and quoted frontmatter wikilinks are plain text.
  Markdown links remain active, including when a label or destination contains
  double brackets. Bare values in `meta.link_keys` use the nearest rule.

The rule applies to bare wikilinks, embeds, quoted frontmatter wikilinks,
and bare values in `meta.link_keys`. Notes take precedence over assets.
Path-qualified wikilinks and Markdown links keep their own path rules.
With `nearest` or `off`, `query --name` rejects multiple matching candidates.

Read commands and index updates use the published index's mode. Check it with
`mdhop stats --format json --fields wikilink_mode`. In `nearest`, `update`,
`add`, `delete`, `set`, and `move` apply the nearest rule to bare links in the
resulting index. In `off`, the same applies to bare frontmatter paths. Bare links retain their original spelling when candidates or
source locations change. If no candidate remains, the link becomes a phantom. When a move rewrites a
path-qualified wikilink or Markdown link, it uses the shortest form that
preserves the target.

Use `mdhop disambiguate --name N --file a/Source.md --target N.md` to pin bare
`[[N]]` links in `a/Source.md` to the root note, even if they currently resolve
to a nearer candidate. Without `--file`, indexed disambiguation only pins
links that already resolve to the selected target. `disambiguate --scan`
rewrites matching bare links in the selected files, or throughout the vault
without `--file`. It leaves the index untouched.

Direct file rewrites select the mode from the selected DB, TOML, or the
`nearest` default, in that order. In `nearest`, `simplify` shortens a
wikilink to a bare name only when the name is unique across the vault.
`convert` resolves bare wikilinks from the source note's location.
`repair` leaves broken links with multiple candidates unchanged.
If notes share a file and require different rewrites, these commands report
the conflict before writing, including when only one note was selected.
Run `mdhop build` after applying rewrites to refresh the index.

In `off`, `simplify`, `repair`, and `move` can still rewrite Markdown links.
`disambiguate` makes no changes, and `convert` is unavailable.
`mentions` can find names inside literal double brackets.
`meta-check --kind auto` skips wikilink-shaped values, while `--kind path`
checks raw paths and `--kind wikilink` is unavailable.

### Recovering from an interrupted edit

The selected DB's `<db>.mutation.json` contains the operation, arguments, start time,
and vault-relative paths it may have changed. Vault edits by `move`, `add`,
indexed `disambiguate`, `delete --rm`, and `set` are recorded before writing.
A completed edit or successful rollback clears its record.

Just before each write that replaces an existing note's contents during these
operations, mdhop rereads the file and compares its contents with what it
expects to find.
A save by an editor or sync tool between that check and the write can be
overwritten without a conflict being reported.

If a record remains, `update`, `add`, `delete`, `move`, indexed `disambiguate`,
and `set` report the operation and affected paths, then exit with status 1.
Read commands still use the published index. Check the reported paths in Git,
then run `mdhop build` for the same vault and DB. If you originally supplied
`--config`, specify the same config file again. Build warns before regenerating
the entire index from the current files. Links may become phantoms. A failed
rebuild preserves the previous index and record.

If an ambiguous basename stops a strict rebuild, use `--wikilink-mode nearest` to apply the nearest rule. To specify the target explicitly in strict mode, run `mdhop disambiguate --scan --name <basename>` with the same vault, DB, and configuration. When there are multiple candidates, pass
`--target <vault-relative-path>` to select the intended note. Then rerun
`mdhop build` with the original vault, DB, and configuration selection.
Publishing a rebuilt index clears its record. `mdhop migrate` also warns
before rebuilding the default index and clears its record after publication.

## Configuration (mdhop.toml)

Place `mdhop.toml` at the vault root to configure build exclusions, query hide / via selection, search exclusions, and frontmatter handling.

```toml
[build]
exclude_paths = ["daily/*", "templates/*"]

[exclude]
paths = ["daily/*"]
tags = ["#daily"]

[query.hide]
paths = ["archive/*"]

[query.via]
exclude = { paths = [], tags = [] }

[meta]
link_keys = ["related", "sources"]

[meta.types]
date = "date"
priority = { ordered = ["low", "high"] }

[[meta.profiles]]
path = "notes/*"
require = ["date"]
```

Each `ordered` key accepts up to 100,000 values. mdhop rejects larger declarations when loading the configuration.

Missing or empty configuration uses defaults. Normal commands ignore the old `mdhop.yaml` and leave it unchanged. Notes continue to use YAML frontmatter.

## Migrating to v0.21.0

- Query removes `--fields`. Select relationships with `--relations backlinks,outgoing,twohop`; read entry tags / metadata / head with `mdhop inspect --file Notes/Design.md --include-head 5 --format json`. Query head belongs to returned notes; snippets show occurrences proving each relationship.
- `--max-backlinks`, `--max-twohop`, and `--max-via-per-target` are removed. The default returns all targets and all via nodes. For pagination, explicitly select one relation, for example `--relations backlinks --limit 20 --offset 20`. This is not a one-to-one replacement for the old caps. Removed flags have no aliases.
- Query removes `--exclude`, `--exclude-tag`, and `--no-exclude`. Use `--hide-path` / `--hide-tag` for display, `--via*` / `--exclude-via*` for twohop discovery, and `--no-config-hide` / `--no-config-via` to ignore configured conditions.
- Legacy config `exclude` falls back to via exclusion only when the **`query.via.exclude` key is absent**. The explicit empty value above disables fallback. It never supplies hide conditions; via include is independent. CLI conditions remain when no-config flags are used. Search retains its existing exclude / fields / head behavior.
- JSON now returns `entry`, selected `backlinks` / `outgoing` / `2hoplink` arrays, and `page`. Each twohop target has all `relation` nodes and `hidden_relation`. Update consumers of the old via→targets shape, standalone tags, or entry preview / metadata. Selected empty arrays and omitted relations differ.
- Tag / asset / phantom entries retain backlinks and have empty outgoing / twohop. Query outgoing includes indexed parent tags; inspect shows leaf tags.

Run `mdhop <command> --help` for flags and examples.

## Documentation

- [Changelog](CHANGELOG.md)
- [Purpose and requirements](docs/requirements.md)
- [Verification procedure](docs/verification.md)
- [Versioning and release procedure](docs/release.md)

## License

[MIT License](LICENSE)

Dependency copyright notices and license texts are in [THIRD-PARTY-NOTICES.txt](THIRD-PARTY-NOTICES.txt). Include both files when redistributing binaries. See the [update and distribution procedure](docs/licensing.md).
