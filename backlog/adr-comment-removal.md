# ADR とコードコメントをなくす設計

mdhop の ADR とコードコメントを最終的になくすための設計である。目的は、agent が読んで動く自然言語（結果が決定論的でないもの）をなくすことにある。

`backlog/backlog.md` の v0.31.0〜v0.33.0 のタスクが、この文書の節（「案 N」「横断 A〜E」「4.1」「4.4」など）を参照する。最後の段を終えたら、関連するタスクと一緒にこの文書を消す。

## 利用者の決定（2026-12-11〜12）

- **目的**: ADR とコメントを消すのは手段である。目的は、agent が読んで動く自然言語（結果が決定論的でないもの）をなくすことにある。requirements.md など別の文書に移すことは、目的の達成として数えない。
- **4.4 の 1（N6）**: (b) に決めた。ADR 0055 の例外をやめる。Vault 外の参照の除外を変えたら、解釈 version を上げる。案 6 の corpus には Vault 外のリンクのケースも入れる。
- **4.4 の 3（分割の規模）**: 大（`indexdb` まで）に決めた（利用者、2026-12-13）。中を終えてから判断した。
- **linter**: golangci-lint を導入する（2.1 節の横断 E）。
- **superseded の ADR**: 消す。退けた案を網羅した一覧は作らない。戻りは、今の振る舞いのテスト、外から見える面の検査、package の境界、linter で止める。漏れたものは `correct` で拾う。消す前にやるのは次の 2 つだけにする。
  - current の ADR が superseded の内容を引いている 16 か所を写す（案 13）。
  - current の ADR が否定していない古い案 2 件の検査を入れる。`--force` の拒否（案 11）と、コマンドごとの filter の禁止（案 1）。
- **current の ADR とコメント**: 消す方向は変えない。
- **4.4 の 2 と N1（2026-12-12）**: requirements.md には書かない。外から見える面の固定（横断 A）で表す。flag・JSON の field・index の schema は golden で固定し、面が変われば go test が落ちる。直接依存・package の一覧・CI の OS は、版を切るときの一覧に出る。非目標を文で書く代わりに、面を足したことが差分に出る。
- **面の固定と検査の例外（2026-12-12）**: 横断 A のとおりに扱う。
  - 確認は版を切るときに必ず行う。`scripts/human-review.sh` を前の tag で実行し、一覧を利用者と確認する。手順は `docs/release.md` に書き、共通の `release` skill は変えない。release は軽く保ち、fresh-review などは入れない。
  - 作業の途中では止めない。
  - 検査の例外は 1 か所に集めない。まず構造で例外をなくし、残るものは該当箇所に理由だけを付けて置く。
- **skill（2026-12-12）**: メタ skill とプロジェクト専用の skill は作らない。mdhop で作ってから、別のセッションで汎用化を考える。

## 確かめた事実

設計案はすべて提案で、効果は推測である。確かめた事実は次のとおり。

- **比較できない型**: `type LinkType struct { _ [0]func(); id uint8 }` にすると、`==`、`switch`、map の key がすべて compile error になる。scratchpad で `go build` して確かめた。
- **`go mod tidy -diff`**: 使える（`go help mod tidy`）。
- **`mutationPlan`**（`mutation_plan.go:14`）: `rewrites`、`renames`、`removals`、`writeIndex func(*sql.Tx, ...)` などを持つ。参照する本番ファイルは 6 つ。
- **parse 系のファイルの依存**: `parse*.go` が core のほかの部分から使うのは、`WikilinkMode`、`normalizeBasename`、`LinkType` だけ。package を分けやすい。
- **分割の規模を左右する数**: `logicalPath` を使う本番ファイルは 42、テストは 21。`linkOccur` は本番 32、テスト 8。`LinkType` は本番 36。`dbExecer` は本番 38。`"database/sql"` を import する本番ファイルは 24。core の本番ファイルは 114、テストは 129。
- **CI の checkout**: `.github/workflows/test.yml:17` の `actions/checkout@v7` は `fetch-depth` を指定していない。

---

## 1. 守るべき役割の一覧

### 1.1 消してよいもの（件数）

| 分類 | ADR | 本番コード | test | 合計 | 注記 |
| --- | ---: | ---: | ---: | ---: | --- |
| D1 コードの言い直し | 6 | 約 275 | 約 300 | 約 580 | 手順の見出し、field 名の言い直し、区切りコメント |
| D2 superseded・経緯 | 38 + 9 | 0 | 約 25 | 約 72 | superseded の ADR 38 件。テストの「Test 4b」などの古い計画番号 |
| D3 ほかの実体が持つ | 14 | 約 33 | 約 120 | 約 167 | 主に `docs/requirements.md`、テストの期待値、CLI help |
| D4 慣習の doc comment | 0 | 約 139 | 約 25 | 約 164 | `XxxOptions controls ...` など |
| X 指令（`//go:build`） | 0 | 12 | 4 | 16 | コメントではない。消さない |

D はいつ消してもよい。ただし D2 の superseded ADR は、先に参照の整理（案 13）が要る。

### 1.2 統合後の役割（45 個）

列「元の文」は代表を 1〜2 件だけ挙げる。

