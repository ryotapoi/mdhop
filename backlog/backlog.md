# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.26.0 形式検証と仕様の整理

形式検証のタスクを先に行い、その結果を踏まえて不具合修正と仕様検討のタスクを決める。

#### 形式検証

- [x] move の本文リンクの書き換えを、パーサーを基準にした fuzz テストで検証する
  - 目的: 書き換えはリンクを行の中の文字列検索で探すが、索引を作るパーサーは `[[` と次の `]]` を組にして探す。基準が2つあるため、入れ子や隣り合ったリンクでずれる。frontmatter の書き換えは書き換えた後に結果を検査する（`rewrite_frontmatter.go:104–119`）が、本文にはない。
  - 守る規則: 書き換えた後のファイルを解析し直すと、書き換えると決めたリンクだけが決めた先と subpath に変わって表示（埋め込みの `!`、wikilink の alias、Markdown のラベル）は変わらず、他のリンクは文字列・種類・行・表示・解決先が変わらない。
  - 完了条件: Go の fuzz テストで規則を検査し、一つのコマンドで再実行できる形で置く。見つかった反例ごとに、修正するか仕様として扱いを決めるタスクを起票する。 結果が仕様検討の既存タスクに関わる場合は、そのタスクの目的・未決の問い・手がかりを結果に合わせて更新する。
  - 手がかり: `internal/core/rewrite.go:159–248,368–411`、`internal/core/move_apply.go:76–87`、`internal/core/parse.go:287–311`、ADR 0037。
  - 結果: [FuzzMoveBodyRewrite](../internal/core/move_body_fuzz_test.go) で規則を検査する。反例は実際の `move` と全量 build で確認し、下の不具合修正と仕様検討に追記した5件で扱う。再実行は [検証スキル](../.agents/skills/verify-formal-move-body/SKILL.md) を参照。

- [x] move・add・disambiguate の後もリンクが同じノートを指すことを、ランダムな vault で検証する
  - 目的: 書き換えるリンクは、同名の数やルート直下にファイルがあるかなど、手で書いた条件で選んでいる。操作の前後でリンクを解決して比べてはいない。全量 build と比べる仕組み（`assertBuildMatchesFull`、`indexSnapshot`）はあるが、決まった場面でしか使っていない。
  - 守る規則: 操作の後に全量 build すると、すべてのリンクが操作前と同じノート（移したノートは新しいパス）を指し、新しい曖昧さエラーが出ない。操作後の索引は、同じディスクの内容から全量 build した索引と一致する。
  - 完了条件: 小さな vault（名前は数個、ディレクトリは2階層程度）と操作の列をランダムに作るテストで規則を検査する。反例ごとに対応のタスクを起票する。 結果が仕様検討の既存タスクに関わる場合は、そのタスクの目的・未決の問い・手がかりを結果に合わせて更新する。
  - 手がかり: `internal/core/move_rewrite.go:42,94–248`、`internal/core/move_apply.go:122`、`internal/core/add.go:235–365`、`internal/core/rewrite_index_test.go:13`、ADR 0004・0025・0027・0028・0037。大文字小文字だけが違う同名ファイルは ADR 0037 で範囲外なので、入力から除く。
  - 結果: [TestRandomMutationLinks](../internal/core/mutation_links_random_test.go) で操作列を検査する。2系統の反例を検出し（最初の生成では 400 seed のうち79件。ラベル構文を広げた後の再現モードでは145件）、下の Markdown ラベル内の wikilink とバッククォート付き fragment の仕様検討に追記した。既定の実行はこの2系統の反例を除外し、再現モードで既知の反例をすべて再現する。再実行は [検証スキル](../.agents/skills/verify-formal-mutation-links/SKILL.md) を参照。

- [x] 増分 build が全量 build と同じ索引を作ることを、ランダムな編集の手順で検証する
  - 目的: 要件は、静止した vault では増分 build が全量 build と意味的に同じ索引を作ると定める。今のテストは10手程度の決まった手順（`TestBuildIncrementalSemanticMatrix`）だけで、ノートとアセットの同名、ルート優先、大文字小文字の違いの組み合わせには届きにくい。
  - 守る規則: 編集・追加・削除・名前変更をどの順で続けても、各手順の後の増分 build は、全量 build と同じ索引と警告を作る。
  - 完了条件: ランダムな手順のテストで、手順ごとに `assertBuildMatchesFull` で規則を検査する。反例ごとに対応のタスクを起票する。 結果が仕様検討の既存タスクに関わる場合は、そのタスクの目的・未決の問い・手がかりを結果に合わせて更新する。
  - 手がかり: `internal/core/build_incremental.go:192–209,383–652,725–780`、ADR 0038。同じ mtime・size の編集とファイルシステムの時刻分解能未満の同サイズ変更は保証外なので、手順ごとに更新時刻を1秒進める。
  - 結果: [TestRandomIncrementalBuild](../internal/core/build_incremental_random_test.go) で400 seed、各16手を検査した。索引・警告の差も、曖昧なリンクの拒否の不一致も見つからなかった。再実行は [検証スキル](../.agents/skills/verify-formal-incremental-build/SKILL.md) を参照。

