# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.29.0

Markhop は mdhop の索引で wikilink・関連ノート・言及を出すので、build が失敗するとそれらが使えない。Markhop は厳密に管理された PKM の Vault だけでなく、開発のフォルダのような完全には build できないフォルダでも使われる。エラーがあっても最低限の索引を作れるようにしたい（2026-12-02 の Markhop のレビューの指摘から）。

- [x] build を止めるエラーを洗い出し、どれを続行可能にするか決める
  - 目的: Vault の外へのリンク以外にも、1 件のノートの問題で build 全体が止まるエラーがあると、Markhop で索引を使う機能が使えなくなる。
  - 結論: エラーの一覧と扱い、wikilink のモード（`nearest` / `strict` / `off`）、警告の返し方を決め、[仕様](wikilink-mode.md)にまとめた。以下のタスクとして起票した。

以下のタスクは [wikilink のモードと build のエラー許容](wikilink-mode.md) に従う。上から順に実装する。

- [ ] Vault の外を指すリンクがあっても build・update・add を止めない
  - 目的: Vault 内のノートに `../` などで Vault の外を指すリンクが 1 つでもあると、build（新規作成も更新も）が `link escapes vault` で終了コード 1 になり、索引全体が作れない。Markhop 本体はこのリンクを元ファイル基準で解決して開けるので、本文では正しいリンクなのに索引だけが止まる。利用者の Vault で実際に止まった記録があり、v0.27.1 の HEAD でも再現した。
  - 完了条件: Markdown・wikilink・frontmatter・先頭 `/` の各形で、Vault の外を指すリンクを含む Vault の build・update・add が成功し、そのリンクは索引に何も残さず、警告も出ないテストが通る。差分 build と全量 build で同じ索引になる。`resolve` は `--line` の有無にかかわらず `link not found`（今の `--line` なしは `link escapes vault`）。disambiguate・repair はそのリンクに触れず、meta-check は報告しない（`vault_escape` をなくす）。Vault の外へのリンクの扱いを決めている ADR（0010、0030、0031、0037）は、`docs/information-management.md` の規則に従って新しい ADR に置き換える。help、README、`examples/skills/mdhop/SKILL.md`（repair の案内）を直す。
  - 手がかり: `ErrLinkEscapesVault`（`internal/core/errors.go:20`）、`validateParsedLink`（`link_ambiguity.go:84`）、共通の振り分け（`link_resolver.go:63,71`）。差分 build の記録も依存の計算で同じエラーを返し（`build_incremental.go:311-314`）、リンク数の照合（同 282、304 行）があるので、保存する前にそのリンクを除く必要がある。

- [ ] Vault の外を指すリンクを持つノートを move したとき、そのリンクを動かした後の場所から計算し直す
  - 目的: 上のタスクの後も、そのリンクを持つノートは move できない。今の move は、計算し直した結果が Vault の外になると拒否する（`move_link.go:160-162`）。一方で、参照定義や frontmatter のパスは edge を起点に扱うので、edge がなくなると書き換えも拒否もされず、リンクの意味が変わる（ルートの `A.md` の `../Outside.md` は、`sub/A.md` に動かすと Vault 内の `Outside.md` を指す）。
  - 完了条件: move・ディレクトリの move・template で、動かしたノートの Vault の外へのリンクが、移動後も同じ場所を指すテストが通る。対象は inline の Markdown リンク、wikilink、参照定義（`[x][ref]` と `[ref]: ../Outside.md`）。書き換えられない frontmatter のパスの値（`meta.link_keys` の `../Outside.md`）は、Vault 内のパスと同じく、意味が変わる move を拒否する。
  - 手がかり: `rewriteMovedOutgoingLink`（`move_link.go:31`）は相対リンクを edge がなくても計算し直すが、参照定義を対象外にしている（同 32 行）。参照定義の書き換え（`move_reference.go:20`）と frontmatter のパスの検査（`frontmatter_path_guard.go:30`）は edge を起点にする。

- [ ] 名前だけのリンクの解決に、書いたノートのパスを渡す（挙動は変えない）
  - 目的: `nearest` は書いたノートの場所で行き先が決まるが、今の名前の解決は書いたノートを受け取らない。挙動を変えない整理を先に入れ、既存テストを安全網にする。
  - 完了条件: 名前の解決と差分 build の依存の記録が、書いたノートのパスを扱える。既存のテストが全部通り、出力が変わらない。
  - 手がかり: `resolveBasename`（`link_resolver.go:13`）、`lookupBasename`（`resolve_maps.go:88`）、差分 build の依存 `basename:<名前>`（`build_incremental.go:179-203`）。

