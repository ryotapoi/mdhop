# Changelog

English · [日本語](CHANGELOG.ja.md)

This changelog was reconstructed from the project's [GitHub Releases](https://github.com/ryotapoi/mdhop/releases), Git tags, commit history, and completed version groups in the backlog. Versions without a GitHub Release are recorded here even when no tag was created.

## [v0.33.2] - 2026-12-19

### Fixed

- `status` no longer lists inputs that `build` skipped with a warning as untracked.

### Changed

- `query` head previews are faster for large notes.
- The README now gives an overview and points to `mdhop <command> --help` for command details.

## [v0.33.1] - 2026-12-18

### Fixed

- A line starting with four or more spaces of indentation followed by a code fence marker no longer fails to close the fence.
- On macOS, `build` no longer replaces a config file with the index when the output path is written in a different spelling of the config path.
- `convert`, `repair`, `simplify`, and `disambiguate` with `--scan` now take the index lock and record the interruption before rewriting several files, so they no longer run alongside other index writers.

### Changed

- New indexes use interpretation version 31. Earlier indexes ask you to rebuild; run `mdhop build`, which keeps the saved wikilink mode.
- Commands without `--db` no longer list every entry of each parent directory of the vault to check its spelling, which makes them faster when a parent directory holds many files.

## [v0.33.0] - 2026-12-13

### Changed

- Paged two-hop results in `query` no longer expand every target before slicing the page, and `mentions` parses fewer note bodies. Results are unchanged.
- Moved all SQLite access into one internal package, gave CLI output values typed states, and replaced the remaining design decision records and code comments with tests, typed boundaries, and the requirements document. CLI behavior and JSON output are unchanged, and existing indexes work without a rebuild.

## [v0.32.0] - 2026-12-13

### Changed

- New indexes use interpretation version 30, which adds a database constraint on frontmatter link rows. Earlier indexes ask you to rebuild; run `mdhop build`, which keeps the saved wikilink mode.
- Reorganized link parsing, link resolution, vault paths, and vault and index writes into separate internal packages. CLI behavior and output are unchanged.

## [v0.31.0] - 2026-12-12

### Changed

- Removed superseded design decision records and code comments that restated the code. CLI behavior is unchanged.
- The project's checks now run golangci-lint, `go mod tidy -diff`, and the full test suite with cgo disabled, so a dependency that needs cgo fails before release. CLI behavior is unchanged.

## [v0.30.0] - 2026-12-12

### Added

- `query --include-title` adds `title` to each returned note. The title is a nonblank frontmatter `title` string, otherwise a level-one heading (`# `) on the first nonblank body line, otherwise the filename without its extension.
- `query --include-head-lines <N>` and `query --include-head-chars <N>` add `head` as plain text from the current file of each returned note. They skip frontmatter and the leading headings, remove Markdown formatting (links become their displayed text, such as `別名` for `[[A|別名]]`), and drop images, HTML tags, and embeds. The line limit counts blank lines. The character limit joins consecutive line breaks into one space and counts Unicode grapheme clusters.

### Changed

- `query --include-head <N>` is removed. Use `--include-head-lines` or `--include-head-chars`. In query results, `head` is now one string instead of an array of raw lines, and it is read from the current file without checking that the index is up to date. `inspect --include-head` and `search --include-head` are unchanged.

## [v0.29.3] - 2026-12-09

### Changed

- New indexes use interpretation version 29. Earlier indexes ask you to rebuild; run `mdhop build`, which keeps the saved wikilink mode.
- `move --from /` is rejected because the source directory is not vault-relative, like `--from //`, instead of reporting that no files are registered under `.`.
- `query --help` says that `--include-snippet 0` returns the link's indexed lines, which can span several lines.

### Fixed

- `convert --to wikilink` converts Markdown links that a bare name cannot reach, such as `[a](N.MD)` next to `N.md` or `[b](...md)`, into wikilinks that keep the `.md` and spell out the path, such as `[[./N.MD.md|a]]`. Before, it skipped them without a message. Both `strict` and `nearest` resolve the result to the original target.
- In `strict`, a Markdown link to a double-extension note such as `two/A.md.md` keeps its target after `add` or `move` creates `two/A.md`. Before, it switched to `two/A.md` only after a full `build`.
- In `strict`, `move` keeps a self-reference `[[./A]]` pointing at the note itself when the note moves to a double-extension name such as `new/N.md.md`, and keeps other relative wikilinks pointing at the same target.
- Snippets, meta line numbers, tags, and quoted wikilink start lines in frontmatter stay on the physical line when a line contains a YAML line break such as NEL, LS, or PS.
- `set` works on a flow-style frontmatter that contains an implicit merge key (`<<`), changes only the requested key, and keeps the other entries as written.

## [v0.29.2] - 2026-12-08

### Changed

- New indexes use interpretation version 28. Earlier versions of mdhop cannot use them and ask you to rebuild, and this version rebuilds an older index with an ordinary `build` while keeping its saved wikilink mode. An index from a newer version than this one is now rejected without any change, instead of being read as `strict`.
- Integer flags such as `resolve --line` are read as decimal numbers. `--line 010` selects line 10, `--line 08` selects line 8, and forms such as `0x10` are input errors. Before, a leading zero made the value octal and could select a different link without a warning.
- `convert --to wikilink` leaves Markdown links whose displayed text a wikilink cannot keep, such as `[See [label]](Target.md)` and `[Foo [draft]](x.md)`.
- An unknown flag or an invalid flag value prints the error once, as `error: <command>: <cause>` after the usage text. `mdhop --version` exits with code 1 when it cannot write its output.
- A change that was applied but whose result could not be written tells you the change is already applied. `move --to /` is rejected as an absolute path, like other absolute destinations; use `.` or `./` for the vault root.
- `meta-validate --require ''` is an input error instead of silently replacing the configured profile. A negative `search --include-head` is an input error. A relative date that cannot be represented, such as `today+9223372036854775807y`, is an error; the year must be 0000 to 9999.
- `resolve` rejects a `--link` that is not written in the source note. `reachable` text output quotes note names that contain the route separator.
- `init-meta` no longer adds the inferred or preset evidence to a type that the configuration already declares.
- `migrate` stops on unreadable inputs and keeps the old YAML and `.mdhop/` in every mode. The help and README now say so.

### Fixed