- [x] mutation の途中での中断と、実行中の外部からの編集を TLA+ で検証する
  - 守る規則
    1. 中断を次の build・mutation で検知して知らせる。中断後の build は [ADR 0038](../decisions/0038-incremental-build-and-location-policy.md#自動差分-build) の保証範囲（同一 mtime・size の編集・復元と、ファイルシステムの時刻分解能以下の同サイズ変更を除く）で、残ったディスクを正として全量 build と同じ索引を作る。全量 build が曖昧さで拒否する場合は同様に拒否する。phantom 化は通知があれば許す。自動再開・自動巻き戻しは求めず、元に戻す場合は利用者が Git を使う。
    2. 書き込み・エラー時の巻き戻し直前に本文を読み直し、内容が変わっていれば上書きせず中止する。再読から書き込み開始までの短い間は保証外。部分更新後に中止した場合は規則1で通知する。
    3. コミット時点の保存済み本文に予定した置換が一件でもなければ、その mutation の索引更新を一件もコミットせず、エラーにする。候補作成時に見つからない場合は引き続き書き込み前に拒否する。
  - 現行モデルと使い捨て vault で、通知漏れ、書き込み・巻き戻しによる外部編集の消失、候補作成時とコミット時の置換漏れの計6件を確認した。現行モデルの全3,095状態で、中断後の通常 build と全量 build の一致を確認した。
  - 修正後モデルの全2,053状態で違反はなかった。故障注入13件で違反を検出し、到達確認14件を満たした。TLC の全検査は23秒だった。モデル、再実行手順、検査の範囲は [検証スキル](../.agents/skills/verify-formal-mutation-interruption/SKILL.md) を参照。

- [ ] build・mutation・読み取りが同じ索引を並行して使う場合を TLA+ で検証する
  - 目的: build は索引をコピーして更新し、検証してから rename で差し替える。mutation は索引をその場で更新する。build のコピーから差し替えまでの間に mutation がコミットすると、その更新が黙って失われると推測される（未再現）。ファイルを変えない mutation（update、`--rm` なしの delete）では失われたことにも気付けない。接続は1本に制限され、busy_timeout は設定していない。ADR 0038 は同時の書き込みを未サポートとするが、読み取りと書き込みの並行は決めていない。
  - 未決の問い: build の差し替えが、コミット済みの mutation を黙って捨てないことを保証するか。1回のコマンドの読み取りが同じ時点の索引を読むことを保証するか（下の仕様検討「1回のコマンドの中で、索引の一貫性をどこまで保証するか決める」と同じ問い）。
  - 完了条件: 守る規則を決め、build・mutation・読み取りの3つの主体の TLA+ のモデルで検査する。反例ごとに対応のタスクを起票する。 結果が仕様検討の既存タスクに関わる場合は、そのタスクの目的・未決の問い・手がかりを結果に合わせて更新する。
  - 手がかり: `internal/core/build_incremental.go:421–436,581–592`、`internal/core/db.go:98`、`internal/core/mentions.go:126–134,244–275,305–345`、ADR 0038。既存のテストは `TestBuildConcurrentSnapshots`、`TestBuildIncrementalReaderGenerations` で、mutation と build の並行は扱っていない。

#### 不具合修正

- [ ] wikilink 内に見える別のリンク文字列を移動時に書き換えない
  - 目的: `[[A|[[old]] and [[old]]` から `old.md` を移すと、パーサーが `A.md` へのリンクの表示として扱う最初の `[[old]]` まで書き換わり、索引には変更前の表示が残る。
  - 完了条件: 独立した2つ目の `[[old]]` だけを更新し、1つ目のリンクは本文と索引の双方で維持する。
  - 手がかり: `bodyLinkSpans` と `wikiLinkSpans` の範囲の選び方を比較する。

- [ ] 移動時に wikilink の表示にあるインラインコードを消さない
  - 目的: ``[[old|`code`]] and ![[old|`x`]]`` から `old.md` を移すと、本文が `[[new/Renamed|      ]] and ![[new/Renamed|   ]]` になり、表示のコードが空白に置き換わって失われる。索引の `raw_link` はコードを空白にした形で保存され、書き換えはその値から新しいリンクを組み立てる。
  - 完了条件: 移動後の本文で表示のコードが原文のまま残り、操作直後と全量 build 後の索引が一致する。
  - 手がかり: `wikiLinkSpans` はコードを空白にした行から `raw_link` を取る。`rewriteRawLink` は `raw_link` から新しいリンクを組み立て、`bodyLinkSpans` はコードを空白にした行で一致を探す。

- [ ] 書き換える予定のリンクが本文に見つからないとき、成功として扱わない
  - move・add・disambiguate は、索引の `raw_link` を予定の行で探す。見つからなくても `rewritten` に出し、索引だけを更新できてしまう。宛先が移動していれば、全量 build で本文のリンクが phantom を指す。下の Markdown リンクの仕様検討と、外部保存で行がずれる場合で再現した。
  - 置換後でも、エディタが古いリンク入りの本文を再保存すると、コミット時点の本文と索引が食い違うことを再現した。
  - 完了条件は、候補作成時に一件でも置換できなければファイルと索引を変えず、ファイル・行・見つからなかったリンクを示してエラーにすること。保存済み本文でコミット時に一件でも予定した置換が確認できなければ、索引更新を一件もコミットせずエラーにする。両方の再現経路をテストする。
  - 手がかりは `internal/core/rewrite.go` の `prepareFileRewrites`・`rewriteContentCandidate`・`replaceBodyLinks` と `internal/core/move_apply.go` の `updateExternalEdgesAndMtimes`。`checkRewriteSourcesFresh` は秒単位の mtime だけを索引と比較する。

- [ ] mutation が途中で止まったことを次の build・mutation で知らせる
  - 外部ノートを書き換えた後、rename の前に move を終了すると、次の build は中断を知らせず phantom を登録する。別の再現では、続けて move を実行しても中断が知らされない。
  - 完了条件は、強制終了や外部編集との競合で書き込みが部分的に残った場合、次の build・mutation が中断を知らせること。通知を伴う phantom の登録は許す。作業記録と通知の方式は実装時に決める。
  - 手がかりは `internal/core/move_dir.go:93–171,277–283` と [再現用テスト](../specs/mutation-interruption/testdata/replay_test.go) の `notification`・`next-mutation`。

- [ ] mutation の書き込み前に本文の外部編集を検知する
  - mdhop が候補を作るために本文を読んだ後、エディタが段落を追記して保存すると、mdhop の上書きで追記が消える。
  - 完了条件は、書き込み直前に本文を読み直し、候補作成時に読んだ本文と違えば上書きせずエラーにすること。mtime だけの変化でこの内容確認を失敗させない。再読直後の短い競合窓は保証外とし、既に部分更新が残っていれば次の build・mutation で通知する。
  - 手がかりは `internal/core/rewrite.go:342–363,447–464`、`internal/core/move_apply.go:55–69`、ADR 0012 と [再現用テスト](../specs/mutation-interruption/testdata/replay_test.go) の `write-overwrites`。

- [ ] mutation の巻き戻し前に本文の外部編集を検知する
  - mdhop が書き換えた後、エディタが追記して保存し、その後の索引更新でエラーが出ると、古い本文の復元で追記が消える。
  - 完了条件は、本文復元の直前に読み直し、mdhop が書いた本文と違えば上書きせず中止し、エラーにすること。再読直後の短い競合窓は保証外とし、部分更新は次の build・mutation で通知する。
  - 手がかりは `internal/core/rewrite.go:257–287,425–445`、`internal/core/move_dir.go:118–139` と [再現用テスト](../specs/mutation-interruption/testdata/replay_test.go) の `rollback-overwrites`。

#### 仕様検討

- [ ] 書き換え対象の wikilink を表示に含む Markdown リンクの扱いを決める
  - 目的: `[see [[old]]](Kept.md)` から `old.md` を移すと、内側のリンクとともに外側の表示が変わり、外側の `raw_link` は全量 build まで古いままになる。fuzz でも、外側が未解決の `[0[[old]]](0)` と `[0[[old]]](0)0` で同じ不整合を検出した。参照リンク `[see [[old]]][r]`（`[r]: Kept.md`）でも外側の `raw_link` が全量 build まで古いまま残る。add の自動曖昧性解消と disambiguate でも外側の索引が古くなる。古い `raw_link` が残ったまま外側の宛先を move すると、move は書き換えたと報告するが本文は変わらず、全量 build で外側のリンクが phantom を指す。
  - 追加の再現手順: `one/A.md` と `B.md` を作り、`Source.md` に `[see [[A]]](B.md)` を置いて全量 build する。`two/A.md` を作って `add --file two/A.md` するか、追加を行わず `disambiguate --name A --target one/A.md` すると、内側は `[[one/A]]` になり、外側は全量 build まで `[see [[A]]](B.md)` のまま索引に残る。seed 29（add）・305（disambiguate）でも再現する。その後に `move --from B.md --to sub/B.md` すると、`rewritten` に `[see [[A]]](/sub/B.md)` が出るが本文は `[see [[one/A]]](B.md)` のままで、全量 build で外側のリンクが phantom の `B` を指す。
  - 未決の問い: 内側のリンクを書き換えられるよう外側の表示変更と索引更新を許すか、表示を維持するため操作を拒否するか。
  - 完了条件: 選んだ扱いを規則にし、move・add・disambiguate が成功する場合は操作直後と全量 build 後の内側・外側のリンクを一致させる。
  - 手がかり: `replaceBodyLinks` の Markdown ラベル合成は外側も書き換え対象のときに実行される。move・add・disambiguate が使う `updateExternalEdgesAndMtimes` は書き換え対象の edge を更新する。

- [ ] バッククォートを直書きした Markdown fragment の移動時の扱いを決める
  - 目的: ``[t](old.md#`0`)`` の subpath は移動前の索引で `#`。移動で `#%600%60` と書かれ、索引上は `#` のまま残るが、全量 build をするとバッククォートを含む値に変わる。
  - 追加の再現手順: `one/A.md` に ``[shown](../B.md#`Heading`)`` を置き、`B.md` を作って全量 build する。`one/A.md` を `deep/A.md` に移すと `../B.md#%60Heading%60` になり、操作直後から subpath が `#` からバッククォートを含む値に変わる。全量 build 後もその値になる。
  - 未決の問い: 解析済み fragment を保持するか、直書きのバッククォートを parser がどう解釈するかを見直すか。
  - 完了条件: 扱いを決め、成功する移動では操作直後と全量 build 後の subpath を決めた解釈に揃える。
  - 手がかり: `parseBodyMarkdown` はマスク済みの宛先、`rewriteRawLink` と `parseRelativeLink` は原文の宛先を使う。ADR 0037 は fragment と URL decode の意味を維持する。

- [ ] basename が空の `.md` を移動先として受け付けるか決める
  - 目的: `move` は `.md` への移動に成功するが、`[[old]]` は `[[]]` になり、全量 build でリンクが消える。Markdown は `[move](./old.md)` が `[move](/.md)`、fuzz 入力の `[](old )` が `[](/)` になり、全量 build でどちらも未解決になる。
  - 未決の問い: `.md` への移動を変更前に拒否するか、移動後にも同じノートを指す表記と解決規則を用意するか。
  - 完了条件: 両書式で、拒否ならファイルと索引が不変、成功なら全量 build 後も移動先を指すことを確認する。
  - 手がかり: `validateMoveOptions`、`buildRewritePath`、`normalizeBasename` と `resolveLinkWithBackend` の空の名前の扱いを確認する。

- [ ] `#a//b` のように空の階層を含むタグの扱いを決める
  - 目的: mdhop は空の階層を詰めて `#a/b` として索引するが、Obsidian は `#a//b` を `#a/b` とは別の、名前が空の階層を含むタグ（`a` → 空 → `b`）として扱う（2026-11-26 にタグ一覧で確認）。詰める処理は Obsidian 互換のタグパーサー（21c68a5）で入ったが、テストも ADR もない。この結果、`--include-location` で `#a//b` の位置が見つからない、または同じ行の別のタグの位置を返す。
  - 完了条件: Obsidian に合わせるか、別の規則に整理し直すかを決める。
  - 未決の問い: 名前が空の階層を mdhop でどう表すか。タグの `raw_link` が原文でなく生成したタグ名であること（ADR 0035）も合わせて見直すか。
  - 手がかり: `internal/core/parse.go:413–420`、`internal/core/query_location.go:193–211`。全体の見直しのときに扱う。どちらに決めても再 build が要る。

- [ ] リンク位置を返してよい「索引とファイルが一致している」状態を決める
  - 目的: `--include-location` は、索引の秒単位の更新時刻と今のファイルを比べて、変わっていなければ位置を返す。同じ秒の中でリンク先を書き換えると気付かず、古いリンク先の結果に今の位置を付ける（例: `[ref]: E.md` を同じ秒に `[ref]: F.md` へ変えると、E への backlink に `[ref]` の位置を返す）。build はファイルごとにナノ秒の更新時刻とサイズを記録しているが、update・add・move・delete の後は次の build まで使えない。秒単位の比較は以前からの抜粋（`--include-snippet`）の判定と同じ規則。また入れ子のリンクを書き換えると、`move` 自体がファイルと索引の更新時刻を揃えても外側の `raw_link` が古いままのことがある。実際の backlink では古い `raw_link` が返り、位置が省略された。
  - 完了条件: 位置を返す条件を決める。mutation コマンドの後に位置がどこまで出るかも含める。
  - 未決の問い: 外部編集の検知に加え、mutation が書いた本文と索引のリンク出現が一致していることを、位置を返す前提としてどこで確かめるか。
  - 手がかり: `readLocationFile` は更新時刻を、`locationFile.findSpan` は本文上の出現を確認する。`updateExternalEdgesAndMtimes` は書き換え対象の edge と更新時刻を更新する。増分 build の比較は `internal/core/build_incremental.go:17–22,308–319`、編集検知の保証は ADR 0038。

- [ ] 行をまたぐインラインコードをどう解釈するか決める
  - 目的: CommonMark では、段落の中のインラインコードは改行をまたげる。mdhop の共有パーサーは1行単位で判定するため、mentions がコードの中の名前を言及として返し、閉じた後ろの言及を落とすことがある。索引の作成も同じ判定を使う。
  - 完了条件: 行をまたぐインラインコードを除くか、1行だけ扱うと明記するかを決める。
  - 手がかり: `internal/core/parse.go:84–155,198–241`。共有パーサーを変える場合は再 build が要る。

- [ ] frontmatter の同じ行に複数のリンクがあるときの `raw_link` を決める
  - 目的: `related: ["./E.md", "[[E]]"]` の backlink で、`raw_link` は左の `./E.md` でなく右の `[[E]]` になる。索引が wikilink をパスより先に登録するため。ヘルプは同じ行の中では左端のリンクを選ぶと書いている。
  - 完了条件: 左端を優先するか、索引の順になると明記するかを決める。左端を優先する場合は、YAML の値と位置の対応付けが要る。
  - 手がかり: `internal/core/parse.go:192–195`、`internal/core/parse_frontmatter.go:65–96,207–244`、`internal/core/query_location.go:35–43,86–94`。

- [ ] 仕様の整理の後に、位置付き query の性能を改善する
  - 目的: 位置取得の処理には、出力を変えずに減らせる処理が残っている。
    - 2-hop で、同じ段落の解析を経由ノートの数だけ繰り返す（1つの段落に経由ノート 2,048 件で 0.97 秒、位置なしで 0.017 秒）。
    - 2-hop の組ごとに SQL を1回発行する（対象 100 件 × 経由ノート 33 件で 3,300 回、CLI 全体の中央値が 15.4 ms から 83.7 ms）。
    - 位置・抜粋・冒頭を同時に指定すると、同じ本文を別々に読んで保持する（400 ノートでピーク RSS が位置だけ 244.0 MiB、3つすべて 369.6 MiB）。
  - 対応: improve-performance を使って計測・比較する。
  - 完了条件: 出力が変わらず、同じ例で時間とメモリが下がる。
  - 手がかり: `internal/core/query_preview.go:20–92`、`internal/core/query_location.go:35–60,153–185`、`internal/core/query_content.go:53–73,116–128`。

- [ ] 1回のコマンドの中で、索引の一貫性をどこまで保証するか決める
  - 目的: mentions は1回の実行の中で、索引に何度か別々に問い合わせる（リンク済みのノート、`--where` の絞り込み、並べ替えの値）。その間に別のプロセスの update が書き込むと、問い合わせごとに更新前と更新後の値が混ざり、条件に合わないノートが結果に入りうる（同じ接続で2つの問い合わせの間に update を挟んで再現）。読み取りにトランザクションを使っている箇所はなく、query と search も同じ。ADR 0038 は build と update の同時書き込みを未サポートとするが、読み取りと書き込みの並行は決めていない。
  - 完了条件: 読み取りを1つのトランザクションにまとめて同じ時点の索引を読むか、呼び出す側に直列化を求めて明記するかを決める。
  - 未決の問い: 読み取りのトランザクション中は、今の SQLite の設定では update の書き込み確定が待たされるか失敗する。それを受け入れるか、設定を変えるか。
  - 手がかり: `internal/core/mentions.go:126–134,244–275,305–345`、`internal/core/update.go:132–164`。
