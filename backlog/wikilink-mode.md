# wikilink のモードと build のエラー許容（v0.29.0 の仕様）

[backlog](backlog.md) の v0.29.0 のタスクが従う仕様。2026-12-05〜06 に利用者と決めた。実装したら、残すべき判断は ADR、利用者向けの形は README と help に移し、このファイルは版を切る変更で消す。

## 背景

Markhop は mdhop の索引で wikilink・関連ノート・言及を出す。build が 1 件のノートの問題で終了コード 1 になると、それらが使えない。Markhop は開発のフォルダのような完全には build できないフォルダでも使われる。

洗い出した、build を止めるエラー（HEAD `a999b13` で再現・コード確認）:

| # | 種類 | 範囲 | 扱い |
|---|---|---|---|
| 1 | Vault の外を指すリンク（Markdown・wikilink・frontmatter・先頭 `/`） | 1 リンク | 全モードで止めない |
| 2 | 曖昧な名前だけのリンク（ノート・asset・frontmatter の値・後からファイルが増えて曖昧になる） | 1 リンク | `nearest`・`off` では起きない。`strict` では止める |
| 3 | 読めないノート | 1 ファイル | `nearest`・`off` では飛ばす。`strict` では止める |
| 4 | 読めないディレクトリ | 1 ディレクトリ | 同上 |
| 5 | 壊れた symlink（`.md` と asset） | 1 ファイル | 同上 |
| 6 | ディレクトリを指す `.md` の symlink | 1 ファイル | 同上 |
| 7 | Unicode 正規化で同じ名前になるファイル・ディレクトリ | 衝突した各パス（ディレクトリなら配下全部） | 同上 |
| 8 | 設定ファイルの構文エラー | Vault 全体 | 止める |
| 9 | 未対応の glob | Vault 全体 | 止める |
| 10 | build 中の入力変化 | 索引 | 止める |
| 11 | lock の衝突 | 索引 | 止める |
| 12 | DB の I/O・回復の失敗など | 索引 | 止める |

## 軸

`nearest` の書き換えと解決は、次の 1 本の軸で決める。

- **名前だけのリンク（`[[Spec]]`）は、いつも近い順の規則で決まる。** mdhop は、元の行き先を保つための書き換えをしない。
- **パスつきの `[[a/Spec]]` と Markdown リンク `[x](a/Spec.md)` は、そのファイル自体を名指ししている。** ファイルが動けば（名前を変えても）ついていくように書き換える。
- **確かめる・固定する道具は、使いたい人だけが使う。** diagnose の `rule_resolved_links`（今の状態）、`retargeted`（変化）、`disambiguate --file`（固定）。

## モード

| モード（`wikilink_mode`） | `[[N]]` | 名前の候補が複数のとき |
|---|---|---|
| `nearest`（新しい DB の既定） | リンク | 近い順の規則で決める |
| `strict`（今の挙動） | リンク | エラー。ルート直下にあればそれに決まる（ルート優先） |
| `off` | ただの文字 | 起きない |

近い順の規則:

1. 書いたノートのフォルダから探す。
2. フォルダの中は、まずフォルダ直下のファイルを見て、次にサブフォルダを辞書順に 1 つずつ、同じ手順で深さ優先に探す。
3. 見つからなければ 1 つ上のフォルダで 2 を行う。ルートまで繰り返し、最初に見つかったものに決める。
4. 例: `a/Note.md` の `[[N]]`、候補 `a/x/y/N.md`・`a/z/N.md`・`b/N.md` → `a/x/y/N.md`。`a/N.md` があればそれが最優先。

- 辞書順は、NFC にそろえて大文字小文字を無視した名前で比べ、同じなら元の名前のコード順で比べる。
- `nearest` ではルート優先を使わない。
- 規則は、本文の wikilink、`![[ ]]`、frontmatter の wikilink、`meta.link_keys` の名前だけの値、asset の名前だけのリンクのすべてに使う（`off` でも `link_keys` の名前だけの値には使う）。
- 同じ名前のノートと asset があるときは、今どおりノートを先にし、その中で近い順を使う。
- `query --name` のように書いたノートがない名前の指定は、近い順を使えない。候補が複数なら今どおりエラー。
- Markdown リンクは全モードで元ノート相対のまま。

## モードの決め方

