# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.29.3

- [x] convert --to wikilink が、名前だけでは宛先に届かない Markdown リンクをパスを明記して変換する
  - 目的: 索引解釈版 25（2cb8469）以降、`N.md` と `N.MD` が共存する Vault の `[a](N.MD)` や、`...md` という名前のノートへの `[b](...md)` は正しい宛先に解決できる。しかし `convert --to wikilink` は、`.md` を落とした候補 `[[./N|a]]` が別のノート（`N.md`）に解決されるため変換を見送り、利用者には何も知らせない。名前だけで解決できないリンクは、パスを明記して書く、という既存の規則に従っていない。
  - 完了条件: 上の 2 例が、`[[./N.MD.md|a]]` のように `.md` を残してパスを明記した wikilink に変換され、変換後に解決すると元と同じ宛先になる。strict と nearest の両方で確かめる。宛先を保てる通常のリンクの変換結果は変わらない。
  - 決定: 見送りは見逃しで、意図した挙動ではない（利用者の確認、2026-12-08）。ADR 0055 の「保てない場合は指定した宛先に解決する明示表記を使う」を Markdown から wikilink への変換にも適用する。
  - 手がかり: `internal/core/convert.go` の `convertMarkdownToWikilink` と `markdownConversionKeepsTarget`。現行の挙動を固定している `TestExplicitMarkdownDotPathRewrite`（`internal/core/markdown_relative_test.go`）の期待値は、nearest で食い違う見込み（strict は未確認）。出典は v0.29.2 のリリース時に Ubuntu の CI が失敗した件の調査。

- [x] strict の Vault で、add・move の直後と全量 build の後で二重拡張子のノートへの Markdown リンクの宛先が変わらないようにする
  - 目的: strict の Vault に `two/A.md.md` があり、`S.md` の `[x](two/A.md#H)` がそれを指しているとき、`two/A.md` を add するか別のノートを `two/A.md` へ move すると、操作の直後の resolve は `two/A.md.md` のままで、`build --full` の後に `two/A.md` へ黙って切り替わる。move ではリンクの書き換えも起きない。`docs/requirements.md` の「影響を受ける既存リンクの再解決」「全量 build と同じ結果」と ADR 0055 の「移動先が実ノートを隠すなら元の宛先へ書き換える」に反する。
  - 完了条件: 上の構成で add・move の直後の resolve が全量 build の後と同じ宛先になる。move は元の宛先を保つ。再評価する範囲の設計判断とテストを合わせる。
  - 決定: add は本文を保って明示パスへ再解決し、move は元の二重拡張子のノートへリンクを書き換える。delete や update で明示パスのノートがなくなると、残った二重拡張子のノートへ再解決する。[ADR 0058](../decisions/0058-persisted-wikilink-mode-and-index-build.md) に従う。
  - 手がかり: `refreshStrictMarkdownPaths`（`internal/core/markdown_path_mutation.go`）の再評価条件と、`markdownPathTakingMovedNote`（`internal/core/move_rewrite.go`）。2cb8469 の旧方式との比較は、操作前後の宛先が変わるのに再評価から外れる原因だった。出典は v0.29.2 の Change v0292-032-compat の評価結果（v0292-032-C1）。
- [x] frontmatter の 1 行に YAML 固有の改行（NEL・LS・PS）が混じっても、snippet の開始行がずれないようにする
  - 目的: `status: active\u0085kind: note` のような行を持つノートで、`related: |-` の値を指すリンクの snippet が、値の行ではなく後ろの行（`after: wrong`）を表示する。リンクの解決は正しく、表示だけがずれる。
  - 完了条件: 上のノートで `query --include-snippet 0` が値の物理行を表示する。meta の行番号・タグ・引用符付き wikilink の開始行も同じ規則になる。
  - 手がかり: 開始行を求める `frontmatterFileLine`（`internal/core/parse_frontmatter.go`）と、終了行が使う `splitFrontmatterYAMLLines`。YAML 行を物理行に直す規則が 2 か所にあるため、開始行も後者の写しから導く案がある。出典は v0.29.2 の Change v0292-043 の評価結果（F4）。