- [ ] wikilink のモードを索引に記録し、`nearest` の索引を build と読み取りコマンドで使えるようにする
  - 目的: 名前の候補が複数あっても、近い順で行き先を決めて索引を作れるようにする。
  - 完了条件: `[build] wikilink_mode` と `build --wikilink-mode` で `nearest` / `strict` を選べ、仕様の「モードの決め方」の全組み合わせ（値の有無、DB の有無、モード未記録の古い DB）のテストが通る。モードの変更で全量の作り直しになる。モードの記録は index mutation の後も残る。近い順の規則（辞書順、ルート優先なし、ファイル → サブフォルダの順）と、ファイルの追加・削除の後に差分 build と全量 build が同じ索引になるテストが通る。`strict` の曖昧エラーに `--wikilink-mode nearest` の案内が出る。新しい DB の既定はまだ `strict` のまま。`nearest` の索引への build 以外の書き込みは、書き込みのタスクが済むまで拒否する。
  - 未決: 仕様の「実装時に確かめること」のうち、frontmatter の `link_keys`、モードの記録場所、`build --full`、asset、索引の解釈の版、`migrate`。

- [ ] diagnose に `rule_resolved_links` を足す
  - 目的: 規則で行き先を決めたリンクを、エージェントが一覧で見て、必要なら disambiguate で明示できるようにする。
  - 完了条件: 仕様の「diagnose の `rule_resolved_links`」のとおりに出るテストが通る。`strict` では `root`、`nearest` では `nearest`。help に近い順の規則と直し方の例がある。

- [ ] `nearest` の索引で書き込みコマンドを動かす
  - 目的: add・move などを `nearest` の索引で使えるようにする。
  - 完了条件: 各書き込みコマンドの後の索引が全量 build と一致するテストが通る。move・add は他のノートの名前だけのリンクを自動で書き換えず、拒否もしない。動かしたファイルを指すパスつきのリンクは書き換える。モードのタスクで入れた拒否を外す。要件 `docs/requirements.md:15`・`:18` と ADR 0027 を「`strict` では」の条件つきに直す。
  - 手がかり: 大きければ（update・add・delete・set）、（move 系）、（disambiguate・simplify・convert・repair・meta-check）に分ける。

- [ ] `nearest` で、読めないファイル・ディレクトリ・壊れた symlink などを飛ばして build を続ける
  - 目的: 1 件のファイルの問題で索引全体が作れないのをなくす。
  - 完了条件: 仕様の表の 3〜7 を飛ばして build が成功し、stderr に 1 件 1 行の警告が出て終了コード 0 になるテストが通る。読めるようになった次の build で索引に入る。`strict` では今のまま止まる。飛ばしたファイルがあっても差分 build が「入力が変わった」と誤って失敗しない。help に、飛ばしたファイルが `status --format json` の `untracked` に出ることと、モードと飛ばす扱いの関係を書く。
  - 未決: build 以外にディスクを歩くコマンド（status など）でも、読めないディレクトリで止まらないようにするか。

- [ ] 新しい DB の既定の wikilink のモードを `nearest` にする
  - 目的: 普通の利用者には、おかしなところがあっても動く方がよいため。
  - 完了条件: 設定も DB もない build が `nearest` になり、既存の DB のモードは変わらないテストが通る。要件 `docs/requirements.md:14`、README、help、ADR を直し、CHANGELOG に破壊的変更として書く。

- [ ] 行き先が変わったリンク `retargeted` を build で出す
  - 目的: `nearest` で、ファイルの追加・移動によって行き先が変わったリンクを、エージェントが確かめて disambiguate で戻せるようにする。
  - 完了条件: `build --include-retargeted` が、仕様の「行き先の変化 `retargeted`」のとおりに出し、差分 build と全量 build で同じ結果になるテストが通る。同じ JSON の出力に、飛ばしたファイル `skipped: [{"path","reason"}]` も入る。

- [ ] 通常の move に `--dry-run` を足し、書き換え予定と `retargeted` を出す
  - 目的: move を実行する前に、行き先が変わるリンクを確かめられるようにする。今の `--dry-run` は template 専用で、通常の move に付けるとエラーになる（`cmd/mdhop/move.go:115-117`）。
  - 完了条件: `move --dry-run` がファイルも索引も変えずに、書き換え予定と `retargeted` を出すテストが通る。`strict`・`off` では `retargeted` は空。

- [ ] add に `--dry-run` を足し、`retargeted` を出す
  - 目的: add の前に、行き先が変わるリンクを確かめられるようにする。
  - 完了条件: `add --dry-run` が索引を変えずに、追加・昇格・書き換えの予定と `retargeted` を出すテストが通る。

- [ ] wikilink のモード `off`（`[[ ]]` をただの文字にする）を足す
  - 目的: `[[ ]]` を文字の装飾などに使い、リンクとして扱いたくない利用者向け。
  - 完了条件: 仕様の「off での各コマンド」のとおりに動くテストが通る。読めないファイルは `nearest` と同じく飛ばす。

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