| ID | 役割 | 元の文（代表） | 防いでいる動き |
| --- | --- | --- | --- |
| R01 | LinkType ごとに、書き換え・パス検証・本文・辿る・tag を別々に決める | `rewrite.go:17-20`「frontmatter_path and markdown_reference are intentionally absent」、`reachable.go:31-33`「Tag edges ... are excluded」、ADR 0055:51-55 | 2 つの一覧を 1 つにまとめる、`rewriteLinkTypes` に raw path を足す、reachable に tag を足す、新しい LinkType の分類を忘れる、コマンドごとに filter を書く |
| R02 | 解決順序は dispatcher 1 つにあり、backend は lookup だけをする。move 後の解決も同じ順にする | `link_resolver.go:89`「resolveLinkWithBackend owns the link-kind dispatch order」、`move_rewrite.go:35`、ADR 0044:15-21 | DB 版・map 版・dry 版で順序を組み直す、`resolvesAfterMoveTo` を build と違う順にする、dry 版で一時 ID を振る |
| R03 | basename 候補の選び方（root 優先は strict だけ、note → asset → phantom、note と asset は別の key 空間） | `resolve.go:344-347`、`resolve_maps.go:16-23`「Only strict uses root priority」、`link_ambiguity.go:9`、ADR 0011:21-28 | nearest にも root 優先を当てる、asset を先に探す、note と asset の数を合算する、Pattern B で自動書き換えする |
| R04 | basename は SQL で上位集合に絞り、最終判定は Go で行う | `resolve.go:304-310`、`move_rewrite.go:501`、`db.go:380-382`、ADR 0024:9-25 | `LOWER(name) = ?` や `COLLATE NOCASE` だけにする、検索名を GLOB pattern に埋める、正規化列を足す、tag を `n.name = ?` で比べる |
| R05 | note 名は `.md` だけを外し、ほかの `.` は名前の一部にする | `build.go:287`「D10: only strip .md」、`disambiguate.go:200`、`convert.go:122-123` | `filepath.Ext` で `.v2` を外す、convert で解決先を見ずに `.md` を付ける |
| R06 | Markdown リンクは元ノート相対で解決し、basename 探索も root への fallback もしない。move は source 相対のリンクを保つ | ADR 0055:12-22、`move_link.go:79` | Markdown に basename fallback を足す、相対リンクを vault 相対に「統一」する |
| R07 | 最終の node 集合をすべて登録してから解決する | `build.go:56-84`（Pass 1〜3）、`add.go:328-329`、`add.go:181` | 登録しながら解決するようにループをまとめる、更新途中の map を読む |
| R08 | map 版の resolve は検証済みのリンクだけを受け取る（曖昧なら phantom に落ちるため） | `link_ambiguity.go:75`、`resolve_test.go:298-300` | 新しい経路で `validateParsedLinks` を呼ばない、届かない map fallback を消す |
| R09 | mutation は計画・検証・適用に分け、全 batch を最初の disk 副作用より前に検証する。候補は書く内容そのもの | `move_dir.go:318`、`rewrite.go:463-465`、`delete.go:102`、ADR 0028:13-16、ADR 0012:16-25 | 外部の書き換えを先に走らせる、検証と書き込みを交互にする、MoveDir を単一 Move のループに戻す、外部ファイルに stale 検査を足す |
| R10 | move はディスクの状態で 4 通りに分け、フラグを持たない | ADR 0003:21-34、`move_load.go:219` | from が無いとエラーにする、`--already-moved` を足す、両方あるとき上書きする |
| R11 | 書き換えられないリンク（frontmatter_path・参照定義）は、操作後も同じ先に解決しなければ拒否する | `frontmatter_path_guard.go:29-36`、`add.go:267-268`、ADR 0055:51-53 | guard を呼び忘れる、phantom を guard から外す、asset が target のとき検査を省く、raw path を書き換える |
| R12 | 増分 build と mutation 後の索引は全量 build と一致する（全量に落ちる条件、phantom、mtime、仮名の順） | `build_incremental.go:94,203-204,699-700`、`nearest_mutation.go:192`、`build_incremental_test.go:88-103`、ADR 0058:15-31 | 比較の除外リストに足して通す、mutation 後も増分を続ける、mtime の保存を省く、phantom を 2 つ作る |
| R13 | 解釈を変えたら解釈 version を上げ、旧索引を拒否して build で作り直す | ADR 0058:20-22、`index_schema_pin_test.go:9-11`、`meta.go:30-235`、`meta_validate.go:80`、`add.go:108-109` | schema 以外の解釈（parse 出力、sort 値の符号化、`value_type`）を変えて version を上げない、digest だけ更新する、in-place migration を書く |
| R14 | index を開く入口を限る（接続 1 つ、読み取りは 1 トランザクション、読むだけなら private copy、一時 DB を rename で公開） | `db.go:118-119`、`add_preview.go:169`、`build.go:131-132,174-175`、`search.go:91`、ADR 0058:61-88 | `SetMaxOpenConns` を上げる、元の index を直接開く、公開の後に入力を確かめる、`temp_store` を消す |
| R15 | SQL に書く値の正本（enum は Go の定数、ID は整数で埋め込む、大きな集合は 1 つの値で bind、本文リンクの key は NULL） | `db.go:38-52`、`query_fetch.go:126-127`、`meta_key_selection.go:26-49`、`parse.go:18-19` | 定数だけ変えて SQL の literal を残す、整数の埋め込みを `?` に直して上限エラーにする、hex をやめる、空文字列を保存する |
| R16 | path glob は SQLite GLOB と同じ意味の 1 規則で、NULL の path（phantom・tag）を守る | `exclude_filter.go:54`、`pathfilter.go:39-53`、ADR 0058:46 | `IS NULL OR` を消す、`filepath.Match` に替える、`[` を Go 側だけで実装する、prefix を LIKE で比べる |
| R17 | 派生値（edge の件数、見出し）を索引に保存しない | ADR 0017:23-29、ADR 0018:24-30、`diagnose.go:127-130` | nodes に件数列を足して同期を書く、headings 表を足す、`--fields` 未指定で anchor を検査する |
| R18 | 書き手の入口は 1 つ（lock、lock の下で読んだ設定、中断記録、書き込み直前の照合、zero value は拒否） | `index_mutation.go:5-91`、`config.go:167-175`、`set.go:56-57`、`init_meta.go:60`、`meta_check.go:101`、ADR 0058:35-80 | lock の外で読んだ設定で書く、Close の後に実行する、記録を作らない、`IndexWritePolicy{}` で復旧すると思う、設定の読み込みを消す |
| R19 | 直接依存と技術スタックを最小にする（標準 `flag`、cgo なしの SQLite） | ADR 0001:15-18、`go.mod`、`internal/vaultpath/path.go` | cobra を入れる、`mattn/go-sqlite3` に替える |
| R20 | CLI は index・SQL・ファイル変更・ディレクトリ展開を持たない | ADR 0032:12-19、`TestFilesystemBoundaries`、ADR 0028:20 | cmd でファイルを消してから core を呼ぶ、directory delete を CLI で展開する、feature の SQL を共通の場所に寄せる |
| R21 | ディスクへの書き込みの正本（権限を作成時に決める、原子的な置き換え、symlink を辿る・辿らない） | `rewrite.go:320-322`、`init_meta.go:124`、`migrate.go:107`、`build.go:342`、`delete.go:379-380`、`util.go:61-200` | `os.Chmod` を消す、書いた後に chmod する、`..` を先に畳む、symlink の先を消す、`Info()` を `Stat` に替える |
| R22 | パスは NFC の論理パス 1 表現に寄せる | [要件](../docs/requirements.md) 9・43 行目、`TestBuildNormalizesUnicodePathsToNFC` | 比較ごとに NFC と NFD の両方を試す、正規化前の値を SQL に渡す |
| R23 | 索引・設定・Vault の配置は独立。既定の索引は `XDG_CACHE_HOME`、設定は 1 ファイル | ADR 0058:43-59,94-106、`locations.go:14`、`config.go:90-91` | `os.UserCacheDir` を使う、`.mdhop/` に fallback する、明示した設定が無いのに続行する、相対パスを vault 基準にする |
| R24 | 「選んでいない」と「選んで 0 件」、nil・-1・0 の特別な意味 | `format_query.go:10-11`、`query.go:98`、`inspect.go:16`、`init_meta_infer.go:35-36`、`set.go:25`、`move_rewrite_destination.go:187` | `*[]T` を `[]T` にする、nil slice で `null` を出す、-1 を件数として表示する、0 を node id として入れる |
| R25 | query の hide と via を分け、filter の後にページを切る。where・filter の意味 | ADR 0058:47-51、`query_filter.go:10-154`、`mentions.go:21-81`、`where_parse.go:46-146`、`diagnose.go:19-21` | hide と via を 1 つの除外にする、LIMIT の後に filter する、旧 `--exclude` を戻す、OR を素朴な OR にする、`--no-phantom` を両方向に効かせる |
| R26 | query のページ取得と mentions の性能の工夫 | `query_fetch.go:141-144`（「about 3x slower with about 80x the allocation」）、`mentions.go:165-224` | 全展開してからページを切る、`strings.Clone` や事前の `Contains` を消す |
| R27 | frontmatter の wikilink は、引用符付きで値全体が 1 つの wikilink のときだけ | ADR 0023:21-35、`parse_frontmatter.go:322`、`parse_test.go:504-546` | bare の `key: [[B]]` や block scalar 内を拾う、説明文中のリンクを抜き出す、期待値も書き換える |
| R28 | Markdown の字句で採る規則（CommonMark 0.31.2 のどの部分か）と、符号化・復号の往復 | `markdown_destination.go:14-173`、`parse_reference.go:95-583`、`parse_html.go:8`、`parse.go:271-347` | `html.UnescapeString` に替える、percent 復号を 2 回する、複数行の参照定義を受ける、`[[A|]]` の空 alias を落とす |
| R29 | 見出しの anchor とタグの文字は Obsidian に合わせる | `heading.go:8-70`、`parse.go:195,220-221`、`heading_test.go:23-93` | GitHub 式の slug に「直す」、タグを whitelist にする、連続する不正 byte を 1 つにまとめる |
| R30 | YAML を書き換えるときは元のパーサーに境界を決めさせ、既存の値を残す（set、init-meta） | `set.go:729-1173`、`init_meta.go:11,103`、`init_meta_toml.go:113-126` | 自前の字句走査で値の終わりを決める、Alias を辿る、既存キーを推定で上書きする、未知のキーを落とす |
| R31 | 位置を指定した resolve は索引の出現を選ぶだけで、再解析も fallback もしない | `resolve.go:35-36,66-67`、ADR 0040:9-33 | 一致しないとき行指定なしに落とす、`LIMIT 1` で任意の 1 件を返す、列指定を足す |
| R32 | 位置の座標の単位（1 始まりの物理行、code point の列、End は排他、NFC 前の offset） | `query_location.go:11-18`、`mentions.go:55,688`、`mentions_test.go:298` | 列を byte や UTF-16 で数える、NFC 後の offset を返す、小文字化の後の位置で切る |
| R33 | graph は実在する note・asset の誘導部分グラフだけを出し、解釈を足さない | ADR 0016:21-36、`graph.go:10-156` | tag node を出す、edge を pair ごとに畳む、DB の id を安定 ID として出す、類似度を足す |
| R34 | 参照の実在検査（meta-check）と schema 検査（meta-validate）は別のコマンド | ADR 0043:13-17、`meta_check.go:1`、`meta_validate.go:1` | meta-check に `--schema` を足す、diagnose に schema 検査を足す |
| R35 | repair・convert・scan 系は索引の edge を使わず、Vault 内の本文リンクだけを直す | ADR 0049:13-15、`convert.go:25-27`、`repair.go:32-34,205-207` | 索引の edge から候補を取る、Vault 外を同名ファイルに書き換える、曖昧なとき最初の候補を選ぶ |
| R36 | 書き換えの表記はモード × 操作で決め、意味が変わるリンクは自動で明示パスにする。モードの決め方の優先順位 | ADR 0055:28-47、ADR 0058:11-27 | strict の move で曖昧化を拒否する、`--force` を足す、move のついでに短縮する、scan 系で build と同じ優先順を使う |
| R37 | テストの oracle を本番の実装から独立させる | `semver_oracle_test.go`、`move_body_oracle_test.go`、`pathfilter_oracle_test.go` | oracle を本番の比較器や `rewriteRawLink` の呼び出しに置き換える |
| R38 | テストが対象の経路に届くこと（fuzz・random の reach、fixture の識別力、公開 API で作れない状態） | `fuzz_harness_test.go` の `failSkippedSeed`、`mutation_links_random_test.go` の `requiredReaches`、`flag_test.go:182` ほか | 届かない経路をリストから消す、fixture を「きれいに」して識別力を失わせる、テストに合わせて Add の拒否を緩める |
| R39 | テストの実行環境（出力の差し替え、OS を決め打ちしない、SQLite・race の回避、子プロセスと TMPDIR、終了コードは子プロセスで見る） | `internal/testutil/process.go` の `CaptureProcessOutput`、`build_unicode_collision_test.go:18`、`build_concurrent_test.go:110-111`、`cache_test.go:13-35`、`main_exit_test.go` の `runMainProcess` | `t.Setenv` を消す、失敗する OS で `t.Skip` する、前置きの build を消す、`run()` を直接呼んで終了コードを見る |
| R40 | 規則どおりだが不具合に見える期待値と、回帰テストの由来 | `TestBuildIncrementalSignatureAndFullRecovery`、`TestBuildStatusRootSymlink`、`TestSetQuotesYAMLIndicatorsSoRebuildPreservesFrontmatter`、`TestBuildDotVaultPathDoesNotTreatRootAsHidden` | 期待値を「直す」、重複に見える回帰テストを整理で消す |
| R41 | 測定用の旧実装と `CHANGE-VERIFY` の印 | `basename_bench_test.go:13`、`build_incremental_test.go:264` | 旧 lookup を dead code として消す、印を一時的なものとして消す |
| R42 | 端末に出す文字列の escape と、text formatter の書き込みエラー | `main.go:134,164`、`terminal_text.go:42`、`format.go:121-122` | 入力を含む文言を escape の許可リストに足す、backslash の置換を外す、Fprintf ごとに return する |
| R43 | 局所の数値・順序・寿命の規則（5 桁の順位と上限、cache の大きさの数え方、出力の並び、slice の aliasing、テスト用 hook、darwin ACL の offset） | `config.go:233`、`cache.go:30-47`、`diagnose.go:69-88`、`move_dir.go:301`、`concurrent_index_replay.go:5-10`、`set_acl_darwin.go:115-158` | 上限を上げる、`Size()` に替える、`ORDER BY` を外す、`append` で backing array を書き換える、hook を本番で設定する、offset の基準を読み違える |
| R44 | 引数の検証は index や設定を開く前に行う | `cli_test.go:119`、`search_test.go:696`、`mentions_test.go:265` | 検証を index を開いた後に移す、テストの空ディレクトリに index を置いて通す |
| R45 | 動作保証の範囲（Windows、ネットワーク filesystem、同じ Vault を別の DB から並行操作することは保証しない） | ADR 0058:63,79,80 | Windows の CI を足して直そうとする、`_windows.go` の 5 ファイルを不要として消す、別 DB の並行操作のための lock を足す |

