# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.28.0

版の注記：索引の作り直しが要る失敗は終了コード 3 で終わるようになった（以前は 1）。

終了コードを足すと利用者に見える契約が変わるので minor にした。v0.27.2 を出してから着手する（2026-12-04）。

- [x] 索引の作り直しが要る失敗を、専用の終了コード 3 で返す
  - 目的: Markhop は、索引を読むコマンド（query、inspect、mentions、resolve など）が索引の作り直しを求めたかを、stderr の文言 `requires rebuild: run 'mdhop build' first` で見分けている。今はどの失敗も終了コード 1 で、文言が変わると Markhop は「索引が未作成」ではなく一般のエラーとして表示してしまう（2026-12-04 の Markhop からの依頼）。
  - 完了条件: 索引を読むコマンドが、`mdhop build` を実行すれば解決する状態で失敗したとき、終了コード 3 で終わる。少なくとも `checkIndex` の索引の解釈の版（`PRAGMA user_version`）の不一致と、表の構成の不一致（`index schema requires rebuild`）が対象。索引ファイルがない場合（`ErrIndexNotFound`）も 3 にする（`mdhop build` で解決するため）。SQLITE_BUSY など作り直しで解決しない失敗は、今までどおり 3 以外。stderr の文言は変えない。終了コードの意味を help と README（英日）の契約に書き、各対象コマンドの代表と、3 にならない失敗をテストで固定する。
  - 手がかり: `internal/core/db.go:151, 163, 169`、`internal/core/errors.go`、`cmd/mdhop/main.go` の `os.Exit(1)`。
  - 対象外: 中断した書き換えの記録が残っているときに書き込み系コマンドが止まる場合は対象にしない（依頼の範囲外）。
  - 値の選定: 1 は一般のエラー、2 は使い方の誤りの慣習で将来のために空ける、126 以上はシェルの予約、64〜78（sysexits）は Go の CLI でなじみが薄いので、3 にした。

- [x] 終了コード 3 で失敗した索引を、`--full` なしの `mdhop build` で必ず作り直せるようにする
  - 目的: Markhop は索引の作り直しに `--full` なしの `mdhop build` を使う。今は、解釈の版（`PRAGMA user_version`）が合っていて表の構成だけが合わない索引（例: `nodes.mtime_ns` がない）で、索引を読むコマンドは終了コード 3 になるが、通常の build は増分の経路で `no such column` になり終了コード 1 で失敗する。`--full` なら直る。終了コード 3 だけでは `--full` が要るかを Markhop は判断できない（2026-12-04 の Markhop からの依頼）。
  - 完了条件: 終了コード 3 になる索引の状態（索引がない、解釈の版の不一致、表の構成の不一致）のどれでも、`--full` なしの `mdhop build` が成功し、続く索引を読むコマンドが終了コード 0 になるテストが通る。表の構成の不一致では、通常の build が増分の経路に入る前にそれを検出し、全体を作り直す。新しい終了コードは足さない。README（英日）と help の「`mdhop build` か `mdhop build --full`」を、終了コード 3 は通常の `mdhop build` で直ると書き換える。
  - 手がかり: `checkIndex`（`internal/core/db.go`）、`BuildWithRecovery` の増分の経路の選択（`internal/core/build_incremental.go:127`）、解釈の版の不一致で全体を作り直す既存の処理。再現手順は `.tmp/workflow/index-rebuild-exit/changes/rebuild-exit/node-results/evaluator-0.md`（`nodes.mtime_ns` を改名した索引）。
  - 対象外: `SQLITE_BUSY` など、作り直しで解決しない失敗の扱いは変えない。

### 完全でない Vault でも索引を作る

Markhop は mdhop の索引で wikilink・関連ノート・言及を出すので、build が失敗するとそれらが使えない。Markhop は厳密に管理された PKM の Vault だけでなく、開発のフォルダのような完全には build できないフォルダでも使われる。エラーがあっても最低限の索引を作れるようにしたい（2026-12-02 の Markhop のレビューの指摘から）。