- [x] strict の move で、ノート内の自己参照 `[[./A]]` が二重拡張子の移動先でも自分を指すようにする
  - 目的: strict の Vault で `docs/A.md` に `self [[./A]]` があり `new/N.md` が存在するとき、`docs/A.md` を `new/N.md.md` へ move すると、リンクが `[[./N.md]]` に書き換わり、解決先が別のノート `new/N.md` になる。終了コードは 0。nearest では正しく `new/N.md.md` を指す。ADR 0055 の「両端が移動するときの元ノート相対リンクは移動後の target へ向ける」に反する。
  - 完了条件: 上の move の後も自己参照が移動後のノート自身に解決する。dry-run も同じ書き換えを示す。
  - 決定: 移動後も元ノート相対の表記を使い、例では `[[./N.md.md]]` と書く。ディレクトリ移動で一緒に移る別ノートへの相対リンクも同じ処理を通り、宛先と alias・fragment を保つ。2026-12-08 に macOS の Obsidian 1.15.1 を専用プロファイルで起動し、使い捨て Vault に new URI でノートを作成した。ファイル名 `N.md.md`、指定した本文、タブ名 `N.md` を確認した。[Obsidian URI](https://obsidian.md/help/uri)
  - 原因: `internal/core/move_link.go` の元ノート相対の書き換えが、移動先の末尾から常に `.md` を落としていた。eb7ec5a では Vault 相対の経路で二重拡張子を扱うようにしていた。出典は v0.29.2 の承認済み 2 件の Orchestrator の報告。
- [x] 暗黙の merge（`<<`）を含むフロー形式の frontmatter で、別のキーを set できるようにする
  - 目的: frontmatter が `{<<: [{inherited: kept}], title: draft}` のフロー形式のノートに `set --key title --value done` を実行すると、`set candidate changes frontmatter entries other than "title"` で拒否される。ブロック形式の同じ内容では成功する。`set --help` の拒否条件とも合わない。
  - 完了条件: 上のノートで set が成功し、ほかのキーは意味も表記も変わらない。
  - 決定: 対象の値または新しい項目だけを YAML として出力し、元のフロー形式に差し込む。保存前の YAML ノードの照合を維持する。暗黙の `<<` は alias を値にする場合も元の綴りと継承結果を保ち、対象外の明示タグも元の綴りと値を保つ。
  - 原因: yaml.v3 v3.0.1 はマッピングの再出力で暗黙の `<<` を `!!merge <<` に変え、タグの指定を示す Style の差で `validateSetFrontmatter` が拒否していた。明示タグの `!<tag:yaml.org,2002:str>` も再出力で `!!str` に変わり、この綴りの差は Style の比較では検出できない。
- [x] `move --from /` の拒否理由を、実際の理由（絶対パス）で表示する
  - 目的: `move --from / --to archive/` が `no files registered under directory: .` と表示する。拒否は正しいが理由が違う。`--from //` と `--to /` は `must be vault-relative` で拒否される。
  - 完了条件: `--from /` が `--from //` と同じく vault-relative でないことを理由に拒否される。ファイルと DB は変わらない。
  - 決定: CLI は移動元を `core.NormalizePath` で正規化し、絶対パスの拒否を `validateMoveDirOptions` に任せる。正規化はルートの `/` を保持し、相対ディレクトリ `sub/` の末尾の `/` を除くため、中断記録の `FromDir` には従来どおり `sub` が渡る。
  - 手がかり: `core.NormalizePath(strings.TrimSuffix(*from, "/"))` が `/` を `.` に変え、`validateMoveDirOptions`（`internal/core/move_load.go`）の絶対パス検査を通り抜ける。不具合なので、よほど大きな変更でなければ実装する（利用者の方針、2026-12-08）。
- [x] `query --help` の説明を、文脈 0 の snippet が複数行を含みうることに合わせる
  - 目的: 説明段落の `--include-snippet 0 includes just the link line` が単数で、フラグ一覧の `source link lines` や、edge ごとに複数行を含みうる実装と合わない。
  - 完了条件: `query --help` の説明段落とフラグ一覧の表現が実装と合っている。
  - 手がかり: `cmd/mdhop/query.go` の help の文字列 1 か所。出典は v0.29.2 の Change v0292-043 の評価結果（F2）。