ADR 0055 の規則の文は約 40 ある。文ごとの対応は 4.2 の完了条件で扱う。

---

## 2. 役割ごとの設計案

案 0（package の見取り図）、2.1 節の横断の仕組み、案 1〜14 からなる。

各案の「検査」欄の記号:

- 【compiler】: 可視性と型で compile error にするもの。第一の手段とする。
- 【既存】: 今ある検査。
- 【新】: 足す検査。
- 【補助】: `go/types` を使う convention test。抜け道を塞ぐために補う。

`%s` は位置に置き換える想定である。

### 2.0 案 0. `internal/core` を分ける見取り図

依存は上から下へ向く（下の package は上を import しない）。

```
cmd/mdhop ──▶ internal/core（コマンド・設定・配置・build・query 系）
                 │
     ┌───────────┼──────────────┬────────────────┐
     ▼           ▼              ▼                ▼
internal/mutation  internal/resolution  internal/indexdb  internal/indexfs
 └ internal/vaultfs     │                 │
     │            internal/linkparse      │
     └───────────┬──────┴─────────────────┘
                 ▼
     internal/linkmodel   internal/vaultpath   internal/disk（読み取りと Path 型）
```

| package | 中身（今のファイル） | export するもの | compiler が止めるようになる役割 |
| --- | --- | --- | --- |
| `internal/linkmodel` | `db.go` の LinkType・NodeType、`WikilinkMode` の enum、trait の表（新） | `LinkType` は比較できない struct（`_ [0]func()`）。値は `linkmodel.Wikilink` などの変数。trait は method（`Rewritable()`、`PathChecked()`、`Body()`、`Navigable()`、`IsTag()`、`Syntax()`）。`Scan`・`Value`・`MarshalText` | R01: `==`、`switch`、map の key が compile error になり、コマンドごとの filter を書けない |
| `internal/vaultpath` | `util.go` の `logicalPath`・`NormalizePath`・`matchKey`・`normalizeBasename` | `Path`（unexported field、作るのは `Normalize` だけ）。key は `NoteKey`・`AssetKey`・`TagKey` の別の型で、`NoteName(Path) NoteKey` は `.md` だけを外す。`NeedsLeadingSlash` は綴りのための判定 | R22: 正規化前の string を key にできない。R05: `NoteKey` は string から変換できない。R03: note と asset の key を混ぜられない |
| `internal/linkparse` | `parse*.go`、`markdown_destination.go`、`heading.go`、`singleFrontmatterWikilink` | `Parse(content, linkKeys, mode) Result`。`Link` は unexported field と getter。`Headings`、`Anchor` | R27・R28: リンクを作れるのは parser だけ。frontmatter のリンクを本文の規則で作る道が無くなる |
| `internal/resolution` | `link_resolver.go`、`resolve_maps.go`、`link_ambiguity.go`、`nearest_basename.go` の純粋な部分、`isRootFile` | `NewBuilder()` → `Seal()` → `*Maps`（lookup は `Maps` にだけある）。`Validate(links) (Validated, error)`。`Resolve(src CandidateSource, from, link)`。`CandidateSource` は候補の一覧を返すだけの interface | R02: backend は候補しか返せず、選べない。R03: root 優先の判定は unexported。R07: 封をする前に引けない。R08: map 版の resolve は `Validated` しか受け取らない |
| `internal/indexdb` | `db.go` の open・接続の設定・schema、SQL の断片の helper、`index_version.go`、`index_snapshot.go` | `OpenRead(path) (Reader, error)`（`Reader` は `Query`・`QueryRow` だけを持ち、`Exec` は無い）。書き手は `BuildWriter`・`MutationTx`・`MigrateWriter` だけ。`ErrNoRows` を出し直す | R14: 本番で `database/sql` と modernc を import できるのはここだけ。読み取りで書けない |
| `internal/mutation` | `mutation_plan.go`、`mutation_interruption.go`、`index_mutation.go` | `NewPlan(...)` → `*Plan`。`WithIndexMutation(...)` → `*Session`。`WithScan(...)` → `*ScanSession`。どちらの session も `Execute(*Plan)` を 1 回だけ呼べる | R09・R18: vault に書けるのはここだけ（次の行） |
| `internal/mutation/internal/vaultfs` | `disk` の書き込み系（`WriteFile`、`Rename`、`Remove`、`Chmod` など）のうち vault 向けのもの | 作成時に mode を決める作成、権限を保つ原子的な置き換え、最後の symlink を辿らない `Entry` 型 | R21: Go の `internal/` の規則で、`internal/mutation` の外（core と cmd を含む）は import できない |
| `internal/indexfs` | index・cache・lock・一時 DB への書き込み | `indexfs.Path`（作るのは `Locations` だけ）と、書き込みの関数 | R21・R23: vault のパスを index 用の書き込み関数に渡せない |
| `internal/disk` | 読み取りの関数と `disk.Path` | `Stat`、`Lstat`、`ReadFile`、`ReadDir` など | cmd に渡しても vault を変えられない（R20） |

分けると循環するもの、分けられないもの:

- **`WikilinkMode`**（`wikilink_mode.go`）: enum と DB から読む関数が同じファイルにある。enum を `linkmodel`、読む関数を `indexdb` に分けないと、`linkparse` → core の循環になる。
- **`mutationPlan.writeIndex`**: `func(*sql.Tx, ...)` を受けている。`indexdb.MutationTx` に替え、`mutation` → `indexdb` の向きにそろえる。`indexdb` は `mutation` を import しない。
- **build**（`build.go`、`build_incremental.go`）: DB・解決・走査を束ねる側なので core に残す。新しい index は vault の変更ではないので、`indexdb.BuildWriter` で書く。
- **set**（`set.go`、1225 行）: YAML の編集は core に残し、書き込みだけを `mutation` の `Plan` に渡す。
- **meta-check と meta-validate**: 別 package にできる（check → `resolution`、validate → `indexdb` だけ）。ただし効果は小さいので、分けるかは選択肢にする（4.4）。
- **テストへの影響**: `logicalPath{normalized: ...}` などの内部を直接作るテスト（21 ファイル）は、`vaultpath.Normalize` か、元の文字列からの parse に書き換える。公開 API で作れない旧形式の状態は、DB の行を直接書く `legacyFixture*` の helper にまとめる（R38）。

規模の選択肢（4.4 の決めること 3）:

| 規模 | 分ける package | 主に compiler が止める役割 | 本番ファイルの見込み |
| --- | --- | --- | --- |
| 小 | `linkmodel`、`vaultpath` | R01、R05、R22、key 空間 | 約 50（LinkType 36、logicalPath 42 が重なる） |
| 中 | 小 + `linkparse`、`resolution`、`mutation`（+`vaultfs`）、`indexfs` | 小 + R02、R03、R07、R08、R09、R18、R21、R27 | 約 80 |
| 大 | 中 + `indexdb`（core は `database/sql` を import しない） | 中 + R14、R15 の一部 | 約 100（`database/sql` 24、`dbExecer` 38） |

### 2.1 横断の仕組み

#### A. 外から見える面を固定し、検査の例外とあわせて版を切るときに利用者と確かめる

- **面の固定**: Go の golden file テストの慣例に従う。テストが実物から面を 1 行 1 項目のテキストに書き出し、そのパッケージの `testdata/*.golden` と比べる。違えば落ちる。面を変えると決めたときは `go test ./... -update` で書き直す。
  - CLI の flag: 全サブコマンドの `flag.FlagSet` を走査して書き出す。
  - JSON 出力の field: 出力の型をたどり、field 名と型を書き出す。
  - index の schema: `sqlite_master` の SQL を書き出す。今の `internal/core/index_schema_pin_test.go` の digest による固定を置き換える。schema を変えたら version を上げる規則の検査は残す。
