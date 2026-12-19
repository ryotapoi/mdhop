# mdhop

[![Test](https://github.com/ryotapoi/mdhop/actions/workflows/test.yml/badge.svg)](https://github.com/ryotapoi/mdhop/actions/workflows/test.yml)

A CLI tool that indexes link relationships in Markdown repositories into SQLite. It parses wikilinks, markdown links, tags, and frontmatter in Obsidian Vault-compatible directories, enabling fast navigation to related notes without relying on grep. Designed for both Coding Agents (Claude Code, Codex, etc.) and CLI users.

English · [日本語](README.ja.md)

## Features

- **Pre-indexed, instant responses** — Indexes the entire vault into SQLite. Queries return in milliseconds
- **Backlinks / Two-Hop Links / Tags** — Retrieve related information from any starting note in a single call
- **Wikilink / Markdown link / Tag / Frontmatter support** — Obsidian-compatible link parsing
- **Fully local** — No external services required. Pure Go + SQLite
- **Optimized for Coding Agents** — `query --relations`, `inspect --fields`, and `--include-snippet` return only the minimal context needed ([skill example](examples/skills/mdhop/SKILL.md))

## Installation

```bash
go install github.com/ryotapoi/mdhop/cmd/mdhop@latest
```

mdhop supports macOS and Linux. Windows is not supported. Requires Go 1.27.1 or later.

When upgrading, check the [Changelog](CHANGELOG.md). If mdhop reports that the index must be rebuilt, run `mdhop build`.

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

Run `mdhop --help` for the list of commands and `mdhop <command> --help` for command-specific flags, output fields, and examples. Run `mdhop --version` to discover the installed version.

## Configuration (mdhop.toml)

Place `mdhop.toml` at the vault root to configure the wikilink mode, build exclusions, query hide / via selection, search exclusions, and frontmatter handling.

```toml
[build]
wikilink_mode = "nearest"   # strict | nearest | off
exclude_paths = ["daily/*", "templates/*"]

[exclude]
paths = ["daily/*"]
tags = ["#daily"]

[query.hide]
paths = ["archive/*"]

[query.via]
exclude = { paths = [], tags = [] }

[meta]
link_keys = ["related", "sources"]   # frontmatter keys whose raw path values become link edges

[meta.types]
date = "date"
priority = { ordered = ["low", "high"] }

[[meta.profiles]]
path = "notes/*"
require = ["date"]
```

The wikilink mode decides how a bare `[[N]]` with several candidates resolves. `nearest` (the default for new indexes) picks the candidate closest to the source note, `strict` reports an error unless a root candidate exists, and `off` treats wikilinks as plain text.

## Documentation

- [Changelog](CHANGELOG.md)
- [Purpose and requirements](docs/requirements.md)

## License

[MIT License](LICENSE)

Dependency copyright notices and license texts are in [THIRD-PARTY-NOTICES.txt](THIRD-PARTY-NOTICES.txt). Include both files when redistributing binaries. See the [update and distribution procedure](docs/licensing.md).