- 設定は `mdhop.toml` の `[build] wikilink_mode`。CLI は `mdhop build --wikilink-mode <値>`（build だけが受ける）。知らない値は設定エラーとして止める。
- 設定ファイルの値は CLI 引数の既定値として働く。CLI で付ければそちらが勝つ。
- build: 値があればそのモードで作る（DB のモードと違えば書き換える）。値がなく DB があれば、DB のモードを引き継ぐ（`--full` でも同じ。help の「既存の索引を無視する」を直す）。モードを記録していない古い DB は `strict` として扱う。値も DB もなければ `nearest`。
- `migrate`: 旧索引があれば、そのモード（未記録なら `strict`）を引き継ぐ。
- モードの切り替えは全量の作り直しになる。切り替えの build が失敗したら、公開済みのモードも索引も元のまま。
- 索引を使うコマンドは、DB に記録したモードに従う。設定ファイルと引数は見ない。
- DB を開かないコマンド（simplify、repair、convert、`disambiguate --scan`）は、DB があれば DB のモード、なければ今の設定で build したら選ばれるモード（設定の値、なければ既定）に従う。
- 今のモードは stats か status の JSON に出す。
- 要件（`docs/requirements.md:14`、`:15`、`:18` のうち名前だけのリンクに関わる文）、ADR 0010・0027・0030・0031・0037 を、`docs/information-management.md` の規則で置き換える。

## Vault の外を指すリンク（全モード）

- build・update・add: 止めない。そのリンクは索引に何も残さない（edge・phantom・build の記録のどれにもしない）。警告も出さない。URL と同じ扱い。
- `resolve`: `--line` の有無にかかわらず `link not found`。
- disambiguate: 止めない。そのリンクに触れない。
- move・ディレクトリの move・template: 止めない。動かしたノートのそのリンクは、動かした後の場所から計算し直して書き換える（例: ルートの `A.md` の `../Outside.md` は、`sub/A.md` に動かすと `../../Outside.md`）。対象は inline の Markdown リンク、wikilink、参照定義。書き換えられない frontmatter のパスの値は、意味が変わる move を拒否する。
- repair: 触れない。
- meta-check: 報告しない。URL と同じく飛ばす。reason の `vault_escape` はなくなる。

## nearest での書き込み

- **名前だけのリンクは書き換えない。** 次のどれでも、本文の `[[Spec]]` はそのままで、操作後のファイルの並びで規則どおりの行き先になる。
  - ファイルの追加（近い方に変わる）
  - 動かしたノート自身のリンク（新しい場所から近い方に変わる）
  - 他のノートが指していたファイルの move・リネーム・delete（規則どおり次の候補を指すか、phantom になる）
- **パスつきの `[[ ]]` と Markdown リンクは、動かしたファイルについていくように書き換える。** 書き換えた後も、そのファイルを指す最も短い書き方にする。
- 書き換えられない値の拒否: 名前だけの frontmatter の値による拒否はしない。パスつきの値と参照定義の拒否は残す。
- delete・update で消えたファイルを指していた名前だけのリンクは、次の候補に解決し直す（今の strict のように phantom のまま残さない）。
- disambiguate: `--file` を付けたときは、そのノートの名前だけの `[[N]]` を、今の行き先に関係なく `--target` を確実に指す書き方にする（ルートのファイルはルートと分かるパスつきの書き方）。`--file` なしは今のまま（今その行き先を指しているリンクだけ）。`--scan` は索引を使わないので、`--file` なしなら全部書き換える。
- simplify: パスつきを名前だけに短くするのは、Vault 全体でその名前が 1 つのときだけ。
- convert: 近い順で解決して変換する。
- repair: 候補が複数のものは今どおり飛ばす。
- meta-check: 実在の判定に近い順の規則を使う（`ambiguous` は出ない）。
- 普段の出力には何も足さない。行き先が変わったかは、確かめたい人が `retargeted` で確かめる。

## strict での変更

- 曖昧なリンクで止まったときのエラーに、nearest の案内を足す。build では `--wikilink-mode nearest`、update・add・move では `mdhop build --wikilink-mode nearest` と全体を書く。

## 読めないファイルなど（3〜7、`nearest`・`off`）

- 無いものとして続行する。3・5・6 はそのファイル、4 は配下をまとめて、7 は衝突した各パス（ディレクトリなら配下全部）を索引に入れない。そこへのリンクは、規則どおり別の候補を指すか、phantom になる。
- 飛ばしたファイルは build の記録に残さない。次の build で毎回読み直し、読めれば入る。
- 索引に入った後に、mtime・size が同じまま読めなくなったファイル（chmod）は、差分 build では検出しない。署名が同じなら変わっていないとみなす今の要件（`docs/requirements.md:43`）と同じ。全量 build では飛ばす。help に書く。
- stderr に 1 件 1 行で警告し、終了コードは 0。例 `warning: B.md: not indexed: permission denied`。ディレクトリは末尾に `/` を付けて 1 行。
- build の結果では、frontmatter の型の警告とは別に持つ。`build_files.warnings` には保存しない。
- 飛ばしたファイルだけが前回と違う場合は、索引を公開し直さない。
- status も、読めないディレクトリを飛ばして止まらないようにする。status では、そのディレクトリの配下は見えない。
- 明示したファイルを読む add・update は、今どおりエラー。
- `strict` では今のまま止める。

