# mdhop

[![Test](https://github.com/ryotapoi/mdhop/actions/workflows/test.yml/badge.svg)](https://github.com/ryotapoi/mdhop/actions/workflows/test.yml)

Markdown リポジトリ内のリンク関係を SQLite にインデックス化する CLI ツール。Obsidian Vault 相当のディレクトリで wikilink / markdown link / tag / frontmatter を解析し、grep に頼らず関連ノートへ辿れるようにする。Coding Agent（Claude Code, Codex 等）と CLI ユーザーの両方で使える。

[English](README.md) · 日本語

frontmatter の wikilink は、引用符付き YAML scalar または配列の各文字列要素の値全体が単一の `[[foo]]` の場合だけ扱います。`related: ["[[Existing]]", "[[Missing]]"]` は二つのリンクですが、`related: "[[Existing]] [[Missing]]"` や `related: "説明 [[foo]]"` は通常の属性文字列です。内部のリンクは辿らず、書き換えません。`meta-check --kind auto` はこれらを skip し、明示 `--kind wikilink` は `not_wikilink` とします。本文の複数リンクと `meta.link_keys` の raw path は従来どおりです。旧索引は `mdhop build` で全量再生成してください。未変更ファイルも再解析し、旧 edge / phantom を除去します。旧索引の読み取り・部分更新はできません。

## 特徴

- **事前解析・即応答** — Vault 全体を SQLite にインデックス化。クエリは数ミリ秒で返る
- **Backlinks / Two-Hop Links / Tags** — 起点ノートから関連情報を一発取得
- **wikilink / markdown link / tag / frontmatter 対応** — Obsidian 互換のリンク解釈
- **Markdown 参照リンク対応** — 同一文書の定義を使って完全形・省略形の参照を解決し、関連検索に反映
- **ローカル完結** — 外部サービス不要。pure Go + SQLite
- **Coding Agent 向け最適化** — `query --relations`、`inspect --fields`、`--include-snippet` で必要最小限のコンテキストだけ返す

## インストール

```bash
go install github.com/ryotapoi/mdhop/cmd/mdhop@latest
```

macOS と Linux に対応する。Windows には対応しない。

v0.22.0 では `mdhop migrate` で旧設定・索引を新しい配置へ移行してください。[旧配置からの移行](#旧配置からの移行)を参照してください。

既存の Vault を v0.20.0 または v0.21.0 にアップグレードした場合は、`mdhop build` を実行してください。v0.20.0 では参照リンクの定義先を保存し、v0.19.5 で変更された number 型 frontmatter metadata の sort 形式も再生成します。v0.21.0 では表内のリンク文脈と index の解釈 version を保存するため、旧 index の再生成が必要です。

Markdown link の `to.md` と `./to.md` は元ノートと同じディレクトリを指します。`path/to.md`・`./path/to.md`・`../to.md` も元ノート相対、先頭 `/` の `/path/to.md` は Vault ルート基準です。参照リンクの定義と画像・asset も同じ規則で解決し、Vault 全体の basename 探索やルートへのフォールバックは行いません。wikilink と frontmatter の raw path 値は従来どおりです。

従来の Markdown basename / Vault 相対リンクは解釈が変わります。意図する参照先に合わせてリンクを直し、`mdhop build` で索引を全量再生成してください。旧索引は参照・差分更新に利用できません。自動変換や互換モードはありません。

索引の再生成を求められたら、参照・差分更新の前に `mdhop build` を実行してください。再生成では未変更のノートも再解析します。

inline Markdown の fragment に直書きしたバッククォートを保持します。インラインコードは同じ段落内で改行をまたげます。同数のバッククォートで閉じ、対応する閉じがない列は普通の文字として扱います。索引と `mentions` はこのコード範囲を除外します。

semver 型の metadata は非負整数のドット列を左から数値比較し、欠けた末尾要素を 0 とみなします。整数単体（YAML 数値・文字列の両方）と任意桁数・要素数を受理し、`1 = 1.0 = 1.0.0`、`1 < 1.0.0.0.5 < 1.1 < 100` とします。先頭ゼロと `v` / `V` prefix は比較に影響せず、元属性値は保持します。prerelease / build metadata は受理しません。無効値は warning と文字列 fallback を維持し、昇順では有効な semver より前、fallback 同士は文字列順に並びます。この比較形式へ更新するには `mdhop build` が必要です。旧索引の参照・差分更新は拒否され、通常 build で再生成されます。

date 型の日時は受理した小数秒をナノ秒（9桁）まで比較に保持し、9桁を超える桁は切り捨てます。秒ちょうども固定9桁の比較値にし、元属性値は保持します。timezone 付き日時は UTC へ正規化し、timezone なしとは同一視しません。日付だけの値は従来どおり日付として扱います。`mdhop build` で旧索引を全量再生成してください。旧索引の参照・部分更新は拒否され、未変更ノートも通常 build で新しい比較形式へ更新されます。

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

`mdhop query --include-location` は、索引で対象へのリンクが最初に現れる物理行から候補を選びます。本文では一致する出現のうち左端のリンクを `raw_link` として返します。frontmatter では索引上の左端のリンクを `raw_link` として返し、`location` を省略します。

backlink と 2-hop の本文位置は、ナノ秒単位の更新時刻とバイト数が一致し、現在の本文でリンクの種類・開始物理行・索引上の `raw_link` が一致する場合に返します。参照リンクは定義の宛先も fragment を含めて照合します。索引を更新する操作の直後も同じ条件で位置を返します。ファイルが見つからない場合や条件を満たさない場合は、索引の関係と `raw_link` を返して `location` を省きます。

本文タグは `/` の間の空の階層を保持します。`#a//b` は `#a`・`#a/`・`#a//b` を別々のタグとして索引します。空の階層の祖先は `mdhop query --tag 'a/'`、葉は `mdhop query --tag 'a//b'` で選べます。本文タグの末尾の `/` は除きます。`--include-location` が返す `raw_link` は、葉では認識した本文タグの綴り、祖先では索引した prefix です。位置は本文中の対応する範囲を指します。

クリックした索引出現を選ぶには `mdhop resolve --from Notes/A.md --link '[[B]]' --line 12` を使います。任意の `--line` は正の整数だけを受け付け、`line_start` に完全一致させます。行番号はファイル先頭を 1 とする元の物理行で frontmatter も数え、表示行・折返し行ではありません。参照リンクは定義行でなく使用行を指定します。escape・alias・embed・fragment・空白を含む索引の raw 原文を変更せず渡してください。行指定時は一致しなければ再解析や別行へのフォールバックをせず、同じ行に異なる解決先・fragment があれば曖昧エラーになります。省略時は索引の原文に完全一致するリンクを優先し、正規化したリンクでも照合します。

呼び出し元は同じ Vault / DB と索引作成時の保存済み本文から元ノート・raw・物理行を取得します。保存後は `build` または適切な `update` / `add` を完了し、位置を取得し直してください。参照定義・表境界の編集も索引更新が必要で、設定・解析規則の変更時は `build` します。位置取得から解決まで本文・索引を変更しないことが利用条件です。未保存 buffer、原文へ逆対応できない renderer、行移動後の古い索引には正しいクリック先を保証しません。行と原文の一致だけでは本文と索引の同一世代を証明できません。本文再読・mtime/hash 検査・自動更新・排他制御や、並行編集・索引更新をまたぐ snapshot 保証は追加しません。本文の inline / reference Markdown リンクは、同一段落内で表示文字・使用側 label が複数行にわたる場合も対象です。`--line` は開始物理行を指定し、raw には改行（CRLF を含む）をそのまま渡します。

build・update・add は Vault 外を指す Markdown リンク・参照リンク・wikilink・frontmatter のパスを警告なしで索引から除外し、元の宛先を保持します。resolve は `--line` の有無にかかわらず `link not found` を返します。disambiguate と repair は Vault 外を指す宛先を保持し、meta-check は Vault 外のファイル・ディレクトリへの参照を飛ばします。

### 複数行 Markdown リンクの範囲

`[長い説明\n続き](B.md)` のような同一段落の表示文字を一つのリンクとして索引化し、開始・終了物理行と原文を保持します。inline の宛先は単一行に限ります。full / collapsed / shortcut reference の使用側 label の改行は空白として正規化し、定義は既存の単一行形式に限ります。空行・fence・参照定義行を越えて括弧を結びません。nested / escaped reference label、多行の宛先・title・定義、多行 wikilink は対象外です。

inline リンクでは、空白を含む裸の宛先にも括弧で囲んだ単一行の title を続けて書けます。title 内の括弧はエスケープします。inline の引用符付き title や参照定義の title に先行する裸の宛先では、宛先内の空白を `%20` で表します。

宛先の移動時は表示文字の改行とコード表記を保ちます。実在ノートを指す使用中の参照定義に括弧で囲んだ title がある場合は、参照先を保つために必要な宛先だけを書き換えます。ノートの移動時は、Vault 外を指す元ノート相対のリンクも再計算し、同じ宛先を保ちます。使用中の参照定義も title の有無を問わず対象です。その他の参照定義や設定済みのパス付き frontmatter 値の意味を変える移動は書き込み前に拒否します。設定済みの frontmatter の裸名は、`strict` では宛先を保護し、`nearest` では解決し直します。`convert --to wikilink` は改行入りの表示文字を原文のまま残します。

`move`・`add`・索引を使う `disambiguate` が inline または参照 Markdown リンクのラベル内の wikilink を書き換えると、ラベルのその部分が変わり、索引にも反映されます。外側の Markdown リンクは同じ宛先を指し、宛先のノートが移動すれば新しいパスに追従します。移動しないノートを書き換えるときは、維持すべき宛先を事前に確認します。移動するノートでは、変更対象のラベルの外側の宛先を移動後の位置から確認します。

`disambiguate --scan` はファイルを直接調べ、一致する basename リンクを `--target` で指定したノートへ書き換えます。`--target` を省略した場合は、候補が1件ならそのノートを使います。

## コマンド一覧

| コマンド | 説明 |
|---------|------|
| `build` | 追加・変更・削除を自動検出して索引を更新（`--full` で全量再生成） |
| `add` | 新規 Markdown ノートをインデックスに追加 |
| `update` | 既存ファイルのインデックスを更新 |
| `set` | frontmatter の単一 key または相対日付を設定しインデックスを更新 |
| `delete` | ファイルをインデックスから削除 |
| `move` | ファイル移動を反映しリンクを更新（frontmatter 由来の移動先テンプレートにも対応） |
| `disambiguate` | 裸名のリンクを明示パスで固定 |
| `simplify` | 参照先を保ってパスを短縮（Markdown は元ノート相対） |
| `convert` | リンク形式を wikilink ↔ markdown で変換 |
| `repair` | Vault 内を指す壊れた本文パスリンクを修復 |
| `resolve` | リンクの解決先を返す |
| `query` | 一つの入口の backlinks / outgoing / twohop を返す |
| `inspect` | 索引済み note 一件の tags / meta と任意 head を返す |
| `search` | frontmatter メタデータ・パス・孤立検出条件で Vault 全体からノートを検索 |
| `mentions` | リンクせずにノート名・未作成リンク名を書いているノートを探す（本文を読む） |
| `reachable` | 入口 note からリンクで到達できる / できない note を列挙 |
| `graph` | リンクグラフを JSON / Graphviz dot で出力 |
| `stats` | ノート数・リンク数などの統計情報 |
| `diagnose` | basename 衝突・phantom ノードの検出。`--fields anchors` で見出し anchor 切れ、`--fields rule_resolved_links` で複数候補から規則で解決した裸名リンクを検出 |
| `status` | 同期せずにディスクと現在の索引を比較 |
| `meta-check` | frontmatter の path / wikilink 値が実在する対象に解決するか検査 |
| `meta-validate` | frontmatter を必須 key・profiles・`meta.types` 宣言に照らして検査 |
| `cache-list` | 既定キャッシュのフォルダ・ディスク使用量・生成元 Vault を一覧 |
| `migrate` | 旧 YAML 設定と Vault 内索引を既定配置へ移行 |
| `init-meta` | `mdhop.toml` の frontmatter 型定義を生成 |

`meta-check`・`meta-validate`・`diagnose` は、検査が正常に完了すると、検出の有無にかかわらず終了コード 0 を返す。検出件数は出力から判断する。

`meta-check --kind auto` と `--kind wikilink` は、保存済みノートが索引の元データと一致する場合、YAML ブロックスカラー（`|` や `>`）に完全な wikilink 表記を含む値を検査から除く。書式を確認できない場合は、索引内の復号済みの値を検査する。

`add` は大小文字を区別しない `.md` パスのみ受け付けます。非 Markdown パスを含むバッチは変更前に全体を拒否します。asset の登録には `build` を使います。

`mdhop add --file Notes/NewNote.md --dry-run --format json` は、Vault と索引を変えずにノートの追加、phantom の昇格、リンクの書き換えを確認できます。既存の裸名リンクの実在する宛先が変わる場合は `retargeted` に表示します。

`move` は `.md` や `Folder/.md` のように、ファイル名が拡張子 `.md`（大小文字を区別しない）だけの移動先ノートを拒否します。`--to` と `--to-template` の展開結果に適用し、dry-run でも検査します。

`move --dry-run` は、ファイル・ディレクトリ・テンプレートの移動予定、リンクの書き換え予定、実在の宛先が変わる裸名リンクを、Vault と索引を変えずに表示する。`--format json` では宛先の変化を `retargeted` に出し、phantom になるときは `new_target` が `null` になる。リンクを書いたノートも移動する場合は、移動先のパスを出す。

`--vault <path>`（省略時はカレントディレクトリ）は各コマンドで使える。`cache-list` は `--vault` を受け付けない。出力・field 系のフラグはコマンドごとに異なる。

正確なコマンド別フラグ・出力フィールド・使用例は `mdhop <command> --help` を参照。導入済みのバージョンは `mdhop --version` で確認できる。

`query`・`inspect`・`search` の head と `query` の snippet は、表示に必要な行まで読み取る。表示範囲にある行が改行を除いて 65,536 バイトを超える場合は、その行を `[line omitted]` の 1 行に置き換える。本文のナノ秒単位の更新時刻またはバイト数が索引と異なる場合、プレビューはエラーになる。

## Agent Skill の例

最新の Codex / Claude 形式の skill 例は [`examples/skills/mdhop`](examples/skills/mdhop) にある。適切なコマンドを選ぶための薄い agent 入口で、正確なフラグ・出力フィールド・例は `mdhop <command> --help` に寄せている。

```bash
mdhop stats --format json
mdhop search --where "status=active || status=review" --fields meta --format json
mdhop query --file Notes/Design.md --relations backlinks,outgoing --format json
mdhop set --file Notes/Design.md --key reviewed --date today-90d --format json
mdhop move --from Notes/ --to-template "99-Archive/{client|others}/{updated:year}/{basename}" --dry-run --format json
```

## Vault・DB・設定の配置

専用の `migrate` を除き、DB または設定を扱う全コマンドで `--vault`・`--db`・`--config` を使える。`--vault` はカレントディレクトリ、`--db` は `<cache>/mdhop/vaults/<vault-hash>/index.sqlite` が既定。配置引数は絶対パスとカレントディレクトリ基準の相対パスを受け付ける。ノートのパス・リンク解釈・本文プレビュー・出力パス・設定内 glob の基準は常に Vault とし、DB や設定の場所から推定しない。

`<cache>` は空でない絶対パスの `XDG_CACHE_HOME` を使い、未設定・空・相対パスなら対応 OS によらず `~/.cache` を使う。`<vault-hash>` は絶対パス化・symlink 解決後の Vault root の SHA-256 全長・小文字 hex とする。同じ実体への相対パス・symlink は同じ索引を使い、Vault を移動すると別の索引になる。設定はハッシュに含めないため、異なる索引設定を併用する場合は `--db` で保存先を分ける。

`mdhop cache-list`（JSON は `mdhop cache-list --format json`）は Vault の指定なしで、現在の `<cache>/mdhop/vaults/` 直下にある全長 64 桁・小文字 hex の実ディレクトリを、キャッシュの絶対パス昇順で一覧する。各項目はフォルダの絶対パス・現在のディスク使用量・生成元 Vault を返す。text は IEC 単位と、生成元不明の場合は `unknown` を使う。JSON は `cache_path`・丸め前の `size_bytes`・`vault`（不明は null）の配列とし、空一覧は空 text または `[]`。一覧操作はディレクトリ・DB・記録を作成・更新せず、不正・読取不能な記録はエラーにする。

使用量はフォルダ自身と全子孫の file・directory・symlink entry の割当ブロック数 × 512 bytes の合計で、SQLite 補助ファイル・一時ファイル・生成元記録も含む。symlink の参照先は辿らず、hardlink は entry ごとに数える。現在内容を測定するが同時点の snapshot は保証せず、共有 extent や圧縮によって削除時の回収容量とは異なる場合がある。

`--db` を省略した build は、hash に使う canonical Vault root を `{"vault":"/absolute/vault/path"}` として既定索引と同じフォルダの `origin.json` に保存する。`migrate` も記録する。明示 `--db` は既定位置を指定した場合も記録を作成・更新しない。記録のない旧キャッシュは既定再 build まで生成元不明とし、Vault の移動・削除後も生成時のパスを保持する。外部 DB や過去の cache root は追跡しない。キャッシュは再生成可能なので、mdhop が使用していないときにフォルダごと削除し、必要時に build で再生成できる。

キャッシュを削除した場合や Vault を移動した場合は `mdhop build` で再生成する。通常操作は旧 `<vault>/.mdhop/` を利用・移行・削除しない。

`--config` があれば任意名の指定ファイルだけを読む。未指定時は `<vault>/mdhop.toml` だけを読み、既定ファイルがなければ設定なしで動作する。明示ファイルの欠落、読み取り失敗、TOML の構文・型エラー、不正なメタデータ設定は、設定フィルタを無効化していてもエラー。自動検出・併読・マージはしない。`init-meta --write` は選択した設定先を更新し、明示指定ファイルは存在している必要がある。

`search --no-exclude` と `query --no-config-hide` / `--no-config-via` は、それぞれ無効化した設定フィルタのパターンを検査しない。設定ファイルの読み込み・デコードは行い、有効なフィルタの不正パターンは引き続きエラーになる。`migrate` は、索引の再生成で使用しないものも含めて全設定フィルタを検査する。

```sh
mdhop build --vault ./Notes --db ./indexes/notes.sqlite --config ./settings/notes.toml
mdhop query --vault ./Notes --db ./indexes/notes.sqlite --config ./settings/notes.toml --file Index.md
```

外部 DB を使う build・参照系は Vault の書込権限を必要とせず、Vault 内に索引や一時ファイルを作らない。build は選択 DB と同じディレクトリで固有の一時 DB を完成させ、commit と close の成功後に置換する。失敗時は旧 DB を保持する。索引・status の走査とディレクトリ単位のノート変更から、選択 DB と補助ファイルを除く。ハードリンクは別のファイルとして asset に登録する。build で選択 DB を置換すると、ハードリンクには旧 DB が残る。ノートを削除・移動しても DB 保存先は維持する。選択 DB と直接の補助ファイルは `add` で登録できない。旧版等で登録済みの場合、それらを対象に含む `delete`・`move`（template の実行・計画を含む）は副作用前に操作全体を拒否する。ファイルを直接書き換える scan は、選択 DB の wikilink モードだけを参照する。明示 `--db` の scan は DB と補助ファイル・一時ファイルを実名で走査から除く。設定生成でも同じ除外を適用する。

`build`・`build --full`・`migrate`、索引を変更するコマンド、`convert`・`repair`・`simplify`・`disambiguate --scan` の書き換えは、選択 DB の排他ロックを共有する。走査による書き換えでは、索引が未作成でもロックファイルを作成する。`--dry-run` はロックを取得しない。競合した書き手はロックのパスを表示して即座に終了コード 1 で止まる。先行操作の終了後に再実行する。解放後もロックファイル（`<db>.lock`）は DB の隣に残る。明示的な `--config` には別のファイルを指定する。プロセスが強制終了した場合も OS がロックを解放する。参照コマンドはこのロックを取得しない。同じ Vault を別々の DB から並行して変更する場合は保証範囲外とする。ファイルシステムが別の綴りの `--db` を同じ既存 DB に解決する場合は、DB と既存の補助ファイルの綴りを実際のディレクトリエントリ名に揃える。新しい補助ファイルの名前は DB の実名から作る。索引資源の走査除外と設定の配置判定には実名を使う。

`status`・`stats`・`diagnose`・`query`・`search`・`mentions`・`inspect`・`graph`・`resolve`・`reachable`・`meta-check`・`meta-validate` は、呼び出しごとに選択した索引の同じコミット済み時点を読む。Ubuntu・macOS のローカルファイルシステムでは、置換前に接続した参照コマンドは旧索引を読み終え、置換後の接続は新索引を読む。本文はその時点のディスクから読み、プレビューでは索引位置が古くなっていないかを引き続き確認する。

索引を必要とするコマンドは、選択した索引が未作成または非互換の場合に終了コード `3` を返す。索引が未作成か古い非互換版の場合は、同じ Vault と索引を指定して `mdhop build` を実行する。mdhop の対応上限より新しい索引を開くコマンドは、build、migrate、本文書き換えの直接走査も含めて、索引を保持して終了コード `3` を返す。その索引を扱うには新しい版の mdhop を使う。

ノートまたは索引を変更した `set`・`move`・`add`・`delete`・`update`・`disambiguate`・`simplify`・`repair`・`convert` が結果を stdout に書けなかった場合は、変更が適用済みであることを示す `changes applied` と出力エラーの原因を stderr に表示して終了コード `1` を返す。閉じたパイプでも同じ診断を表示する。直接走査でノートを書き換えた場合は、索引を更新するための `mdhop build` の案内も表示する。

SQLite の待機時間は読み取り・書き込みともに5秒固定。読み取りで索引のコミットが止まった場合、期限内に読み取りが終わればコミットできる。期限が過ぎると書き手は `SQLITE_BUSY` を返し、索引は更新されない。コミット待機中に読み取りを始めた場合も、読み取り側の期限を過ぎると `SQLITE_BUSY` を返す。

## 旧配置からの移行

`mdhop migrate` を Vault 内で実行するか、`mdhop migrate --vault ./Notes` で対象を指定する。対象は Vault 直下の `mdhop.yaml`・`mdhop.toml`・`.mdhop/` と、その Vault の既定キャッシュ DB に固定され、`--db`・`--config`・位置引数は受け付けない。

YAML があれば全設定を TOML に変換・検証・保存し、その設定で索引を全量再生成する。TOML だけがある場合は内容を変更せず使用する。`.mdhop/index.sqlite` があればそのモードを引き継ぐ。記録のない旧索引は strict とし、旧索引がなければ通常の build と同じ順に選ぶ。再生成成功後だけ旧 YAML と `.mdhop/` を削除する。削除予定の YAML は新索引の asset に含めず、リンク先は削除後の状態で解決する。成功時の stdout は空で、警告は stderr に出る。

YAML と TOML が共存する場合は両ファイルを保持してエラーになる。先に両方を保管して使用する設定を確認し、片方を Vault 外へ移してから再実行する。未知の項目・不正値・複数 YAML 文書・YAML merge key は黙って捨てずエラーにする。固定対象の symlink や、既定キャッシュが削除対象内に入る配置も拒否する。

nearest と off の `build` は、読めないノートやディレクトリ、壊れた symlink、名前付きパイプやディレクトリなどの通常ファイル以外のものを指す Markdown パス、Unicode 正規化で衝突する名前を検出した場合、その入力を飛ばして警告する。strict の `build` はエラーにする。`migrate` はいずれのモードでもこれらの入力に遭遇すると終了コード 1 で停止する。エラーに示された原因を解消してから `mdhop migrate` を再実行する。

変換・保存・再生成に失敗した場合は旧 YAML・`.mdhop/`・既存キャッシュ DB を保持し、新しく作成した TOML は削除して戻す。復元に失敗すると残った TOML のパスを報告するため、旧 YAML を保管したうえで生成 TOML を確認・退避して再実行する。後始末に失敗した場合はエラーとなり、新キャッシュは公開済みで、旧ファイルの一部が残る可能性がある。報告された残パスを確認して権限等を直し、TOML と YAML が共存していれば旧 YAML を保管・退避してから再実行する。通常参照は新 TOML と既定キャッシュを使える。migrate は既定索引の書き手とロックを共有する。

## build の自動差分更新

`mdhop build` は対象一覧と保存済みのファイル別 nanosecond mtime・size を等値比較し、追加・変更・削除を反映する。移動は削除＋追加として扱い、未変更ノートの本文は読み取り・解析しない。候補ファイルの追加・削除で書いたノートからの解決結果が変わる既存リンクも再解決する。

`mdhop build --full` は全ノートを読み取り・解析して再生成する。モードの選択順は通常の build と同じ。初回、旧形式、必要保存情報の欠落、canonical Vault root または索引に影響する実効設定（wikilink モード、`build.exclude_paths`、`meta.link_keys`、metadata 型）の変更、成功した index mutation (`update` / `add` / `delete` / `move` / `set` / `disambiguate` 等) 後は自動的に全量方式へ戻る。`set` の編集結果が元の内容とバイト単位で同じなら、ノートと索引はそのままで、差分 build に使う保存情報も保つ。設定のコメント・キー順・設定ファイルの場所だけの変更と query / search 専用設定は再生成条件にしない。設定 parse error は旧 DB を残して失敗する。

同一秒でも nanosecond mtime または size が変われば検出し、mtime を保持しても size の変更を検出する。同じ mtime・size に保った編集・復元や、filesystem の時刻分解能以下の同サイズ変更は検出しないため `--full` を使う。`status` は索引を更新する操作の直後も、登録済みのノートと asset に同じ比較を使う。

build 中に読み取り前後や最終一覧・署名の確認で検知した入力変動はエラーとなり、旧 DB を保持する。外部アプリによる最終確認後の編集や同一署名への復元は検出できない場合がある。無変更時も警告と既定 origin の契約を保つ。差分更新の性能比較と条件は [計測記録](cache/build-incremental-performance.md) を参照。

`mdhop build --include-retargeted --format json` は、実在ファイルを指していた裸名リンクが別のファイルまたは phantom を指すようになった出現を返す。`--full` でも公開済みの旧索引と新索引を比べる。起点パスと名前ごとに索引の出現順で対応付けるため、mdhop の外で移動した起点のリンクは載らない。各出現には `source_path`、`line`、`raw_link`、`name`、`old_target`、`new_target` があり、phantom の `new_target` は `null` になる。

JSON の `skipped` には、その回に飛ばした入力の `path` と `reason` が入る。`--include-retargeted` を付けると `compared` と `retargeted` 配列も返る。`compared: false` は比較できる旧索引がないことを示す。既定の text 形式では比較を指定したときだけ stdout に出力する。どちらの形式も警告は stderr に出る。

### wikilink のモード

build は `--wikilink-mode strict|nearest|off`、TOML の `[build] wikilink_mode`、選択した既存索引の順にモードを決める。新しい索引の既定は `nearest`。モードを切り替えると全量再生成し、失敗時は以前の索引とモードを保持する。build は対応する version 21 以降の索引に記録されたモードを引き継ぎ、モードを記録しない version 20 以前の索引には strict を使う。旧モードを読み出せない場合は `--full` とモードを明示する。

既定キャッシュを削除した場合や、まだキャッシュのない場所に Vault を移動した場合は索引を新しく作るため、未指定なら `nearest` になる。同じ明示 DB を使い続ける場合は、保存済みのモードを引き継げる。索引を作り直しても `strict` を使い続けるには、Vault の `mdhop.toml` に次の設定を書く。

```toml
[build]
wikilink_mode = "strict"
```

- `strict` はルート直下の候補を優先する。ルートに候補がなく複数の同名候補があればエラーになる。
- `nearest` は書いたノートのフォルダ直下から始め、サブフォルダを名前順で深さ優先に探す。候補がなければ親フォルダに移って繰り返す。たとえば `a/Source.md` からは `a/z/N.md` や `b/N.md` より先に `a/x/y/N.md` が見つかる。`a/N.md` があれば最優先になる。名前を NFC にそろえて大小文字を無視して比較し、同順位なら綴りのコード順で決める。
- `off` では `[[N]]`・`![[N]]`・frontmatter の引用符付き wikilink は普通の文字になる。二重角括弧を含むラベルや宛先も Markdown リンクとして扱う。`meta.link_keys` の裸名は近い順で解決する。

本文と frontmatter の裸名 wikilink、埋め込み、`meta.link_keys` の裸名に適用し、ノートを asset より優先する。パス付き wikilink と Markdown リンクはそれぞれのパス解決規則に従う。`nearest` と `off` では `query --name` は複数候補をエラーにする。

読み取りと索引の部分更新は公開済みの索引と同じモードで行う。`mdhop stats --format json --fields wikilink_mode` で確認できる。`nearest` では `update`・`add`・`delete`・`set`・`move` の後の索引も、裸名を近い順で解決する。`off` でも frontmatter の裸名に同じ規則を使う。候補や起点の位置が変わっても裸名の表記はそのままで、候補がなくなれば phantom になる。移動に伴ってパス付き wikilink や Markdown リンクを書き換えるときは、同じ宛先を指す最短の表記を使う。

`mdhop disambiguate --name N --file a/Source.md --target N.md` を使うと、近い候補を指している `a/Source.md` の `[[N]]` もルート直下のノートに固定できる。索引を使う場合に `--file` を省略すると、すでに指定先を指すリンクだけを固定する。`disambiguate --scan` は指定ファイルを直接書き換え、`--file` を省略すると Vault 全体を走査する。索引は書き換えない。

ファイルの直接走査は選択 DB、TOML、`nearest` の順でモードを決める。`nearest` では、`simplify` は Vault 全体で名前が一意のときだけ wikilink を裸名に短縮する。`convert` は書いたノートの位置から裸名の wikilink を解決する。`repair` は候補が複数ある壊れたリンクをそのまま残す。同じファイルを共有するノートで必要な書き換えが異なるときは、一件だけを指定した場合も書き込む前に拒否する。書き換え後は `mdhop build` で索引を更新する。

`off` の `simplify`・`repair`・`move` は Markdown リンクに対応する。`disambiguate` は無変更で完了し、`convert` は使えない。`mentions` は二重角括弧の中の言及も拾う。`meta-check --kind auto` は wikilink 表記の値を飛ばし、`--kind path` は raw path を検査する。`--kind wikilink` は使えない。

### 中断した書き換えからの復旧

`move`・`add`・索引を使う `disambiguate`・`delete --rm`・`set` が Vault を書き換えるとき、選択 DB の隣の `<db>.mutation.json` に、先に操作・引数・開始時刻・書き込み予定の Vault 相対パスを記録する。操作または巻き戻しが完了すると記録を消す。

これらの操作で既存ノートの内容を書き換えるときは、ノートごとに書き込みの直前にファイルを読み直し、想定していた内容と照合する。照合から書き込みまでの間にエディタや同期ツールが保存すると、競合が報告されないまま、その保存内容が上書きされることがある。

記録が残っている間、`update`・`add`・`delete`・`move`・索引を使う `disambiguate`・`set` は、前回の操作と変更された可能性のあるパスを stderr に出し、終了コード 1 で止まる。参照コマンドは公開済みの索引を使える。表示されたパスを Git で確認し、同じ Vault と DB を指定して `mdhop build` を実行する。元の操作で `--config` を明示していた場合は、同じ設定ファイルを再指定する。build は警告を出してから現在のファイルで全量再生成し、参照先が存在しなければ phantom を登録する。再生成に失敗した場合は旧索引と記録を保持する。

strict の曖昧エラーで再生成が止まったときは、`--wikilink-mode nearest` を指定すると近い順で解決できる。strict で宛先を明示するには、同じ Vault・DB・設定で `mdhop disambiguate --scan --name <basename>` を実行する。候補が複数あれば `--target <Vault 相対パス>` で意図したノートを指定する。その後、元の Vault・DB・設定の指定で `mdhop build` を再実行する。索引を公開すると記録を消す。`mdhop migrate` も警告を出してから既定索引を再生成し、公開時に記録を消す。

## 設定（mdhop.toml）

Vault 直下に `mdhop.toml` を置くと、build 除外、query の表示・経由先選択、search 除外、frontmatter の扱いを指定できる。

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

`ordered` 型はキーごとに 100,000 件まで宣言できる。上限を超える宣言は設定の読み込み時にエラーになる。

設定がない場合や空の場合は既定値を使う。通常のコマンドは旧 `mdhop.yaml` を読み込まず、変換・削除もしない。ノートの YAML frontmatter は引き続き扱う。

## v0.21.0 への移行

- query の `--fields` は削除。関係は `--relations backlinks,outgoing,twohop` で選び、入口の tags / meta / head は `mdhop inspect --file Notes/Design.md --include-head 5 --format json` へ移す。query の head は関連 note、snippet は各関係の根拠行を返す。
- `--max-backlinks` / `--max-twohop` / `--max-via-per-target` は削除し、既定は全件・全経由先。一対一の置換ではなく、必要な関係を一つ選び `--relations backlinks --limit 20 --offset 20` を使う。旧 flags の alias はない。
- query の `--exclude` / `--exclude-tag` / `--no-exclude` は削除。表示は `--hide-path` / `--hide-tag`、twohop の経由先選択は `--via*` / `--exclude-via*`、設定無効化は `--no-config-hide` / `--no-config-via` へ分ける。
- 旧 config `exclude` は `query.via.exclude` **キー不在時だけ**経由先除外へ fallback する。上例の明示空は fallback を無効にする。`query.hide` には流用せず、via include の有無は fallback と独立。CLI 値は no-config 指定時も残る。search の旧 exclude / fields / head 契約は変わらない。
- JSON は `entry`、選択した `backlinks` / `outgoing` / `2hoplink` 配列、`page` を返す。twohop は対象ごとの全 `relation` と `hidden_relation` を持つ。独立 tags、入口 preview / meta、旧 via→targets 構造を読む処理は更新が必要。選択済み空と未選択を区別する。
- tag / asset / phantom 入口の backlinks は維持する。outgoing / twohop は空。query outgoing には親タグも含み、inspect tags は葉タグを返す。

フラグと使用例は `mdhop <command> --help` を参照。

## ドキュメント

- [変更履歴](CHANGELOG.ja.md)
- [目的・要件](docs/requirements.md)
- [検証手順](docs/verification.md)
- [Versioning・release 手順](docs/release.md)

## ライセンス

[MIT License](LICENSE)

依存ライブラリの著作権表記とライセンス全文は [THIRD-PARTY-NOTICES.txt](THIRD-PARTY-NOTICES.txt) に掲載。バイナリの再配布時は両ファイルを同梱する。[更新・配布手順](docs/licensing.md)を参照。