- Links and tags after a code fence opened with four or more spaces of indentation and never closed are no longer dropped from the index, search, and `move` rewrites.
- A `#######` line (seven or more `#`) in a table no longer ends the table, and in a table cell two backslashes and `|` after a wikilink target no longer create a phantom for `X\`. Tables are parsed cell by cell, so a wikilink fragment that spans cells no longer hides a Markdown link in the next cell. In a table, an unescaped `[[Note|alias]]` and a Markdown link whose label or destination contains a raw `|` are not links, as in Obsidian; write `\|`.
- Wikilinks inside a table in a quote or callout point to the right target. Reference links whose label wraps across lines in a quote match their definition.
- `init-meta --scan --write` writes a configuration that `build` can read when a frontmatter value or key contains control characters, and it keeps edits you saved while it scans.
- `simplify` no longer fails when a note has reference links, and in `strict` it keeps wikilinks to notes whose names end in `.md` (such as `docs/N.md.md`) pointing at the same note. `disambiguate --scan` picks the right note when names differ only by repeated `.md`. `move` keeps those wikilinks in `strict`.
- `move` no longer overwrites a file saved at the source during a rollback or a file created at the destination just before the rename, and it treats a broken symbolic link at the source as existing. In `strict`, moving a relative symbolic link to a folder with a same-named note reads the body at its new path.
- `set` keeps a `<<` key quoted, no longer mistakes `#` inside a tagged quoted value for a comment, and does not rewrite the file or the index when the value does not change. Special mode bits are not guaranteed to survive; the README says so.
- `status` no longer reports the same path twice or fails when names collide after Unicode normalization, and it treats a symbolic link to a directory like `build` does. `update` treats a registered `.md` symbolic link whose target disappeared as deleted, and `delete` can remove a registered symbolic link to a directory by itself and tidies empty parent directories left after an intermediate directory was removed.
- Commands that open an existing index no longer create an empty database when the index is missing. `build` no longer waits forever on a named pipe called `.md`, and it uses one resolved vault path throughout. A command that changes the index releases the writer lock before it prints its result.
- In `nearest`, a partial `update` treats folders that differ only by Unicode normalization as the same folder, and `convert` does not point to a broken asset link. In `nearest` and `off`, re-indexing a shared note stores the signature of the body that was read.
- `meta-check` reports a value that points to a broken symbolic link as not existing, and no longer reports a `[[...]]` inside a block scalar. `search --fields` snippets include the value lines of a link property written as a block scalar. An `ordered` type with more than 100,000 declared values keeps its declared order.
- `repair`, `convert`, `simplify`, and `disambiguate --scan` print a rebuild hint that repeats the `--vault`, `--db`, and `--config` you used. A row count in the index is updated when `move` rewrites links in a note that does not move. `--config` that points to an existing lock file is rejected even when the database directory cannot be listed. The worst-case work of path pattern matching is bounded, and a message formatter no longer panics on a long offset.

### Performance

- `status`, and `update` and `disambiguate` in `nearest`, no longer read a directory listing again for every file. On a generated vault of 3,000 notes in one directory, `update` for one file took 3.5 seconds before.
- A build that does not change the set of notes skips re-evaluating link dependencies. `query --include-location` computes the line and column only for the selected links. `search --fields meta.<key>`, `meta-check`, and `meta-validate` read only the requested keys from the index. Single-file `move`, `simplify`, and Markdown destination decoding do less repeated work.

## [v0.29.1] - 2026-12-06

### Fixed

- `move`, `set`, and link rewrites that update the index now reject a note that was edited after the last `build` or `update`, even when the edit happened within the same second. They compare the same file signature (modification time and size) that `status` and the read commands use. Before, such an edit was written through, so `search --fields lines` could keep returning stale line counts until the next `build`, and `status` did not report it. Run `mdhop update` or `mdhop build` and retry the command when it is rejected.

## [v0.29.0] - 2026-12-06

### Breaking changes

- New indexes default to the `nearest` wikilink mode when no mode is specified. Direct file scans without an index or a configured mode use the same default. Existing indexes keep their saved mode unless you override it, and indexes from earlier versions read as `strict`. If you delete the default cache or move the vault to a path with no cached index, add the following to the vault's `mdhop.toml` to keep using `strict`.

  ```toml
  [build]
  wikilink_mode = "strict"
  ```

- New indexes use interpretation version 21. Earlier versions of mdhop cannot use them and ask you to rebuild.
- Links to locations outside the vault are no longer errors. `build`, `update`, and `add` omit them from the index and keep the destinations in the source. `resolve` reports `link not found` for them, `meta-check` no longer reports `vault_escape`, and `repair` no longer rewrites them.

### Added

- Wikilink modes `strict`, `nearest`, and `off`, selected with `build --wikilink-mode` or `[build] wikilink_mode` in `mdhop.toml` and saved in the index. `nearest` resolves a basename with several candidates to the closest one from the source note. `off` treats `[[ ]]` as plain text while Markdown links stay active. Read commands, index updates, and direct rewrites (`simplify`, `convert`, `repair`, `disambiguate --scan`) follow the selected mode. `stats --format json` reports `wikilink_mode`.
- `disambiguate --name N --file <source> --target <path>` pins bare links in the source to the target, even when they currently resolve to another candidate.
- `diagnose --fields rule_resolved_links` lists basename links that root priority or the nearest rule resolved among several candidates.
- `build --format json` reports skipped inputs in `skipped`. `build --include-retargeted` also reports basename links whose target changed since the previous index, in incremental and full builds.
- `move --dry-run` works for single files and directories as well as templates. It shows planned moves, link rewrites, and basename links whose target would change (`retargeted`) without changing the vault or index.
- `add --dry-run` previews additions, phantom promotions, link rewrites, and `retargeted` links without changing the vault or index.

### Changed

- In `nearest` and `off`, `build` skips unreadable notes and directories, broken symbolic links, Markdown symbolic links to directories, and entries whose names collide after Unicode normalization. It writes one warning per skipped input to stderr, exits with code `0`, and tries those inputs again on the next build. `status` also continues past unreadable directories. `strict` still stops at these inputs.
- `strict` ambiguity errors from `build`, `update`, `add`, and `move` suggest `--wikilink-mode nearest`.

### Fixed

- Moving a note rebases its source-relative links to locations outside the vault, including used reference definitions, so they keep pointing to the same place. Moves that would change the meaning of a path-qualified frontmatter value outside the vault are rejected before writing.

### Documentation

- The README and command help describe the wikilink modes, the nearest rule, pinning with `disambiguate`, skipped inputs, and the new dry-run and retargeted output.

## [v0.28.0] - 2026-12-04

### Changed

- Commands that need the index exit with code `3`, instead of `1`, when the selected index is missing or incompatible with this version, and `mdhop build` would fix it. The error messages are unchanged. Other failures, such as `SQLITE_BUSY`, still exit with code `1`. This applies to reference commands and to commands that change notes, such as `add`, `move`, `set`, and `update`.

### Fixed

- A plain `mdhop build` regenerates an index whose tables do not match this version, even when its interpretation version matches. Previously the incremental build failed with `no such column`, and only `mdhop build --full` recovered the index. Every index that causes exit code `3` can now be fixed with a plain `mdhop build`.

### Documentation

- The README and the help of commands that use the index describe exit code `3` and its recovery.

## [v0.27.2] - 2026-12-04

