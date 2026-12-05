# wikilink のモードと build のエラー許容（v0.29.0 の仕様）

[backlog](backlog.md) の v0.29.0 のタスクが従う仕様。2026-12-05 に利用者と決めた。実装したら、残すべき判断は ADR、利用者向けの形は README と help に移し、このファイルは版を切る変更で消す。

## 背景

Markhop は mdhop の索引で wikilink・関連ノート・言及を出す。build が 1 件のノートの問題で終了コード 1 になると、それらが使えない。Markhop は開発のフォルダのような完全には build できないフォルダでも使われる。

洗い出した、build を止めるエラー（HEAD `a999b13` で再現・コード確認）:

| # | 種類 | 範囲 | 扱い |
|---|---|---|---|
| 1 | Vault の外を指すリンク（Markdown・wikilink・frontmatter・先頭 `/`） | 1 リンク | 全モードで止めない |
| 2 | 曖昧な basename リンク（ノート・asset・後からファイルが増えて曖昧になる） | 1 リンク | 近い順では起きない。厳密では止める |
| 3 | 読めないノート | 1 ファイル | 近い順・文字では飛ばす。厳密では止める |
| 4 | 読めないディレクトリ | 1 ディレクトリ | 同上 |
| 5 | 壊れた symlink（`.md` と asset） | 1 ファイル | 同上 |
| 6 | ディレクトリを指す `.md` の symlink | 1 ファイル | 同上 |
| 7 | Unicode 正規化で同じ名前になる 2 つのファイル | 2 ファイル | 同上 |
| 8 | 設定ファイルの構文エラー | Vault 全体 | 止める |
| 9 | 未対応の glob | Vault 全体 | 止める |
| 10 | build 中の入力変化 | 索引 | 止める |
| 11 | lock の衝突 | 索引 | 止める |
| 12 | DB の I/O・回復の失敗など | 索引 | 止める |

## モード

| モード（`wikilink_mode`） | `[[N]]` | 名前の候補が複数のとき |
|---|---|---|
| `nearest`（新しい DB の既定） | リンク | 書いたノートのフォルダのファイル → そのサブフォルダを辞書順に再帰 → 見つからなければ 1 つ上のフォルダで同じことを、ルートまで繰り返す。最初に見つかったものに決める |
| `strict`（今の挙動） | リンク | エラー。ルート直下にあればそれに決まる（ルート優先） |
| `off` | ただの文字 | 起きない |

- 辞書順は、NFC にそろえて大文字小文字を無視した名前で比べ、同じなら元の名前のコード順で比べる。
- `nearest` ではルート優先を使わない。近い方が勝つ。
- Markdown リンクは全モードで元ノート相対のまま。

## モードの決め方

- 設定は `mdhop.toml` の `[build] wikilink_mode`。CLI は `mdhop build --wikilink-mode <値>`（build だけが受ける）。知らない値は設定エラーとして止める。
- 設定ファイルの値は CLI 引数の既定値として働く。CLI で付ければそちらが勝つ。
- build: 値があればそのモードで作る（DB のモードと違えば書き換える）。値がなく DB があれば、DB のモードを引き継ぐ。モードを記録していない古い DB は `strict` として扱う。値も DB もなければ `nearest`。
- build 以外の全コマンド（読み取りも書き込みも）は、DB に記録したモードに従う。設定ファイルと引数は見ない。
- モードの変更は全量の作り直しになる。
- 要件 `docs/requirements.md:14`（曖昧はエラー）、`:15`、`:18` と ADR 0027 を、「`strict` では」の条件つきに直す。README と help は既定が `nearest` である前提に直す。

## Vault の外を指すリンク（全モード）

- build・update・add: 止めない。そのリンクは索引に何も残さない（edge・phantom・build の記録のどれにもしない）。警告も出さない。URL と同じ扱い。
- `resolve --line`: 索引にないので `link not found`。
- disambiguate: 止めない。そのリンクに触れない。
- move・ディレクトリの move・template: 止めない。動かしたノートのそのリンクは、動かした後の場所から計算し直して書き換える（例: ルートの `A.md` の `../Outside.md` は、`sub/A.md` に動かすと `../../Outside.md`）。
- repair: 触れない（ADR 0010 の「Vault の外へのリンクを直す」をやめる）。
- meta-check: 報告しない。URL と同じく飛ばす。reason の `vault_escape` はなくなる。

## nearest での書き込み

- ファイルの追加・移動で、他のノートの名前だけのリンクの行き先が変わるのを受け入れる。move・add は他のノートのリンクを自動で書き換えず、拒否もしない。操作後のファイルの並びのまま近い順で決まる。
- 動かしたファイルを指すパスつきのリンクは、今までどおり書き換える。
- 普段の出力には何も足さない。行き先が変わったかは、確かめたい人が下の `retargeted` で確かめる。
- meta-check は、実在の判定に近い順の規則を使う（`ambiguous` は出ない）。

