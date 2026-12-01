# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.26.0 形式検証と仕様の整理

形式検証の結果を踏まえ、不具合修正、仕様の変更、性能改善、全体確認の順に行う。

#### 形式検証

- [x] move の本文リンクの書き換えを、パーサーを基準にした fuzz テストで検証する
  - 目的: 書き換えはリンクを行の中の文字列検索で探すが、索引を作るパーサーは `[[` と次の `]]` を組にして探す。基準が2つあるため、入れ子や隣り合ったリンクでずれる。frontmatter の書き換えは書き換えた後に結果を検査する（`rewrite_frontmatter.go:104–119`）が、本文にはない。
  - 守る規則: 書き換えた後のファイルを解析し直すと、書き換えると決めたリンクだけが決めた先と subpath に変わって表示（埋め込みの `!`、wikilink の alias、Markdown のラベル）は変わらず、他のリンクは文字列・種類・行・表示・解決先が変わらない。
  - 完了条件: Go の fuzz テストで規則を検査し、一つのコマンドで再実行できる形で置く。見つかった反例ごとに、修正するか仕様として扱いを決めるタスクを起票する。既存タスクに関わる結果は該当タスクに反映する。
  - 手がかり: `internal/core/rewrite.go:159–248,368–411`、`internal/core/move_apply.go:76–87`、`internal/core/parse.go:287–311`、ADR 0037。
  - 結果: [FuzzMoveBodyRewrite](../internal/core/move_body_fuzz_test.go) で規則を検査する。反例は実際の `move` と全量 build で確認し、下の不具合修正と仕様の変更に追記した5件で扱う。再実行は [検証スキル](../.agents/skills/verify-formal-move-body/SKILL.md) を参照。

- [x] move・add・disambiguate の後もリンクが同じノートを指すことを、ランダムな vault で検証する
  - 目的: 書き換えるリンクは、同名の数やルート直下にファイルがあるかなど、手で書いた条件で選んでいる。操作の前後でリンクを解決して比べてはいない。全量 build と比べる仕組み（`assertBuildMatchesFull`、`indexSnapshot`）はあるが、決まった場面でしか使っていない。
  - 守る規則: 操作の後に全量 build すると、すべてのリンクが操作前と同じノート（移したノートは新しいパス）を指し、新しい曖昧さエラーが出ない。操作後の索引は、同じディスクの内容から全量 build した索引と一致する。
  - 完了条件: 小さな vault（名前は数個、ディレクトリは2階層程度）と操作の列をランダムに作るテストで規則を検査する。反例ごとに対応のタスクを起票する。既存タスクに関わる結果は該当タスクに反映する。
  - 手がかり: `internal/core/move_rewrite.go:42,94–248`、`internal/core/move_apply.go:122`、`internal/core/add.go:235–365`、`internal/core/rewrite_index_test.go:13`、ADR 0004・0025・0027・0028・0037。大文字小文字だけが違う同名ファイルは ADR 0037 で範囲外なので、入力から除く。
  - 結果: [TestRandomMutationLinks](../internal/core/mutation_links_random_test.go) で操作列を検査する。導入時は2系統の反例を検出した（最初の生成で400 seed のうち79件、ラベル構文を広げた後の再現モードで145件）。ラベルと fragment の修正後は除外も再現モードも廃止した。旧反例の seed 2・29・305 は通常検査で照合する。再実行は [検証スキル](../.agents/skills/verify-formal-mutation-links/SKILL.md) を参照。

- [x] 増分 build が全量 build と同じ索引を作ることを、ランダムな編集の手順で検証する
  - 目的: 要件は、静止した vault では増分 build が全量 build と意味的に同じ索引を作ると定める。今のテストは10手程度の決まった手順（`TestBuildIncrementalSemanticMatrix`）だけで、ノートとアセットの同名、ルート優先、大文字小文字の違いの組み合わせには届きにくい。
  - 守る規則: 編集・追加・削除・名前変更をどの順で続けても、各手順の後の増分 build は、全量 build と同じ索引と警告を作る。
  - 完了条件: ランダムな手順のテストで、手順ごとに `assertBuildMatchesFull` で規則を検査する。反例ごとに対応のタスクを起票する。既存タスクに関わる結果は該当タスクに反映する。
  - 手がかり: `internal/core/build_incremental.go:192–209,383–652,725–780`、ADR 0038。同じ mtime・size の編集とファイルシステムの時刻分解能未満の同サイズ変更は保証外なので、手順ごとに更新時刻を1秒進める。
  - 結果: [TestRandomIncrementalBuild](../internal/core/build_incremental_random_test.go) で400 seed、各16手を検査した。索引・警告の差も、曖昧なリンクの拒否の不一致も見つからなかった。再実行は [検証スキル](../.agents/skills/verify-formal-incremental-build/SKILL.md) を参照。

