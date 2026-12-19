# mdhop

[![Test](https://github.com/ryotapoi/mdhop/actions/workflows/test.yml/badge.svg)](https://github.com/ryotapoi/mdhop/actions/workflows/test.yml)

Markdown リポジトリ内のリンク関係を SQLite にインデックス化する CLI ツール。Obsidian Vault 相当のディレクトリで wikilink / markdown link / tag / frontmatter を解析し、grep に頼らず関連ノートへ辿れるようにする。Coding Agent（Claude Code, Codex 等）と CLI ユーザーの両方で使える。

[English](README.md) · 日本語

## 特徴

- **事前解析・即応答** — Vault 全体を SQLite にインデックス化。クエリは数ミリ秒で返る
- **Backlinks / Two-Hop Links / Tags** — 起点ノートから関連情報を一発取得
- **wikilink / markdown link / tag / frontmatter 対応** — Obsidian 互換のリンク解釈
- **ローカル完結** — 外部サービス不要。pure Go + SQLite
- **Coding Agent 向け最適化** — `query --relations`、`inspect --fields`、`--include-snippet` で必要最小限のコンテキストだけ返す（[skill の例](examples/skills/mdhop/SKILL.md)）

## インストール

```bash
go install github.com/ryotapoi/mdhop/cmd/mdhop@latest
```

macOS と Linux に対応する。Windows には対応しない。Go 1.27.1 以降が必要。

更新したときは[変更履歴](CHANGELOG.ja.md)を確認する。索引の再生成が必要と表示されたら `mdhop build` を実行する。

## クイックスタート

```bash
# Vault ディレクトリに移動
cd /path/to/vault

# インデックスを作成（ユーザーのキャッシュ領域に生成される）
mdhop build

# ノートの関連情報を取得
mdhop query --file Notes/Design.md

# タグ起点で探索
mdhop query --tag '#project'

# リンクを解決
mdhop resolve --from Notes/A.md --link '[[B]]'
```

コマンドの一覧は `mdhop --help`、コマンド別のフラグ・出力フィールド・使用例は `mdhop <command> --help` を参照。導入済みのバージョンは `mdhop --version` で確認できる。

## 設定（mdhop.toml）

Vault 直下に `mdhop.toml` を置くと、wikilink のモード、build 除外、query の表示・経由先選択、search 除外、frontmatter の扱いを指定できる。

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
link_keys = ["related", "sources"]   # raw path 値をリンク edge にする frontmatter key

[meta.types]
date = "date"
priority = { ordered = ["low", "high"] }

[[meta.profiles]]
path = "notes/*"
require = ["date"]
```

wikilink のモードは、候補が複数ある裸名の `[[N]]` の解決方法を決める。`nearest`（新しい索引の既定）は書いたノートに近い候補を選び、`strict` はルートの候補がなければエラーにし、`off` は wikilink を普通の文字として扱う。

## ドキュメント

- [変更履歴](CHANGELOG.ja.md)
- [目的・要件](docs/requirements.md)

## ライセンス

[MIT License](LICENSE)

依存ライブラリの著作権表記とライセンス全文は [THIRD-PARTY-NOTICES.txt](THIRD-PARTY-NOTICES.txt) に掲載。バイナリの再配布時は両ファイルを同梱する。[更新・配布手順](docs/licensing.md)を参照。