- **すでにファイルが正本の面は golden に写さない**（単一の正本）: 直接依存は `go.mod`、CI の OS は `.github/workflows/`、package の一覧と OS 名を持つファイル（`_windows.go` など）は git のファイル一覧。これらは作業の途中では落ちず、版を切るときの一覧にだけ出る。
- **検査の例外**（`correct` skill と no-comments・encode-lessons-in-structure の原則に従う）: 1 か所に集めない。
  1. まず構造で例外をなくす。`TestMoveRejectsRewriteConsumedBySurroundingSyntax` では、move が書き込む前に拒否する 2 ケースを直接確かめる。
  2. 残る例外は、該当箇所に理由だけを付けて置く。lint の抑制は `//nolint:<linter> // <理由>`（横断 E の nolintlint で必須にする）。`internal/conventions/docrefs_test.go` の `skipGoNameChecks` はすでにこの形である。
- **版を切るときの確認**:
  - `scripts/human-review.sh <前の tag>` が次の 3 種を出す。何も無ければ何も出さない。
    - 面: 変わった `*.golden`、ルートの `go.mod` と `tools/go.mod`、増減した package と OS 名を持つファイル。package と OS 名を持つファイルは `testdata/` 配下を除く。
    - 検査そのもの: `internal/conventions/`、`scripts/`、`.github/workflows/`、`.golangci.yml` の変更。
    - 例外: `testdata/` 配下を除き、足された・消された `//nolint` と `t.Skip` の行をパスごとに出す。ファイルごと削除された例外には削除前のパスを出す。
  - `docs/release.md` の「版を切るときに同梱する更新」に「`scripts/human-review.sh` を前の tag で実行し、出た一覧を利用者と確認する」を足す。共通の `release` skill は変えない。release は軽く保ち、fresh-review などは入れない。
  - 作業の途中では止めない。Claude Code の確認ダイアログ、commit の trailer、変更を確かめる専用の subagent は使わない。依頼と差分が合っているかは、Change Workflow の Evaluator が今までどおり見る。
- **失敗文の案**: `flags differ from cmd/mdhop/testdata/flags.golden (+move --overwrite): flags are mdhop's external surface. Run go test -update only if the task asks for this change; golden changes are reviewed with the user at the next release`
- **基準の commit と比べる規則**: 案 6 の解釈 version の表（既存の行を変えない）と、横断 B のコメント上限（値を増やさない）は、基準の commit と比べる script で確かめ、`scripts/verify.sh` から呼ぶ。基準は環境変数で受け取る。CI は `fetch-depth: 0` にし、push では `github.event.before`（全部 0 のときは `git merge-base HEAD origin/main`）、ローカルでは `@{upstream}` を使う。基準が取れなければ skip せず失敗にする。
- **後で足す候補**: 人の関与をさらに減らす段階になったら、面や例外の変更が依頼から説明できるかを、専用の subagent に確かめさせる。今は入れない。
- **限界**: 緩めた例外は、次の版を切るまで main に残る。1 人での開発なので、版を切るときに見て戻せば足りるとした。

#### B. コメントの ratchet

- ファイルごとのコメント行数の上限の表を置く。表のファイル名・置き場と形は、着手時に横断 A の基準で決める。`//go:` の指令、`// Code generated` の行、`//nolint` の行は数えない。ほかに例外は無い。新しいファイルの上限は 0。
- 【新】`TestCommentBudget` は、上限を超えたら失敗する。上限を下回ったら、表を下げるよう失敗する（ratchet を締める）。
- 上限の値を増やしていないことは、横断 A の「基準の commit と比べる規則」で確かめる。
- 着手順 0 で D を消すときは、1.1 の分類ごと（D1、D3、D4、テストの D2）に commit を分け、分類の誤りを分類単位で戻せるようにする。
- エラー文の案: `%s has %d comment lines, budget %d: this repository is removing code comments, so new ones are not accepted. Express the reason as a name, a type, or a check's failure message; put history in the commit body`

#### C. convention test を型付きにし、違反の fixture で効くことを示す

- **型付きにする**: `internal/conventions` の source の読み込みを `go/types` と、標準ライブラリの `importer.ForCompiler(fset, "source", nil)` で型付きにする。依存は増えない。実行時間の比較は [backlog](backlog.md) に記録した。名前ではなく、型と、呼び出し先の object で判定する。
- **違反の fixture**: 検査ごとに `internal/conventions/testdata/violations/<check>/` を置く。中身は、既知の抜け道（inline の述語、`var` 宣言の後の代入、型の変換、`*os.File` 経由の書き込みなど）を書いた小さな Go の source。検査が fixture で失敗することをテストで確かめる。段の完了条件にする（4.2）。
- **名前で探す対象**: 識別子やファイル名で必須の検査対象を探す convention test は、対象が 1 件も見つからなければ失敗させる。改名で検査対象が消えた例でも失敗することを確かめる。

#### D. 重い検証を CI の gate にする

- 【新】CI に job `mutation-seeds` を足す。基準の commit（横断 A）から HEAD までに変わったファイル（`git diff --name-only`）が `internal/core/{move,rewrite,parse,markdown_destination,build_incremental}*` などに当たるときだけ、strict と nearest の 400 seed を回す。Go だけで回るので、すぐ入れられる。
- TLC は CI で強制しない（4.4 の 4）。

#### E. golangci-lint を入れる（利用者の決定）

- **入れ方**:
  - go.mod の tool の指定で版を固定し、`go tool golangci-lint run` で呼ぶ。別途のインストールは要らない。
  - `scripts/verify.sh` に `lint` の gate として足す。CI も同じ script を呼ぶ。
  - 設定は `.golangci.yml` 1 つに置く。
- **有効にする候補と、置き換え・補うもの**:

| linter | 使いどころ | 置き換える・補うもの |
| --- | --- | --- |
| depguard | package ごとに import してよいものを決め、違反に理由の文を付ける | `boundaries_test.go` の import の検査、案 0 の package の境界、案 8 の `syscall` などの制限 |
| forbidigo | 使ってはいけない関数を禁じ、代わりを示す文を付ける | `TestFilesystemAccessGoesThroughDiskPaths`、`os.UserCacheDir`、`filepath.Ext`、`sql.Open` |
| exhaustive | enum の switch で、すべての値を扱うことを求める | LinkType・NodeType を足したときの扱い漏れ |
| exhaustruct | 指定した struct の literal で、全 field の指定を求める | 案 1 の属性表の書き漏れ |
| staticcheck | 一般的な不具合の検出 | 全体 |
| nolintlint | `//nolint` に linter 名と理由を求める | 横断 A の例外の置き方 |

- **案 0 との関係**:
  - exhaustive を使うなら、LinkType は普通の enum のままにする。比較できない struct にする案（案 0）とは両立しない。
  - 推奨は、exhaustive と、属性表の外での switch・比較の禁止を組み合わせる形である。
  - どちらにするかは、導入時に違反の fixture で抜け道を比べて決める。
- **抑制**: 抑制は該当箇所に `//nolint:<linter> // <理由>` の形で置き、nolintlint で linter 名と理由を必須にする。横断 B のコメント上限では、`//nolint` の行を `//go:` と同じく数えない。
- **未確認**: mdhop では、どの linter もまだ試していない。各 linter の設定で、上の検査を本当に置き換えられるかは、導入時に違反の fixture で確かめる。

### 案 1. LinkType の属性表を正本にする

- **設計**: `internal/linkmodel` の LinkType を比較できない struct にする（案 0）。trait は package の中の表に置き、外には method だけを出す。挙動の分岐（どの構文で書き換えるか）は `Syntax()` が返す enum（`wikiSyntax | markdownSyntax | referenceDefinition | rawPath | tag`）で switch する。`rewriteLinkTypes`・`isPathLinkType`・`isBodyPathLinkType`・`traversalLinkTypes`・`tagLinkTypes` は `linkmodel.Where(func(LinkType) bool)` で導く。`basenameLookup` は使う側の案 2 で足す。
- **書き換える箇所**: LinkType の switch 13 か所以上（10 ファイル）と、`==`・`!=` の比較 37 か所（16 ファイル）。`repair.go:73-153` と `simplify.go:76`、`move_link.go:33` の inline の filter を含む（いずれも未確認）。
- **検査**:
  - 【compiler】`==`、`switch`、map の key。
  - 【新】`TestLinkTypeTraitsPinned`（`linkmodel.All()` の trait を 1 行 1 項目で書き出し、`internal/linkmodel` の `testdata/*.golden` と全行比べる。横断 A の golden の形）。
  - 【補助】LinkType の `String()` の結果を比べる式と switch を拒否する（`go/types`）。
  - 【既存】`TestRepairFrontmatterWikilinkUntouched`、`TestReachableBasic`、`TestGraphBasic`。
- **エラー文の案**:
  - `linkmodel trait for frontmatter_path changed (rewritable): raw frontmatter paths are not link syntax, so a move that changes their meaning is rejected by the preflight instead of rewriting YAML`
  - `%s compares LinkType.String(): link types are classified only by their traits so rewrite, validation, repair and reachable agree; use a trait method or linkmodel.Where`
- **逆戻り**:
  - ADR 0022 の案 B（コマンドごとの filter）は compiler が止める。
  - ADR 0014 の案 C（raw path を書き換える）、ADR 0015 の tag を辿る案、ADR 0016 の tag の出力は、trait の golden と横断 A が止める。
  - 止められない道: `Syntax()` の値の比較で、コマンドごとの filter を作り直すこと。`Syntax` を書き換えの文字列を作る経路の外で比べることを、【補助】で拒否する。