### Changed

- `set` writes the edited note to a temporary file in the same directory and renames it over the original. If the write fails, for example on a full disk, the original note and the index stay unchanged. Previously a failed write could leave a truncated note. The note keeps its ownership, ACL, and extended attributes, such as macOS Finder tags and Linux `user.*` attributes. A successful save or a successful rollback after an index update fails preserves the nine Unix read, write, and execute permission bits for owner, group, and others (`0777`). Preservation of setuid, setgid, and sticky bits is outside this guarantee.
- `set` requires write permission on the note's parent directory and fails without changing files or the index if it cannot write there.
- `set` rejects a note that has more than one hard link, before it creates the index lock.
- `set` reads the edited frontmatter back before saving. It rejects the write if the key does not read back as the requested value or if other entries change meaning. Frontmatter whose keys are all indented, and frontmatter that holds only `null` or `~`, are now rejected. Previously `set` could write invalid YAML, or report success while the value was missing from the index.
- `move` creates the destination with the Unicode spelling given in `--to`, such as decomposed (NFD) characters. The index still records the NFC path. Previously the destination was created with the NFC spelling.

### Fixed

- Code fences inside block quotes (`> ~~~`) and list items (`- ~~~text`) are recognized. Links, tags, and reference definitions inside them are no longer indexed, and `move` and `convert --to markdown` no longer rewrite them. Links after the closing fence of a list item are no longer dropped from the index.
- On case-insensitive file systems, a directory `move` records the paths that exist on disk in the index and in rewritten links. This applies when an existing destination parent has a different case, such as `DEST/` for `--to dest/new/`, and when a file was renamed only in case after the last build. Previously `status` then reported the moved files as untracked and deleted.
- On case-insensitive file systems, `move --to-template` no longer leaves index paths that are absent from the disk when destinations differ only in the case of a new directory, such as `kind: Dir` and `kind: dir`. The index and rewritten links use the spelling of the directory on disk, and `status` reports no differences after the move.
- The same vault given with a different case on a case-insensitive file system uses the same default index and the same writer lock.
- `migrate` fails without deleting files when `XDG_CACHE_HOME` points to the legacy `.mdhop` directory in a different case. Previously the old and new indexes and the origin record could be deleted. After migration, a legacy configuration file whose actual name differs in case, such as `MDHOP.yaml`, is no longer indexed as an asset.
- `--hide-tag` and other tag filters match tags with combining characters, such as `#J̌`.
- Incremental builds resolve path links by the same rules as full builds when note names differ only in case or Unicode normalization. For example, an unresolved `[[d/J̌]]` resolves after `d/J̌.md` is added.
- `convert`, `repair`, and `simplify` with an explicit `--db` inside the vault no longer treat the index file as a link target asset.

### Performance

- `add`, `move` (including `--to-template` and its dry-run), and `convert`, `repair`, `simplify`, and `disambiguate --scan` without a narrowed scope list each parent directory once per command while planning, instead of once per note. Previously, with thousands of notes in one directory, a single `add` took seconds while it held the index lock.

### Upgrade

- Run `mdhop build` once. Other commands reject indexes created with v0.27.1 or earlier until they are rebuilt. A normal build regenerates them fully; `--full` is not required.

### Documentation

- `set --help` states that `set` needs write permission on the note's parent directory, rejects notes with multiple hard links, and rejects edits that change the meaning of the frontmatter.

## [v0.27.1] - 2026-12-03

### Fixed

- `status`, head previews in `query`, `inspect`, and `search`, `query` snippets, and body link locations compare nanosecond modification time and file size with the index, so they detect edits within the same second. `status` now uses the same comparison as `build`. Previously these checks compared whole seconds.
- Head previews and `query` snippets read a note only as far as needed for display. A displayed line over 65,536 bytes, excluding its line ending, appears as `[line omitted]`. Previously a long line anywhere in the note could make the command fail. If a note is saved while `query` reads it, snippets fail as stale and locations are omitted, instead of mixing two versions of the note.
- A line that starts with backticks and contains another backtick after them, such as ```` ```ls``` ````, is read as inline code instead of an opening code fence. Previously the rest of the note was hidden from link, tag, and heading extraction.
- The closing `---` of frontmatter must start at the beginning of the line. An indented `---`, such as one inside a YAML block scalar, no longer ends frontmatter early. Previously later properties were dropped and their links were indexed as body links.
- `move` preserves inline code in wikilink headings and aliases, and `convert --to markdown` preserves it in link labels. `raw_link` in `query --include-location` keeps that inline code instead of spaces, so the wikilink can be passed with its starting line directly to `resolve --line`.
- `move` no longer rewrites an outgoing wikilink whose name contains a dot, such as `[[Design.v2]]`, when it still resolves to the same note after the move.
- `convert --to markdown` leaves wikilinks inside Markdown link labels, such as `[See [[B]]](C.md)`, unchanged. Previously it converted them, and the next build lost those references. Other wikilinks on the same line are still converted.
- `move --to-template` and its dry-run reject batches that would make an unresolved wikilink ambiguous, before changing any files or the index.
- `move --to-template` rejects an unsupported date part, such as `{updated:yer|2099}`, even when the key is missing and the fallback would be used.
- `delete --rm` with directories removes empty directories only inside the selected directories, including the selected directories themselves and directories that held only assets added after the last build. It no longer removes empty parent directories above the selection. If such an asset resolves outside the vault through a symlink, the command fails without changing files or the index.
- `delete` and `update` with several missing files give the same result regardless of argument order. Previously, listing a note before the only note that linked to it could report it as phantomed although it was removed. The `deleted` and `phantomed` lists are sorted by path.
- `update` accepts registered assets. It refreshes their stored modification time and size, so `status` no longer reports a replaced asset as modified. A missing asset is removed or kept as a phantom, as for notes, also in batches with notes. Previously `update` rejected assets as unregistered.
- `add` rejects the selected index DB given in another spelling (case or Unicode normalization) before changing files or the index.
- `build` fails before changing any files if the configuration file is a path that build writes: the index DB, its SQLite auxiliary files, or the default cache's origin record.
- Before publishing a new index, `build` completes recovery of a SQLite rollback journal left by an interrupted write. Previously the first reader could replay old pages from that journal into the rebuilt index. If the DB path is a symlink and such a journal exists, `build` fails and keeps both files.
- `--where` equality and inequality also compare value types. A text value no longer equals a date or ordered-rank literal with the same normalized value, such as a quoted string holding today's date for `checked=today`. Such notes now match `!=`.
- For keys declared `string` in `[meta.types]`, relative date tokens such as `today` in `--where` are compared as literal text instead of dates, including inside `coalesce(...)`.
- Values with two signs, such as `+-5`, are no longer parsed as numbers. Keys declared `number` report them as unparseable, and `init-meta` no longer infers `number` from them.
- `diagnose --fields anchors` recognizes ATX headings with a tab after `#`. When a directory in a stale target path is now a file, it reports the anchor as broken instead of failing.
- `cache-list` no longer fails when a file in a cache folder, such as a temporary build file, is removed during the listing.
- `repair` matches Markdown link file names written in decomposed Unicode (NFD) to existing notes.
- `init-meta --write` rejects a configuration file that is a symlink and suggests selecting its target with `--config`. Previously the write replaced the link with a regular file and left the shared configuration unchanged.

