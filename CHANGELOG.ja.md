# 変更履歴

[English](CHANGELOG.md) · 日本語

この変更履歴は、プロジェクトの [GitHub Releases](https://github.com/ryotapoi/mdhop/releases)、Git tag、コミット履歴、backlog の完了済みバージョングループを照合して再構成しています。GitHub Release がないバージョンは、tag が作成されていなくても記載しています。

## [v0.33.2] - 2026-12-19

### 修正

- `build` が警告して読み飛ばした入力を、`status` が untracked と報告しなくなった。

### 変更

- `query` の先頭プレビューが、大きなノートで速くなった。
- README を概要に絞り、コマンドの詳細は `mdhop <command> --help` に案内をまとめた。

## [v0.33.1] - 2026-12-18

### 修正

- 4 スペース以上字下げしたコードフェンスの記号の行で、フェンスが閉じない不具合を直した。
- macOS で、`build` の出力先が設定ファイルと別の綴りで指定されたとき、設定ファイルを索引で置き換えてしまう不具合を直した。
- `convert`・`repair`・`simplify`・`disambiguate` の `--scan` が、複数ファイルを書き換える前に索引のロックを取り、中断の記録を残すようにした。ほかの索引の書き込みと同時に動かなくなる。

### 変更

- 新しい索引は解釈の版 31 を使う。それ以前の索引は作り直しを求める。`mdhop build` を実行すると、保存済みの wikilink モードを保ったまま作り直す。
- `--db` を指定しないコマンドが、Vault の綴りを確かめるために祖先ディレクトリの全エントリを読まなくなった。祖先のディレクトリにファイルが多いときに速くなる。

## [v0.33.0] - 2026-12-13

### 変更

- `query` の 2 hop の結果をページで返すとき、全宛先を展開してから切り出すのをやめた。`mentions` が本文を解析するノートを減らした。結果は変わらない。
- SQLite への接続を 1 つの内部 package に集め、CLI の出力の値の状態を型で表した。残っていた設計判断の記録とコードのコメントを、テスト、型の境界、要求の文書に置き換えた。CLI の動作と JSON 出力は変わらず、既存の索引は作り直さずに使える。

## [v0.32.0] - 2026-12-13

### 変更

- 新しい索引は解釈の版 30 で作る。frontmatter のリンクの行に DB の制約を足した。以前の索引は作り直しを求めるので、`mdhop build` を実行する。保存済みの wikilink のモードは保たれる。
- リンクの解析、リンクの解決、Vault のパス、Vault と索引への書き込みを、別々の内部 package に分けた。CLI の動作と出力は変わらない。

## [v0.31.0] - 2026-12-12

### 変更

- 置き換えられた設計判断の記録と、コードを言い直しているだけのコメントを削除した。CLI の動作は変わらない。
- プロジェクトの検査で golangci-lint、`go mod tidy -diff`、cgo を無効にした全テストを実行するようにした。cgo を要する依存はリリース前に検出される。CLI の動作は変わらない。

## [v0.30.0] - 2026-12-12

### 追加

- `query --include-title` で、返す各ノートに `title` を付ける。タイトルは、空白以外を含む frontmatter の `title` の文字列、なければ本文の最初の空白でない行にあるレベル 1 の見出し（`# `）、なければ拡張子を除いたファイル名である。
- `query --include-head-lines <N>` と `query --include-head-chars <N>` で、返す各ノートの今のファイルから、書式を外した `head` を付ける。frontmatter と先頭に続く見出しを飛ばし、Markdown の書式を外し（リンクは表示される文字になり、`[[A|別名]]` は「別名」になる）、画像・HTML のタグ・埋め込みを除く。行数版は空行も数える。文字数版は続く改行を空白 1 文字にまとめ、Unicode の書記素クラスタで数える。

### 変更

- `query --include-head <N>` を削除した。`--include-head-lines` か `--include-head-chars` を使う。query の結果の `head` は、元の行の配列でなく 1 つの文字列になり、索引が最新かを確かめずに今のファイルから読む。`inspect --include-head` と `search --include-head` は変わらない。

## [v0.29.3] - 2026-12-09

### 変更

- 新しい索引は解釈の版 29 で作る。以前の索引は作り直しを求めるので、`mdhop build` を実行する。保存済みの wikilink のモードは保たれる。
- `move --from /` は、`.` の下に登録されたファイルがないと表示する代わりに、`--from //` と同じく Vault 相対でないことを理由に拒否する。
- `query --help` に、`--include-snippet 0` が索引上のリンクの行（複数行になりうる）を返すと明記した。

### 修正

- `convert --to wikilink` が、名前だけでは宛先に届かない Markdown リンク（`N.md` と並ぶ `[a](N.MD)`、`[b](...md)` など）を、`.md` を残してパスを明記した wikilink（`[[./N.MD.md|a]]` など）に変換する。以前は何も知らせず変換を見送っていた。`strict` と `nearest` の両方で、変換後も元の宛先に解決される。
- `strict` で、`two/A.md.md` のような二重拡張子のノートへの Markdown リンクが、`add` や `move` で `two/A.md` ができた後も宛先を保つ。以前は全量 `build` の後でようやく `two/A.md` に切り替わった。
- `strict` で、ノートを `new/N.md.md` のような二重拡張子の名前へ `move` しても、ノート内の自己参照 `[[./A]]` が自分自身を指し続ける。ほかの相対 wikilink も同じ宛先を保つ。
- frontmatter の行に NEL・LS・PS などの YAML 固有の改行が混じっても、snippet、meta の行番号、タグ、引用符付き wikilink の開始行が物理行に合う。
- 暗黙の merge キー（`<<`）を含むフロー形式の frontmatter でも `set` が成功し、指定したキーだけを変えて、ほかのエントリは書かれたまま保つ。

## [v0.29.2] - 2026-12-08

### 変更

- 新しい索引は解釈の版 28 で作る。以前の版の mdhop はこの索引を使えず、作り直しを求める。この版は、以前の版の索引を、保存済みの wikilink のモードを保ったまま通常の `build` で作り直す。この版より新しい版の索引は、`strict` と取り違えず、何も変更せずに拒否する。
- `resolve --line` などの整数フラグを十進数として読む。`--line 010` は 10 行目、`--line 08` は 8 行目を選び、`0x10` などの表記は入力エラーとする。以前は先頭の 0 で八進数と読み、別の行のリンクを黙って選ぶことがあった。
- `convert --to wikilink` は、`[See [label]](Target.md)` や `[Foo [draft]](x.md)` のように、wikilink では表示文字を保てない Markdown リンクを変換せず残す。
- 未知のフラグや不正なフラグ値のエラーは、usage の後に `error: <command>: <cause>` を 1 回だけ出す。`mdhop --version` は、出力に失敗したら終了コード 1 で終える。
- 変更を確定した後に結果を出力できなかったときは、変更が適用済みであることを伝える。`move --to /` は、ほかの絶対パスと同じく拒否する。Vault ルートは `.` か `./` で指定する。
- `meta-validate --require ''` は、設定のプロファイルを黙って置き換えず、入力エラーにする。`search --include-head` の負数も入力エラーにする。`today+9223372036854775807y` のように表現できない相対日付はエラーにする。年は 0000〜9999 とする。
- `resolve` は、元のノートに書かれていない `--link` を拒否する。`reachable` の text 出力は、経路の区切りを含むノート名を引用符で囲む。
- `init-meta` は、設定にすでに宣言された型に、推定や preset の根拠を付けない。
- `migrate` は、どのモードでも読めない入力で止まり、旧 YAML と `.mdhop/` を保持する。help と README にその旨を書いた。

### 修正

- 4 空白以上で字下げした開始記号で開き、閉じられていないコードフェンスの後ろのリンクとタグを、索引・検索・`move` の書き換えから落とさない。
- 表の中の 7 個以上の `#` の行で表を終えない。表のセルで wikilink の宛先の後にバックスラッシュ 2 本と `|` が続いても、`X\` の phantom を作らない。表をセルごとに解析するため、セルをまたぐ wikilink の断片が、隣のセルの Markdown リンクを隠さない。表の中のエスケープしない `[[Note|alias]]` と、ラベルや宛先に生の `|` を含む Markdown リンクは、Obsidian と同じくリンクとして扱わない。`\|` と書く。
- 引用やコールアウトの中の表にある wikilink が、正しい宛先を指す。引用の中で改行した参照リンクのラベルが、定義と一致する。
- `init-meta --scan --write` は、frontmatter の値やキーに制御文字があっても `build` が読める設定を書き、走査中に保存した設定の編集を消さない。
- `simplify` は参照リンクを含むノートがあっても失敗せず、`strict` では `docs/N.md.md` のように名前が `.md` で終わるノートへの wikilink の参照先を保つ。`disambiguate --scan` は `.md` が重なる名前を正しく選ぶ。`move` も `strict` でそのような wikilink を保つ。
- `move` は、巻き戻しの間に移動元へ保存されたファイルや、rename の直前に宛先へ作られたファイルを上書きしない。移動元に壊れた symlink が残っていても、存在するものとして扱う。`strict` で相対 symlink のノートを、同名の別ノートがあるフォルダへ移すと、移動後のパスから本文を読む。
- `set` は `<<` キーを引用して書き、タグ付きの引用値の中の `#` をコメントと誤認せず、値が変わらないときはファイルも索引も書き換えない。特殊モードビットは保たれない場合があり、README に書いた。
- `status` は、Unicode 正規化で名前が衝突しても同じパスを重複表示せず失敗もせず、ディレクトリを指す symlink を `build` と同じく対象外にする。`update` は、リンク先が消えた登録済みの `.md` symlink を削除として扱う。`delete` は、ディレクトリを指す登録済みの symlink を単独で消せ、途中のディレクトリが先に消えていても空の親を片付ける。
- 既存の索引を開くコマンドは、索引がないときに空の DB を作らない。`build` は、`.md` という名前の名前付きパイプで待ち続けず、Vault の実体のパスを一度だけ求める。索引を変更するコマンドは、結果を出力する前に書き手のロックを解放する。
- `nearest` では、綴りの正規化だけが違うフォルダを同じフォルダとして扱って部分 `update` し、`convert` は壊れた asset の symlink を変換後の宛先にしない。`nearest` と `off` で共有ノートを再索引するとき、読んだ本文の署名を保存する。
- `meta-check` は、壊れた symlink を指す値を実在しないと報告し、ブロックスカラー内の `[[...]]` を報告しない。ブロックスカラーで書いたリンクの属性は、snippet に値の行を含める。宣言した値が 100,001 件以上の `ordered` 型も、宣言した順序を保つ。
- `convert`・`repair`・`simplify`・`disambiguate --scan` の後に出す再構築の案内は、指定した `--vault`・`--db`・`--config` を繰り返す。`move` が移動しないノートのリンクを書き換えると、索引の行数も更新する。DB の親ディレクトリを一覧できなくても、既存のロックファイルを指す `--config` を拒否する。パスのパターン照合は最悪の探索量を抑え、診断メッセージの整形は長い offset でも panic しない。

### 性能

- `status` と、`nearest` の `update`・`disambiguate` が、ファイルごとにディレクトリの一覧を読み直さない。1 つのディレクトリに 3,000 ノートがある生成 Vault では、一件の `update` が 3.5 秒かかっていた。
- ノートの集合が変わらない build は、リンクの依存の再評価を省く。`query --include-location` は選んだリンクだけ行・列を計算する。`search --fields meta.<key>`・`meta-check`・`meta-validate` は、要求されたキーだけを索引から読む。単一ファイルの `move`・`simplify`・Markdown の宛先の文字参照の復号は、繰り返しの処理を減らした。

## [v0.29.1] - 2026-12-06

### 修正

- `move`・`set`・索引を更新するリンクの書き換えは、最後の `build` や `update` の後に編集されたノートを、同じ秒内の編集であっても拒否する。`status` や読み取りコマンドと同じファイル署名（更新時刻とサイズ）で比べる。以前は、そのような編集をそのまま書き込みに進めたため、次の `build` まで `search --fields lines` が古い行数を返すことがあり、`status` もずれを報告しなかった。拒否されたときは、`mdhop update` か `mdhop build` を実行してからやり直す。

## [v0.29.0] - 2026-12-06

### 破壊的変更

- モードを指定せず新しい索引を作ると、wikilink のモードは `nearest` になる。既存索引も設定もない直接走査にも同じ既定値を使う。既存索引は、モードを上書きしなければ保存済みのモードを引き継ぎ、以前の版の索引は `strict` として読む。既定キャッシュを削除した場合や、まだキャッシュのない場所に Vault を移動した場合も `strict` を使い続けるには、Vault の `mdhop.toml` に次の設定を書く。

  ```toml
  [build]
  wikilink_mode = "strict"
  ```

- 新しい索引は解釈の版 21 で作る。以前の版の mdhop はこの索引を使えず、作り直しを求める。
- Vault の外を指すリンクをエラーにしない。`build`・`update`・`add` は索引に入れず、本文の宛先はそのまま残す。`resolve` はこのリンクに `link not found` を返し、`meta-check` は `vault_escape` を報告せず、`repair` はこのリンクを書き換えない。

### 追加

- wikilink のモード `strict`・`nearest`・`off` を足した。`build --wikilink-mode` か `mdhop.toml` の `[build] wikilink_mode` で選び、索引に記録する。`nearest` は候補が複数ある名前だけのリンクを、書いたノートから近い候補に解決する。`off` は `[[ ]]` をただの文字として扱い、Markdown リンクは今どおり読む。読み取りコマンド、索引の更新、本文の直接書き換え（`simplify`・`convert`・`repair`・`disambiguate --scan`）は選んだモードに従う。`stats --format json` は `wikilink_mode` を出す。
- `disambiguate --name N --file <書いたノート> --target <パス>` で、今の行き先に関係なく、そのノートの名前だけのリンクを指定した行き先に固定できる。
- `diagnose --fields rule_resolved_links` は、ルート優先か近い順の規則で、複数の候補から行き先を決めた名前だけのリンクを一覧にする。
- `build --format json` は読み飛ばした入力を `skipped` に出す。`build --include-retargeted` は、前の索引から行き先が変わった名前だけのリンクも出す。差分 build と全量 build のどちらでも使える。
- `move --dry-run` を template だけでなく、ファイルとディレクトリの move でも使える。Vault も索引も変えずに、移動・リンクの書き換えの予定と、行き先が変わる名前だけのリンク（`retargeted`）を出す。
- `add --dry-run` で、Vault も索引も変えずに、追加・phantom の昇格・リンクの書き換えの予定と `retargeted` を確かめられる。

### 変更

- `nearest` と `off` の `build` は、読めないノートやディレクトリ、壊れた symlink、ディレクトリを指す Markdown の symlink、Unicode の正規化で名前が衝突するエントリを飛ばす。飛ばした入力ごとに stderr に 1 行の警告を出して終了コード `0` で終わり、次の build で再び読む。`status` も読めないディレクトリで止まらない。`strict` は今どおりこれらの入力で止まる。
- `build`・`update`・`add`・`move` の `strict` の曖昧エラーに、`--wikilink-mode nearest` の案内を出す。

### 修正

- ノートを move したとき、Vault の外を指す元ノート相対のリンク（使われている参照定義を含む）を移動後の場所から計算し直し、同じ場所を指し続けるようにした。Vault の外を指すパスつきの frontmatter の値の意味が変わる move は、書き込む前に拒否する。

### ドキュメント

- README とコマンドの help に、wikilink のモード、近い順の規則、`disambiguate` による固定、読み飛ばす入力、新しい dry-run と `retargeted` の出力を書いた。

## [v0.28.0] - 2026-12-04

### 変更

- 索引を必要とするコマンドは、選択した索引が未作成、またはこの版と互換がなく `mdhop build` で直る場合に、終了コード `1` ではなく `3` で終わる。エラーの文言は変わらない。`SQLITE_BUSY` などその他の失敗は、従来どおり終了コード `1` で終わる。参照コマンドのほか、`add`・`move`・`set`・`update` などのノートを変えるコマンドも対象。

### 修正

- 解釈の版は合っていて表の構成だけがこの版と合わない索引も、通常の `mdhop build` で全体を作り直す。従来は増分 build が `no such column` で失敗し、`mdhop build --full` でしか直らなかった。終了コード `3` になる索引は、どれも通常の `mdhop build` で直る。

### ドキュメント

- README と、索引を使うコマンドの help に、終了コード `3` とその直し方を書いた。

## [v0.27.2] - 2026-12-04

### 変更

- `set` は、編集したノートを同じディレクトリの一時ファイルに書き、元のファイルへ rename する。ディスクフルなどで書き込みに失敗しても、元のノートと索引は変わらない。従来は書き込みに失敗すると途中で切れたノートが残ることがあった。ノートの所有者、ACL、拡張属性（macOS の Finder タグ、Linux の `user.*` 属性など）は保たれる。保存に成功したときと、索引更新の失敗後に巻き戻しに成功したときは、所有者・グループ・その他の読み取り・書き込み・実行を表す Unix ファイルモードの基本 9 ビット（`0777`）を保つ。setuid・setgid・sticky ビットの保持は保証の対象外とする。
- `set` はノートの親ディレクトリへの書き込み権限を必要とする。書き込めない場合は、ファイルも索引も変えずに失敗する。
- `set` は、ハードリンクが2つ以上あるノートを、索引のロックを作る前に拒否する。
- `set` は保存の前に、編集後の frontmatter を読み直す。対象キーが指定した値として読めない場合や、他の項目の意味が変わる場合は書き込みを拒否する。全キーが字下げされた frontmatter と、`null` または `~` だけの frontmatter は拒否されるようになった。従来は YAML を壊したり、索引に値がないのに成功を返したりすることがあった。
- `move` は、`--to` で指定した Unicode の綴り（分解形 NFD の文字など）のまま移動先を作る。索引には従来どおり NFC のパスを記録する。従来は移動先を NFC の綴りで作っていた。

### 修正

- 引用（`> ~~~`）とリスト項目（`- ~~~text`）の中のコードフェンスを認識する。その中のリンク・タグ・参照定義は索引に入らず、`move` と `convert --to markdown` でも書き換えない。リスト項目のフェンスを閉じた後のリンクが索引から落ちなくなった。
- 大文字小文字を区別しないファイルシステムで、ディレクトリの `move` は、索引と書き換えたリンクにディスク上に実在するパスを記録する。既存の移動先の親の大文字小文字が違う場合（`--to dest/new/` に対して `DEST/` がある場合など）と、最後の build の後にファイル名の大文字小文字だけを変えた場合が対象。従来は移動後の `status` が、移動したファイルを Untracked と Deleted として報告していた。
- 大文字小文字を区別しないファイルシステムで、`move --to-template` の展開先が、新しく作るディレクトリの大文字小文字だけ違う（`kind: Dir` と `kind: dir` など）場合に、ディスクにないパスを索引に残さなくなった。索引と書き換えたリンクはディスク上のディレクトリの綴りを使い、移動後の `status` に差分は出ない。
- 大文字小文字を区別しないファイルシステムで、同じ Vault を大文字小文字の違う綴りで指定しても、同じ既定の索引と書き手ロックを使う。
- `XDG_CACHE_HOME` が大文字小文字の違う綴りで旧 `.mdhop` ディレクトリを指す場合、`migrate` はファイルを消さずに失敗する。従来は新旧の索引と元の Vault の記録が消えることがあった。また、実名の大文字小文字が違う旧設定ファイル（`MDHOP.yaml` など）が、移行後に asset として索引に残らなくなった。
- `--hide-tag` などのタグの絞り込みが、結合文字を含むタグ（`#J̌` など）に一致する。
- ノート名が大文字小文字や Unicode の正規化だけ違う場合も、増分 build はパス指定のリンクを全量 build と同じ規則で解決する。たとえば、未解決の `[[d/J̌]]` は `d/J̌.md` を追加すると解決する。
- Vault 内の `--db` を明示した `convert`・`repair`・`simplify` は、索引ファイルをリンク先の asset として扱わなくなった。

### 性能

- `add`、`move`（`--to-template` とその dry-run を含む）、範囲を絞らない `convert`・`repair`・`simplify`・`disambiguate --scan` は、計画の間、親ディレクトリをノートごとでなくコマンドごとに一度だけ列挙する。従来は同じディレクトリに数千件のノートがあると、1件の `add` に索引のロックを持ったまま数秒かかった。

### アップグレード

- `mdhop build` を一度実行すること。v0.27.1 以前に作った索引は、再生成するまで他のコマンドで拒否される。通常の build で全量再生成され、`--full` は不要。

### 文書

- `set --help` に、`set` がノートの親ディレクトリへの書き込み権限を必要とすること、ハードリンクが複数あるノートを拒否すること、frontmatter の意味を変える編集を拒否することを追記。

## [v0.27.1] - 2026-12-03

### 修正

- `status`、`query`・`inspect`・`search` の head、`query` の snippet、本文リンクの位置は、ナノ秒単位の更新時刻とファイルサイズを索引と比べ、同じ秒の中の編集も検出する。`status` は `build` と同じ比較を使う。従来は秒単位で比べていた。
- head と `query` の snippet は、表示に必要なところまでだけノートを読む。表示する行が行末を除いて 65,536 バイトを超える場合は `[line omitted]` と表示する。従来はノートのどこかに長い行があるとコマンドが失敗することがあった。`query` の読み取り中にノートが保存された場合は、2つの版の内容を混ぜず、snippet は古い索引として失敗し、位置は省く。
- バッククォートで始まり、その後にもバッククォートがある行（```` ```ls``` ```` など）を、コードフェンスの開始でなくインラインコードとして読む。従来はノートの残りからリンク・タグ・見出しを取り出せなかった。
- frontmatter を閉じる `---` は行頭から始まる必要がある。YAML のブロックスカラー内などにある字下げした `---` で frontmatter が途中で終わらなくなった。従来は後続のプロパティが失われ、そのリンクが本文のリンクとして索引されていた。
- `move` は wikilink の見出し指定と表示文字のインラインコードを保持し、`convert --to markdown` は表示文字のインラインコードを保持する。`query --include-location` の `raw_link` はそのインラインコードを空白に置き換えずに保つので、wikilink を開始行とともにそのまま `resolve --line` に渡せる。
- `move` は、`[[Design.v2]]` のように名前にドットを含む出て行く wikilink を、移動後も同じノートに解決できる場合は書き換えなくなった。
- `convert --to markdown` は、`[See [[B]]](C.md)` のように Markdown リンクのラベル内にある wikilink を変換しない。従来は変換してしまい、次の build でその参照が失われていた。同じ行の他の wikilink は従来どおり変換する。
- `move --to-template` は、未解決の wikilink が曖昧になる一括移動を、ファイルや索引を変更する前に拒否する。dry-run でも同じ検査を行う。
- `move --to-template` は、`{updated:yer|2099}` のような未対応の日付の部分指定を、キーがなく fallback を使う場合も拒否する。
- ディレクトリを指定した `delete --rm` は、指定したディレクトリの中だけで空のディレクトリを消す。指定したディレクトリ自体と、最後の build の後に追加した asset だけがあったディレクトリも消す。指定より上の空の親ディレクトリは消さなくなった。そうした asset が symlink 経由で Vault の外を指す場合は、ファイルも索引も変えずに失敗する。
- 存在しない複数のファイルを指定した `delete`・`update` は、引数の順序によらず同じ結果を返す。従来は、ノートを、それにリンクしていた唯一のノートより先に指定すると、削除したのに phantom として報告することがあった。`deleted` と `phantomed` の一覧はパス順に並ぶ。
- `update` が登録済みの asset を受け付けるようになった。保存した更新時刻とサイズを更新するので、`status` が置き換えた asset を変更ありと報告し続けなくなった。存在しない asset は、ノートと同じく削除するか phantom として残す。ノートと一緒に指定した場合も同じ。従来は未登録として拒否していた。
- `add` は、選択した索引 DB を別の綴り（大文字小文字や Unicode 正規化の違い）で指定された場合も、ファイルや索引を変更する前に拒否する。
- 設定ファイルが、索引 DB、その SQLite 補助ファイル、既定キャッシュの生成元記録など build が書き込むパスにある場合、`build` はファイルを変更する前に失敗する。
- `build` は、新しい索引を公開する前に、中断した書き込みが残した SQLite の rollback journal の復旧を済ませる。従来は、最初の読み取りがその journal の古いページを再生成した索引に書き戻すことがあった。DB のパスが symlink でそうした journal がある場合、`build` は失敗し、両方のファイルを残す。
- `--where` の等価・不等価の比較は、値の型も比べる。正規化した値が同じでも、文字列の値は日付や順序付きの値と等しいとみなさない（`checked=today` に対する、今日の日付を引用符で囲んだ文字列など）。そうしたノートは `!=` に一致するようになった。
- `[meta.types]` で `string` と宣言したキーでは、`--where` の `today` などの相対日付を日付でなく文字列として比べる。`coalesce(...)` の中でも同じ。
- `+-5` のように符号が2つある値を数値として解釈しなくなった。`number` と宣言したキーでは解釈できない値として報告し、`init-meta` はそうした値から `number` を推定しない。
- `diagnose --fields anchors` は、`#` の後がタブの ATX 見出しも認識する。古い参照先のパスの途中のディレクトリがファイルに置き換わっている場合も、失敗せずに anchor 切れとして報告する。
- `cache-list` は、一覧の作成中にキャッシュフォルダー内のファイル（build の一時ファイルなど）が消えても失敗しなくなった。
- `repair` は、ファイル名を分解形の Unicode（NFD）で書いた Markdown リンクも既存のノートに対応付ける。
- `init-meta --write` は、symlink の設定ファイルを拒否し、`--config` でリンク先を直接指定するよう案内する。従来は書き込みでリンクを通常のファイルに置き換え、共有している設定は変わらなかった。

### 性能

- `diagnose --fields anchors` は、複数の anchor の参照先が同じディレクトリにある場合、そのディレクトリを一度だけ列挙する。

### アップグレード

- `mdhop build` を一度実行すること。v0.27.0 以前に作った索引は、再生成するまで他のコマンドで拒否される。通常の build で未変更のノートも含めて全量再生成され、`--full` は不要。

### 文書

- README 日英と CLI ヘルプに、`diagnose`・`meta-check`・`meta-validate` は検出の有無によらず終了コード 0 で終えること、mdhop の最後の内容照合から書き込みまでの間にエディタや同期ツールが保存すると、競合を報告せずに上書きしうることを追記。中断した書き換えの後で曖昧なリンクにより再生成が止まった場合の復旧手順（`--config` の再指定を含む）と、`query --file`・`--name` が asset を受け付けることも追記。
- README 日英に、対応 OS は macOS と Linux で、Windows は対象外であることを追記。

## [v0.27.0] - 2026-12-02

### 変更

- `move`・`add`・索引を使う `disambiguate` は、先のノートを書き換えた後で、後のノートがディスク上で変わっていると気づいた場合、先のノートを元に戻し、作業記録を消して、競合エラーで終える。従来は先の書き換えを残し、次の書き手が中断した作業を通知していた。戻す途中でも外部の編集に当たった場合は、従来どおり止まって作業記録を残す。
- text 出力とエラー表示は、パスや値の制御文字（C0・DEL・C1）を escape する。backspace・tab・LF・form feed・CR は `\b`・`\t`・`\n`・`\f`・`\r`、その他の制御文字は `\u00hh` になる。text 出力で引用符なしに出すパスや値は、backslash も `\\` にする。対象は `query`・`mentions`・`search`・`status`・`reachable`・`diagnose`・`inspect`・`meta-check`・`meta-validate`・`move`・`cache-list` など。JSON 出力は変わらない。
- `search` の text の metadata は、制御文字を `\xhh` でなく `\u00hh` で、backspace と form feed を `\b` と `\f` で表す。

## [v0.26.0] - 2026-12-01

### 追加

- `move`・`add`・索引を使う `disambiguate`・`delete --rm`・`set` は、Vault を書き換える前に `<db>.mutation.json` に作業を記録する。書き換えが途中で止まると、`mdhop build` が今のファイルから索引を作り直すまで、`update`・`add`・`delete`・`move`・索引を使う `disambiguate`・`set` は操作と対象パスを示して終了コード 1 で終える。読み取りコマンドは公開済みの索引を使い続ける。
- `build`・`build --full`・`migrate` と索引を書き換えるコマンドは排他ロック（`<db>.lock`）を共有する。競合した書き手はロックのパスを示して直ちに終了コード 1 で終える。読み取りコマンドはロックを取らない。

### 変更

- `status`・`stats`・`diagnose`・`query`・`search`・`mentions`・`inspect`・`graph`・`resolve`・`reachable`・`meta-check`・`meta-validate` は、1回の実行で索引のコミット済みの1時点を読む。読み取り・書き込みとも SQLite のロックを最大5秒待ち、期限を過ぎると直ちにではなく `SQLITE_BUSY` で失敗する。
- `move`・`add`・索引を使う `disambiguate`・`set` は、各ファイルの書き込み直前に、読み込んだ後でディスク上の内容が変わっていないかを確かめ、変わっていれば止まる。巻き戻しも外部の編集を上書きせずに止まる。
- 書き換える予定のリンクがノートに見つからない場合や、コミット時に保存済みのノートで予定した書き換えを確認できない場合、mutation はファイルと索引を変えずに失敗する。従来は本文に古いリンクが残ったまま索引だけ更新されることがあった。
- `move`・`add`・索引を使う `disambiguate` が Markdown リンクのラベル内の wikilink を書き換えると、ファイル上のラベルが変わり、外側のリンクも索引し直す。既存のリンク先を失う変更は拒否する。
- 有効な Markdown リンクの宛先や title の中にある wikilink に似た文字列（`[a](b[[c]]d.md)` など）は、wikilink として索引・書き換えしない。
- 裸の Markdown 宛先の後に空白と括弧の title が続く書き方は、Obsidian と同じく常に title として分離する。`[a](old.md (t))` は `old.md` へのリンクになる。
- `move` と `convert` は、書き込む Markdown 宛先の `[`・`]` を百分率符号化（`%5B`・`%5D`）し、同じ行の後続のリンクの意味を保つ。
- inline の Markdown リンクの fragment に直書きしたバッククォートを保つ（``[t](old.md#`0`)`` など）。
- インラインコードを段落内で行をまたいで判定する。対応する閉じがないバッククォートは普通の文字として扱う。索引と `mentions` はどちらもこの範囲を除く。
- 本文のタグは空の階層を保つ。`#a//b` は `#a`・`#a/`・`#a//b` として索引に入る。
- frontmatter の同じ行にある複数のリンクを原文の順に索引に入れ、`query --include-location` は左端のリンクを返す。
- `query --include-location` は、今のノートに索引と同じ種類・開始行・`raw_link` の出現があり、参照リンクでは定義の宛先も同じ場合だけ本文の位置を返す。そうでなければ `location` を省く。
- `move` は、ファイル名が `.md` だけになる移動先ノートを、`--to-template` の展開結果も含めて拒否する。
- 同じファイルを別の綴り（大文字小文字や Unicode 正規化の違い）で `--db` に明示した場合も、build・status・索引を使わない走査は、DB と補助ファイルを実名で除外する。

### 修正

- `move` が、別の wikilink の表示の中にある wikilink に似た文字列を書き換えなくなった。wikilink の表示にあるインラインコードも消さなくなった。
- `add`・`update`・`delete`・`move` の後片付けが、`build` で登録した asset を索引から消さなくなった。
- 不正な UTF-8 を含むタグにも `query --include-location` が位置を返すようになった。
- `meta-check` が、`build` と同じく `mailto:`・`ftp:` の値を壊れた参照として報告しなくなった。URL の判定を `build` に揃えたため、`[[http://x]]` のように URL を含む wikilink や、`see https://x` のように URL の前に文字がある値は URL とみなさず検査の対象になり、`not_found` として報告されうる（この版の公開後に追記）。
- `set` が、引用符を含む plain scalar の値（`title: don't # c` など）の後ろのコメントを消さなくなった。
- Windows 向けの CLI を再びビルドできるようになった。

### 性能

- 同じノートに多くの位置がある `query --include-location` と、build 時の索引ファイル名の解決を速くした。

### アップグレード

- `mdhop build` を一度実行すること。v0.25.0 以前に作った索引では問い合わせも増分更新もできず、通常の build で作り直される。
- 索引の書き手を並行して動かすスクリプトは、ロック競合で終了した場合に再試行すること。

### 文書

- 書き手のロック、読み取りの時点、中断した編集からの回復、変わったリンク構文について、README 日英と CLI ヘルプを更新。

## [v0.25.0] - 2026-11-27

### 追加

- リンクしていない名前の言及を探す `mentions` を追加。`--file` は、入口の名前をリンクせずに書いているノート（`incoming`）と、入口の本文にリンクせずに書かれている既知のノート名・未作成リンク名（`outgoing`）を返す。`--phantom` は incoming だけを返す。名前は NFC に揃えて大文字小文字を区別せずに比べ、既定では英字の途中に当てない（`--partial` で当てる）。frontmatter・コード・リンク・参照定義・URL・メールアドレスの自動リンクは探さず、入口自身、入口とどちらかの向きでリンク済みのノート、`[query.hide]` のノートは返さない。1ノート1件で、最初の一致の原文・位置・抜粋と方向ごとの総数を返す。本文は今のファイルから読み、候補の名前とリンク済みかどうかは索引で判断する。
- `mentions` は `--relations incoming,outgoing`・`--path`・`--hide-path`・`--no-phantom`・`--where`・`--sort`・`--limit`（方向ごと）を受け付ける。絞り込みは `--limit` の前に効き、総数は絞り込み後の件数。
- `query --include-location` を追加。各 backlink が入口を指す最初のリンクと、各 2-hop の対象が経由先を指す最初のリンクについて、原文と開始・終了の行・列を返す。行は frontmatter を含む1始まりの物理行、列は Unicode コードポイント単位、終端は含まない。frontmatter 内のリンクや、最後の索引更新以降に削除・編集されたファイルでは、問い合わせは成功し、位置なしで原文を返す。索引の形式は変えない。
- `search --sort` と `mentions --sort` に、最後の build・索引更新で記録したファイルの更新日時（秒）を表す `mtime` を追加。

### 変更

- **破壊的変更:** `search --sort` と `mentions --sort` で、frontmatter のキーは `meta.<key>` と書く（例: `--sort -meta.updated`）。名前だけで書けるのは計算フィールド（`lines`・`outgoing_count`・`incoming_count`・`mtime`）だけで、それ以外の名前だけのキーや空の `meta.` は索引を開く前にエラーになる。`meta.mtime` のように計算フィールドと同名の frontmatter キーでも並べられるようになった。`--where` は名前だけのキーのまま。
- **破壊的変更:** `search --sort ''` は既定のパス順で成功せず、エラーになる。`--sort` を省略した場合は変わらない。

### アップグレード

- `--sort priority` のような frontmatter キーの指定を `--sort meta.priority` に書き換えること。索引の再生成は不要。

### 文書

- `mentions` と `query --include-location` に合わせ、README 日英・CLI ヘルプ・agent skill 例を更新。

## [v0.24.1] - 2026-11-26

### 変更

- frontmatter の wikilink は、引用符付き scalar または配列の各文字列要素の値全体が単一の `[[foo]]` である場合だけ認識する。複数のリンクや説明文を含む文字列は通常の属性値として扱い、辿らず書き換えない。`meta-check --kind auto` も検査しない。
- semver 型の属性を、`.` 区切りの非負整数として要素数・桁数を問わず数値比較し、足りない末尾要素は 0 とみなす（`1 = 1.0.0`、`1 < 1.0.0.0.5 < 1.1 < 100`）。YAML の整数値も受け付け、元の値は保持する。
- date 型の属性で受理した小数秒を、ナノ秒まで並べ替え・比較に使う。
- 同じ段落内で表示文字が改行される Markdown リンクを、原文と開始・終了行を保持した一つのリンクとして索引化する。`resolve --line` には開始行を指定する。閉じていない `[` の後ろにある有効なリンクも検出する。
- `add` は `.md` のパスだけを受け付け、他のファイルを含む指定は変更前に全体を失敗させる。asset は `build` で登録する。
- `move` は、ノートと asset の境界をまたぐ改名（`.md` ↔ `.md` 以外）、既存の添付参照をノート参照に変える改名、一括移動の途中で宛先が生じる移動を、上書きせずに変更前に拒否する。
- 複数のディスク項目が Unicode 正規化（NFC）後に同じパスとなる場合、`build` は衝突する表記を示して失敗し、索引を公開しない。
- 明示的に空の `--db` / `--config` を、既定の配置へ戻さずに拒否する。
- `search` の属性の text 出力と CLI のエラー表示で、端末制御文字を見える表記にエスケープする。

### 修正

- フォルダーの削除・移動で、大小文字だけが異なるフォルダー（`docs/` 指定時の `Docs/` など）を選ばないようにした。
- `set` が壊れた YAML を保存しないようにした。anchor / alias に関わる更新は拒否し、apostrophe を含む flow sequence のリストを正しく置き換える。
- `move` は `meta.link_keys` で設定した未解決の相対 raw path の意味が変わる移動を拒否し、`add` は asset を指す raw path を曖昧にするノートの追加を拒否する。
- `disambiguate` が未解決のパスリンクを別の場所の同名ファイルへ付け替えないようにし、名前の NFC / NFD 表記を同一視するようにした。
- ルートへのフォルダー移動で、`./A.md` ではなく `A.md` のような正規化したパスを登録するようにした。
- `[` の直前のバックスラッシュによるエスケープを、inline リンクと参照リンクで同じ規則で扱うようにした。
- `migrate` が旧索引を削除する前に、全ての設定フィルタを検査するようにした。
- CRLF のノートの参照リンクと、型タグ付きの引用符付き frontmatter 値（`!!str "[[B]]"`）を索引化するようにした。
- `--where` の比較値の末尾にある `NOT EXISTS` を値として扱うようにした。
- `inspect --fields tags` が末端タグを選ぶ際、タグ階層を大小文字を区別せずに比較するようにした。
- `diagnose --fields anchors` が `^` で始まる見出しへのリンクを有効と判定するようにした。
- `basename_conflicts` が Unicode の大小文字違いを path 順に並べ、代表名を先頭の path から決めるようにした。
- `build.exclude_paths` が Unicode 正規化の違いによらず名前に一致するようにした。
- `..archive/` のような空フォルダーを削除後に片付け、`move` が `..` で始まる名前を Vault 外と扱わないようにした。
- `move` のリンク書き換えで、表示文字にコードを含む Markdown リンクの原文を保持し、画像を含むリンクの外側の宛先を書き換え、同じ行の複数の書き換えを元の本文へ一度だけ適用するようにした。
- `convert` が wikilink の表示文字の `]` をエスケープし、拡張子のない asset の実際のパスを使うようにした。
- 大小文字を区別しない filesystem で、`add` が登録済みファイルの大小文字違いを拒否するようにした。
- ディスク上の名前や symlink の親フォルダーの Unicode 正規化が異なるファイルを、`move`・`add`・パス解決で見つけるようにした。`move` は末尾 `/` なしでもそのフォルダーを判定する。
- `resolve` の fallback を `build` と同じ解決規則にした。
- `status` が存在する directory symlink を削除済みと表示しないようにした。

### 性能

- テンプレート移動、`meta-check` のフォルダー参照検査、正規化を区別する filesystem での `build`・`query`・`search` のフォルダー参照、一括移動の同名衝突検査、移動するノートのリンク照合で、重複する処理を減らした。

### アップグレード

- `mdhop build` を実行すること。旧索引は参照・差分更新に使えず、通常の build で全量再生成される。

### 文書

- 上記の変更に合わせて README 日英・CLI ヘルプ・agent skill 例・要件・現行 ADR を更新し、無効化した設定フィルタのパターン検査の説明を訂正した。

## [v0.24.0] - 2026-10-12

### 変更

- Markdown の参照先を `to.md` のような裸の名前も含めて元ノート相対で解決し、先頭 `/` は Vault ルート基準とした。参照リンクの定義・画像・asset にも同じ規則を適用する。Markdown link では Vault 全体の basename 探索とルートへの fallback を行わず、wikilink と frontmatter の raw path 値は従来の規則を維持する。
- convert・move の書き換え・repair・simplify を新しい Markdown 規則に合わせ、参照先を維持するようにした。convert は明示的な相対 wikilink と Vault ルート基準の Markdown path、repair は安全な Vault ルート基準の Markdown path、simplify は短い元ノート相対 path を使う。
- `build` が nanosecond mtime・size で追加・変更・削除を自動検出し、未変更ノートの読み取り・解析を省き、影響するリンクを再評価するようにした。強制全量再生成の `--full` を追加。旧形式・不完全な索引、索引に影響する実効設定・canonical Vault root の変更、成功した index mutation 後は自動的に全量再生成する。

### アップグレード

- 既存の Markdown basename / Vault 相対リンクを意図する参照先に合わせて直し、`mdhop build` を実行すること。旧索引は全量再生成が必要で、参照・差分更新には利用できない。リンクの自動移行や互換モードは提供しない。
- mtime と size を両方保持した編集・復元には `build --full` を使うこと。`status` は秒精度 mtime 比較を維持し、build の更新対象のプレビューにはならない。build 中に検知した入力変動は旧索引を保持して失敗するが、filesystem snapshot や lock は提供しない。

### 文書

- 元ノート相対の Markdown link と自動差分 build に合わせ、README 日英・CLI ヘルプ・agent skill 例・要件・現行 ADR を更新。build の性能比較を記録し、wikilink 無効化設定は追加の実用的効果を確認できなかったため導入しなかった。

## [v0.23.0] - 2026-10-11

### 追加

- Vault を指定せずに既定キャッシュのフォルダ・割当ディスク使用量・生成元 Vault を一覧する `cache-list` を追加。text / JSON に対応し、一覧操作ではキャッシュを作成・更新しない。
- 既定キャッシュへの build / migrate で生成元 Vault を `origin.json` に記録する。明示 `--db` では記録せず、既存キャッシュは既定配置で再 build するまで生成元不明として一覧に含める。
- `resolve` に任意の `--line` を追加し、索引済み raw link の完全一致と、frontmatter を含むファイル先頭からの物理行番号でリンク出現を選択できるようにした。参照リンクは使用行を指定する。原文・行の不一致は fallback せずエラーになり、異なる宛先・fragment は引き続き曖昧として拒否する。呼出側は選択した索引と整合する保存済み本文の位置を使うこと。

### 変更

- `paths` コマンドを削除。`--vault`・`--db`・`--config` による独立した配置指定は維持する。

### 文書

- キャッシュ管理と行指定 resolve に合わせ、README 日英・CLI ヘルプ・agent skill 例・現行 ADR を更新。

## [v0.22.1] - 2026-10-11

### 修正

- symlink の Vault root からの走査を修正し、`build`・`status` が実体パスと同じノート・asset・リンクを収集するようにした。root 自体を asset として登録せず、関連するディスク走査でも Vault 外保護を維持する。

### 性能

- 索引の配置解決を操作内で再利用し、`build`・`status` と関連する scan・ノート操作の filesystem 処理の重複を削減。索引の自己除外と symlink の扱いは維持する。

## [v0.22.0] - 2026-10-11

### 変更

- Vault 設定を `mdhop.toml` に変更し、`init-meta` の生成・更新も TOML に対応。ノートの frontmatter は引き続き YAML を使う。
- `--vault`・`--db`・`--config` で配置を独立して指定可能にし、既定索引をユーザーのキャッシュ領域へ移動。`mdhop paths` で実効的な配置を確認できる。再生成の失敗時は旧索引を保持し、対応するローカル filesystem では再生成中も並行参照できる。

### 追加

- 旧 YAML 設定を変換し、既定キャッシュ索引の再生成に成功してから旧設定・Vault 内索引を削除する `mdhop migrate` を追加。

### 修正

- scan・ノート操作での選択中索引の保護、移行の公開前の設定検証、設定更新・移行でのファイル権限保持を改善。

### アップグレード

- `mdhop.yaml` または `.mdhop/` を使う既存 Vault は `mdhop migrate --vault <path>` を実行すること。通常コマンドは旧配置を読み込まない。[旧配置からの移行](README.ja.md#旧配置からの移行)を参照。

## [v0.21.0] - 2026-10-08

### 追加

- 索引済み note 一件の tags / meta と任意の head を取得する `inspect` を追加。属性選択と head 指定は独立し、head 読取時は本文の欠落・更新を検出する。
- query に関係選択と単一関係の対象ページングを追加。入口・経由先を型付きで返し、twohop の各対象に全経由先を含め、次ページがある場合は `next_offset` を返す。
- query の表示条件（`--hide-path` / `--hide-tag`）と twohop の経由先選択（`--via*` / `--exclude-via*`）を独立させ、設定の無効化も別々に指定可能にした。query の head は返却 note、snippet は各関係の根拠となる実リンク出現を返す。

### 変更

- query の JSON を `entry`、選択した `backlinks` / `outgoing` / `2hoplink` 配列、`page` に変更。twohop は対象ごとの `relation` と `hidden_relation` を持ち、選択済みの空配列と未選択欄の省略を区別する。outgoing には索引済み親タグも含む。
- query の `--fields` / `--max-backlinks` / `--max-twohop` / `--max-via-per-target` / `--exclude` / `--exclude-tag` / `--no-exclude` を削除。既定は全対象・全経由先を返す。旧 config `exclude` は `query.via.exclude` キー不在時だけ経由先除外へ fallback し、search の挙動は維持する。

### 修正

- Markdown destination の backslash escape・HTML entity・percent escape を参照定義も含めて一貫して復号し、convert / move の書き換えで符号化されたファイル名区切りと fragment の意味を保持する。
- Markdown 表内の wikilink alias separator の escape と原文位置を保持。URL / email autolink や inline HTML で始まる表にも対応する。索引済み raw link の完全一致 resolve は source snapshot を使い、同じ原文の出現が異なる宛先・fragment を指す場合は曖昧として拒否する。
- escaped backtick 後のリンクを解析と書き換えで一貫して扱い、実際の inline code span 内のリンクは引き続き保護する。
- convert / move で wikilink alias や Markdown 表示文の内側を独立した Markdown link として書き換えないよう修正。表内の安全でない自己リンクなど、wikilink で意味を保持できないリンクは convert 時に原文を保持する。
- quoted frontmatter では backtick を含む wikilink の必須書き換えを許可。末尾の閉じ角括弧で参照先の意味が変わる書き換えは、file / index の変更前に拒否する。

### 性能

- twohop の経由先選択を backlinks 展開前に適用し、query のページ候補の保持量を制限。全経由先の関係展開は選択されたページ対象だけに行う。
- 同一 query の snippet 間で本文を共有し、抜粋行をコピーして返却結果が本文全体の buffer を保持しないようにした。
- SQL で printable ASCII の不一致 basename を事前除外し、Unicode / NFD と既存の解決規則を維持。ASCII が多い索引で allocation を削減する一方、Unicode が多い索引では走査コストが増える場合がある。

### 文書

- 要件・開発手順を整理し、README 両版と agent skill 例を更新。versioning と GitHub Release 公開を別手順にした。
- 実行時依存と Go の通知を `THIRD-PARTY-NOTICES.txt` に追加し、バイナリ配布時に `LICENSE` と同梱する手順を整備。

### アップグレード

- 既存 Vault はアップグレード後に `mdhop build` を実行すること。表文脈と index 解釈 version を保存するため、旧 index は再生成まで拒否される。
- query 呼出側を削除 flags と新出力に合わせて更新すること。関連 note の選択は `--relations`、入口の属性・head は `inspect`、ページングは単一関係の `--limit` / `--offset` を使う。[v0.21.0 への移行](README.ja.md#v0210-への移行)を参照。

## [v0.20.0] - 2026-10-04

### 追加

- Markdown 参照リンクの完全形・省略形と image 参照を索引化。同一文書内の定義から解決したリンクを outgoing、backlinks、2-hop、reachable、graph に反映し、未作成の参照先は phantom として扱う。`resolve --from ... --link ...` は索引内の使用箇所から解決する。

### 修正

- `convert` で Markdown の自己リンクに含まれる釣り合った括弧を保持し、往復変換でも fragment を壊さないよう修正。
- `move` 失敗時に書き換えたファイルの内容・permission とともに元の mtime を復元し、rollback 自体が再試行時の stale 判定を招かないよう修正。

### 変更

- head の返却行をノート全文の buffer から切り離し、大きなノートを複数検索したときのメモリ保持量を削減。
- `add`・`move` で、索引済み参照リンクの定義先が変わるか曖昧になる操作をファイル・index の変更前に拒否。参照定義は自動で書き換えない。

### アップグレード

- 既存 Vault はアップグレード後に `mdhop build` を実行すること。参照先を保存するため index schema が変わり、旧 index は再生成まで読み取り・更新できない。

## [v0.19.6] - 2026-10-02

### 変更

- 重複したテストと CLI 出力 capture の構成を整理し、異なる振る舞いの検証を維持。CLI の挙動は変更なし。

### 文書

- 位置引数、snippet のエラー、frontmatter link、書き込み時の安全性など、v0.19 の修正に合わせてコマンドヘルプ・仕様・要件・内部コマンドマップを更新。

## [v0.19.5] - 2026-10-02

### 修正

- 同じ行の wikilink と後続の Markdown link の間にある tag を保持し、tag・phantom 起点の 2-hop targets にも tag 除外を適用。
- `--where` 式の最初の演算子を条件として解釈し、値に `=` や `!=` が含まれても検索できるよう修正。LIKE pattern の末尾空白も保持。
- `meta-validate` で不正な frontmatter list 値を個別に報告し、現在のファイル行数を超える snippet 位置は error を返すよう修正。長い小数の数値 sort・比較も修正。number の保存用 sort 形式が変わったため、既存 Vault の index はアップグレード後に `mdhop build` で再生成する必要がある。
- `meta.types: null` の既存 `mdhop.yaml` に preset 型を保存できるよう修正。余剰位置引数を拒否し、`init-meta` の stdout YAML 出力失敗を error として返すよう修正。

### 文書

- `simplify` は引用符付き frontmatter wikilink を書き換え、raw `frontmatter_path` 値と tag は変更しないことを明記。

## [v0.19.4] - 2026-10-01

### 修正

- 複数 backtick で囲んだ inline code 内の link・tag を無視し、Unicode path link を build と後続の lookup で一貫して解決。
- `add`・`move` で、basename が同じだけの別 path link を無関係な phantom から昇格させないよう修正。
- note 移動時に前後空白を含む相対 Markdown link、大小文字が異なる相対参照先、大小文字だけの basename 衝突がある既存参照を保持。
- `disambiguate --scan` と link 変換時の asset link を保持。scan で dotted note basename を認識し、括弧を含む note link の変換後も参照先を保持。
- template move 完了時の text・JSON 出力に、実際の移動先を表示。

## [v0.19.3] - 2026-10-01

### 修正

- 並行 build の一時 DB と `init-meta --write` の一時設定ファイルを実行ごとに分離し、実行間の干渉と既存 `.tmp` ファイルの変更を防止。
- Vault 外を指す `add` path、外部 symlink 経由の Markdown 書き込み、Vault 外への move、未登録 asset を上書きする directory move を拒否。
- 正規化済み Unicode path に対応する実ファイルを content query・診断で参照し、NFD 名のファイルの delete に実 disk path を使用。
- `set` による flow style frontmatter の他キーの消失を防ぎ、引用符が必要な YAML key と隣接する comment・空行を保持。
- link 書き換え後の frontmatter metadata・index を更新し、disambiguate 後の phantom edge を実在する参照先に接続。再 build なしで結果が一致するよう修正。

## [v0.19.2] - 2026-10-01

### 変更

- 重複した SQL・formatter テストを整理し、内部の node upsert と stale check の共通処理を集約。CLI の挙動は変更なし。
- CLI テストの stdout・stderr capture を並行して読み、大量の出力による停止を防止。CLI の挙動は変更なし。

## [v0.19.1] - 2026-09-24

### 修正

- `set`・rewrite・move で、書き込みに失敗した file 自体も rollback 時の復元対象に含めるよう修正。
- `add` の曖昧性 error で、衝突する basename を特定できるよう修正。
- content query で、file の不存在とその他の filesystem stat error を区別するよう修正。
- `delete --rm` で、親 path が symlink を経由して Vault 外へ到達する場合の削除を防止。

### 変更

- 最低 Go version を 1.22 から 1.27.1 に引き上げ。

### ドキュメント

- requirements と command overview に、`move` における source-relative link 保持の例外を明記。

## [v0.19.0] - 2026-09-23

### 追加

- `set --list <json-array>` を追加。index を更新しながら frontmatter key を文字列リスト全体で置き換え、順序・重複・空文字列・空リストを保持する。

## [v0.18.0] - 2026-09-21

### 追加

- Vault や index を変更せず、未登録・変更済み・削除済みの note と asset の path を一覧する `status` を追加。
- 指定した frontmatter key の下で記録された link だけに、直接 backlinks / outgoing を絞り込む `query --link-key` を追加。
- `meta-check` と `meta-validate` の診断に 1 始まりの位置情報を追加し、指摘箇所を直接開けるようにした。

### 修正

- HTTP 以外の外部 URI を内部 link として index 化しないよう修正。
- code fence の marker と長さを正しく扱い、内部の link・tag・heading を解析しないよう修正。
- text / DOT 出力の書き込み失敗時に、CLI が非 0 で終了するよう修正。
- build から除外されている既存ファイルも `meta-check` が解決できるよう修正。
- build の一時 DB cleanup 失敗時に処理を続行せず、既存 index を維持するよう修正。

### 変更

- build・query・move・出力の内部経路をリファクタリングし、対象を絞った回帰テストを安定化。CLI 契約の変更は意図していない。

### ドキュメント

- `resolve` の asset 出力契約を整合させ、現行コマンドのドキュメントと test plan を更新。

## [v0.17.1] - 2026-09-14

### 追加

- `meta-check --kind auto` を追加。同じ frontmatter key に混在する path と wikilink を値ごとに判定し、一度に検証できるようにした。URL と空値は従来どおり許可する。

### 変更

- frontmatter の wikilink 抽出を Obsidian の property link に合わせた。引用符付き YAML scalar / list item 内の wikilink だけを index 化し、bare 値と block scalar 内の値は frontmatter link edge、phantom node、書き換え対象を生成しない。

### 修正

- frontmatter の全書き換え候補を、ファイル書き込み・DB 更新・path 移動より前に検証するよう修正。YAML の decode 結果と source の対応を証明できない場合は部分変更を行わず失敗し、dry-run も実行時と同じ検証結果を返す。
- ディレクトリ指定の `delete --rm` で未登録 asset の削除や空ディレクトリの cleanup に予期しない失敗が起きた場合、部分完了を成功として報告せずエラーにするよう修正。通常のファイル不在と、空でないディレクトリの扱いは維持する。

### ドキュメント

- 現行 CLI 挙動に合わせてコマンド仕様、test-plan、example agent skill を同期し、詳細なコマンド使用法を `mdhop <command> --help` に集約した。

## [v0.16.6] - 2026-07-26

### 変更

- コマンドのエラー出力を `error: <サブコマンド>: <メッセージ>` の形式に統一。個別のメッセージ側はコマンド名のプレフィックスを持たず、サブコマンド名の付与を 1 箇所に集約。エラー文言は変わるが、exit code と正常時の出力は変更なし。
- `resolve` と `query` に残っていた同義の生文字列エラーを、対応する sentinel error に揃えた。
- `init-meta --write`、`meta-check` の vault escape、diagnose formatter 出力の回帰テストを拡充し、move テストを責務別に分割。CLI の挙動は変更なし。
- link type の SQL filter、resolve の出力 field 定数、formatter の正規化を整理。CLI の挙動は変更なし。

### ドキュメント

- コンセプト資料・要件定義の `diagnose` 記述を修正。パース失敗も除外数も報告しないこと、opt-in の anchor 切れ検出が未記載だったことを実装に合わせた。
- core / mutate を分ける分類軸（Vault の Markdown ノートを書き換えるか）を明記。
- rules 側に残っていた旧語 `reconcile` / `canonicalize` を `disambiguate` / `simplify` へ更新完了。
- 当時のコマンド仕様書を正本とし、CLI ヘルプはその要約である位置づけを明記。

## [v0.16.3] - 2026-07-12

### 変更

- 内部の保守性を対象を絞ったリファクタリングで改善し、回帰契約を強化。CLI の挙動は変更なし。

## [v0.16.2] - 2026-07-12

### 修正

- rewrite と `set` 操作におけるロールバック復元と失敗報告を改善。
- ラップされたテンプレートの source lookup エラーを修正。

## [v0.16.1] - 2026-07-05

### 修正

- macOS の GitHub Actions runner を `macos-15` に固定し、`macos-latest` の移行により発生していた release CI の失敗を修正。CLI の挙動は変更なし。

## [v0.16.0] - 2026-07-05

### 変更

- `query` と `search` の複数 `--where` は、同じ metadata key に対するものを含め、常に AND で結合するよう変更。
- 明示的な OR には 1 つの `--where` 式の中で `||` を使用。既存の `!=` による除外挙動は維持。
- 新しい filter ルールに合わせて、コマンドヘルプ、仕様、要件、SQL 生成ドキュメント、回帰テストを更新。

旧来の暗黙的な同一 key の OR 挙動、たとえば `--where "status=active" --where "status=review"` に依存していた場合は破壊的変更です。

## [v0.15.0] - 2026-07-05

### 追加

- 相対日付による frontmatter 書き込みと frontmatter block の自動作成に対応する `set --date` を追加。
- `--where` filter に `||` 式を追加。
- `move --to-template` の挙動を完成させ、dry-run 計画、directory mode、日付部分の抽出、fallback、placeholder path 検証に対応。

### 変更

- 明示した `meta-validate --require` は、その実行に限り `meta.profiles` を上書きするよう変更。
- shared mover 経路、rollback failure の報告、幅広い回帰テストにより move 実行の安全性を改善。
- link resolution、resolve map 登録、utility 境界、出力 field 定数を整理。

## [v0.14.0] - 2026-07-04

### 追加

- `move` に destination template を追加し、ファイルと directory の移動先を template で指定できるようにした。

### 修正

- 単一ファイルの move を shared mover 経由に統一し、rollback failure の報告を改善。

## [v0.13.0] - 2026-07-04

### 追加

- index を更新しながら frontmatter の単一 key を安全に書き換える `set` を追加。
- path-scoped な `meta-validate` require profile を追加。
- `search` に sampling、count-only 出力、`coalesce(key1, key2, ...)` filter を追加。

### 変更

- query のデフォルト上限を core 定数へ集約。
- 各コマンドの `--help` に field、挙動メモ、使用例を追加。
- 正確なコマンド詳細を `mdhop <command> --help` に寄せ、example agent skill を簡素化。

## [v0.12.1] - 2026-06-24

### 修正

- Linux における NFD/NFC filename の Unicode 正規化済み path 処理を修正。
- 移動した相対 link が末尾 `/` 付きで書き換えられる問題を修正。

## [v0.12.0] - 2026-06-13

### 追加

- source note を選択する `repair --path` と `--exclude` filter を追加。

### 変更

- filesystem 間で path resolution を一貫させるため、index 内の path を NFC に正規化。
- `meta-check` が directory path を受け付けるよう変更。

## [v0.11.0] - 2026-06-11

### 追加

- `today-90d` などの相対日付を `--where` 比較で利用可能にした。
- `search` の計算フィールドと `meta.<key>` の出力選択を追加。
- `diagnose` に heading anchor 検査を追加。
- frontmatter の path と wikilink 参照を検証する `meta-check` を追加。
- frontmatter schema を検査する `meta-validate` を追加。

### 修正

- inline-code heading と stale target に対する anchor 検査を修正。
- 相対日付比較で date 宣言された key を必須にした。

## [v0.10.0] - 2026-06-11

### 追加

- `diagnose` に source note 用の `--path` と `--exclude` filter を追加。
- `query` に結果 path 用の `--path` filter を追加。
- `meta.link_keys` により、frontmatter の raw path 値を link edge として index 化できるようにした。
- link の到達性を検査する `reachable` を追加。
- JSON と Graphviz の subgraph を出力する `graph` を追加。

### 修正

- vault path が current directory の場合に asset が収集されない問題を修正。

## [v0.9.0] - 2026-06-10

### 変更

- search と path filter の挙動を厳密化し、glob matching を SQLite GLOB の挙動と整合。
- DB 側の basename resolution を root-priority ルールに統一し、diagnose 内部処理を改善。
- 既存コマンドの CLI テストを拡充し、example skill を更新。

主に保守性と品質を向上させるリリースで、新しい CLI command の追加はありません。

## [v0.8.0] - 2026-05-09

### 追加

- `search` に `--no-tags`、`--no-outgoing`、`--no-incoming` の isolation filter を追加。
- `--where "priority NOT EXISTS"` のような frontmatter `NOT EXISTS` filter を追加。

### 修正

- 既存 note と metadata 欠落時の `search` filter 挙動を厳密化。

## [v0.7.1] - 2026-05-09

### 変更

- プロジェクトの agent workflow で Codex Goals を有効化。

この tag は agent workflow の変更のみで、CLI の挙動は変更していません。

## [v0.7.0] - 2026-05-07

### 追加

- frontmatter wikilink の parse と rewrite を `add`、`update`、`move`、`disambiguate`、`simplify` に追加。
- `claude -p` の stream output を assistant text と tool name として表示。

### 修正

- frontmatter wikilink の scan 時に YAML comment を無視。
- YAML block scalar 内の frontmatter wikilink を保持し、block scalar body をより深い indent の行に限定。
- note の移動時に相対 frontmatter wikilink を正しく rewrite。
- Ctrl+C 時に `runner.sh` を正常停止。

## [v0.6.1] - 2026-05-06

### 変更

- internal type の境界、query と formatter のファイル構成、Go formatting の自動化、agent workflow の検査を改善。

この tag は保守と workflow の変更のみで、記録された CLI 挙動の変更はありません。

## [v0.6.0] - 2026-03-22

### 追加

- frontmatter metadata の保存、metadata type、sort value normalization を追加。
- `query` に `--where` filter と `--fields meta` を追加。
- entry を指定しない Vault 全体の note 検索向けに `search` を追加。
- frontmatter type の scaffold を生成する `init-meta` を追加。
- 同一 key の AND filter 用に `&&` 式を追加。
- 曖昧な link の build error に候補 path を追加。

## [v0.5.0] - 2026-03-18

### 変更

- move、resolve、repair、simplify、database、tag、node update の共通 helper を集約。
- directory move、collateral rewrite、asset resolution、phantom node、frontmatter parse のテストを拡充。
- 公開ドキュメントと agent workflow の構成を整理。

主に内部 architecture と保守性のリリースで、新しい CLI command の追加はありません。

## [v0.4.0] - 2026-02-26

### 追加

- wikilink と Markdown link の形式を変換する `convert` を追加。
- 冗長な path link を basename 形式へ短縮する `simplify` を追加。

### 修正

- `move` と `movedir` を妨げる外部 rewrite stale check を削除。

## [v0.3.0] - 2026-02-26

### 追加

- Markdown 以外の asset を index 化・管理できるようにし、asset link、resolution、update、move、delete、query、stats に対応。

## [v0.2.0] - 2026-02-25

### 追加

- 壊れた path link と Vault 外を指す link を修復する `repair` を追加。

## [v0.1.0] - 2026-02-23

### 追加

- Markdown link indexer と SQLite-backed CLI の初回公開リリース。
- `build`、`add`、`update`、`delete`、`move`、`disambiguate`、`resolve`、`query`、`stats`、`diagnose` を追加。
- basename が曖昧な場合の root-priority を含む厳密な link resolution と、自動 disambiguation に対応。
- Obsidian 互換 tag、Unicode 対応、JSON/text 出力、Vault 設定、index 除外 path、`delete --rm` による任意の disk file 削除に対応。
- directory move、directory delete、collateral link rewrite、Coding Agent 向け example skill を追加。