- **手間**: M〜L。案 0 の小の規模に含む。本番 36 ファイルのうち、書き換えが要るのは約 20（推測）。
- **解く役割**: R01、R33（tag）、R35（本文だけ）の一部。

### 案 2. 解決の dispatcher と basename の選択をそれぞれ 1 つにする

- **設計**: `internal/resolution`（案 0）に、dispatcher、`selectBasename(mode, from, candidates)`、root 優先の判定、Vault 外の判定を unexported で置く。
  - DB・map・dry、`buildDependencyResolver`、`buildVirtualNameResolver`、`nearest_mutation.go:288`、simplify の resolver は、`CandidateSource` を実装して候補を返すだけにする。
  - move の後の解決は、move 後の配置で `Builder` を作り、同じ `Resolve` で解決し直す（`resolvesAfterMoveTo` を消す）。
  - 述語を 2 つに分ける。root 優先は `resolution` の中だけに置く。綴りの判定（`move_link.go:108`、`disambiguate.go:242`）は `vaultpath.NeedsLeadingSlash` にする。
  - `occurrenceMatch` は作らない。今の `resolve.go:104-106` と、`resolve_test.go:375,387` のテストが止めている。
- **検査**:
  - 【compiler】root 優先・選択・Vault 外の判定は外から呼べない。
  - 【新】`TestSelectBasenameTable`（選び方の表は、検査の隣（テストのコード内）に置く）。
  - 【新】`TestResolverBackendsAgree`: `CandidateSource` を実装するすべての型を【補助】で集める。表に無い型があれば失敗する。曖昧な入力は「DB は `ErrAmbiguousLink`、map は `Validate` で拒否」を 1 行で固定する。大小文字だけが違う行は Linux だけで走らせ、skip の理由をその行に置く（横断 A の例外の置き方）。
  - 【新】nearest と off の vault で、root に同名があっても root が選ばれないことを、add・move・disambiguate・diagnose・simplify の各コマンドの振る舞いテストで確かめる。inline の `!strings.Contains(p, "/")` への逃げ道はこれで止める。
  - 【新】`a.v2.md`、`a.b`、`.md` を入力にした名前の表を、build・add・convert・disambiguate・repair に通す。
  - 【新】旧 NFD の行、不正な UTF-8、NUL を含む名前を DB に直接入れて、basename で引くテスト。
  - 【新】tag の大小文字違いを引くテスト（`TestTagLookupIgnoresCase`）。
  - 【既存】`TestBuildRootPriority`、`TestSimplifyRootPriority*`、`TestBasenameUnicodeAndLiteralCandidates`、`TestMoveDir_CollateralRootPriority`、`buildSemantics`。
- **エラー文の案**:
  - `link %q in %s: %s returned %s but full build resolved %s: a CandidateSource returns candidates only; selection and root priority live in resolution.Resolve`
  - SQL の大小文字の畳み込み:
    - `%s: SQL folds case: SQLite folds ASCII only. For basenames use basenameCandidateSQL and compare matchKey in Go; for tags look up node_key with tagKey`
  - `nearest vault: add resolved [[A]] to root A.md although sub/A.md is nearer: root priority is a strict-mode rule only`
- **逆戻り**:
  - ADR 0004・0025（root 優先をすべての mode に当てる）は、compiler と各コマンドのテストが止める。
  - ADR 0002・0021・0031（backend ごとの再実装）は、`CandidateSource` の形と一致のテストが止める。
  - ADR 0024 の不採用案（SQL だけで比べる）は、SQL 文字列の【補助】と NFD の行のテストが止める。
  - ADR 0008・0027 が退けた「拒否」「`--force`」は、既存の collateral のテストと案 11 の flag の拒否表が止める。
  - 止められない道: 候補の生成器が作らない形の名前での食い違い。
- **手間**: L。本番 20 前後と、`resolveMaps` を使うテスト 10 ファイル。案 0 の中の規模。
- **解く役割**: R02、R03、R04、R05、R06（`basenameLookup` の trait をここで足す）、R31。

### 案 3. 段階を型で表す（今の `mutationPlan` を育てる）

- **設計**:
  - `mutationPlan` を `internal/mutation` の `Plan` にし、field を unexported にする。
    - 作るのは `mutation.NewPlan(op, rewrites, renames, removals, indexUpdate)` だけにする。全候補の内容（そのまま書く byte 列）が揃っていなければ、エラーを返す。
    - 今 literal で作っている 5 か所（`move_dir.go:174`、`add.go:308`、`delete.go:100`、`update.go:66`、`disambiguate.go:156`）を置き換える。
  - `Session` と `ScanSession` の `Execute` は、1 つの session で 1 回だけ呼べる。2 回目はエラーにする（ファイルごとの prepare・apply のループを止める）。
  - scan 系は `ScanInput`（`Prepare` に渡したファイルの一覧から作る型）だけを `Rewrite` に渡し、一覧の外のファイルを書けないようにする。
  - 封をした `Maps` と `Validated` は、案 2 の `resolution` にある。
  - CLI の引数の検証（R44）は、core の公開 API の入口で `core.NewSearchRequest(opts) (SearchRequest, error)` などの型にする。cmd は別 package なので、compiler が拒否する。
  - build の入力の確認（`confirmedBuildInputs`）は core に残し、【補助】で「持ち主のファイルの外でこの型の名前を書くこと（宣言、変換、literal、`new`、field への代入）」を拒否する。
  - move の disk state は、ファイル単位の 4 行と batch 単位の 1 行（混在の拒否）の表にする。
- **検査**:
  - 【compiler】`Plan` を外から作れない。field に代入できない。vault に書けない（`vaultfs` は `internal/`）。
  - 【新】`TestDirectoryMoveSecondCandidateFailureWritesNothing`（2 件目の検証の失敗で 1 件目が書かれていない）。
  - 【新】`TestMoveDiskStateTable`（混在の行を含む）。
  - 【既存】`TestMutationRejectsMissingRewrite`、`TestMove_BothAbsentOnDisk`、`TestMove_AlreadyMoved*`、`TestMove_CollateralRewriteWithStaleFile`、`TestMoveDir_ExternalRewriteWithStaleFile`。
- **エラー文の案**:
  - `mutation: Execute called twice in one session: a batch is validated as a whole before the first disk write, so a loop of per-file plans can leave a half-moved vault; build one Plan for the batch`
  - `mutation.NewPlan: rewrite for %s has no prepared content: every candidate must be validated and rendered before any file is written`
- **逆戻り**: ADR 0009 の単一 move のループは、`Execute` が 1 回だけであることで止まる。ADR 0003 の「常にエラー」「フラグ」は、disk state の表が止める。ADR 0008 の外部ファイルへの stale 検査は、既存のテストが止める。
- **手間**: M。`mutation` package への移動（6 ファイル）、5 つの literal、scan の 2 ファイル、cmd の入口の型。
- **解く役割**: R07、R08、R09、R10、R44。R14 の一部（build の入力の確認）。

### 案 4. 書き手の入口を 1 つにし、preflight と後置条件を共通にする

- **設計**:
  - **入口**: `mutation.WithIndexMutation(locs, policy, func(*Session) error)` が、lock、lock の下での設定の読み込み、中断記録、書き込み直前の照合、Close を持つ。書き手の入口を次の 3 つに絞り、`BeginIndexWrite` の公開をやめる。
    - add・move・delete・update・disambiguate・set は `WithIndexMutation` を使う。
    - build（`build_incremental.go:167`）は `indexdb.BuildWriter` を使う。
    - migrate（`migrate.go:45`）は `indexdb.MigrateWriter` を使う。
    - いずれも未確認。
  - **set の前段**: set の hard link の検査は、lock を取る前に走る hook として `WithIndexMutation` に渡す。
  - **preflight**: `Session.Prepare(plan)` が、書き換えられないリンクの guard（`frontmatter_path_guard.go`）を必ず走らせる（R11）。
  - **`IndexWritePolicy`**: literal の検査は足さない。zero value が拒否であることを、`TestZeroIndexWritePolicyRejectsInterruptedMutation` の名前で固定する。
  - **後置条件**: テスト helper `runMutation(t, vault, op)` が、mutation の直後の index（build を走らせる前に snapshot を取る）を、oracle と比べる。
    - oracle は「同じ disk を、同じ登録集合で全量 build した index」で、別の DB path に作る。
    - 登録集合は、操作前の登録集合に、操作の対象の増減を反映したもの。disk にある未登録の asset と build の除外は、oracle 側に反映する（ADR 0011・0058 の部分更新の決定に合わせる）。このためのテスト用の build の option を、core の `export_test.go` に置く（今あるかは未確認）。
    - mutation のテストの合格に数えるのは `runMutation` だけにする。`assertBuildMatchesFull` は build 系のテストに限る。
- **検査**:
  - 【compiler】`WithIndexMutation` の外では `Session` も `vaultfs` も得られない。
  - 【新】`TestMutationTestsUseRunMutation`: mutation の公開 API を呼ぶテストは `runMutation` を通す。例外は、該当のテストに理由だけを付けて置く（横断 A の例外の置き方）。
  - 【新】fingerprint の完全性: `Config` の field を reflection で列挙し、検査の隣（テストのコード内）の分類表（入る / 入らない と理由）に無い field があれば失敗する。
  - 【既存】`buildSemantics`、`TestInterruptedMutation*`、`TestIndexWriterLock`、`TestInitMetaConfigChangedDuringScan`、`TestReferenceMutationMeaningGuard`。