### Performance

- `diagnose --fields anchors` lists each directory once when several anchor targets share it.

### Upgrade

- Run `mdhop build` once. Other commands reject indexes created with v0.27.0 or earlier until they are rebuilt. A normal build regenerates them fully, including unchanged notes; `--full` is not required.

### Documentation

- Both READMEs and CLI help now state that `diagnose`, `meta-check`, and `meta-validate` exit with status 0 whether or not they report findings, and that an editor or sync tool saving between mdhop's final content check and its write can be overwritten without a conflict. They also describe recovery when ambiguous links stop a rebuild after an interrupted edit, including reusing `--config`, and that `query --file` and `--name` accept assets.
- The READMEs state that mdhop supports macOS and Linux, and that Windows is not supported.

## [v0.27.0] - 2026-12-02

### Changed

- When `move`, `add`, or indexed `disambiguate` finds that a later note changed on disk after earlier notes were already rewritten, it now restores the earlier notes, removes the interruption record, and fails with the conflict error. Previously the earlier rewrites were kept and the next writer reported an interrupted edit. If restoring also hits an external edit, the command stops and keeps the interruption record as before.
- Text output and error messages escape control characters (C0, DEL, and C1) in paths and values: backspace, tab, LF, form feed, and CR as `\b`, `\t`, `\n`, `\f`, and `\r`, and other controls as `\u00hh`. Unquoted paths and values in text output also escape a backslash as `\\`. This covers `query`, `mentions`, `search`, `status`, `reachable`, `diagnose`, `inspect`, `meta-check`, `meta-validate`, `move`, `cache-list`, and others. JSON output is unchanged.
- `search` text metadata escapes controls as `\u00hh` instead of `\xhh`, and backspace and form feed as `\b` and `\f`.

## [v0.26.0] - 2026-12-01

### Added

- Vault edits by `move`, `add`, indexed `disambiguate`, `delete --rm`, and `set` are recorded in `<db>.mutation.json` before writing. If an edit is interrupted, `update`, `add`, `delete`, `move`, indexed `disambiguate`, and `set` report the operation and affected paths and exit with status 1 until `mdhop build` regenerates the index from the current files. Read commands keep using the published index.
- `build`, `build --full`, `migrate`, and index-modifying commands share an exclusive lock (`<db>.lock`). A competing writer exits immediately with status 1 and names the lock path. Read commands do not take the lock.

### Changed

