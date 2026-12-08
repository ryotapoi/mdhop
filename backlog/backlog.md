# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.29.3

- [ ] convert --to wikilink が、名前だけでは宛先に届かない Markdown リンクをパスを明記して変換する
  - 目的: 索引解釈版 25（2cb8469）以降、`N.md` と `N.MD` が共存する Vault の `[a](N.MD)` や、`...md` という名前のノートへの `[b](...md)` は正しい宛先に解決できる。しかし `convert --to wikilink` は、`.md` を落とした候補 `[[./N|a]]` が別のノート（`N.md`）に解決されるため変換を見送り、利用者には何も知らせない。名前だけで解決できないリンクは、パスを明記して書く、という既存の規則に従っていない。
  - 完了条件: 上の 2 例が、`[[./N.MD.md|a]]` のように `.md` を残してパスを明記した wikilink に変換され、変換後に解決すると元と同じ宛先になる。strict と nearest の両方で確かめる。宛先を保てる通常のリンクの変換結果は変わらない。
  - 決定: 見送りは見逃しで、意図した挙動ではない（利用者の確認、2026-12-08）。ADR 0055 の「保てない場合は指定した宛先に解決する明示表記を使う」を Markdown から wikilink への変換にも適用する。
  - 手がかり: `internal/core/convert.go` の `convertMarkdownToWikilink` と `markdownConversionKeepsTarget`。現行の挙動を固定している `TestExplicitMarkdownDotPathRewrite`（`internal/core/markdown_relative_test.go`）の期待値は、nearest で食い違う見込み（strict は未確認）。出典は v0.29.2 のリリース時に Ubuntu の CI が失敗した件の調査。