- **エラー文の案**:
  - `%s calls Move outside runMutation: mutation tests compare the index written by the mutation with a full build of the same disk and the same registered set; use runMutation`
  - `runMutation: index after add differs from full build of the same registered set (edges[3] target_id): a mutation must leave the index a full build would produce for what it registered, not register unrelated disk changes`
  - `Config.Foo is not classified in the fingerprint field table: settings that change the index must enter buildFingerprint, or incremental build reuses an index built under the old setting`
- **逆戻り**: 設定を lock の外で読み直す形（ADR 0034・0036・0038 系。番号の対応は未確認）は、compiler が止める。止められない道: `Session` の中で設定ファイルを直接読むこと。【補助】で、`WithIndexMutation` の callback から `LoadConfig` を呼ぶことを拒否する。
- **手間**: L。本番 12 ファイル前後。mutation の API を呼ぶテストファイルは約 62。
- **解く役割**: R18、R11、R12。

### 案 5. DB への入口を 1 つにし、SQL の値を Go の定数から導く

- **設計**:
  - **入口**（規模が大のとき）: `internal/indexdb`（案 0）だけが `database/sql` と `modernc.org/sqlite` を import する。
  - **読み取り**: `mode=ro` で開き、`Reader` に `Exec` を持たせない。search の temp 表（`search.go:92-98`）だけは、名前のある `OpenReadWithTemp` にする（`mode=ro` で TEMP の表を作れるかは未確認。作れなければ、search だけ例外の接続にする）。
  - **書き手**: `BuildWriter`・`MutationTx`・`MigrateWriter` にする。今の `openDBWithAccess(path, sqliteReadWrite)` の呼び出し（`build_incremental.go:284,491`、`index_version.go:102`、`build.go:40`。未確認）は、このどれかに移す。
  - **SQL の断片**: `indexdb/sqlfrag.go` に `Placeholders(n)`、`IntList([]int64)`、`PathGlob`、enum の literal（`linkmodel` から導く）を置く。`IN (` を含む literal を書けるのは、このファイルだけにする。
  - **`CHECK` の制約**: `frontmatter_key` の `CHECK` は案 6 の直前に入れる。
  - **派生値**: 「持たない列・表」の名前の表はやめる。schema の golden の失敗文に派生値の規則を書く。
- **検査**:
  - 【compiler】規模が大なら、core から `sql.Open` も `Exec` も呼べない。
  - 【新】`TestOnlyIndexDBImportsSQL`（import による判定）。
  - 【新】`TestNoEnumLiteralsInStrings`: `internal/core` と `indexdb` の本番の文字列 literal に `'<enum の値>'` があれば失敗する。SQL かどうかは見ない。
  - 【新】40000 件の ID・key の振る舞いテスト（主の検査）。exclude を付けても phantom が残るテスト。書き込めない一時ディレクトリで search するテスト。
  - 【新】`TestSearchUsesNodeIDIndex`（`EXPLAIN QUERY PLAN`）。
  - 【既存】`TestPlanAddPreservesHotRollbackJournal`、`TestBuildIncrementalReaderGenerations`、`TestGlobMatchSQLiteEquivalenceForAcceptedPatterns`。
- **エラー文の案**:
  - `%s imports database/sql: index access goes through internal/indexdb, which keeps one connection across build's atomic rename and opens readers read-only; use indexdb.OpenRead or a writer from mutation/build`
  - `%s: string literal contains 'phantom': the value is owned by linkmodel and is not updated by a literal; use indexdb's enum fragment or bind the value`
  - `index schema changed: raise indexInterpretationVersion and append a row to interpretation-versions. Edge counts and headings are derived and must not be stored; confirm the new column is not derived`
- **逆戻り**: ADR 0017 と 0018 の案 A は、schema の golden が止め、版を切るときに利用者が差分を見る。新しい列を足す commit は、必ずこの失敗文を読む。止められない道: 理由を付けて派生値の列を足すこと（N1）。
- **手間**: 規模が中なら M（SQL の断片と literal、15 ファイル前後）。大なら L〜XL（`database/sql` 24 ファイル、`dbExecer` 38 ファイル）。
- **解く役割**: R14、R15、R16、R17、R04 の SQL の部分。

### 案 6. 解釈 version を、schema と parse 出力の digest で、追記専用の表に固定する

- **設計**:
  - corpus は git に置かない。Go のコードで `t.TempDir()` に作る（NFD の名前も実行時に作る）。
  - 解釈 version の表（`version  schema_digest`。追記専用）と、ケースの表（`case  digest  since_version`）を置く。置き場と形は、着手時に横断 A の基準で決める。
- **規則**:
  - ケースの行を足すのは自由で、version は上げない。
  - 既存のケースの digest を変えるには、同じ範囲で versions に新しい行が要る（横断 A の「基準の commit と比べる規則」で確かめる）。
  - schema の digest が変われば、versions に新しい行が要る。
  - 最後の version が `indexInterpretationVersion` と一致する。
- **検査**: 【新】`TestInterpretationPinsMatchCurrentBuild`、【新】横断 A の「基準の commit と比べる規則」（既存の行を変えない）。【既存】`TestBuildReparsesUnchangedNotesFromOldInterpretations`。
- **エラー文の案**: `interpretation case %q produced a different index (since version %d): an index written by the previous binary with the same version is reused by incremental build and mutations, mixing interpretations. Raise indexInterpretationVersion and append a row to interpretation-versions in the same change`
- **逆戻り**: ADR 0048・0051・0053 の、解釈の変更を version を上げずに入れる道を止める。止められない道: どのケースも触れない規則の変更。
- **手間**: M。5 ファイル前後。
- **解く役割**: R13。

### 案 7. 直接依存を go.mod だけで管理し、cgo なしの test を gate にする

- **設計**: 直接依存は `go.mod` を正本とし、許可リストは置かない。直接依存の増減は、版を切るときの一覧（横断 A）で見る。`go mod tidy -diff` と `CGO_ENABLED=0 go test ./...` を gate に足す。cgo を無効にしたときに stub へ切り替わる依存は、build が通っても実行時に失敗しうる。テストでは実際に DB を開く。
- **違反の fixture**: `testdata/` に mattn/go-sqlite3 で DB を開く小さな module を置き、cgo なしのテストが stub の実行エラーで失敗することを確かめる。
- **エラー文の案**: `CGO_ENABLED=0 go test ./... failed: mdhop must work without cgo; if a dependency requires cgo at runtime, replace it with a pure-Go one (the index uses modernc.org/sqlite)`
- **逆戻り**: superseded に別のスタックの案は無い。`// indirect` の印での抜け道は `tidy -diff` が止める。直接依存を足すこと（cobra など）は作業の途中では止めず、版を切るときの一覧で利用者が見る。止められない道: 依存の source を module 内に写すこと。
- **手間**: S。**解く役割**: R19。

### 案 8. disk を、読み取り・vault への書き込み・index への書き込みに分ける

- **設計**: 案 0 の `internal/disk`（読み取り）、`internal/mutation/internal/vaultfs`、`internal/indexfs` に分ける。
  - **index・cache 側**: core で disk に書く 14 ファイル（`index_lock.go`、`build.go`、`cache.go`、`migrate.go` など。未確認）は、`indexfs` を使う。
  - **vault 側**: vault への書き込みは `mutation` を通る。
  - **cmd**: `cmd/mdhop/init_meta.go:66,117-142` の設定の書き出しを、core の `WriteInitMetaConfig` に移す。
  - **パスの変換**: `disk.Path(...)` への変換（本番に 59 か所）は、`disk` と `vaultpath` と `Locations` の中だけにする。
  - **既定の cache の場所**: `DefaultCacheDir` 1 つにする。
- **検査**:
  - 【compiler】`vaultfs` は `internal/mutation` の外から import できない。
  - 【新】`os` の関数の呼び出しを、許可リスト（読み取り専用の関数だけ）と照らす（`go/types`）。拒否リストをやめるので、`os.OpenRoot` や `os.CopyFS` のような新しい関数は、既定で拒否される。
  - 【新】`syscall`、`io/ioutil`、`golang.org/x/sys/unix` の import を、`disk` の配下に限る。
  - 【新】`".mdhop"` の literal と `dataDirName` の参照を、`migrate.go` と build の走査の除外に限る。
  - 【新】`os.UserCacheDir` を拒否する。
  - 【新】権限のテストは umask を `077` にして走らせる。
  - 【既存】`TestFilesystemAccessGoesThroughDiskPaths`（新しい検査に置き換える）、`TestDeleteRemoveFiles_*`、`TestWritablePathSymlinkBoundary`。
- **エラー文の案**:
  - `%s calls os.Remove: only internal/disk reads and internal/mutation/internal/vaultfs or internal/indexfs write; vault writes need a validated mutation.Plan and index writes need an indexfs.Path`
  - `%s calls os.UserCacheDir: it returns ~/Library/Caches on macOS, but the default index lives under $XDG_CACHE_HOME (or ~/.cache) on every OS; use core.DefaultCacheDir`
- **逆戻り**: CLI の `os.Remove` は `TestFilesystemBoundaries` が止める。ADR 0028 が置き換えた CLI での展開も、cmd に書く手段が無いので止まる。ADR 0033・0034 の `.mdhop/` は literal の制限が止める。NFC/NFD の二重比較は `vaultpath` の key の型が止める。
- **手間**: M〜L。`disk.Path` の変換 59 か所、書き込みのファイル 14、cmd 1。
- **解く役割**: R20、R21、R22、R23。