## strict での変更

- 曖昧なリンクで止まったときのエラーに、`--wikilink-mode nearest` の案内を足す。

## 読めないファイルなど（3〜7、`nearest`・`off`）

- 無いものとして続行する。3・5・6 はそのファイル、4 は配下をまとめて、7 は両方を索引に入れない。そこへのリンクは phantom になる。
- 飛ばしたファイルは build の記録に残さない。次の build で毎回読み直し、読めれば入る（chmod では mtime・size が変わらないため）。
- stderr に 1 件 1 行で警告し、終了コードは 0。例 `warning: B.md: not indexed: permission denied`。ディレクトリは末尾に `/` を付けて 1 行。
- build の結果では、frontmatter の型の警告とは別に持つ。`build_files.warnings` には保存しない。
- 機械で調べる経路として、飛ばしたファイルは `status --format json` の `untracked` に出ることを help に書く。
- `strict` では今のまま止める。

## off での各コマンド

- disambiguate: 対象がないので何もしない。
- simplify・repair: Markdown リンクだけ扱う。
- convert: 両方向とも拒否する。
- move: `[[ ]]` は書き換えない。Markdown リンクは今どおり。
- `resolve --link '[[X]]'`: このモードではリンクではない、とエラー。
- meta-check: `--kind wikilink` は拒否。`path` は動く。`auto` はパスとしてだけ検査する。
- `![[ ]]` と frontmatter の `"[[ ]]"` もただの文字。

## diagnose の `rule_resolved_links`（エージェント向け）

- `--fields` で指定したときだけ出す（`anchors` と同じ）。
- 名前だけで書いた wikilink（本文・`![[ ]]`・frontmatter）のうち、候補が複数あって規則で決めたものを 1 リンク 1 件で出す。`nearest` では近さで決めたもの、`strict` ではルート優先で決めたもの、`off` では空。
- 1 件の JSON: `source_path`, `line`, `raw_link`, `name`, `target`, `candidates`, `rule`（`nearest` / `root`）。
- `source_path`, `line` の順に固定。DB だけから作る。`--path` / `--exclude` で書いた側を絞れる。
- help に近い順の規則を正確に書き、直し方の例 `mdhop disambiguate --name Spec --file projects/a/Note.md --target projects/a/Spec.md` を載せる。
- disambiguate は `--file` 付きなら今のまま使える。`nearest` で `--file` なしに使うと他のノートの行き先も変わる。拒否はせず help に書く。

## 行き先の変化 `retargeted`（エージェント向け）

- 1 件: `source_path`, `line`, `raw_link`, `name`, `old_target`, `new_target`。`source_path`, `line`, `raw_link` の順に固定。
- 載せるのは、名前だけで書いた wikilink のうち、前後とも実在のファイルに解決し、行き先が違い、前後のどちらかで候補が複数のもの。phantom との行き来は載せない。
- `build --include-retargeted`: 公開済みの旧 DB と新しい DB の edge を比べ、公開に成功した後だけ出す。比べる相手がなければそれと分かる形で返す（例 `compared: false`）。差分 build と全量 build で同じ結果。
- `move --dry-run`: 今は template 専用なので、通常の move の `--dry-run` 自体を作り、書き換え予定と `retargeted` を出す。
- `add --dry-run`: 足す。
- 形の細部は実装で決めてよい（利用者が任せた）。エージェントが使えることをテストで確かめる。

## 実装時に確かめること

- frontmatter の `meta.link_keys` の名前だけの値も名前で解決される。各モードでの扱いと、`rule_resolved_links` に入れるか。
- モードの名前は wikilink を指すが、読めないファイルを飛ばすかも決める。`strict` は読めないファイルで止まること、`off` でも飛ばすことを help に書く。
- build 以外にもディスクを歩くコマンドがある（status、meta-check、convert、repair、simplify、`disambiguate --scan`）。読めないディレクトリで止まるかを揃えるか。
- モードの記録場所は、index mutation の後も残る所にする（今の build の状態は mutation で消える）。
- `build --full` でもモードを DB から引き継ぐか（help は「既存の索引を無視する」）。キャッシュを消すと `strict` の利用者が `nearest` になるので、設定に書く案内が要るか。
- `![[p.png]]` などの asset の名前だけのリンクにも近い順を使うか。
- 索引の解釈の版（`indexInterpretationVersion`）を上げるか。`migrate` でのモードの扱い。

## Markhop 側（参考）

Markhop は `markhop.toml` がなければ自前の `default.toml` を `--config` で渡す。そこに `wikilink_mode = "nearest"` を書けば、既存の DB も近い順に切り替わる（値があれば DB のモードを書き換えるため）。