- Each invocation of `status`, `stats`, `diagnose`, `query`, `search`, `mentions`, `inspect`, `graph`, `resolve`, `reachable`, `meta-check`, and `meta-validate` reads one committed snapshot of the index. Readers and writers wait up to 5 seconds for SQLite locks and then fail with `SQLITE_BUSY` instead of failing immediately.
- `move`, `add`, indexed `disambiguate`, and `set` check each file just before writing and stop if it changed on disk since it was read. Rollback also stops instead of overwriting external edits.
- A mutation fails without changing files or the index if a link it plans to rewrite cannot be found in the note, or if the saved note no longer contains the planned rewrite at commit time. Previously the index could be updated while the body kept the old link.
- When `move`, `add`, or indexed `disambiguate` rewrites a wikilink inside a Markdown link label, the label changes in the file and the outer link is reindexed. These operations reject changes that would lose an existing link target.
- Wikilink-like text inside a valid Markdown link destination or title, such as `[a](b[[c]]d.md)`, is no longer indexed or rewritten as a wikilink.
- A space followed by a parenthesized title after a bare Markdown destination is always split off as the title, as in Obsidian: `[a](old.md (t))` links to `old.md`.
- `move` and `convert` percent-encode `[` and `]` in Markdown destinations they write (`%5B`, `%5D`), so following links on the same line keep their meaning.
- Literal backticks in inline Markdown link fragments are preserved, for example ``[t](old.md#`0`)``.
- Inline code spans across lines within a paragraph. Unmatched backtick runs are literal text. The index and `mentions` both skip these spans.
- Body tags preserve empty levels: `#a//b` indexes `#a`, `#a/`, and `#a//b`.
- Multiple frontmatter links on one line are indexed in source order, so `query --include-location` returns the leftmost one.
- `query --include-location` returns a body location only when the current note still contains an occurrence with the indexed link type, starting line, and `raw_link` (and, for reference links, the same definition destination). Otherwise it omits `location`.
- `move` rejects destination notes whose filename is only `.md`, including `--to-template` results.
- With an explicit `--db` given in another spelling of the same file (case or Unicode normalization), builds, status, and index-free scans exclude the DB and its auxiliary files by their actual names.

### Fixed

- `move` no longer rewrites a wikilink-looking string inside another wikilink's display text, and no longer drops inline code in wikilink display text.
- `add`, `update`, `delete`, and `move` no longer remove assets registered by `build` from the index during orphan cleanup.
- `query --include-location` now returns locations for tags that contain invalid UTF-8.
- `meta-check` no longer reports `mailto:` and `ftp:` values as broken references, matching `build`. Because URL detection now matches `build`, a wikilink that contains a URL such as `[[http://x]]`, or a value with text before the URL such as `see https://x`, is no longer treated as a URL. It is checked and can be reported as `not_found` (added after this release).
- `set` no longer drops a trailing comment after a plain scalar value that contains a quote, such as `title: don't # c`.
- The CLI builds for Windows again.

### Performance

- Faster `query --include-location` for many locations in the same note, and faster index name resolution during builds.

### Upgrade

- Run `mdhop build` once. Indexes created with v0.25.0 or earlier cannot be queried or incrementally updated; a normal build regenerates them.
- Scripts that run index writers concurrently should retry when a writer exits because the lock is held.

### Documentation

- Updated both READMEs and CLI help for the writer lock, read snapshots, interrupted-edit recovery, and the changed link syntax.

## [v0.25.0] - 2026-11-27

### Added

- Added `mentions` to find unlinked name mentions. `--file` returns notes that write the entry's name without linking to it (`incoming`) and known note and phantom names written in the entry body without links (`outgoing`); `--phantom` returns incoming only. Names are compared case-insensitively after NFC normalization and, by default, do not match inside Latin words (`--partial` allows it). Frontmatter, code, links, reference definitions, URLs, and email autolinks are not searched; the entry, notes already linked with it in either direction, and `[query.hide]` notes are excluded. Each note appears once with its first match's text, location, and excerpt, plus per-direction totals. Note bodies are read from disk; candidate names and existing links come from the index.
- `mentions` accepts `--relations incoming,outgoing`, `--path`, `--hide-path`, `--no-phantom`, `--where`, `--sort`, and `--limit` (per direction). Filters apply before `--limit`, and totals count filtered results.
- Added `query --include-location`, which returns the raw text and start/end line and column of the first link from each backlink to the entry and from each two-hop target to its via node. Lines are 1-based physical lines including frontmatter; columns count Unicode code points; the end is exclusive. Links in frontmatter, and files deleted or edited since the last index update, return the raw link without a location while the query still succeeds. The index format is unchanged.
- `search --sort` and `mentions --sort` accept `mtime`, the file modification time (seconds) recorded at the last build or index update.

### Changed

- **Breaking:** `search --sort` and `mentions --sort` require `meta.<key>` for frontmatter keys (for example, `--sort -meta.updated`). Bare names are accepted only for computed fields (`lines`, `outgoing_count`, `incoming_count`, `mtime`); any other bare name, and an empty `meta.`, fail before the index is opened. A frontmatter key named like a computed field, such as `meta.mtime`, can now be used for sorting. `--where` keeps bare frontmatter keys.
- **Breaking:** `search --sort ''` now fails instead of using the default path order. Omitting `--sort` is unchanged.

### Upgrade

- Rewrite frontmatter sort keys such as `--sort priority` to `--sort meta.priority`. No index rebuild is required.

### Documentation

- Updated both READMEs, CLI help, and the example agent skill for `mentions` and `query --include-location`.

## [v0.24.1] - 2026-11-26

### Changed

- Frontmatter wikilinks are recognized only when a quoted scalar, or each string element of an array, is entirely a single `[[foo]]`. Strings with several links or surrounding prose remain ordinary metadata and are no longer traversed or rewritten; `meta-check --kind auto` skips them.
- Semver metadata compares dot-separated nonnegative integers numerically with any number of components and digits, treating missing trailing components as zero (`1 = 1.0.0`, `1 < 1.0.0.0.5 < 1.1 < 100`). Integer YAML numbers are accepted; original values are retained.
- Date metadata keeps accepted fractional seconds, up to nanoseconds, for sorting and comparison.
- Markdown link display text that spans lines within one paragraph is indexed as one link with its raw text and start/end lines; `resolve --line` uses the starting line. Valid links after an unclosed `[` are no longer missed.
- `add` accepts only `.md` paths; a batch containing any other file fails before changes. Assets are registered by `build`.
- `move` rejects, before any change, renames that cross the note/asset boundary (`.md` ↔ non-`.md`), renames that would turn existing attachment references into note references, and batch moves whose destination appears during the batch instead of overwriting it.
- `build` fails without publishing the index when several disk entries normalize to the same Unicode (NFC) path, naming the conflicting spellings.
- Explicitly empty `--db` or `--config` values are rejected instead of falling back to the default locations.
- Text output of `search` metadata and CLI error messages show terminal control characters in a visible escaped form.

### Fixed

- Directory delete and move no longer select folders that differ only in letter case (for example, `Docs/` when `docs/` is given).
- `set` no longer saves broken YAML: edits involving anchors or aliases are rejected, and flow-sequence lists containing apostrophes are replaced correctly.
- `move` rejects moves that would change the meaning of unresolved relative raw paths configured through `meta.link_keys`; `add` rejects notes that would make raw paths pointing to assets ambiguous.
- `disambiguate` keeps unresolved path links instead of retargeting them to a same-named file elsewhere, and matches NFC and NFD spellings of names.
- Directory moves to the vault root register normalized paths such as `A.md` instead of `./A.md`.
- Backslash escapes before `[` are handled the same way for inline and reference links.
- `migrate` validates all configuration filters before removing the old index.
- Reference links in CRLF notes and quoted frontmatter values with type tags (`!!str "[[B]]"`) are indexed.
- `--where` comparison values ending in `NOT EXISTS` are treated as values.
- `inspect --fields tags` compares tag hierarchies case-insensitively when choosing leaf tags.
- `diagnose --fields anchors` accepts links to headings starting with `^`.
- `basename_conflicts` lists Unicode case variants in path order with a representative name from the first path.
- `build.exclude_paths` matches names regardless of Unicode normalization.
- Empty folders such as `..archive/` are cleaned up after deletion, and `move` no longer treats names starting with `..` as outside the vault.
- Link rewrites during `move` preserve Markdown links with code in the display text, rewrite the outer destination of image links, and apply several rewrites on one line once to the original text.
- `convert` escapes `]` in wikilink display text and keeps the real path of extensionless assets.
- `add` rejects case variants of registered files on case-insensitive filesystems.
- `move`, `add`, and path resolution find files whose on-disk names, or symlinked parent folders, use a different Unicode normalization; `move` detects such folders without a trailing `/`.
- `resolve` fallback uses the same resolution rules as `build`.
- `status` no longer reports existing directory symlinks as deleted.

### Performance

- Reduced repeated work in template moves, `meta-check` directory checks, directory lookups during `build`, `query`, and `search` on normalization-sensitive filesystems, batch move name-collision checks, and link lookups for moved notes.

### Upgrade

- Run `mdhop build`. Older indexes cannot be queried or incrementally updated; a normal build fully regenerates them.

### Documentation

- Updated both READMEs, CLI help, the example agent skill, requirements, and current ADRs for the changes above, and corrected the description of pattern validation for disabled configuration filters.

## [v0.24.0] - 2026-10-12

### Changed

- Markdown destinations now resolve relative to the source note, including bare names such as `to.md`; a leading `/` starts at the vault root. Reference definitions, images, and assets follow the same rule. Vault-wide basename lookup and root fallback no longer apply to Markdown links; wikilinks and raw frontmatter paths retain their existing rules.
- Link conversion, move rewrites, repair, and simplification preserve targets under the new Markdown rules. Conversion uses explicit relative wikilinks and vault-root Markdown paths; repair uses safe vault-root Markdown paths, and simplification uses shorter source-relative paths.
- `build` now automatically detects added, changed, and deleted files using nanosecond mtime and size, skipping reads and parsing of unchanged notes and re-evaluating affected links. Added `--full` to force full regeneration. Old or incomplete indexes, changed index-effective settings or canonical vault roots, and successful index mutations trigger full regeneration automatically.

### Upgrade

- Adjust existing Markdown basename and vault-relative destinations to preserve their intended targets, then run `mdhop build`. Older indexes require full regeneration and cannot be queried or incrementally updated. No automatic link migration or compatibility mode is provided.
- Edits or restores preserving both mtime and size require `build --full`. `status` retains its whole-second mtime comparison and is not a preview of build's update set. Detected input changes during build fail while preserving the old index; build does not provide a filesystem snapshot or lock.

### Documentation

- Updated both READMEs, CLI help, the example agent skill, requirements, and current ADRs for source-relative Markdown links and automatic incremental builds. Recorded build performance comparisons; no wikilink-disable setting was introduced after evaluation found no practical additional benefit.

## [v0.23.0] - 2026-10-11

### Added

- Added `cache-list` to list existing default cache folders, their allocated disk usage, and their original vault paths without selecting a vault. Text and JSON output are available; listing does not create or update caches.
- Default-cache builds and migrations now record the original vault in `origin.json`. Explicit `--db` builds do not record it; older caches remain listed with an unknown origin until rebuilt with the default DB location.
- Added optional `resolve --line` to select an exact indexed raw-link occurrence by its one-based physical source line, including frontmatter. Reference links use the usage line; unmatched text or lines fail without fallback, and conflicting targets or fragments remain ambiguous. Callers must use saved source positions consistent with the selected index.

### Changed

- Removed the `paths` command. Independent `--vault`, `--db`, and `--config` location options remain available.

### Documentation

- Updated both READMEs, CLI help, the example agent skill, and current ADRs for cache management and line-qualified resolution.

## [v0.22.1] - 2026-10-11

### Fixed

- Fixed vault scans through a symlink root so `build` and `status` collect the same notes, assets, and links as the real path, without indexing the root itself as an asset. Related disk scans retain vault boundary protection.

### Performance

- Reused index placement resolution within each operation, reducing repeated filesystem work in `build`, `status`, and related scan and note mutation paths while preserving index self-exclusion and symlink handling.

## [v0.22.0] - 2026-10-11

### Changed

- Switched vault configuration to `mdhop.toml`, including `init-meta` output and updates. Note frontmatter remains YAML.
- Added independent `--vault`, `--db`, and `--config` locations and moved the default index to the user cache. `mdhop paths` reports effective locations. Rebuilds preserve the previous index on failure and allow concurrent readers on supported local filesystems.

### Added

- Added `mdhop migrate` to convert legacy YAML configuration and rebuild the default cache index before removing the old configuration and vault-local index.

### Fixed

- Strengthened protection of the selected index during scans and note mutations, validated migration settings before publication, and preserved configuration file permissions during updates and migration.

### Upgrade

- Run `mdhop migrate --vault <path>` for existing vaults using `mdhop.yaml` or `.mdhop/`. Normal commands no longer read those legacy locations. See [Migrating legacy locations](README.md#migrating-legacy-locations).

## [v0.21.0] - 2026-10-08

### Added

- Added `inspect` to read one indexed note's tags and metadata, with optional head lines. Attribute selection and head selection are independent; head reads detect missing or stale source files.
- Added relationship selection and single-relation target pagination to `query`, with typed entry and via nodes, all via nodes per two-hop target, and `next_offset` when another page exists.
- Added independent query display filters (`--hide-path` / `--hide-tag`) and two-hop via selection (`--via*` / `--exclude-via*`), with separate configuration controls. Query head previews belong to returned notes; snippets show the actual link occurrences proving each relationship.

### Changed

- Changed the query JSON contract to `entry`, selected `backlinks` / `outgoing` / `2hoplink` arrays, and `page`. Two-hop results are grouped by target with `relation` and `hidden_relation`; selected empty arrays differ from omitted relationships. Outgoing results include indexed parent tags.
- Removed query `--fields`, `--max-backlinks`, `--max-twohop`, `--max-via-per-target`, `--exclude`, `--exclude-tag`, and `--no-exclude`. The default returns all targets and via nodes. Legacy config `exclude` applies only as a via-exclusion fallback when `query.via.exclude` is absent; search behavior is unchanged.

### Fixed

- Decoded Markdown destination backslash escapes, HTML entities, and percent escapes consistently, including reference definitions. Preserved encoded filename delimiters and fragments during link conversion and move rewrites.
- Preserved escaped wikilink alias separators and source positions in Markdown tables, including tables starting with URL/email autolinks or inline HTML. Exact indexed raw-link resolution uses the source snapshot and rejects occurrences with conflicting targets or fragments.
- Indexed and rewrote links after escaped backticks consistently, while continuing to protect real inline code spans.
- Prevented conversion and move rewrites from treating wikilink aliases or Markdown display text as independent Markdown links. Links that cannot preserve their meaning as wikilinks, including unsafe table self-links, remain unchanged during conversion.
- Allowed required wikilink rewrites containing backticks in quoted frontmatter, while rejecting destinations whose trailing closing brackets would change their meaning before any file or index mutation.

### Performance

- Filtered two-hop via nodes before expanding backlinks and bounded retained query page candidates; expanded all via relations only for selected page targets.
- Reused source bodies across snippets within one query and copied excerpt lines so returned snippets do not retain entire source buffers.
- Prefiltered nonmatching printable ASCII basenames in SQL while retaining Unicode/NFD matching and existing resolution rules. This reduces allocations for ASCII-heavy indexes; Unicode-heavy indexes can incur additional scan cost.

### Documentation

- Consolidated requirements and development procedures, updated both READMEs and the example agent skill, and separated versioning from GitHub Release publication.
- Added runtime dependency and Go license notices in `THIRD-PARTY-NOTICES.txt`, with distribution guidance for including it and `LICENSE` with binaries.

### Upgrade

- Run `mdhop build` for every existing vault after upgrading. Stored table context and an index interpretation version require index regeneration; older indexes are rejected until rebuilt.
- Update query callers for the removed flags and new output shape. Use `--relations` for related-note selection, `inspect` for entry attributes/head, and single-relation `--limit` / `--offset` for pagination. See [Migrating to v0.21.0](README.md#migrating-to-v0210).

## [v0.20.0] - 2026-10-04

### Added

- Indexed Markdown reference links in full, collapsed, and shortcut forms, including image references. Defined links now appear in outgoing links, backlinks, two-hop results, reachable notes, and graph output; unresolved destinations become phantom nodes. `resolve --from ... --link ...` reads the indexed reference occurrence.

### Fixed

- Preserved balanced parentheses in Markdown self-link fragments during `convert`, including round trips.
- Restored original modification times as well as contents and permissions when a failed `move` rolls back rewritten files, so rollback alone does not trigger a stale-index error on retry.

### Changed

- Detached returned head lines from the full note buffer, reducing retained memory when a search returns heads from large notes.
- Protected reference definitions from changes in meaning during `add` and `move`: operations that would redirect or make an indexed reference ambiguous now fail before changing files or the index. Reference definitions are not rewritten automatically.

### Upgrade

- Run `mdhop build` for each existing vault after upgrading. The index schema now stores reference destinations; older indexes cannot be read or updated until rebuilt.

## [v0.19.6] - 2026-10-02

### Changed

- Simplified redundant tests and CLI output-capture setup while retaining coverage of distinct behavior. CLI behavior is unchanged.

### Documentation

- Aligned command help, specifications, requirements, and internal command maps with the v0.19 fixes, including positional arguments, snippet errors, frontmatter links, and write safety.

## [v0.19.5] - 2026-10-02

### Fixed

- Preserved tags between a wikilink and a later Markdown link on the same line, and applied tag exclusions to two-hop targets from tag and phantom starting points.
- Parsed `--where` expressions using the first operator so values can contain `=` or `!=`; preserved trailing spaces in LIKE patterns.
- Reported each invalid frontmatter list value in `meta-validate`, returned an error for snippet locations beyond the current source, and kept long-decimal numeric sorting and comparisons accurate. Run `mdhop build` after upgrading an existing vault index: the stored number sort format changed.
- Saved preset types when an existing `mdhop.yaml` has `meta.types: null`; rejected unexpected positional arguments in commands; returned an error when `init-meta` could not write YAML to stdout.

### Documentation

- Clarified that `simplify` rewrites quoted frontmatter wikilinks, but leaves raw `frontmatter_path` values and tags unchanged.

## [v0.19.4] - 2026-10-01

### Fixed

- Ignored links and tags inside inline code delimited by multiple backticks, and resolved Unicode path links consistently during build and later lookup.
- Prevented `add` and `move` from promoting unrelated phantom path links with the same basename.
- Preserved padded relative Markdown links, case-insensitive relative targets, and existing references through case-only basename collisions when moving notes.
- Kept asset links intact during `disambiguate --scan` and link conversion; recognized dotted note basenames during scanning and preserved note links containing parentheses after conversion.
- Reported the actual destination of a completed template move in text and JSON output.

## [v0.19.3] - 2026-10-01

### Fixed

- Isolated temporary databases for concurrent builds and temporary configuration files for `init-meta --write`, preventing runs from interfering with one another or existing `.tmp` files.
- Rejected vault-escaping `add` paths, Markdown writes through external symlinks, move destinations outside the vault, and directory moves that would overwrite unregistered assets.
- Resolved normalized Unicode paths to on-disk files for content queries and diagnostics, and used the actual disk path when deleting NFD-named files.
- Preserved other keys in flow-style frontmatter when using `set`, and kept quoted YAML keys valid and adjacent comments or blank lines intact.
- Refreshed frontmatter metadata and index entries after link rewrites, and pointed disambiguated phantom edges at their real targets without requiring a rebuild.

## [v0.19.2] - 2026-10-01

### Changed

- Simplified overlapping SQL and formatter tests and shared internal node-upsert and stale-check logic. CLI behavior is unchanged.
- Made CLI test output capture drain stdout and stderr concurrently to avoid hanging on large output. CLI behavior is unchanged.

## [v0.19.1] - 2026-09-24

### Fixed

- Rollback now attempts to restore the file whose write failed in `set`, rewrite, and move operations.
- `add` ambiguity errors now identify the conflicting basename.
- Content queries now distinguish missing files from other filesystem stat errors.
- `delete --rm` now prevents removal outside the vault when a parent path traverses a symlink.

### Changed

- Raised the minimum Go version from 1.22 to 1.27.1.

### Documentation

- Clarified the source-relative link preservation exception for `move` in the requirements and command overview.

## [v0.19.0] - 2026-09-23

### Added

- Added `set --list <json-array>` to replace a frontmatter key with a complete string list while updating the index. List order, duplicates, empty strings, and empty lists are preserved.

## [v0.18.0] - 2026-09-21

### Added

- Added `status` to list untracked, modified, and deleted note and asset paths without changing the vault or index.
- Added `query --link-key` to restrict direct backlinks and outgoing links to links recorded under the specified frontmatter key.
- Added 1-based locations to `meta-check` and `meta-validate` diagnostics for direct navigation to the reported issue.

### Fixed

- Excluded non-HTTP external URIs from internal-link indexing.
- Corrected code-fence parsing to respect fence marker and length, so enclosed links, tags, and headings are not parsed.
- Made text and DOT output write failures cause a nonzero CLI exit.
- Allowed `meta-check` to resolve existing files excluded from the build.
- Made build temporary-database cleanup failures preserve the existing index instead of proceeding.

### Changed

- Refactored internal build, query, move, and output paths and stabilized focused regression coverage; no CLI contract change is intended.

### Documentation

- Aligned the `resolve` asset output contract and refreshed current command documentation and test plans.

## [v0.17.1] - 2026-09-14

### Added

- Added `meta-check --kind auto` to validate mixed frontmatter references in one pass. Values are classified as paths or wikilinks individually, while URLs and empty values remain allowed.

### Changed

- Aligned frontmatter wikilink extraction with Obsidian property links. Only wikilinks in quoted YAML scalar or list-item values are indexed; bare values and block scalar contents no longer create frontmatter link edges, phantom nodes, or rewrite targets.

### Fixed

- Validated all frontmatter rewrite candidates before writing files, updating the database, or moving paths. Unsupported YAML decode/source mappings now fail without partial changes, and dry-run reports the same validation result as execution.
- Directory `delete --rm` now reports unexpected failures while removing unregistered assets or empty directories as errors instead of reporting success after partial completion. Normal missing-file and non-empty-directory handling is preserved.

### Documentation

- Synchronized command specifications, the test plan, and the example agent skill with the current CLI behavior, keeping detailed command usage in `mdhop <command> --help`.

## [v0.16.6] - 2026-07-26

### Changed

- Command errors are now printed as `error: <subcommand>: <message>`. Individual error messages no longer carry their own command prefix; the subcommand name is attached in one place. Error text changed, but exit codes and successful output are unchanged.
- Aligned duplicated raw-string errors in `resolve` and `query` with their sentinel errors.
- Expanded regression coverage for `init-meta --write`, `meta-check` vault escapes, and diagnose formatter output; split move tests by responsibility. CLI behavior is unchanged.
- Refactored link-type SQL filtering, resolve output-field constants, and formatter normalization. CLI behavior is unchanged.

### Documentation

- Corrected the `diagnose` description in the concept and requirements documents: it reports neither parse failures nor exclusion counts, and the opt-in anchor check was missing.
- Stated the axis that separates core from mutate commands: whether a command rewrites Markdown notes in the vault.
- Finished renaming `reconcile` / `canonicalize` to `disambiguate` / `simplify` in the rules documents.
- Declared the command specification document as the source of truth at that time, with CLI help as its summary.

## [v0.16.3] - 2026-07-12

### Changed

- Refined internal maintainability through focused refactoring and strengthened regression contracts; CLI behavior is unchanged.

## [v0.16.2] - 2026-07-12

### Fixed

- Improved rollback restoration and failure reporting for rewrite and `set` operations.
- Fixed wrapped template source lookup errors.

## [v0.16.1] - 2026-07-05

### Fixed

- Pinned the macOS GitHub Actions runner to `macos-15`, fixing release CI failures caused by the `macos-latest` migration. CLI behavior is unchanged.

## [v0.16.0] - 2026-07-05

### Changed

- Repeated `--where` flags for `query` and `search` are now always combined with AND, including repeated filters for the same metadata key.
- Use `||` inside a single `--where` expression for explicit OR semantics. Existing `!=` exclusion semantics are preserved.
- Updated command help, specifications, requirements, SQL-generation documentation, and regression coverage for the new filter rules.

This is a breaking change for commands that relied on the former implicit same-key OR behavior, such as `--where "status=active" --where "status=review"`.

## [v0.15.0] - 2026-07-05

### Added

- Added `set --date` for relative-date frontmatter writes and automatic frontmatter block creation.
- Added `||` expressions to `--where` filters.
- Completed `move --to-template` behavior, including dry-run planning, directory mode, date-part extraction, fallbacks, and placeholder path validation.

### Changed

- Explicit `meta-validate --require` values now override `meta.profiles` for that invocation.
- Hardened move execution through shared mover paths, rollback-failure reporting, and broader regression coverage.
- Refactored link resolution, resolve-map registration, utility boundaries, and output field constants.

## [v0.14.0] - 2026-07-04

### Added

- Added destination templates to `move`, including template-based file and directory destinations.

### Fixed

- Routed single-file moves through the shared mover and improved rollback-failure reporting.

## [v0.13.0] - 2026-07-04

### Added

- Added `set` for safe single-key frontmatter updates with index refresh.
- Added path-scoped `meta-validate` require profiles.
- Added `search` sampling, count-only output, and `coalesce(key1, key2, ...)` filters.

### Changed

- Centralized query default limits in core constants.
- Expanded per-command `--help` output with fields, behavior notes, and examples.
- Slimmed the example agent skill so exact command details live in `mdhop <command> --help`.

## [v0.12.1] - 2026-06-24

### Fixed

- Fixed Unicode-normalized path handling on Linux for NFD/NFC filenames.
- Fixed moved relative links that could be rewritten with a trailing `/`.

## [v0.12.0] - 2026-06-13

### Added

- Added `repair --path` and `--exclude` filters for selecting source notes.

### Changed

- Normalized indexed paths to NFC for consistent path resolution across filesystems.
- Allowed `meta-check` to accept directory paths.

## [v0.11.0] - 2026-06-11

### Added

- Added relative date values such as `today-90d` to `--where` comparisons.
- Added computed `search` fields and `meta.<key>` output selection.
- Added heading-anchor checking to `diagnose`.
- Added `meta-check` for frontmatter path and wikilink reference validation.
- Added `meta-validate` for frontmatter schema checks.

### Fixed

- Corrected anchor checking for inline-code headings and stale targets.
- Required date-declared keys for relative date comparisons.

## [v0.10.0] - 2026-06-11

### Added

- Added `--path` and `--exclude` source-note filters to `diagnose`.
- Added the `--path` result filter to `query`.
- Added `meta.link_keys` for indexing raw frontmatter path values as link edges.
- Added `reachable` for link reachability checks.
- Added `graph` for JSON and Graphviz subgraph export.

### Fixed

- Fixed asset collection when the vault path is the current directory.

## [v0.9.0] - 2026-06-10

### Changed

- Tightened search and path-filter behavior and aligned glob matching with SQLite GLOB semantics.
- Unified database-side basename resolution with the root-priority rule and improved diagnostics internals.
- Expanded CLI coverage and refreshed the example skill for existing commands.

This was primarily a maintenance and quality release; no new CLI command was introduced.

## [v0.8.0] - 2026-05-09

### Added

- Added `search` isolation filters: `--no-tags`, `--no-outgoing`, and `--no-incoming`.
- Added frontmatter `--where` `NOT EXISTS` filtering, for example `--where "priority NOT EXISTS"`.

### Fixed

- Tightened `search` filter behavior around existing notes and missing metadata.

## [v0.7.1] - 2026-05-09

### Changed

- Enabled Codex Goals in the project's agent workflow.

This tag contains agent-workflow changes only; CLI behavior is unchanged.

## [v0.7.0] - 2026-05-07

### Added

- Added frontmatter wikilink parsing and rewriting across `add`, `update`, `move`, `disambiguate`, and `simplify`.
- Added rendering of `claude -p` stream output as assistant text plus tool names.

### Fixed

- Ignored YAML comments while scanning frontmatter wikilinks.
- Preserved frontmatter wikilinks inside YAML block scalars and scoped block-scalar bodies to deeper-indented lines.
- Rewrote relative frontmatter wikilinks correctly when moving notes.
- Stopped `runner.sh` cleanly on Ctrl+C.

## [v0.6.1] - 2026-05-06

### Changed

- Improved internal type boundaries, query and formatting file organization, Go formatting automation, and agent workflow checks.

This tag contains maintenance and workflow changes only; no documented CLI behavior change was introduced.

## [v0.6.0] - 2026-03-22

### Added

- Added frontmatter metadata storage, metadata types, and sort-value normalization.
- Added `--where` filtering and `--fields meta` to `query`.
- Added `search` for entry-free vault-wide note search.
- Added `init-meta` for frontmatter type scaffolding.
- Added `&&` expressions for same-key AND filtering.
- Added candidate paths to ambiguous-link build errors.

## [v0.5.0] - 2026-03-18

### Changed

- Consolidated shared move, resolve, repair, simplify, database, tag, and node-update helpers.
- Expanded coverage for directory moves, collateral rewrites, asset resolution, phantom nodes, and frontmatter parsing.
- Reorganized the public documentation and agent workflow structure.

This was primarily an internal architecture and maintenance release; no new CLI command was introduced.

## [v0.4.0] - 2026-02-26

### Added

- Added `convert` for converting links between wikilink and Markdown formats.
- Added `simplify` for shortening redundant path links to basename form.

### Fixed

- Removed an external rewrite stale check that could block `move` and `movedir` operations.

## [v0.3.0] - 2026-02-26

### Added

- Added indexing and management of non-Markdown assets, including asset links, resolution, updates, moves, deletes, queries, and statistics.

## [v0.2.0] - 2026-02-25

### Added

- Added `repair` for broken path links and links that escape the vault.

## [v0.1.0] - 2026-02-23

### Added

- Initial public release of the Markdown link indexer and SQLite-backed CLI.
- Added `build`, `add`, `update`, `delete`, `move`, `disambiguate`, `resolve`, `query`, `stats`, and `diagnose`.
- Added strict link resolution with root-priority handling for ambiguous basenames and automatic disambiguation support.
- Added Obsidian-compatible tags, Unicode support, JSON/text output, vault configuration, index exclusion paths, and optional disk removal via `delete --rm`.
- Added directory move and directory delete support, collateral link rewriting, and Coding Agent example skills.