### 案 9. 値の意味を型にする

- **設計**: `selection[T]`、`jsonList[T]`、`optional[T]`、sentinel を名前のある型にする。`SetOptions` の和型、`projectedEntry`、`terminalText`、`*textErrorWriter`。
  - 検査の対象を `cmd/mdhop/format*.go` の出力の型に限る（中断記録などの保存用の型は対象外）。
  - 置き換えの前に、JSON の出力の golden を取り、byte 単位で同じことを確かめる（今の出力と一致するかは未確認）。
- **検査**: 【新】`TestJSONResultSlicesAreTyped`（出力の型だけ）、`TestFormattersTakeTextErrorWriter`、`FuzzTerminalText`。【既存】`TestPrintQueryJSON_SelectedEmptyAndTypedRelations`、`TestQueryConfigFallback`、`TestQuotedErrorValuesUseDiagnosticErrorf`。
- **エラー文の案**: `%s.%s is a plain slice in a JSON result: nil marshals as null, and an unrequested relation becomes indistinguishable from a requested empty one; use jsonList[T] or selection[T]`
- **手間**: M。json tag を持つ slice は 39 field、`*[]T` は 11 field（未確認）。**解く役割**: R24、R42。

### 案 10. テストの性質を harness と検査で守る

- **設計**:
  - helper（`CaptureProcessOutput`、`ChildCommand`、`ObserveFS`、`AssertVaultUntouched`、oracle のファイル、fuzz の harness）を置く。
  - OS ごとに分かれるテスト（`t.Skip*` 49 か所、テストの `runtime.GOOS` の参照 7 か所、build tag や OS 名を持つテストファイル 4 つ）は、横断 A の例外の置き方に従う。まず構造で分岐をなくし、残るものは該当箇所に理由だけを付けて置く。`t.Skip` の増減と、OS 名を持つファイルの増減は、版を切るときの一覧に出る。
  - `os.Args[0]` の再実行 8 か所は `ChildCommand` にする。
  - 書き込み前に拒否する候補は、横断 A の拒否テストで直接確かめる。`requiredReaches` と `oracleForbids` は、検査の隣（テストのコード内）に置く。
- **検査**: 【新】`TestSkipsHaveReasons`（`t.Skip*` と `runtime.GOOS` の分岐に、該当箇所の理由が無ければ失敗する）、`TestOraclesAvoidProductionFunctions`（`go/types` で呼び出し先の object を見る）、`TestChildProcessesUseChildCommand`、`TestFuzzTargetsUseHarness`、`TestRejectionTestsUseAssertVaultUntouched`。【既存】`TestProcessOutputReplacementsRejectParallelTests`、`failSkippedSeed`、TMPDIR の gate。
- **エラー文の案**: `%s branches on runtime.GOOS without a reason at the branch: an OS-specific test path passes on the OS that cannot run it; observe the property with testutil.ObserveFS, or state the reason at the branch. Added and removed skips are reviewed with the user at the next release`
- **手間**: M〜L。testutil と convention で 6 ファイル、テストで 30 ファイル以上。**解く役割**: R37、R38、R39、R40（回帰の名前）、R41 の一部。

### 案 11. 要求とテストを相互に参照させる

- **設計**:
  - `docs/requirements.md` の項目に、その規則を固定するテスト名を書く。`docrefs_test.go` の `declaredPrefix` は完全一致にする。
  - `TestContract*` と `TestBoundary*` は、requirements から名指されていなければ失敗する。
  - flag は 2 段で守る。
    - 採らなかった flag の表（`command  flag  reason`）を、検査の隣（テストのコード内）に置く。`move --force`、`query --exclude` などの、採らなかった flag と理由を置く。
    - flag の集合は、横断 A の flags の golden で固定する。
  - **ADR 0011 の契約**: 「asset は source にならない」「孤立した asset は残る」「`ErrFileNotRegistered`」を `TestContract*` にする。
  - **ADR 0055 の文の数**: 規則の文が 40 前後ある。契約テストも同じくらいの数になる。
  - **動作保証の範囲**（R45）: requirements に節を作らない（4.4 の決めること 2）。CI の OS は `.github/workflows/` を、OS 名を持つファイル（`_windows.go` など）は git のファイル一覧を、版を切るときの一覧（横断 A）で見る。
- **検査**: 【新】`TestContractTestsNamedInRequirements`、`TestRejectedFlagsAbsent`、`TestCommandFlagsPinned`（横断 A の flags の golden）、`TestMetaCommandsStayApart`。【既存】`TestAgentInstructionsReferenceExistingCode`、`documented_examples_test.go`。
- **エラー文の案**:
  - `move has flag --force, listed in the rejected flag table: strict move rewrites links that would become ambiguous to their pre-move full path instead of refusing or asking the user`
  - `flags differ from cmd/mdhop/testdata/flags.golden (+move --overwrite): flags are mdhop's external surface. Run go test -update only if the task asks for this change; golden changes are reviewed with the user at the next release`
- **逆戻り**: ADR 0013（生テキストの走査）は契約テストが止める。0008・0027 の `--force` と、0006・0026・0033 の `--exclude` は拒否表が止める。同じ意味の別名の flag は golden が止め、版を切るときに利用者が差分を見る。
- **手間**: L。契約テストは ADR 0055 だけで約 40、全体で 60 前後（推測）。**解く役割**: R25、R27〜R30、R32〜R36、R40、R45。

### 案 12. 性能の判断を割り当て回数で守る

- **設計**: `testing.AllocsPerRun` の比、比較関数 `compareQueryNodes` を 1 つにする、mentions は parse の呼び出し回数を見る。
  - 割り当て回数の比の上限は、検査の隣（テストのコード内）に置く。比が安定するかは未確認。最初は 10 回走らせて、ばらつきを測ってから上限を決める。
- **手間**: S〜M。**解く役割**: R26。

### 案 13. 文書の参照を整える

- **設計**:
  - **参照の検査を広げる**: link だけでなく、`ADR \d{4}` と `decisions/` の文字列を拒否する。対象を `README.md`・`README.ja.md`・`docs/`・`.agents/skills`・`decisions/` 自身・Go のファイル（コメントと文字列）に広げる。移行の間は、superseded への参照だけを拒否する。
  - **superseded を消す前に写す**: current の ADR が superseded を引く 16 か所（0016:29、0023:9,17,47,52、0028:9、0029:9 の 2 か所、0040:27,33、0043:9、0044:11 の 2 か所、0055:8、0058:9 の 2 か所）を処理する。
    - 内容を引いている箇所は、current の側に写す。特に 0023:52 は「ADR 0022 の書き換え展開は引き続き有効」と書いている。
    - 経緯として触れているだけの箇所は消す。
  - **ADR を指すほかの箇所**: `docs/enforced-rules.md` の ADR の記述 3 か所、`docs/development.md:5`、`internal/conventions/boundaries_test.go:9` のコメント、convention test の失敗文の `(ADR 0032)` は、着手順 1 で処理する。
  - **最後まで残すもの**: README の `decisions/` への link（`README.md:352`、`README.ja.md:292`）と、`docs/information-management.md:38,52` は、`decisions/` を消すときに一緒に消す。
  - **用語**: Pattern A/B、D10、D4、`CHANGE-VERIFY` は名前に置き換える。
  - **コメントの禁止**: 横断 B の ratchet で行う（最後の gate は ratchet を 0 にすることになる）。
- **検査**: 【新】`TestNoReferencesToSupersededDecisions` → 最後に `TestNoReferencesToDecisions`。【新】`TestNoUndefinedShorthand`。【既存】`TestAgentInstructionsReferenceExistingCode`。
- **エラー文の案**: `%s:%d mentions ADR 0039, which is superseded and describes old behavior; reference the test or requirement that holds the current rule`
- **手間**: S〜M。ADR 9 件の 16 か所、skill 3 つ、docs 3 つ、README 2 つ。**解く役割**: R41。全体の完了条件。

### 案 14. 局所の規則を、名前・境界のテスト・書き方の置き換えに移す

| 規則 | 移し先 |
| --- | --- |
| 5 桁の順位と上限 | 桁数を定数 `orderedRankDigits` にし、上限を `10^桁数` から導く。上限と上限 + 1 の境界のテスト |
| cache の大きさの数え方と順 | 並べ替えを明示する。`TestCacheSizeUnits` に、hardlink と symlink の行を足す |
| 出力の並び | 出力ごとに、並んでいることを確かめる共通の assert（diagnose、graph、query） |
| slice の aliasing、本文の edge の行の条件 | `slices.Concat` に置き換え、注釈が要らない書き方にする。行の条件は、案 1 の `Body()` の trait から作る |
| 本番では nil の hook | hook への代入を `_test.go` に限る【補助】。失敗文は `%s assigns concurrentIndexReplayHook outside tests: the hook is a test seam and must stay nil in the shipped binary` |
| darwin の ACL | N2（外部の API）。scan の入力の部分は案 3 |

- **手間**: S。6 ファイル。**解く役割**: R43。

---

## 3. どうしても検査にできないもの