- [x] mutation の途中での中断と、実行中の外部からの編集を TLA+ で検証する
  - 守る規則
    1. 作業記録が残っているときは、次の build・mutation が中断を知らせる。build は [ADR 0039 の中断復旧](../decisions/0039-index-entry-spellings.md#vault-書き換えの中断通知と復旧) に従い、同一 mtime・size の変更も読み直し、静止した Vault の内容から索引を全量再生成する。[自動差分 build](../decisions/0039-index-entry-spellings.md#自動差分-build) の署名による再利用は、作業記録がないときの増分経路に適用する。曖昧さで拒否すれば旧索引と作業記録を保持する。通知後の phantom 化は許す。元に戻す場合は利用者が Git を使う。
    2. 書き込み・エラー時の巻き戻し直前に本文を読み直し、内容が変わっていれば上書きせず中止する。再読から書き込み開始までの短い間は保証外。部分更新後に中止した場合は規則1で通知する。
    3. コミット時点の保存済み本文に予定した置換が一件でもなければ、その mutation の索引更新を一件もコミットせず、エラーにする。候補作成時に見つからない場合は引き続き書き込み前に拒否する。
  - 導入時は修正前モデルと使い捨て vault で、通知漏れ、書き込み・巻き戻しによる外部編集の消失、候補作成時とコミット時の置換漏れの計6件を確認した。修正前モデルの全3,095状態で、中断後の通常 build と全量 build の一致を確認した。当時提案した修正後モデルは全2,053状態、故障注入13件、到達確認14件だった。
  - 実装に合わせて更新した現行モデルは全4,563状態、故障注入20件、到達確認19件を検査する。修正前の反例は実装の回帰テストで検査する。再実行手順と検査の範囲は [検証スキル](../.agents/skills/verify-formal-mutation-interruption/SKILL.md) を参照。

- [x] build・mutation・読み取りが同じ索引を並行して使う場合を TLA+ で検証する
  - 結果: 索引への書き込みは共通ロックで直列化し、取得できなければ待たずにエラーにする。強制終了でロックは解放され、次の書き手が必要な中断通知を行う。1回の読み取りコマンドの索引 SQL は1つのトランザクションで実行し、書き手は読み取りの終了を有限時間待つ。本文の読み取りは時点保証の対象外とする。
  - 修正前モデルと使い捨て vault で、増分・全量 build によるコミット済み更新の消失、書き込み済みの update が rename をまたいだ後の成功表示と更新消失、増分の再利用状態の復活、並行 build による古い候補の公開、mentions の読み取り時点の混在、読み取り中の commit の即時失敗を確認した。
  - 修正前モデルの反例11件を13検査で、当時の動作の区別を対照4件で確認した。修正前の全5,798状態で公開前の入力検証を確認し、現行規則を表す修正後モデルの全2,380状態で不変条件と有限待機の進行性を確認した。故障注入20変種・24検査、到達確認24件を満たした。現行 CLI の回帰検査と再実行手順は [検証スキル](../.agents/skills/verify-formal-concurrent-index/SKILL.md) を参照。

#### 不具合修正

各タスクは [変更時の検証](../docs/verification.md) の該当する gate を通して完了する。mutation-interruption の「両スクリプト」は `specs/mutation-interruption/` の `check.sh` と `replay-current.sh`。反例を回帰テストに移すときは、該当する現行モデルと replay の期待を実装に合わせ、修正後モデルと実装の順序を照合し、検証スキルの基準コミット・件数・反例表を更新する。

- [x] wikilink 内に見える別のリンク文字列を移動時に書き換えない
  - 目的: `[[A|[[old]] and [[old]]` から `old.md` を移すと、パーサーが `A.md` へのリンクの表示として扱う最初の `[[old]]` まで書き換わり、索引には変更前の表示が残る。
  - 前提: 不具合修正の先頭で行う。置換漏れを拒否する前に、パーサーが認識するリンクだけを置換対象にする。
  - 完了条件: 独立した2つ目の `[[old]]` だけを更新し、1つ目のリンクは本文と索引の双方で維持する。
  - 完了条件（検証）: `knownMoveBodyViolation` の別の wikilink の内側から始まる判定を消し、`[[A|[[old]] and [[old]]` を通常 seed に移す。移した seed で書き換えが成功することを確認し、move-body の通常 seed と30秒 fuzz、mutation-links の400 seed を通す。
  - 手がかり: `bodyLinkSpans` と `wikiLinkSpans` の範囲の選び方を比較する。

- [x] 移動時に wikilink の表示にあるインラインコードを消さない
  - 目的: ``[[old|`code`]] and ![[old|`x`]]`` から `old.md` を移すと、本文が `[[new/Renamed|      ]] and ![[new/Renamed|   ]]` になり、表示のコードが空白に置き換わって失われる。索引の `raw_link` はコードを空白にした形で保存され、書き換えはその値から新しいリンクを組み立てる。
  - 前提: wikilink 内の別リンクを誤って書き換える修正の後に行う。置換漏れを拒否する前に、正しい範囲の表示を原文から復元できるようにする。
  - 完了条件: 移動後の本文で表示のコードが原文のまま残り、操作直後と全量 build 後の索引が一致する。
  - 完了条件（検証）: `knownMoveBodyViolation` の `codeInDisplay` の判定を消し、``[[old|`code`]]`` を通常 seed に移す。移した seed で書き換えが成功することを確認し、move-body の通常 seed と30秒 fuzz、mutation-links の400 seed を通す。
  - 手がかり: `wikiLinkSpans` はコードを空白にした行から `raw_link` を取る。`rewriteRawLink` は `raw_link` から新しいリンクを組み立て、`bodyLinkSpans` はコードを空白にした行で一致を探す。

- [x] mutation が途中で止まったことを次の build・mutation で知らせる
  - 外部ノートを書き換えた後、rename の前に move を終了すると、次の build は中断を知らせず phantom を登録する。別の再現では、続けて move を実行しても中断が知らされない。
  - 前提: wikilink の範囲と表示の修正の後に行う。後続の外部編集検知と共通ロックが使う中断通知をここで整える。
  - 決定:
    - 作業記録は選択 DB ごとの `<db>.mutation.json` とし、DB と同じディレクトリの一時ファイルから rename で置換する。診断用に操作（op）、引数、開始時刻、書き込み予定のファイル一覧を保存する。同じ Vault を別の `--db` で操作する場合（同じ DB を指す別の綴りを含む）は範囲外とする。
    - Vault のファイルを書き換えるか削除する索引 mutation はすべて記録する。`delete --rm` と、本文を書いてから索引を更新する `set` も含む。共通ロック取得後、最初のディスク書き込みの直前に記録する。共通ロックの実装前は、並行書き込みが未サポートのため「実行中」と「中断」を区別しない。
    - 当該 mutation の索引コミットとディスク操作が完了したとき、巻き戻しが完了したとき、または書き込み前に拒否したときは、自分の記録を残さない。巻き戻し失敗、部分書き込み後の競合、強制終了では残す。コミット後・記録消去前の強制終了による誤通知は許す。ディレクトリに対する `delete --rm` はコミット後にもファイルを削除するため、その処理も記録の対象に含める。
    - 先行する操作の記録があれば、次の索引 mutation（`update`・`delete`・`move`・`add`・`disambiguate`・`set`）は副作用前に終了コード1で拒否する。stderr に記録された操作と書き換わった可能性のあるファイルを示し、Git で確認後に `mdhop build` を実行するよう案内する。読み取りコマンドは記録を参照しない。専用の消去コマンドは作らない。
    - `build` は記録があれば全量経路に入る前に stderr に警告する。残ったディスクの内容を正とし、通知を伴う phantom の登録は許す。先行する操作の記録は `build` と既定 DB を全量再生成する `migrate` で、索引の公開に成功した時点で消す。曖昧さで拒否された場合は旧索引と記録を残す。
  - 完了条件: DB が Vault 内にある場合は記録とその一時ファイルを `index_files.go` の索引資源に加え、索引・走査の対象から除く。ADR 0038、日英 README、build・migrate と対象 mutation のヘルプに中断通知と復旧の契約を反映する。
  - 完了条件（検証）: `notification`・`next-mutation` を回帰テストに移す。成功・拒否・巻き戻し完了で記録が残らず、巻き戻し失敗・部分書き込み・強制終了で残ることを確認する。次の mutation の stderr・終了コード・無変更、読み取りへの影響がないこと、build の警告と全量 build との一致、migrate での公開成功後の消去、曖昧な場合の旧索引と記録の保持、Vault 内の記録の除外を確認する。mutation-interruption の両スクリプトと incremental-build の400 seed を通す。
  - 手がかり: `internal/core/move_dir.go:93–171,277–283`、`internal/core/delete.go` の `cleanupDeletedDirectories`、`internal/core/set.go` の `setUpdate` と [回帰テスト](../internal/core/mutation_interruption_test.go) の `notification`・`next-mutation`。`convert`・`repair`・`simplify` は索引を更新しない直接走査コマンド。

- [x] mutation の書き込み前に本文の外部編集を検知する
  - mdhop が候補を作るために本文を読んだ後、エディタが段落を追記して保存すると、mdhop の上書きで追記が消える。
  - 前提: 中断通知の後に行う。先に書き換えたファイルが残った場合に次のコマンドで知らせる。
  - 完了条件は、書き込み直前に本文を読み直し、候補作成時に読んだ本文と違えば上書きせずエラーにすること。mtime だけの変化でこの内容確認を失敗させない。再読直後の短い競合窓は保証外とし、既に部分更新が残っていれば次の build・mutation で通知する。
  - 完了条件（検証）: `write-overwrites` を回帰テストに移す。初回と部分更新後の競合を区別し、再読から書き込みまでの順序を照合して mutation-interruption の両スクリプトを通す。
  - 結果: `move`・`add`・索引版 `disambiguate`・`set` は、各候補の書き込み直前に期待するバイト列と比較する。同じ実ファイルの別名には、一致した元の本文をもとに先行して書いた内容を使う。初回競合と部分更新後の競合、移動済みの宛先、mtime だけの変更、別名で同じファイルを操作するケースは [回帰テスト](../internal/core/mutation_write_test.go) で確認する。現行モデルと残る反例は [検証スキル](../.agents/skills/verify-formal-mutation-interruption/SKILL.md) を参照。

- [x] mutation の巻き戻し前に本文の外部編集を検知する
  - mdhop が書き換えた後、エディタが追記して保存し、その後の索引更新でエラーが出ると、古い本文の復元で追記が消える。
  - 前提: 中断通知と書き込み前の外部編集検知の後に行う。復元する側でも、その時点の本文を確認し、復元を断念して部分更新が残った場合に知らせる。
  - 完了条件は、本文復元の直前に読み直し、mdhop が書いた本文と違えば上書きせず中止し、エラーにすること。再読直後の短い競合窓は保証外とし、部分更新は次の build・mutation で通知する。
  - 完了条件（検証）: `rollback-overwrites` を回帰テストに移す。書き戻す直前の比較と競合時の中断記録を照合して mutation-interruption の両スクリプトを通す。
  - 手がかりは `internal/core/rewrite.go:257–287,425–445`、`internal/core/move_dir.go:118–139` と [回帰テスト](../internal/core/mutation_interruption_test.go) の `TestMoveRollbackProtectsExternalEdit`。

- [x] 書き換える予定のリンクが本文に見つからないとき、成功として扱わない
  - move・add・disambiguate は、索引の `raw_link` を予定の行で探す。見つからなくても `rewritten` に出し、索引だけを更新できてしまう。宛先が移動していれば、全量 build で本文のリンクが phantom を指す。下の Markdown ラベル内の wikilink と、外部保存で行がずれる場合で再現した。
  - 置換後でも、エディタが古いリンク入りの本文を再保存すると、コミット時点の本文と索引が食い違うことを再現した。
  - 前提: wikilink の範囲・表示と中断通知を修正した後に行う。候補の誤りを先に取り除き、コミット拒否後に部分更新が残れば知らせる。
  - 完了条件は、候補作成時に一件でも置換できなければファイルと索引を変えず、ファイル・行・見つからなかったリンクを示してエラーにすること。保存済み本文でコミット時に一件でも予定した置換が確認できなければ、索引更新を一件もコミットせずエラーにする。両方の再現経路をテストする。
  - 完了条件（検証）: mutation-interruption の両スクリプト、move-body の30秒 fuzz、mutation-links の400 seed を通す。mutation-interruption の `replay-current.sh` は `line-shift` と `commit-after-save` の回帰を実行し、候補作成時とコミット前の拒否を検査する。
  - 経緯（`13b1ddc`）: 当時の再現モードで、古い Markdown ラベルが残った索引を使う後続 move の拒否と、本文・索引の保持を検査した。初回のラベル不整合は下の「Markdown ラベル内の wikilink を書き換え、外側の索引も更新する」で解消した。現在は [通常の回帰テスト](../internal/core/mutation_markdown_label_test.go) で初回の索引更新と後続 move の成功を検査する。
  - 手がかりは `internal/core/rewrite.go` の `prepareFileRewrites`・`rewriteContentCandidate`・`replaceBodyLinks`・`verifySavedRewrite`。`checkRewriteSourcesFresh` は秒単位の mtime だけを索引と比較する。

- [x] 共通ロックで build と mutation の索引更新を直列化する
  - 目的: 増分・全量 build の差し替え前後に update・delete・move が索引を書き込むと、両方が成功しても更新が消える。増分の再利用情報が復活する場合や、先行 build が後続 build の結果を古い索引で置き換える場合もある。
  - 前提: 中断通知の後に行う。強制終了でロックが解放されても、次の書き手が通知できる必要がある。
  - 決定:
    - 選択 DB の親ディレクトリを `MkdirAll` し、同じディレクトリの `<db>.lock` を取得する。解放後もファイルを消さず、Vault 内では索引資源として走査・mutation の対象から除く。同じ Vault を別 DB で並行操作する場合は範囲外とする。
    - `syscall.Flock` がある OS（`//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly`）は `syscall.Flock(LOCK_EX|LOCK_NB)`、Windows は `golang.org/x/sys/windows` の `LockFileEx(EXCLUSIVE|FAIL_IMMEDIATELY)` を使う。それ以外の OS（AIX・Solaris など）では書き手をロック未対応の明示エラーにする。`golang.org/x/sys` は既存の間接依存で、直接依存化に伴う確認は [外部依存のライセンス通知](../docs/licensing.md) に従う。Windows は引き続き CI 対象外で動作保証の範囲外とする。
    - 競合時は待たずに sentinel error（例 `ErrIndexLocked`）を返し、CLI は終了コード1とする。診断にはロックのパスと再試行の案内を含める（例 `index is being updated by another mdhop process (lock: <path>); retry after it finishes`）。読み取りコマンドはロックを取らない。
  - 完了条件: 同じ索引の書き手（増分・全量 build、migrate、update、delete、move、add、disambiguate、set）は、索引を開く、入力を調べる、本文を変更するといった事前処理より前に取得し、中断記録の確認から、公開・コミット・必要な巻き戻しと記録の消去まで保持する。`set` が内部で行う索引更新も同じ取得区間に含める。競合側は副作用前に拒否される。強制終了で解放され、次の書き手が中断を通知できる。ADR 0038、日英 README、build・migrate のヘルプにある利用側の直列化の記述を、新しい契約に改訂する。
  - 回帰テストは、最終検査後の update（増分・全量）、同一署名を取り込む update、`--rm` なしの delete と move、書き込み済み update の rename またぎ、コピー後の update・delete による再利用情報の復活、並行 build で古い候補が後から公開される経路を対象にする。増分・全量が同じロックで競合を拒否することと、mutation が先に完了した場合は次の build が全量再生成することも確かめる。
  - 完了条件（検証）: 下記の update・delete・move・並行 build の再現を回帰テストに移し、`update-first-write-across-rename` と `move-after-copy` の期待も共通ロックに合わせる。索引も DB 親ディレクトリもない初回 build、競合時の終了コード・診断、読み取りがロックを取らないこと、Vault 内のロックファイルの除外と解放後の再取得を確認する。concurrent-index の `check.sh` と並行索引の回帰テストを通す。ロック解放後の通知は回帰テストで確認する。単一 mutation の中断通知は mutation-interruption の両スクリプトを通し、複数 writer の経路は concurrent-index の範囲として記録する。
  - 手がかり: `internal/core/build_incremental.go:128–153,308–310,369–440,584–601`、`internal/core/build.go:102–125`、`internal/core/update.go:133–200`、`internal/core/move_dir.go:93–192,277–283`、[再現用テスト](../cmd/mdhop/concurrent_index_replay_test.go)の `update-before-rename`、`update-before-full-rename`、`update-same-signature`、`delete-before-rename`、`move-before-rename`、`update-after-write-across-rename`、`update-after-copy`、`delete-after-copy`、`older-build-publishes-last`。
  - 参考: Go の `unix` build tag は `syscall.Flock` のない AIX・Solaris にも一致するため使わない。CI 対象は Ubuntu・macOS。

- [x] 1回の読み取りコマンドで索引時点を揃え、書き手の待機を有限にする
  - 目的: mentions のリンク済み判定とメタ条件の間に update が入ると、どちらの時点でも条件を満たさないノートを返す。query・search・inspect も索引を複数回読む。現行の `busy_timeout=0` では、読み取りトランザクションが開いている間に update の commit が即座に失敗する。
  - 前提: 書き手の共通ロックの後に行う。共通ロックの即時拒否と SQLite の読み取り終了待ちを、同じ接続・書き手の経路で区別する。
  - 決定: 索引を読むコマンド（`status`・`stats`・`diagnose`・`query`・`search`・`mentions`・`inspect`・`graph`・`resolve`・`reachable`・`meta-check`・`meta-validate`）ごとに索引 SQL を1つの `*sql.Tx` で実行し、各 helper にその Tx を渡す。`SetMaxOpenConns(1)` を維持する。SQLite の `busy_timeout` は読み取り・書き込みともに5秒（5000 ms）固定とし、設定キーは設けない。読み取りの待機が期限を超えたら `SQLITE_BUSY` エラーで終える。
  - 完了条件: 1回の読み取り結果は同じ索引世代・時点から作り、build 公開前の接続は旧世代から読み終えられる。本文は時点保証の対象外とする。書き手は期限内に読み取りが終わればコミットでき、期限を超えれば索引をコミットせずエラーになる。索引を開く際の version 検査でも `SQLITE_BUSY` を再 build が必要なエラーに置き換えない。ADR 0038、日英 README と関連ヘルプに読み取りの保証と待機の契約を記す。
  - 完了条件（検証）: `mentions-mixes-revisions`・`read-transaction-blocks-commit` を回帰テストに移し、`reader-across-rename` と `TestReplayPendingWriter` を新しい待機の扱いと照合する。実機の SQLite で、読み取りが書き手の COMMIT を待たせる場合と、COMMIT 待機中に新しい読み取りを始める場合を計測する。待機中のロックが期限内に解けた場合の成功と、解けない場合の待機時間・エラー・索引の状態を確認し、5秒で問題があれば報告する。concurrent-index の `check.sh` と並行索引の回帰テストを通す。
  - 手がかり: `internal/core/db.go:86–100`、`internal/core/mentions.go:105–137,257–307,337–377`、`internal/core/query.go:109–155`、`internal/core/search.go:150–320`、`internal/core/inspect.go:45–82`、`internal/core/update.go:195–200`、[再現用テスト](../cmd/mdhop/concurrent_index_replay_test.go)の `mentions-mixes-revisions`、`reader-across-rename`、`read-transaction-blocks-commit`、`TestReplayPendingWriter`。

- [x] 別の綴りで指定した `--db` の DB 本体・作業記録を走査対象から除く
  - 大小文字を区別しないファイルシステムで、Vault 内の `--db Index.sqlite` で build してから同じ DB を `--db index.sqlite` で build すると、DB 本体が asset に入る。DB 本体の混入は中断通知の実装前から起きる。
  - 完了条件: 同じ DB を指す別の綴りで build しても、DB 本体と作業記録、その一時ファイルが走査対象に入らない。
  - 決定（2026-11-29）: 同じファイルかどうかはファイルシステムに判定させ、mdhop は綴りの変換規則（大小文字の畳み込み・Unicode 正規化）を持たない。DB を使う操作の開始時に DB 本体と既存の補助ファイル（`-wal`・`-shm`・ロック・作業記録）を stat し、親ディレクトリのエントリとは `os.SameFile` で照合して実名を確定する。走査では実名と予約接頭辞で判定する。DB が存在するときは、そのディレクトリエントリの実名を一度だけ求め、一時ファイルなど新しく作る補助ファイルの名前はその実名から作る。ロックと設定の配置判定も同じ実体比較にする。大小文字の違いも Unicode 正規化の違いも、OS が同じとみなす範囲でそのまま扱う。
  - 完了条件（検証）: 大小文字だけが違う綴りと、結合文字31個の連続を含む別表記の両方で、DB 本体・ロック・作業記録・一時ファイルが asset に入らない。
  - 2026-11-29 の試行（未コミット、差分は `.tmp/workflow/db-spelling-20261129-073121/db-spelling-wip.patch`）は、名前を大小文字の畳み込みと NFD 正規化で比べたため、APFS が結合文字31個の連続を同一視する別表記で混入が残り、評価の修正上限で止めた。この名前比較（`golang.org/x/text` を含む）は使わない。差分の回帰テストは参考にしてよい。
  - `4557c9b` の実 CLI で再確認した。Vault 内の `Index.sqlite` に作業記録と残存一時ファイルを置き、`--db index.sqlite` で build すると、中断を通知して作業記録を消去するが、DB・ロック・作業記録・一時ファイルがすべて asset に残る。ADR 0038 の別綴りの適用範囲に対応する。
  - 結果: [ADR 0039](../decisions/0039-index-entry-spellings.md#索引設定の独立配置と公開) に従い、ファイルシステムから得た実名に基づき索引資源を除外する。[回帰テスト](../internal/core/index_spelling_test.go) で大小文字と結合文字31個の両方について build・全量 build・中断復旧・ロック配置を確認した。大小文字を区別する APFS では別のファイルが asset として残ることを確認した。通常・全量 build の直後に status を実行し、DB のハードリンクが asset に入り、status の差分が空であることを確認した。DB を使わない convert は外部 DB や既定キャッシュの親を検索できない環境でも変換結果を返す。

- [x] Windows 向け CLI のクロスビルドを直す
  - 目的: `internal/core/cache.go:74` の `syscall.Stat_t` が Windows で未定義のため、CLI 全体をクロスビルドできない。
  - 完了条件: `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./cmd/mdhop` が終了コード 0 になる。

- [x] 不正な UTF-8 を含むタグで `query --include-location` が位置を黙って省く
  - 目的: 本文 `x #caf\xe9 y #ok`（`\xe9` は単独の不正なバイト）のノートを build し、`mdhop query --tag 'caf�' --relations backlinks --include-location --format json` を実行すると、`location` が付かないまま終了コード 0 で返る（`57e51b0` の実バイナリで再現済み）。同じ行の正しいタグには位置が付く。位置を使う利用者には、省かれた理由が分からない。
  - 完了条件: タグの照合キーを `parseTags` と揃えて直し、RR-5 の fuzz（`FuzzBodyParseConsistency`）に入れた不正 UTF-8 タグの除外を外して、除外なしで fuzz が通る。上の再現手順で `location` が付く回帰テストがある。
  - 手がかり: `internal/core/parse.go` の `parseTags` は、タグの rawLink の不正なバイトを U+FFFD に置き換える。`internal/core/query_location.go` の `paragraphTags` は元のバイト列で照合キーを作るので、索引の rawLink と一致しない。除外は `internal/core/body_parse_consistency_fuzz_test.go` の `tagOnInvalidUTF8Line`。
  - 結果: タグの span を索引の rawLink にする規則（不正なバイト1つにつき U+FFFD 1つ）を `tagRawLink` にまとめ、`parseTags` と `paragraphTags` の両方で使う。位置の span は元の行のバイト列のままにした。[FuzzBodyParseConsistency](../internal/core/body_parse_consistency_fuzz_test.go) の除外を消し、タグの位置テキストは同じ規則で置き換えた値と比べる。seed と30秒 fuzz が通った。[回帰テスト](../internal/core/query_location_test.go)（`TestQueryIncludeLocationTagWithInvalidUTF8`）は変更前のコードで失敗する。再現手順を実バイナリで実行し、`#caf�` に 1:3–1:8、`#ok` に 1:11–1:14 の位置が付くことを確認した。

- [x] build が登録した asset を、add などの後片付けで消さない
  - 目的: どこからもリンクされていない asset（例 `image.png`）がある vault で build し、`add`・`update`・`delete`・`move` のどれかを実行すると、後片付けがその asset を索引から消す。その後 `![[image.png]]` を書いたノートを add・update すると、ファイルが実在するのに phantom として登録され、次の build まで戻らない（RR-7 の Planner が実バイナリで再現）。`stats` の asset 数も build 直後と変わる。同じ vault でも操作の順で結果が変わる。
  - 方針（2026-12-01 利用者決定）: 後片付けから asset を外し、参照のない tag・phantom だけを消す。ADR 0011 の帰結にある「`cleanupOrphanedNodes` が未参照 asset を消し `assets_total` がずれる」は誤りとして、ADR を合わせて直す。
  - 完了条件: build → add（無関係なノート）→ add（その asset へリンクするノート）で、リンクが asset に解決する回帰テストがある。build 直後と add・update・delete・move の後で `stats` の asset 数が変わらない。asset の delete・move（ファイル単位とディレクトリ単位）が後片付けに頼らず索引の行を消すか移すことを確かめ、頼っていた箇所があれば直す。増分 build のテストが通る。ADR 0011 を直している。
  - 手がかり: `internal/core/db.go` の `cleanupOrphanedNodes`（呼び出しは `add.go`・`update.go`・`delete.go`・`move_dir.go`）、`delete.go` の `listDirNodesByType`、`build_incremental.go` の asset の保存。
  - 結果: 後片付けの対象を参照のない tag・phantom に絞り、[ADR 0011](../decisions/0011-asset-node-management.md) の帰結を更新した。[回帰テスト](../internal/core/asset_test.go)（`TestAddAssetLinkResolvesToAsset`）で、build 後に無関係なノートを add しても、次に add したノートの `![[image.png]]` が asset へ解決することを確認した。実バイナリでも、ノートの add・update・delete・move の前後で `stats.assets_total` が 2 のままであり、asset を明示的に削除・移動するとファイル単位でもディレクトリ単位でも対象の索引行が消えるか新しいパスに移ることを確認した。

#### 仕様の変更

[変更時の検証](../docs/verification.md) の該当する gate を通す。既知反例を閉じるときは、該当する除外理由・判定と再現専用 seed の登録を外し、決めた規則を通常のテストで検査できるようにする。mutation-links の反例の扱いは [検証スキル](../.agents/skills/verify-formal-mutation-links/SKILL.md#回帰検査) に従う。

- [x] Markdown ラベル内の wikilink を書き換え、外側の索引も更新する
  - 目的: `[see [[old]]](Kept.md)` から `old.md` を移すと、内側のリンクとともに外側の表示が変わり、外側の `raw_link` は全量 build まで古いままになる。fuzz でも、外側が未解決の `[0[[old]]](0)` と `[0[[old]]](0)0` で同じ不整合を検出した。参照リンク `[see [[old]]][r]`（`[r]: Kept.md`）でも外側の `raw_link` が全量 build まで古いまま残る。add の自動曖昧性解消と disambiguate でも外側の索引が古くなる。古い `raw_link` が残ったまま外側の宛先を move すると、move は書き換えたと報告するが本文は変わらず、全量 build で外側のリンクが phantom を指す。
  - 追加の再現手順: `one/A.md` と `B.md` を作り、`Source.md` に `[see [[A]]](B.md)` を置いて全量 build する。`two/A.md` を作って `add --file two/A.md` するか、追加を行わず `disambiguate --name A --target one/A.md` すると、内側は `[[one/A]]` になり、外側は全量 build まで `[see [[A]]](B.md)` のまま索引に残る。seed 29（add）・305（disambiguate）でも再現する。その後に `move --from B.md --to sub/B.md` すると、`rewritten` に `[see [[A]]](/sub/B.md)` が出るが本文は `[see [[one/A]]](B.md)` のままで、全量 build で外側のリンクが phantom の `B` を指す。
  - 決定: move・add・disambiguate で Markdown ラベル内の wikilink が書き換え対象なら、内側を書き換え、その結果として外側の表示が変わることを許す。書き換えたファイルを解析し直し、そのファイルの edge を外側の `raw_link` を含む解析結果で置き換える。
  - 前提: 置換漏れをエラーにする修正の後に行う。古い外側の `raw_link` が本文に見つからない後続 move はそこで拒否されるため、最初の書き換えが外側に与える影響を別に確かめる。
  - 完了条件: 3操作とも内側と外側の参照先を維持し（移したノートは移動後のパスを指す）、外側の表示と `raw_link` を保存済みの本文に揃える。操作直後の索引を全量 build と一致させ、外側が inline リンクの場合はその宛先を続けて move しても正しく書き換えられるようにする。ADR 0037 と [要件](../docs/requirements.md) の表示保存の規則にこの扱いを反映し、日英 README と move・add・disambiguate のヘルプにも記す。
  - 完了条件（検証）: inline と参照リンクの外側を含めて確認する。mutation-links は seed 29・305 と再現モードで挙動を確認し、ラベル用の `knownMutationRowPair`・`labelStale`・連鎖判定を外す。move-body の未選択 Markdown ラベル内の wikilink 判定を消し、ラベルの変更と全量 build 一致を通常検査に移す。400 seed と30秒 fuzz を通す。
  - 結果: 保存するノートの内容を再解析し、外側の `raw_link` を含む edge を更新する。3操作の inline・参照リンクと inline の後続 move は [回帰テスト](../internal/core/mutation_markdown_label_test.go) で全量 build と照合する。ラベルの既知反例は通常検査に移した。
  - 参考: Obsidian が Markdown ラベル内の `[[ ]]` をリンクとして扱うかは未確認。実装・検証の前提にはしない。

- [x] Markdown の宛先に現れる wikilink の移動時の扱いを決める
  - 再現: `docs/Source.md` に `[](0[[old]]0)` を置き、`docs/old.md` を作って build する。`move --from docs/old.md --to 'new/with space.md'` で内側の wikilink が書き換わり、未解決の外側 Markdown リンクの宛先も `0[[new/with space]]0` に変わる。操作直後の索引と全量 build 後の索引は一致する。
  - 根拠: `dabce48` と `4557c9b` の実 CLI で再現した。[FuzzMoveBodyRewrite](../internal/core/move_body_fuzz_test.go) の入力は本文 `[](0[[old]]0)`、移動先の値は `uint8(1)`。外側リンクの原文と、マスク後の未解決宛先に含まれる空白数が変わる。操作直後と全量 build 後でリンクの原文と解決結果が一致した。
  - 現状（2026-11-29 に実 CLI で確認）: 内側の `[[old]]` を `old.md` へのリンクとして索引し、外側の Markdown リンクも wikilink を空白でマスクした `0       0` という phantom へのリンクとして索引する。
  - 決定（2026-11-29）: Markdown リンクは CommonMark どおりに判定し、成立したリンクの宛先と title の中は wikilink として解析しない。`[aa](bb[[cc]]dd.md)` は宛先 `bb[[cc]]dd.md` の Markdown リンク1件だけとし、移動でも書き換えない。参照定義の宛先も同じ。Obsidian も `aa` という名前のリンクとしてだけ表示する。CommonMark で Markdown リンクにならない書き方（宛先に空白を含む場合など）は、従来どおり wikilink として扱う。どちらとも判別しにくい書き方は「書かない」前提の対象外とし、異常終了しないことだけを保つ。
  - 完了条件: 上の例で、索引のリンクは原文の宛先 `bb[[cc]]dd.md` の Markdown リンク1件だけになり、move で本文が変わらず、操作直後と全量 build 後の索引が一致する。move-body と mutation-links の期待をこの扱いに合わせ、再現モードの例外を外して通常検査に移す。ADR 0037 に解釈を記す。索引の形式 version は v0.26.0 で既に 13 に上げているので変えない。
  - 結果: 有効な inline リンクの宛先・title を原文から認識し、その範囲を本文の wikilink の索引・位置検索・書き換えから除く。旧反例と同じ綴りが本文にもある場合、本文側だけを書き換える。通常の move-body と mutation-links、[移動の回帰テスト](../internal/core/mutation_markdown_label_test.go)で確認する。

- [x] バッククォートを直書きした Markdown fragment を原文から解析する
  - 目的: ``[t](old.md#`0`)`` の subpath は移動前の索引で `#`。移動で `#%600%60` と書かれ、索引上は `#` のまま残るが、全量 build をするとバッククォートを含む値に変わる。
  - 追加の再現手順: `one/A.md` に ``[shown](../B.md#`Heading`)`` を置き、`B.md` を作って全量 build する。`one/A.md` を `deep/A.md` に移すと `../B.md#%60Heading%60` になり、操作直後から subpath が `#` からバッククォートを含む値に変わる。全量 build 後もその値になる。
  - 決定: Markdown リンクの宛先と title はコードをマスクする前の原文から解析する。CommonMark と同じく、``[t](old.md#`0`)`` の subpath は、現行の表現どおり先頭の `#` を含め、バッククォートを含む `` #`0` `` とする。
  - 完了条件: 最初に変更する本タスクで `indexInterpretationVersion` を v0.25.0 の12から13へ上げる。後続のタグ・行またぎコード・frontmatter 登録順の変更はこの更新を共用する。旧形式の読み取り・差分 mutation を拒否し、`mdhop build` で全量再生成する。移動前、操作直後、全量 build 後で subpath の意味を保つ。ADR 0037 に解釈を記し、日英 README と build のヘルプに再 build の案内を反映する。
  - 完了条件（検証）: 原文の宛先と title の解析、および v0.25.0 の索引の拒否と全量再生成を確認する。mutation-links は seed 2 と再現モードで差の解消を確認し、fragment の生成を常時有効にして `knownMutationLinkTask`・`knownMutationRowPair` の該当判定を外す。move-body の宛先内バッククォート判定を消し、該当 seed を通常検査に移す。400 seed と30秒 fuzz を通す。
  - 手がかり: `parseBodyMarkdown` はマスク済みの宛先、`rewriteRawLink` と `parseRelativeLink` は原文の宛先を使う。既存の索引・出力では `markdownDestination` が `#` を含む形で subpath を返す。ADR 0037 は fragment と URL decode の意味を維持する。

- [x] basename が空の `.md` への移動を拒否する
  - 目的: `move` は `.md` への移動に成功するが、`[[old]]` は `[[]]` になり、全量 build でリンクが消える。Markdown は `[move](./old.md)` が `[move](/.md)`、fuzz 入力の `[](old )` が `[](/)` になり、全量 build でどちらも未解決になる。
  - 決定: move の `--to` と `--to-template` の展開結果は、移動先ノートの basename が空なら変更前に拒否する。add・build による `.md` ノートの登録は範囲外とする。
  - 完了条件: `.md` とサブディレクトリ内の `.md` を移動先にするとエラーになり、ファイルも索引も変わらない。ADR 0037 の move の規則、日英 README、move のヘルプに反映する。
  - 完了条件（検証）: move-body の `.md` 行きの判定を外す。`--to` とテンプレートの両経路で、wikilink・Markdown リンクを含むファイルと索引が変わらないことを move の入口から確認する。通常 seed と30秒 fuzz を通す。
  - 手がかり: `validateMoveOptions`、`buildRewritePath`、`normalizeBasename` と `resolveLinkWithBackend` の空の名前の扱いを確認する。

- [x] `#a//b` のタグの空の階層を保つ
  - 目的: mdhop は空の階層を詰めて `#a/b` として索引するが、Obsidian は `#a//b` を `#a/b` とは別の、名前が空の階層を含むタグ（`a` → 空 → `b`）として扱う（2026-11-26 にタグ一覧で確認）。詰める処理は Obsidian 互換のタグパーサー（21c68a5）で入ったが、テストも ADR もない。この結果、`--include-location` で `#a//b` の位置が見つからない、または同じ行の別のタグの位置を返す。
  - 決定: 空の階層を詰めず、`#a//b` から祖先 `#a`・`#a/` と葉 `#a//b` を別のタグとして登録する。葉の `raw_link` は原文に一致させる。祖先の `raw_link` は生成した prefix とする ADR 0035 の規則を維持する。
  - 完了条件: `--tag` の入力正規化を確認し、`a/` が `a` に畳まれず祖先 `#a/` を選べるようにする。ADR 0035、日英 README、query のヘルプにタグと `raw_link` の扱いを反映する。再 build が必要な変更であり、索引の形式 version は fragment のタスクで前回リリースから上がっていることを確認する。
  - 完了条件（検証）: 同じ行に `#a/b` と `#a//b` がある本文で、両方のタグの区別、祖先と葉の `--tag` 選択、葉の `raw_link` と `--include-location` の位置を検査する。move-body の30秒 fuzz と incremental-build の400 seed を通す。
  - 原因: 修正前の `parseTags` は内部の空の階層を詰め、位置照合は本文タグの末尾から除かれた `/` も候補に含め得た。
  - 参考: Obsidian のタグ一覧に祖先 `a/` が表示されるかは未確認。実装・検証の前提にはしない。
  - 結果: [回帰テスト](../internal/core/query_location_test.go)で各階層の選択と本文位置を確認した。本文解析と位置照合は同じタグ範囲を使う。v0.25.0 の索引は解釈 version 12 から 13 へ通常の `build` で再生成でき、開発版の version 13 の索引には `build --full` を使える。move-body の30秒 fuzz と incremental-build の400 seed を通過した。

- [x] 段落内で行をまたぐインラインコードを判定する
  - 目的: CommonMark では、段落の中のインラインコードは改行をまたげる。mdhop の共有パーサーは1行単位で判定するため、mentions がコードの中の名前を言及として返し、閉じた後ろの言及を落とすことがある。索引の作成も同じ判定を使う。
  - 決定: `walkBodyParagraphs` を使い、段落単位でインラインコードの開始と終了を判定する。CommonMark と同じく、対応する閉じがないバッククォートは普通の文字として扱う。
  - 完了条件: 索引の本文リンク・タグと mentions で同じコードスパン判定を使い、元の物理行・列を保つ。ADR 0037、日英 README と関連ヘルプに解釈を反映する。再 build が必要な変更であり、索引の形式 version は fragment のタスクで前回リリースから上がっていることを確認する。
  - 完了条件（検証）: 段落内で行をまたいで閉じる場合と閉じない場合を、本文リンクと mentions の双方で検査する。閉じたコードの内側は除外し、閉じた直後や、対応する閉じがないバッククォートの後ろは通常どおり解析する。move-body の30秒 fuzz を通す。
  - 結果: 本文解析と `mentions` は同じコード範囲を使う。[リンクの回帰テスト](../internal/core/markdown_multiline_test.go)、[mention の回帰テスト](../internal/core/mentions_test.go)、[位置と移動の回帰テスト](../internal/core/query_location_test.go) で確認した。実 CLI で v0.25.0 からの通常 build と、解釈 version 13 の開発版索引の `build --full` を照合した。move-body の30秒 fuzz を通過した。

- [x] frontmatter の同じ行では左端のリンクを優先する
  - 目的: `related: ["./E.md", "[[E]]"]` の backlink で、`raw_link` は左の `./E.md` でなく右の `[[E]]` になる。索引が wikilink をパスより先に登録するため。ヘルプは同じ行の中では左端のリンクを選ぶと書いている。
  - 決定: yaml.v3 の `Node.Line`・`Node.Column` で YAML の値と位置を対応付け、occurrence に列を持たせて行・列順に登録する。query のヘルプどおり、同じ行に対象へのリンクが複数あれば左端の `raw_link` を返す。
  - 完了条件: 全量・増分 build と mutation の登録順を揃える。ADR 0035、日英 README、query のヘルプに、左端の選択と frontmatter の `location` は省略する契約を記す。再 build が必要な変更であり、索引の形式 version は fragment のタスクで前回リリースから上がっていることを確認する。
  - 完了条件（検証）: `meta.link_keys` で宣言した同じ key に両書式を置き、両方の並び順について backlink の `raw_link` が左端のリンクになり、`location` が省略されることを確認する。
  - 手がかり: `internal/core/parse.go:192–195`、`internal/core/parse_frontmatter.go:65–96,207–244`、`internal/core/query_location.go:35–43,86–94`。
  - 結果: YAML scalar の行・列で frontmatter の登録順を決める。[CLI 回帰テスト](../cmd/mdhop/query_cli_test.go)で両方の並び順と `location` の省略を確認し、実 CLI で全量・増分 build と mutation の直後に確認した。索引の解釈 version は v0.25.0 の 12 から fragment 対応で 13 に上がっている。

- [x] 今の本文と索引の出現が一致する場合だけリンク位置を返す
  - 目的: 修正前は、`[ref]: E.md` を同じ秒に `[ref]: F.md` へ変えると、索引に残る E への backlink に現在の `[ref]` の位置が付いた。build が記録するナノ秒の更新時刻とサイズは update・add・move・delete の後から次の build までは使えない。秒単位の比較は抜粋（`--include-snippet`）の判定と同じ規則。
  - 前提: Markdown ラベル・fragment、空のタグ階層、行をまたぐインラインコード、frontmatter の登録順の変更を終えてから行う。読み取りトランザクションは索引 SQL の時点を揃える。
  - 決定: 秒単位の mtime 比較を前判定として残す。位置を返す直前に現在の本文を解析し、リンクの種類・開始行・`raw_link` が一致する出現があり、参照リンクなら定義の宛先も索引の `reference_target` と一致する場合だけ位置を返す。一致しなければ位置を省略する。
  - 完了条件: mutation の直後も再解析結果が一致する出現の位置を返す。Markdown ラベル内の wikilink の書き換えでは、書き換えたファイルの edge を再解析結果で更新するため、通常は内側・外側ともに位置が出る。[要件](../docs/requirements.md)、ADR 0035・0038、日英 README、query のヘルプに位置の返却条件を反映する。
  - 完了条件（検証）: backlink と2-hop で、mtime 不一致、同じ秒の本文変更による種類・開始行・`raw_link` の不一致、参照定義の宛先だけを変えた場合に位置が省略されることを確認する。索引と出現が一致する場合と、mutation 直後の内側・外側の出現で位置が返ることを確認する。
  - 経緯: 以前は `move` が入れ子の wikilink を書き換えると、ファイルと索引の更新時刻が一致していても外側の `raw_link` が古いまま残り、位置が省略された。dabce48 で書き換えたノートの edge を再解析結果で更新するようにして解消した。
  - 結果: [回帰テスト](../internal/core/query_location_test.go)で backlink と 2-hop の位置照合を確認した。参照定義の宛先や fragment が変わった場合は位置を省略し、列だけ変わった場合は現在の列を返す。入れ子の wikilink を書き換えた直後は、内側と外側の両方で更新された原文と位置を返す。

- [x] 括弧で囲んだ title を常に宛先から分離する
  - 現状: `[a](old.md (t))` と `[r]: old.md (t)` は宛先 `old.md (t)` の phantom になり、`[w](old.md ([[old]]))` は `[[` を含むため括弧を title として分離して `old.md` に解決する。括弧の中に `[[` があるかで宛先が変わる（ADR 0037 の「宛先または title に `[[` がある場合は、括弧で囲んだ title も分離する」）。
  - 決定（2026-11-29）: Obsidian に合わせ、裸の宛先の後に空白と括弧の title が続く書き方は、`[[` の有無にかかわらず常に title として分離する。利用者が Obsidian で確認した結果、`old.md (t)` と `Meeting (2024)` という名前のノートを作っておいても、`[a](old.md (t))` は `old`、`[b](Meeting (2024))` は `Meeting` へのリンクとして扱われた。括弧の入れ子は CommonMark に従う（宛先の中は釣り合った括弧を許し、括弧の title の中の括弧はエスケープしたものだけ）。成り立たない書き方は Markdown リンクにせず、異常終了しないことだけを保つ。title を含まない裸の宛先の空白を許す既存の解釈は変えない。
  - 完了条件: inline リンクと参照定義で、上の例が `old.md`・`Meeting` に解決し、move で宛先だけを書き換えて title の原文を保つ。移動直後と全量 build 後の索引が一致する。ADR 0037 の該当の記述を直す。索引の形式 version は v0.26.0 で既に 13 に上げているので変えない。move-body・mutation-links の通常検査と30秒 fuzz・400 seed を通す。

- [x] Markdown 宛先の開き角括弧を挟んでも後続のリンクを保つ
  - 再現: `docs/Source.md` の同じ行に `[](old)[](]() x)` を置く。`docs/old.md` を作って build すると、後半は未作成の `]() x` へのリンクとして索引に入る。`move --from docs/old.md --to 'new/open[.md'` は成功し、本文の後半を保持するが、索引から後半のリンクが消える。全量 build 後も消えたままになる。
  - 方針（2026-11-29、統括判断）: move・convert などが Markdown の宛先を書くときは、書いた後の本文で周囲のリンクの区切りが変わらないよう、宛先の `[`・`]` を空白の `%20` と同じく百分率符号化（`%5B`・`%5D`）する。解析側は既存の URL decode で同じパスに戻る。符号化で防げない形が残る場合は、既存の「書き換えで他のリンクが変わるなら書き込み前に拒否する」検査で止める。
  - 完了条件: この操作で移動先と後半の未作成宛先への二つのリンクを維持し、移動直後と全量 build 後の索引が一致する。再現を move-body の回帰検査に含める。

#### 性能改善

- [x] 位置付き query の性能を改善する
  - 目的: 位置取得の処理には、出力を変えずに減らせる処理が残っている。
    - 2-hop で、同じ段落の解析を経由ノートの数だけ繰り返す（1つの段落に経由ノート 2,048 件で 0.97 秒、位置なしで 0.017 秒）。
    - 2-hop の組ごとに SQL を1回発行する（対象 100 件 × 経由ノート 33 件で 3,300 回、CLI 全体の中央値が 15.4 ms から 83.7 ms）。
    - 位置・抜粋・冒頭を同時に指定すると、同じ本文を別々に読んで保持する（400 ノートでピーク RSS が位置だけ 244.0 MiB、3つすべて 369.6 MiB）。
  - 前提: 位置を返す条件の変更を終えてから行う。その条件で固定した出力と比較して計測する。
  - 対応: improve-performance を使って計測・比較する。
  - 完了条件: 出力が変わらず、同じ例で時間とメモリが下がる。
  - 手がかり: `internal/core/query_preview.go:20–92`、`internal/core/query_location.go:35–60,153–185`、`internal/core/query_content.go:53–73,116–128`。
  - 結果: 可視な経由先の位置候補を対象ごとに取得し、段落の解析を再利用する。冒頭・抜粋・位置で本文を共有し、抜粋が不要なソースの後続の位置も同じ本文から求めて全文を解放する。
  - 計測結果（中央値、変更前 → 変更後）: macOS arm64・Go 1.27.3 で、`90567a9` と同一索引を使い各7回を交互に計測した。5条件すべてで JSON がバイト単位で一致した。

  | ケース | 経過時間 | ピーク RSS |
  | --- | ---: | ---: |
  | 2-hop、同じ段落に2,048経由先 | 689.95 → 62.72 ms | |
  | 2-hop、100対象×33経由先 | 86.75 → 32.90 ms | |
  | 400ノートで位置・抜粋・冒頭を併用 | | 139.66 → 22.19 MiB |
  | backlink と 2-hop が重なる400ノート、位置のみ | 47.96 → 46.70 ms | 22.75 → 21.50 MiB |
  | 同じ400ノートで位置と冒頭を併用 | 99.28 → 48.16 ms | 23.55 → 23.09 MiB |

#### 全体確認

- [x] v0.26.0 の実装・仕様・形式検証が揃っていることを確認する
  - 目的: 上の修正と仕様決定を合わせた状態で、実装・検査・規則のずれを版を切る前に見つける。
  - 完了条件: move-body の通常 seed と30秒 fuzz、mutation-links の400 seed と再現モード、incremental-build の400 seed、mutation-interruption の両スクリプトと concurrent-index の `check.sh`、`go test ./...`・`go vet ./...` を実行する。既知反例をすべて解消して再現モードを廃止した場合は、旧再現入力を通常の検査で通す。
  - 既知反例による除外・skip と、現行の不具合を期待する replay は、未完了タスクに対応するものだけであることを確認する。全タスク完了時はそれらが一件もないことを確かめる。
  - 各検証スキルの基準コミット・件数・反例表と、`docs/verification.md`・ADR 0038 など規則を変えたタスクの記録を実装と照合する。現行モデルと修正後モデルの動作の差を確かめ、残る差は検査範囲外として根拠が記録されていることを確認する。不一致は修正するか、残る作業として起票する。
  - 結果（`4557c9b`、macOS arm64・Go 1.27.3・TLC 1.7.4）。move-body の通常20 seed と30秒 fuzz（189,167入力）、mutation-links の400 seed と旧反例 seed 2・29・305 の通常検査、incremental-build の400 seed、両 TLA+ 検査と実装の回帰検査、全 Go テストと `go vet` が通った。
  - move-body の再現用2入力のうち、Markdown 宛先の例は上の未完了タスクで追跡する。参照定義の例は実際の move が変更前に拒否するため、候補だけの再現と区別し、[通常の回帰テスト](../internal/core/mutation_markdown_label_test.go) でファイルと索引の保持を確認する。別綴りの `--db` はモデルの範囲外で、実 CLI で再確認した混入を上の未完了タスクで追跡する。

#### リファクタリング・レビュー

- [x] simplify-code
  - 結果: codebase-map の15要素ごとに整理した（`767ab76`〜`488214d`、56ファイル +830 / −1503）。挙動の変更はない。

- [x] simplify-tests
  - 結果: 同じ map を更新して15要素ごとに整理した（`0380e61`〜`0120500`、70ファイル +1578 / −9797、テスト関数 1290 → 941）。本番コードの変更はない。

- [x] structure-audit
  - 結果（2026-11-30、HEAD `b71e229`）: 構造は維持し、契約と安全網を直す候補を挙げた。指摘は correct の結果と合わせて verify-finding と finding-triage にかけ、すべて判断した。小さいものは対応済み（古いコード参照、README のコマンド表、CI の build・vet、add・disambiguate 後の増分 build のテスト、CLI テスト表の mentions、`.claude/rules` の廃止）。残りはこの版と「構造の整理」のタスクにした。Windows のクロスビルドの CI 検査は、Windows を保証範囲外とする方針（ADR 0039）のまま見送った。

- [x] correct
  - 結果（2026-11-30）: 繰り返すミスを8種類にまとめ、structure-audit の指摘と一緒に振り分けた。対応とタスク化は structure-audit と同じ。

- [x] set で、引用符を含む plain scalar の値の後ろのコメントを消さない
  - 目的: `title: don't # c` のノートに `mdhop set --key title --value new` を実行すると、`title: new` になり、コメント ` # c` が警告なしに消える。終了コードは 0。利用者が書いたコメントが黙って失われる。
  - 原因: `internal/core/set.go` の `yamlCommentStart` が、plain scalar の途中の `'` も引用符の開始として数える。
  - 完了条件: `'` と `"` を引用符の開始とみなすのは、値の先頭（`: ` の後の最初の空白でない文字）だけにする。`title: don't # c` を set してもコメントが残る回帰テストがある。引用符付きの値（`'a # b'`、`"a # b"`）の扱いは変わらない。
  - 結果: `yamlCommentStart` は、scalar の先頭（行の最初の空白でない文字、引用符の外の `: ` の後、flow collection の `[`・`{`・`,` の後の最初の空白でない文字）にある引用符だけを開始とみなす（quoted key も同じ判定で扱う）。`title: don't # c` を set すると `title: new # c` になる回帰テストを、引用符付きの値の 2 case と、`tags: ['a # b']`・`tags: [x, "a # b"]` を list で置き換える 2 case と一緒に `TestSetWritesFrontmatterValue` に足した。

- [x] 索引を使わない走査で、別の綴りの `--db` を書き換え対象から除く
  - 目的: 大文字小文字を区別しないファイルシステムで、vault の中の `--db v/idx.md` で build した後に `convert --db v/IDX.md` を実行すると、SQLite の DB 本体を Markdown として書き換える。以後の `stats` は `database disk image is malformed` で失敗する（macOS APFS の実バイナリで再現済み）。build 側は ADR 0039 に従って実名で除外しているが、走査側は予約名の完全一致のまま残っている。
  - 対象: `internal/core/scan_rewrite.go` の `collectIndexFreeMarkdown`。使うのは convert・repair・simplify・`disambiguate --scan`・init-meta。
  - 完了条件: 走査側も ADR 0039 の実名と `os.SameFile` による判定で索引資源を除く。大文字小文字だけが違う綴りと Unicode の別表記の両方で、5 コマンドが DB 本体・作業記録・一時ファイルを書き換え対象に含めない回帰テストがある。外部 DB や既定キャッシュの親が見つからない環境でも、stat の失敗で convert が止まらない。
  - 結果: `collectIndexFreeMarkdown` は明示 `--db` のとき build と同じ `newIndexFileMatcher` で除外する。DB の場所を調べられないときは指定パスの予約名で除外して続ける。既定 DB は今までどおり DB の場所を調べない。回帰テストは `TestScanExcludesAlternateMarkdownIndexSpellings`（2 種の綴り × 5 コマンド、選択側と別綴りの接頭辞の一時ファイル）と `TestConvertSucceedsWhenIndexPlacementCannotBeInspected`（親の祖先が検索不可・親が無い・祖先が通常ファイル）。ADR 0039 と README 英日を合わせて直した。

- [x] meta-check で `mailto:`・`ftp:` の値を壊れた参照として報告しない
  - 目的: frontmatter に `mailto:a@example.com` や `ftp:x` があると、meta-check がそれを not_found と報告する（実バイナリで再現済み）。build は同じ値を `isURL` で URL として扱い、リンクにしない。2 つのコマンドで同じ値の扱いが食い違う。
  - 対象: `internal/core/meta_check.go` の `checkMetaValue`。URL の判定が `strings.Contains(v, "://")` だけ。
  - 決めること: `isURL` だけにして build と揃えるか（`my note://x` のように scheme として正しくない値は、新たに検査の対象になる）、`://` を含む値も今までどおり許すか。
  - 完了条件: 決めた判定に変え、`mailto:`・`ftp:` の値が報告されない回帰テストがある。
  - 結果: `isURL` だけにして build と揃えた。`checkMetaValue` の URL 判定を `isURL(v)` に変え、`MetaCheck` の doc comment を合わせて直した。`mailto:`・`ftp:`（大文字小文字を問わない）と正しい scheme の `scheme://...` は報告しない。`my note://x` のように scheme として正しくない値は、新たに検査の対象になる。回帰テストは `TestMetaCheck_AutoKind` に足した case（`mailto:a@example.com`・`MAILTO:b@example.com`・`ftp:x` が報告されず、`my note://x` が not_found になる）。

- [x] 並行索引の TLA+ モデルから修正前の設計を消し、今の設計の1つにする
  - 目的: `specs/concurrent-index/ConcurrentIndex.tla` は、ロック・読み取りトランザクション・書き込み待機を入れる前の設計（変種 `current`）と今の設計（変種 `fixed`）の2つを持つ。修正前の設計は過去の状態で、名前と説明も今のコードと食い違って見える。
  - 残す必要があったもの: 不変条件 `NoDetachedCommit` が違反を検出できることを示す検査は、修正前の設計だけにある。今の設計から安全装置を1つ外す故障注入の変種には、この不変条件を狙うものがない。
  - 完了条件: `NoDetachedCommit` を破る故障注入の変種を足して反例が出ることを確かめる。そのうえで修正前の変種、`check.sh` の `current` モード、修正前の動作だけを記述した対照用の不変条件（`NoMoveVerificationReject`、`NoSameInputMutationSurvives`）を消す。今の設計の変種名を `current` に揃える。`check.sh` 全体が通り、[検証スキル](../.agents/skills/verify-formal-concurrent-index/SKILL.md)の記述も合わせて直っている。
  - 結果: 新しい変種は足さず、mutation のロックを外す既存の `skip-mutation-lock` に `detached-write` の検査を足した。`NoDetachedCommit` の反例が出る（94 distinct states）。同じ安全装置を外す変種を別に作ると写しが増えるだけなので作らなかった。修正前の変種（`Current` と分岐、`check.sh` の旧 `current` モードの18検査）と対照の不変条件2件を消し、`fixed` を `current` に改めた。`check.sh` 全体は exit 0 で、`current/all` は baseline の `fixed/all` と同じ 2,380 状態、故障注入20変種・25検査と到達確認24件の結果と状態数は追加の1検査を除き baseline と一致した。検証スキルの説明・実行例・件数を合わせて直した。

- [x] parse・位置の照合・convert の結果を突き合わせる fuzz を置く
  - 目的: 本文の解析は parse・query_location・convert などで別々に組み直されている。構文の修正が一部に漏れると、`query --include-location` が位置を黙って省くなど、通常のテストでは気づきにくい不具合になる。照合のずれは繰り返し直されてきた（`90567a9`、`45da9fc`、`4e7669e` など）。本文の解析を1か所にまとめる後のタスクの安全網にもなる。
  - 完了条件: ランダムな本文に対し、parse が出した本文の出現すべてに query_location が位置を付けること、convert の self-link の判定が parse の結果と一致することを検査する fuzz がある。現在の HEAD で通る。[変更時の検証](../docs/verification.md)の本文リンク解析の行に、この fuzz の実行を足す。
  - あわせて確かめること: convert の `markdownLooseInlineDelimiter` の fallback に、本文パーサーが出す rawLink で届くかを、この fuzz の生成器で調べる。届かなければ fallback とそのテストを消し、届けばその入力を回帰テストにする。
  - 手がかり: `internal/core/move_body_fuzz_test.go` と [move の本文リンク書き換えの検証](../.agents/skills/verify-formal-move-body/SKILL.md)が同じ形の前例。`internal/core/query_location.go` の `locate`、`convert.go` の self-link 判定。
  - 結果: [FuzzBodyParseConsistency](../internal/core/body_parse_consistency_fuzz_test.go) で、parse が出した本文の出現（wikilink・Markdown・参照・タグ）すべてに位置の照合が同じ行・同じ文字列の位置を返すこと、convert の self-link 判定と subpath が parse の分類と一致することを検査する。照合キーの変更と self-link の条件の変更を使い捨てのコピーで入れると、seed で失敗することを確かめた。不正な UTF-8 を含む行のタグには位置が付かない不具合が見つかったので、そのタグだけを位置の検査から外し、上の不具合修正に「不正な UTF-8 を含むタグで `query --include-location` が位置を黙って省く」として起票した。`markdownLooseInlineDelimiter` の fallback には、本文パーサーが出す rawLink では届かなかった（計測を入れた fuzz で約144万入力、Planner の試作で約270万入力）。fallback と、本番から呼ばれなくなる `markdownLooseInlineDelimiter`・`maskParagraphWikiLinks`・`stripInlineCode`、fallback だけを検査していた `TestConvertClosingBracketBoundary` の3 case と `stripInlineCode` の単体テストを消した。fallback を消した後の30秒 fuzz（約52万入力）と move-body の30秒 fuzz も通った。[変更時の検証](../docs/verification.md)の本文リンク解析の行に実行方法を足した。

- [x] move の incoming と outgoing で、ルート優先の判定を1つの関数にする
  - 目的: ルートと別ディレクトリに同名ノートがあるときに basename リンクを書き換えるかの判定が、incoming（`move_rewrite.go`）と outgoing（`move_link.go`）で別の式になっている。同じ問い（移動後に basename リンクが対象に解決するか）を2通りに書いているので、ずれると書き換え先を誤る。
  - 完了条件: 両方を、移動後の basename の解決先を返す1つの関数で判定する。core の move を直接呼び、ルートの B と別ディレクトリの B を同じ batch で入れ替えるテストがある。1つにまとめてもコードが単純にならないなら、2つの式が同じ結果になることだけをテストで確かめて閉じる。
  - 手がかり: `internal/core/move_rewrite.go` の `rootPriorityChanged` の利用箇所、`move_link.go` の outgoing の判定。照合する正本は ADR 0037。
  - 結果: 移動後の basename の解決先を build と同じ順（一意な名前、次にルートのファイル）で引く `moveBasenameSpace.resolvesAfterMoveTo` を置き、incoming（`collectIncomingRewritesForDir`）と outgoing（`rewriteMovedOutgoingLink`）はどちらも「移動後も同じノードに解決するか」をこの関数で判定する。outgoing はリンク先が asset なら asset の名前空間で判定する。入れ替えのテストは `TestPrepareMoveRewrites_SwapRootAndSubdirectoryNote`（ルートの `B.md` と `y/B.md` を同じ batch で入れ替え、`ref.md` と移動したノートの `[[B]]` が `[[x/B]]` になる）で、旧 incoming の式では `ref.md` が書き換わらず失敗する。この入れ替えは公開の move では移動先の検査で拒否されるので、利用者から見える挙動の差はない。巻き添えの書き換えは別の問いなので `rootPriorityChanged` のまま残した。

- [x] add の後に参照されなくなったタグ・phantom・asset の掃除が要るかを調べる
  - 目的: simplify-code の際に add の掃除処理を外してみたが、`go test ./...` はすべて通った。この処理が不要なのか、それを確かめるテストが足りないのかが分からない。
  - 完了条件: add の後に、参照されないタグ・phantom・asset のノードが残る入力があるかを確かめ、掃除処理を消すか、残る入力を確かめるテストを足すかを決める。
  - 手がかり: `internal/core/add.go` の `cleanupOrphanedNodes` 呼び出し（定義は `db.go`）。
  - 判断材料（2026-11-30 の検証）: 孤立しうるのは主に、build が登録した参照されない asset である。build → add → build で `stats` の `assets_total` が 1 → 0 → 1 と変わることを再現した。ADR 0011 の帰結に書かれた既知の食い違いである。tag・phantom が孤立する入力は網羅していない。
  - 結果: 掃除処理は残す。auto-disambiguate が既存ノートを書き換えると、そのノートの edge を消して現在の config で入れ直す。build 後に `meta.link_keys` が変わっていると frontmatter の path の edge が作り直されず、リンク先の phantom が参照されないまま残る。掃除処理を外すとこの phantom が残ることを [TestAddAutoDisambiguateRemovesPhantomOrphanedByLinkKeysChange](../internal/core/add_test.go) で確かめる。tag は config によらず解析され、書き換えはリンクの綴りだけを変えるので、孤立する入力は見つからなかった。build が登録した参照されない asset を掃除処理が消すのは ADR 0011 の帰結に書かれた既知の食い違いで、今回は変えない。

- [x] move で移動するノートのリンク先を引く処理から、重複キー用の再取得をなくす
  - 目的: 同じ行に同じリンクが2つあると、照合キーが重複する。この場合だけ、性能改善の前と同じ選び方を再現するため SQL を発行し直している。指示された条件ではなく、性能改善で動作を変えないための措置だった。build した索引で重複キーがどれも同じリンク先を指すなら、この再取得は結果を変えず、保守の負担になるだけである。
  - 完了条件: build した索引で重複キーがどれも同じリンク先を指すことを確かめ、再取得と、それを確かめるテストの部分を消す。move の結果が変わらないことを確かめる。違うリンク先を指す入力が見つかった場合は、その扱いを決める。
  - 手がかり: `internal/core/move_rewrite.go` の `loadMovedEdgeTargets`、`internal/core/move_edge_targets_test.go`、導入した `e68bfb1`。
  - 判断材料（2026-11-30 の検証。推論のみ）: 呼び出し元は1か所だけ。キー（`raw_link`、開始行、表の中か）が同じなら構文の種類も同じで、解決は決定的なので、同じリンク先を指す見込み。
  - 結果: 重複キーはどれも同じリンク先を指す。edge は `indexParsedLinks` が1つのノートのリンクを同じ解決表で順に解決して作り、解決は `raw_link` と link type から決まる値だけを見る。索引作成後に `target_id` を変えるのは、同じ target の edge をまとめて変える `removeOrPhantomize` と、重複キーの edge 同士で同じ値を見て判定する phantom 昇格だけである。同じ行に同じリンクを置いた使い捨て vault（wikilink・alias・subpath・表・phantom・asset・相対パス・Markdown・frontmatter）では、重複22件すべてが1つの target を指した。`testdata/vault_*` には重複がなかった。`loadMovedEdgeTargets` の再取得と、旧 `LIMIT 1` の SQL で引き直す関数、[テスト](../internal/core/move_edge_targets_test.go)の旧 SQL との比較・異なる target の重複・query plan を変える `ANALYZE` のループを消した。同じ vault で2通りの move を行い、変更前後で全ファイルの内容が一致した。
  - 検証中の別件: move-body の30秒 fuzz が、変更前のコードでも失敗する入力を見つけた。下に起票した。

- [x] move-body の fuzz が、実際の move が書き込み前に拒否する入力を違反として報告する
  - 目的: 本文 `[]([](old ))` で `docs/old.md` を `new/Renamed.md` に移すと、[FuzzMoveBodyRewrite](../internal/core/move_body_fuzz_test.go) は、書き換え後に外側の `[]([](/new/Renamed))` が1つのリンクになるとして失敗する（移動先の値 `uint8(0)`）。実際の `move` は `rewrite_target_guard.go` の検査で「would no longer resolve」と拒否し、本文を書き込まない（3031e09 の実 CLI で確認）。検査がこの拒否を考えないため、30秒 fuzz の gate が無関係な変更でも失敗する。
  - 完了条件: 書き換えで宛先の後ろの空白が消えて外側のリンクが成立する入力について、検査の前提を直すか、move がリンクを保って書き換えるかを決める。決めた扱いで上の入力を通常 seed に入れ、move-body の通常 seed と30秒 fuzz を通す。
  - 手がかり: `checkMoveBodyRewrite` の skip 条件、`validateRewrittenTarget`（`rewrite_target_guard.go`）、`rewriteRawLink`。
  - 結果: 検査の前提を直し、move の挙動は変えなかった。move は宛先の後ろの空白を落として書き換え（`[x]( old.md )` → `[x](/new/Renamed.md)` は通常の入力でも現在の出力）、`[]([](old ))` では索引済みのリンクが候補に見つからないため `prepareReindexedRewrites` が書き込み前に拒否する。空白を残して書き換える案は、通常の入力の書き換え結果の綴りも変わり、拒否していた入力を書き込むようになるため退けた。move の guard 全体が拒否した候補を skip する案は、guard が fuzz の主要な検査と重なり、宛先を更新しない壊し方でも seed の大半が skip になるため退けた。`checkMoveBodyRewrite` に、書き換えたリンクが候補本文に書き込まれ、単独では自分に戻るのに候補の再解析結果に見つからない候補を種類を問わず skip する条件（`rewriteConsumedBySurroundingSyntax`）を足し、参照定義に取り込まれる wikilink だけを比較から外していた `selectedWikisConsumedByReferenceDefinition` を消した。`[]([](old ))`（`uint8(0)`）を通常 seed に足した。回帰テストは `TestMoveRejectsRewriteConsumedBySurroundingSyntax`（`[[old]]]:` の既存テストを2入力の表にした）で、拒否と本文・移動元・索引の保持を確かめる。通常 seed は `[[old]]]:` と `[]([](old ))` の2件だけが新しい理由で skip し、30秒 fuzz（`-parallel=2`、約34万入力）は PASS した。検証 skill の壊し方（`replaceBodyLinks` が書き換え後の raw を書き込まない壊し方を含む）とエスケープを外す壊し方では、どれも通常 seed が失敗した。

### v0.26.1 モデルの確認と残りの整理

TLA+ モデルが決めている動きを利用者が確かめ、v0.26.0 から移した残りを片付け、最後に fresh-review をする。モデルの確認で仕様の変更が決まったら、版を v0.27.0 に上げる。

- [ ] TLA+ モデルが決めている動きを利用者に確かめてもらう
  - 目的: [ConcurrentIndex](../specs/concurrent-index/ConcurrentIndex.tla) と [MutationInterruption](../specs/mutation-interruption/MutationInterruption.tla) は、mdhop の動きを決めるために作り、実装と ADR（0038 など）をそれに合わせた。検査は通っているが、モデルが決めている動きを利用者が確かめていない。意図しない動きや確かめていない前提がモデルにあれば、それが実装と ADR にも入っている。formal-verification skill は、モデルを作ったときと動きの決まりを変えたときに、statechart で利用者に確かめてもらうことを求める（2026-12-01 追加）。2つのモデルはこの規則より前に作った。
  - 完了条件: 2つのモデルの状態遷移を statechart で図にし、利用者が動きを確かめた。意図と違う動きや、確かめていない前提が見つかれば、モデル・ADR・実装を直すタスクをこの版に起票した。
  - 手がかり: 各モデルの `check.sh`、`specs/mutation-interruption/replay-current.sh`、`decisions/` の関連 ADR。「構造の整理」の「mutation の実行順を1つの実行機構にまとめる」は、mutation 系モデルの検査を合格条件にする。

- [ ] text 出力で端末の制御文字を escape する
  - 目的: ファイル名などに U+009B などの C1 制御文字があると、query・mentions の text 出力と search の text の path に生のまま出る。端末によっては制御シーケンスとして働き、表示が乱れる。search meta とエラー表示は escape するが、ここはしない。escape の方式も5種類ある。一般的な CLI（`ls`、`git` など）は、端末向けの出力で制御文字を escape する。
  - 完了条件: text 出力の escape 方式を1つに決め、制御文字（C0・C1）を含むパスや値を出す text 出力すべてに使う。query・mentions・search の text 出力で、C1 制御文字が escape される回帰テストがある。JSON 出力は変えない。
  - 手がかり: `cmd/mdhop/main.go` の `commandErrorTextReplacer`、search meta の escape。

- [ ] 位置付き query で同じ段落を最大3回走査するコストを測り、遅ければ直す
  - 目的: 位置付きの query では、本文の位置を探す処理が同じ段落に `scanMarkdownBoundaries` を最大3回かける。長い段落で遅くなりうるが、計測していない。
  - 完了条件: 「位置付き query の性能を改善する」と同じ条件（2-hop・同じ段落に2,048経由先など）で、今の処理と走査を1回にまとめた場合を計測し、記録する。差が大きければ1回にまとめ、出力がバイト単位で変わらないことを確かめる。差が小さければ計測値を残して閉じる。
  - 手がかり: `internal/core/query_location.go` の位置探索（`findSpan` 周辺）。本文の解析を一本化するタスクをやると、自然に1回になる。

- [ ] fresh-review

### 構造の整理

v0.26.1 の後に着手する。各タスクの前提（突き合わせの fuzz、`--db` の別の綴りの修正、set のコメントの修正）は v0.26.0 にある。この見出しの中のタスクどうしに順序の制約はない。

- [ ] 本文の解析結果に出現位置を持たせ、各機能の組み直しをなくす
  - 目的: 本文の解析手順が parse・rewrite・query_location・convert・mentions の5か所に複製され、照合キーも2種類ある。構文の修正を1か所に入れても残りで漏れ、位置が黙って省かれたり書き換えがずれたりする。直近200 commit のうち20件が、構文の修正で5要素以上を同時に変えていた。
  - 完了条件: parse が段落の offset と開始・終了位置付きの出現を返し、query_location、rewrite の対象判定、convert の self-link 判定がそれを使う。複製した解析手順と2種類目の照合キーがなくなる。索引の再 build が要るかを確かめ、要るなら版の注記に書く。parse・位置・convert の fuzz と move-body fuzz が通る。
  - 手がかり: `parse.go`、`rewrite.go` の `bodyRewriteKey`、`query_location.go` の `locationMatch`、`convert.go`、`mentions.go`。DB の行から作る rewriteEntry（`disambiguate.go`、`move_rewrite.go`）は linkOccur から作れないので対象外。`move_link.go` には既に constructor がある。

- [ ] mutation の実行順を1つの実行機構にまとめる
  - 目的: 検証・書き込み・巻き戻し・索引コミットの実行順が add・disambiguate・move_dir に複製され、移動するノートは move_apply の別系統で処理される。検証の段を足すたびに各所へ手で入れることになり、入れ漏れた操作だけ書き換えの安全性が落ちる。writer の入口も3つあり、どれも resolve・lock・記録の読み取りを自分で行う。`dabce48`・`13b1ddc`・`10719c3` は同じ段を複数箇所へ入れた。
  - 完了条件: 各 mutation は計画（Plan）を作るだけにし、実行順は共通の実行機構が持つ。writer の入口は方針を引数に取る1関数になる。mutation 系の TLC 検査と400 seed の検査、増分 build のテストが通る。
  - 手がかり: `add.go`、`disambiguate.go`、`move_dir.go`、`move_apply.go`、`BeginIndexMutation`。

- [ ] 論理パスとディスク上の綴りを別の型にする
  - 目的: NFC に正規化した論理パスを os 操作に渡す、またはその逆の誤りが繰り返し入る（11 commit、2026-11-29 に4件）。CI の Unicode 回帰は既知のテスト名を並べただけで、新しい箇所の漏れを検出できない。
  - 完了条件: 論理パスとディスクの綴りを別の named type にし、os 操作はディスクの型だけを受ける wrapper を通す。論理パスを os 操作に渡すとコンパイルが通らない。macOS と Ubuntu の CI が通る。
  - 手がかり: 先に「索引を使わない走査で、別の綴りの `--db` を書き換え対象から除く」を直す。ADR 0039。

- [ ] CLI のコマンド定義を1つの表にまとめる
  - 目的: 新しいコマンドを足すと、usage・テスト表・README への追加が漏れる（mentions、status、cache-list、過去には repair など）。`--vault` の宣言が24ファイル、`indexReadHelp` の連結が13か所など、一覧が手書きになっている。
  - 完了条件: `cmd/mdhop/main.go` の switch を、名前・実行関数・種類を持つコマンドの表にする。routing・usage・コマンド一覧のテストを表から導く。README の英日のコマンド表が表と一致することをテストで確かめる。
  - 手がかり: `cmd/mdhop/main.go`。

- [ ] 文書の `mdhop` 実行例が今の CLI で通ることを `go test ./...` で確かめる
  - 目的: CLI を変えた後も、help の Examples・README・`examples/skills` に古い flag が残る（`07cdcfa` の後の `--fields` など）。同期だけの commit が10件ある。
  - 完了条件: 文書中の `mdhop` 実行例を集め、今の flag 定義で解析できることを確かめるテストが `go test ./...` で走る。`07cdcfa` の直後の commit で失敗し、HEAD で通ることを確かめる。
  - 手がかり: 「CLI のコマンド定義を1つの表にまとめる」の後だと、flag 定義を表から引ける。

- [ ] frontmatter の decode と値の走査を1単位にまとめるかを決める
  - 目的: frontmatter の decode の入口が3つ（`parse_frontmatter.go`、`rewrite_frontmatter.go`、`set.go`）あり、値の走査も二重にある。片方だけ直すと build・書き換え・set で解釈がずれる。`b468438` は両方を同時に直した。
  - 完了条件: 「set で、引用符を含む plain scalar の値の後ろのコメントを消さない」を直した後に、まとめた場合の変更範囲を見積もり、まとめるかを決める。まとめるなら、その作業をタスクにする。まとめる作業には、`set` で書き込んだ後に frontmatter を読み直し、対象キー以外の意味が変わっていれば書き込みを拒否する検査を含める。この検査は、リンクの書き換えにある同種の検査を使い回す。