## off での各コマンド

- disambiguate: 対象がないので何もしない。
- simplify・repair: Markdown リンクだけ扱う。
- convert: 両方向とも拒否する。
- move: `[[ ]]` は書き換えない。Markdown リンクは今どおり。
- `resolve --link '[[X]]'`: このモードではリンクではない、とエラー。
- meta-check: `--kind wikilink` は拒否。`path` は動く。`auto` は `"[[X]]"` の値を検査しない。
- mentions: `[[X]]` はただの文字なので、中の言葉は言及として拾う。
- `![[ ]]` と frontmatter の `"[[ ]]"` もただの文字。`meta.link_keys` の名前だけの値は近い順で解決する。

## diagnose の `rule_resolved_links`（エージェント向け）

- `--fields` で指定したときだけ出す（`anchors` と同じ）。
- 名前だけで書いたリンク（本文・`![[ ]]`・frontmatter）のうち、候補が複数あって規則で決めたものを 1 リンク 1 件で出す。`nearest` では近さで決めたもの、`strict` ではルート優先で決めたもの、`off` では空。
- 1 件の JSON: `source_path`, `line`, `raw_link`, `name`, `target`, `candidates`, `rule`（`nearest` / `root`）。
- `source_path`, `line` の順に固定。DB だけから作る。`--path` / `--exclude` で書いた側を絞れる。
- help に近い順の規則を正確に書き、固定の例 `mdhop disambiguate --name Spec --file projects/a/Note.md --target projects/a/Spec.md` を載せる。

## 行き先の変化 `retargeted`（エージェント向け）

- 1 件: `source_path`, `line`, `raw_link`, `name`, `old_target`, `new_target`。`new_target` は phantom になったとき null。`source_path`, `line`, `raw_link` の順に固定。
- 載せるのは、名前だけのリンクのうち、操作の前に実在のファイルを指していて、後で別のファイルを指すか phantom になったもの。モードを問わず条件を満たせば出す（strict でもルートに同名が増えれば出る）。
- 前後の対応は（書いたノート、名前）の組で取る。行は新しい索引のものを出す。move では書いたノートの移動を追い、`source_path` は移動後のパス。mdhop を使わずにノートを動かして build した場合は、書いたノートが変わるので載らない（help に書く）。
- `build --include-retargeted`: 公開済みの旧 DB と新しい DB を比べ、公開に成功した後だけ出す。比べる相手がなければそれと分かる形で返す（例 `compared: false`）。差分 build と全量 build で同じ結果。build に `--format json|text` を足して出す。`--full` でも旧 DB と比べる。
- `move --dry-run`: 今は template 専用なので、ファイル・ディレクトリ・template のすべてに `--dry-run` を作り、書き換え予定と `retargeted` を出す。ファイルも索引も変えない。
- `add --dry-run`: 索引も既存ノートの本文も変えずに、追加・昇格・書き換えの予定と `retargeted` を出す。表示した予定は、実際に実行した結果と一致する。
- JSON の形の細部は実装で決めてよい（利用者が任せた）。エージェントが使えることをテストで確かめる。

## 検証

- 差分 build とリンク解決の変更では、`docs/verification.md` の検査を `nearest` でも行う（増分 build の 400 seed、mutation の 400 seed）。
- mutation の検査（`.agents/skills/verify-formal-mutation-links/SKILL.md`）は、`strict` は今の規則のまま、`nearest` は別の検査として次の規則で確かめる（2026-12-06 利用者確認）。
  1. パスつきの `[[ ]]` と Markdown リンクは、元のノートを指す（動かしたノートは新しいパス）。
  2. 名前だけのリンクは本文の文字を変えず、操作後のファイルの並びで規則どおりの行き先を指す。
  3. 操作直後の索引が、同じディスクから全量 build した索引と一致する。
  4. 動かしたノート自身のリンクも、新しい場所から規則どおりに決まる。

## 実装時に確かめること

- 索引の解釈の版は [ADR 0047](../decisions/0047-persisted-wikilink-mode-and-index-build.md) で決定した。
- `off` の Markdown と二重角括弧の重なりは [ADR 0055](../decisions/0055-markdown-and-wikilink-rewrites.md) で決定した。`FuzzBodyParseConsistency` は wikilink 有効時と off の本文出現を位置照合する。

## Markhop 側（参考）

Markhop は `markhop.toml` がなければ自前の `default.toml` を `--config` で渡し、DB も自前で持つ。そこに `wikilink_mode = "nearest"` を書けば、既存の DB も近い順に切り替わる（値があれば DB のモードを書き換えるため）。