| # | 内容 | 理由 | 残す形と置き場 |
| --- | --- | --- | --- |
| N1 | 製品の境界・非目標（graph に解釈を足さない、meta-check と validate を統合しない、`--line` に列を足さない、hash・watcher・snapshot を足さない、派生値を二重に持たない、将来のためだけの package を作らない） | 「足さない」は、足したときの形を前もって列挙できない | 文では残さない（2026-12-12 の決定）。足すと外から見える面が変わる。flag・JSON の field・schema の golden と、直接依存（`go.mod`）・package の一覧（横断 A）で差分に出し、版を切るときに利用者が見る。面に出ない変更（メモリ上だけの派生値など）は止めない |
| N2 | 外部の挙動が正本のもの（Obsidian、CommonMark 0.31.2、darwin の `fgetattrlist`、SQLite の hot journal） | 正しさの基準がリポジトリの外にある | テストの表の各行の出典の field と、テスト名。文書は置かない |
| N3 | 依存先の不具合への回避（SQLite v1.29.0 の PRNG、race の exit delay） | 確定した失敗にならない | 名前のある helper と、それを足した commit の本文 |
| N4 | 判断を含む面の固定と、検査の例外の正当性 | 変更は検出できるが、正当かは人が判断する | 版を切るときに `scripts/human-review.sh` の一覧で利用者が判断する（横断 A）。理由は例外の該当箇所に置く（`//nolint:<linter> // <理由>` など） |
| N5 | 性能の時間の側面とメモリの保持 | マシンと GC で揺れる | 測定の数値と条件は commit 本文。割り当て回数の部分は案 12 |
| N6 | 解釈 version を上げない例外（Vault 外の参照の除外） | digest は出力の差しか見ない | 4.4 の決めること 1 |

R45（動作保証の範囲）は、CI の OS（`.github/workflows/`）と OS 名を持つファイルを版を切るときの一覧で見る形で表すので、N には入れない（案 11）。

---

## 4. 全体の見立て

### 4.1 着手の順番

| 順 | 内容 | 理由 | 消せるようになるもの |
| --- | --- | --- | --- |
| 0 | 横断 A（CI の `fetch-depth: 0`、面の golden、基準の commit と比べる script、`scripts/human-review.sh`、`docs/release.md` への 1 行）、横断 B（ratchet）、横断 C（型付きの convention test）、横断 E（golangci-lint）。同時に D のコメントを、分類ごとの commit で消す | この後のすべての面の固定と検査の土台になる。ratchet を置くので、消した後に戻らない | コメント約 900 件（D の分類） |
| 1 | 案 13（16 か所を写す、ADR の参照、`enforced-rules.md` の ADR の記述、失敗文）と案 7 | 安い。古い ADR を開く道を塞ぐ。superseded を消す前提になる | superseded の ADR 38 件、ADR 0001 |
| 2 | 案 0 の小（`linkmodel`、`vaultpath`）と案 1 | 逆戻りの危険が大きい R01 を compiler で止める | ADR 0029、ADR 0055:51-55 |
| 3 | 案 5 の schema の変更（`CHECK`）だけを先に入れ、すぐ案 6 を入れる | 案 6 の後に schema を変えると、version がもう一度上がる | ADR 0058:20-22 |
| 4 | 案 8（disk の分割、`indexfs`、`vaultfs`）と横断 D（seed の gate） | 案 3・4 の囲いの土台になる | ADR 0005 の CLI の部分と削除済みの NFC 正規化の決定 |
| 5 | 案 3 と案 4（`mutation` package、`runMutation`） | 案 8 の後なら、vault への書き込みが 1 か所に集まった状態で型を引ける | ADR 0003、0012、0028、ADR 0058:35-80 |
| 6 | 案 0 の中（`linkparse`、`resolution`）と案 2。先に `TestResolverBackendsAgree` を入れる | 差分テストを安全網にして resolver を動かす | ADR 0011 の key、0024、0040、0044、ADR 0055:12-22 |
| 7 | 案 5 の残り（規模が大なら `indexdb`）、案 9、10、11、12、14 | 互いに独立。案 11 の契約テストは段 1〜6 の ADR の対応表を使う | ADR 0011 の残り、0016、0017、0018、0023、0032、0043、0049、0055 と 0058 の残り |
| 8 | ratchet をすべて 0 にし、`decisions/` を消し、`docs/information-management.md` を改訂する | 対応表がすべて埋まった後 | 残りの ADR とコメントすべて |

上位 3 つは、0（横断の仕組みと D の削除）、1（参照の整理と依存の gate）、2（`linkmodel` と `vaultpath`、LinkType の属性表）。

### 4.2 段の完了条件

1. **ADR の文の対応表**: 消す ADR の文を 1 つずつ、「固定するテスト名」「requirements の行」「消してよい理由」のどれかに対応づける。表は ADR ごとに作る。表そのものはこの文書の範囲の外である。4.1 の最後の列は、この対応表ができるまでの暫定の見込みである。
2. **違反の fixture**: その段で足した検査ごとに、横断 C の fixture で検査が失敗することを確かめる。最低限、横断 C に挙げた既知の抜け道を入れる。
3. **重い検証**: その段で変えたファイルが横断 D の path filter に当たるなら、CI で該当する 400 seed の検査が通る。
4. **ratchet**: その段で触ったファイルの上限が、R のコメントの分だけ下がっている。

### 4.3 `docs/information-management.md` の改訂の方向

「理由は実体の隣に」（原則 3）を、違反した瞬間に出る失敗文で満たす。

| 今の置き場 | 新しい置き場 |
| --- | --- |
| current の ADR（どう作ると決めたか、なぜか） | package の境界と型（決定そのもの）、検査の失敗文（何がダメか・なぜか・代わりに何を使うか）、例外の該当箇所に置く理由、commit の本文（比べた案・測定・経緯）。非目標と動作保証の範囲は、外から見える面の固定（横断 A） |
| superseded の ADR | git の履歴だけ |
| コードコメント（Why not） | 名前・型・可視性、失敗文、外部の仕様の出典の field、helper の名前 |
| テスト（What） | 変えない。`TestContract*` / `TestBoundary*` と requirements を相互に参照する |
| `docs/enforced-rules.md` | 表を保つ。ADR の列は着手順 1 で消す。compiler で止める規則も「強制しているもの: package の境界」として行に入れる |

改訂で消す文は、ADR とコードコメントの行、ADR の段落、時制の表の superseded の ADR である。足す文は 2 つ。

- 「外から見える面は、各パッケージの `testdata/*.golden` で固定する。検査の例外は、該当箇所に理由だけを付けて置く。面・検査・例外の変更は、版を切るときに `scripts/human-review.sh` の一覧で利用者と確認する」
- 「コードコメントは置かない（`//go:` の指令、生成コードの印、理由付きの `//nolint` を除く）」

### 4.4 利用者が決めること

1〜4 と 6〜7 は決定済み。5 は未決。

| # | 問い | 選択肢 | 推奨・決定 |
| --- | --- | --- | --- |
| 1 | N6: Vault 外の参照の除外を変えるとき、解釈 version を上げるか（ADR 0055 の例外を残すか） | (a) 例外を残す。案 6 の corpus から Vault 外のリンクのケースを外し、requirements に例外を 1 文書く。(b) 例外をやめる。変われば version を上げ、利用者の index を 1 回作り直す | **決定**: (b)。作り直しは自動で安全であり、検査に例外を作らずに済む |
| 2 | 保証しない範囲（Windows、ネットワーク filesystem、同じ Vault を別の DB から並行操作）を requirements に明記するか | (a) requirements に「動作保証の範囲」の節を作り、ADR 0058:63,79,80 の 3 文を移す。(b) requirements に書かず、外から見える面の固定（横断 A）で表す | **決定**: (b)。CI の OS（`.github/workflows/`）と OS 名を持つファイル（`_windows.go` など）の増減は、版を切るときの一覧に出る |
| 3 | `internal/core` の分割の規模 | 小（`linkmodel`、`vaultpath`）/ 中（+`linkparse`、`resolution`、`mutation`、`indexfs`）/ 大（+`indexdb`） | **決定**: 大。中を終えたあと、DB の作法を業務ロジックから分けられることと、読み取りから書けないことを compiler で止められることを手間より重く見た（利用者、2026-12-13） |
| 4 | TLC を CI に入れるか | (a) path filter で発火する job にする。(b) CI で強制しない | **決定**: (b)。TLC はモデルを検査する。製品コードだけが変わったとき、同じモデルの検査では両者のずれを検出できない。[v0.32.0 の disk 分割タスク](backlog.md#v0320-package-の境界と型)を参照 |
| 5 | 横断 A の「基準の commit と比べる規則」で、ローカルで基準（`@{upstream}`）が取れないとき | (a) 失敗にする。(b) 基準の環境変数の指定を求めて失敗する | (b)。CI は必ず基準を渡すので、ローカルは明示を求める |
| 6 | ADR 0055・0058 の契約テスト（約 60）を書く手間を受け入れるか | (a) 全部書く。(b) 規則がテストで固定済みのものは、対応表にテスト名を書くだけにする | **決定** (b)。対応表を先に作ることで、既存テストとの重複を避け、検査が漏れている規則を発見できる |
| 7 | meta-check と meta-validate を別 package にするか | (a) 分ける。(b) 同じ package に置き、【補助】で依存を見る | **決定** (b)。package 分割による追加の効果は小さく、同じ package で型付きの依存検査により境界を守れる |

### 4.5 残る危険

- 案 0 の中の規模でも、本番 80 前後と、テスト 60 以上のファイルを動かす。
- 面の固定と検査の例外の変更が正当かは、機械で判断できない（N4）。利用者が見るのは版を切るときだけで、それまで緩めた例外は main に残る。