- [ ] build を止めるエラーを洗い出し、どれを続行可能にするか決める
  - 目的: Vault の外へのリンク以外にも、1 件のノートの問題で build 全体が止まるエラーがあると、Markhop で索引を使う機能が使えなくなる。
  - 完了条件: build が終了コード 1 で止まるエラーの種類の一覧と、それぞれを続行可能にするか（無視・警告・止める）の決定がある。続行可能にするものはタスクとして起票されている。決定が「続行するモードを足す」なら、既定の挙動を変えるかモードを足すかも決まっている。
  - 未決: 続行した場合の警告を、利用者や Markhop にどう返すか（JSON の形、終了コード）。

- [ ] Vault の外を指す Markdown リンクがあっても build を止めない
  - 目的: Vault 内のノートに `../` などで Vault の外を指す通常の Markdown リンクが 1 つでもあると、build（新規作成も更新も）が `link escapes vault` で終了コード 1 になり、索引全体が作れない。Markhop 本体はこのリンクを元ファイル基準で解決して開けるので、本文では正しいリンクなのに索引だけが止まる。利用者の Vault で実際に止まった記録があり、v0.27.1 の HEAD でも再現した。
  - 完了条件: Vault の外を指すリンクを含む Vault で build が成功し、残りのノートとリンクが索引に入るテストが通る。そのリンクの扱いを CLI の help と README に書く。
  - 未決: そのリンクを無視するか、警告として返すか。索引に何かとして残すか。
  - 手がかり: `ErrLinkEscapesVault`（`internal/core/errors.go:19`）。

### 優先度低

困ってはいないが、残しておく。急がない。

- [ ] 書き込み側の「索引より新しいか」の判定を、読み取り側と同じ基準にそろえる
  - 目的: status・snippet・位置の判定は秒未満の mtime とサイズで比べるが、move・set・リンク書き換えは秒単位の mtime で比べる。build した秒の中でノートを編集してから move すると、move は読み直さずに索引を更新し、`search --fields lines` が次の build まで古い行数を返す。status もこのずれを報告しない。v0.27.1 より前から起きている。
  - 完了条件: 上の手順で、move・set の後の索引が編集後の本文と一致するか、編集を検出して拒否するテストが通る。判定の基準が読み取り側と書き込み側で一つになっている。
  - 未決: 同じ秒の編集で足したリンクも索引に入らないかを確かめる（未確認）。
  - 手がかり: 書き込み側は `move_load.go:259`、`rewrite.go:94`、`set.go:86`。読み取り側は `signatureOf`（`db.go:177`）。再現手順は v0.27.1-19 の Change で確かめた。

- [ ] 本文を読む間に索引の読み取りトランザクションを持ち続けないようにする
  - 目的: `diagnose --fields anchors`、`inspect --include-head`、`search --include-head 1` は本文を読む間も索引の読み取りトランザクションを持つ。その間に同じ索引へ別ノートの `update` を実行すると、コミットを待ち、5 秒を超えると `SQLITE_BUSY`（終了コード 1）で失敗する。再実行すれば済む。
  - 完了条件: 本文の読み取り中に `update` がコミットできるテストが通る。
  - 未決: 大きな実 Vault で、待ちが 5 秒を超えるほどの時間がかかるか。超えないなら見送るか。
  - 手がかり: `diagnose.go:276`、`search.go:305`。

- [ ] meta-check で、ブロックスカラー内の `[[...]]` を未解決の wikilink として報告しない
  - 目的: `related: |-` の中身が `[[Missing]]` の1行で該当ノートがないと、`meta-check --key related --kind auto`（または `wikilink`）が `not_found` を出す。ADR 0023 はブロックスカラー内のリンク表記を対象外としている。
  - 完了条件: 上の例で報告が出ないテストが通る。または、既知の制限として help・README に書く。
  - 未決: 索引を変えて直すか、既知の制限として書くか。
  - 手がかり: `meta_check.go:158`。索引には復号した値だけが入り、引用符付きの値と区別できない。

- [ ] meta-validate で、宣言した型に合わないマッピング・深い配列の値を報告する
  - 目的: `meta.types.priority = 'number'` で、ノートに `priority: {estimate: 3}` があっても違反を出さない。深さ2以上の配列の要素も検査しない。
  - 完了条件: 上の例が違反として報告されるテストが通る。または、既知の制限として help・README に書く。
  - 未決: 索引を変えて直すか、既知の制限として書くか。「meta-check で、ブロックスカラー内の…」と同じく索引に情報を足す話なので、一緒に決める。
  - 手がかり: `meta_validate.go:190`。マッピング値と深い配列の要素は meta 行にならない。

