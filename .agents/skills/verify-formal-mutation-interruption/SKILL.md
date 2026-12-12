---
name: verify-formal-mutation-interruption
description: move・add・disambiguate の中断通知、build による索引再生成、外部編集の保護、置換前後の索引コミットを TLA+ で検査する。mutation のディスク書き込み・rename・巻き戻し・索引コミットや、中断後の build を変更するときに使う。
---

# mutation の中断と外部編集を検証する

[モデル](../../../specs/mutation-interruption/MutationInterruption.tla)が検査する規則は次のとおり。

- 中断を次の build または mutation で通知する。作業記録を見つけた build は [索引と書き換えの決定](../../../decisions/0058-persisted-wikilink-mode-and-index-build.md#vault-書き換えの中断通知と復旧) に従い、同一 mtime・size のファイルも読み直して残ったディスクから索引を全量生成する。曖昧さで拒否すれば旧索引と記録を保持し、公開できれば記録を消す。phantom は許す。記録が残っている間、次の mutation は通知し、本文・索引・記録を変えずにエラーで止まる。通知なしだと、利用者が途中の書き換えに気づかない。索引が違うと、検索結果やバックリンクが残った本文と食い違う。次の mutation が進むと、途中の書き換えの上に別の変更が重なり、記録も消える。
- 前進書き込みとエラー時の本文復元の直前に内容を比較し、期待していた内容と違えば上書きしない。前進書き込みの最初のファイルで違えば、何も書かずに競合エラーで終わる。2件目以降で違えば、先に書いたノートを本文復元と同じ比較付きで戻し、全部戻せたら記録を消して競合エラーで終わる。本文復元では、元の内容に戻っているノートは書かずに受け入れ、mdhop の候補とも元の内容とも違えば止めて記録を残す。これが破れるとエディタや同期ツールの保存が消えたり、一部だけ変わったことに気づかなかったりする。
- 部分変更が残らなかった操作（候補作成時の拒否、最初の書き込みでの競合、本文復元の完了、成功）は記録を残さない。これが破れると、何も変わっていないのに次の mutation が build まで毎回止まる。
- 予定した置換をすべて保存済み本文で確認できたときにだけ、その mutation の索引更新を一括でコミットする。候補作成時の置換漏れも副作用前に拒否する。これが破れると、検索結果やバックリンクが、書かれていないリンクを示す。

## 対象コード

- 入口と事前確認は `Move`（`move.go`）、`MoveDir`・`prepareMoveRewrites`（`move_dir.go`）、`checkMovedFilesNotStale`（`move_load.go`）、`Add`（`add.go`）、`Disambiguate`（`disambiguate.go`）、`checkRewriteSourcesFresh`（`rewrite.go`）。
- 候補の作成は `buildMovedFileRewrites`（`move_rewrite.go`）、`prepareMovedFileRewrites`（`move_apply.go`）、`prepareFileRewrites`・`rewriteContentCandidate`・`replaceBodyLinks`（`rewrite.go`）。書き込みとコミットの順序は `mutationPlan.execute`・`writeMutationRewrites`（`mutation_plan.go`）が持つ。索引の更新は `indexExternalRewrites`（`move_apply.go`）などの操作ごとの処理、コミット前の内容照合は `verifySavedRewrite`（`rewrite.go`）が受け持つ。
- 前進書き込みの比較は `checkRewriteContent`（`rewrite.go`）。一括書き換えは、候補作成後の再読、比較、バックアップ登録、書き込みの順で進む。再読・比較で競合した場合は、登録済みのバックアップを `restoreBackupFiles` に渡す。`Set` の `replaceSetFile`（`set.go`）は同じ比較を使い、同一ディレクトリの一時ファイルへの書き込みと close に成功してから置換する。move は外部ノートを書いた後で移動対象ノートの書き込みに進むため、後者の最初の競合でも外部ノートのバックアップを使って先に書いたノートを戻す。
- 巻き戻しは `restoreBackupFiles` が書き込みの逆順で進め、`writeRollbackContent` が復元対象の本文を元のバイト列と直前に mdhop が書いたバイト列に照合する。`rollbackMutationDisk`（`mutation_plan.go`）は rename を戻した後、移動対象と外部ノートの本文を一つの順序で復元する。比較不能か両方に不一致なら以降の本文復元も止め、`mutationPlan.execute` が記録を残す。`restoreSetBackup` も同じ比較を使う。
- 同じ実ファイルへの別名がある場合、前回の書き込みと今回の候補作成・再読が同じファイルを指し、候補作成時の元バイト列も一致したとき、前回書いたバイト列を期待値とする。巻き戻しでは各書き込みの直前のバイト列を逆順にたどる。モデルは実ファイルを別名で共有するケースを持たないため、通常の移動、別名経由の外部保存、パスの置き換え、異なる候補作成時点、別名への複数書き込みの巻き戻しを [回帰テスト](../../../internal/core/mutation_write_test.go) で確認する。
- 候補作成では、本文パーサーの実出現と予定のリンクを一件ずつ照合する。コミット直前に `verifySavedRewrite` が実際のファイルを再読し、書き込んだ候補全体と比較する。移動対象ノートは rename 後のパスで読み、リンク以外の外部保存も同じ比較で検出する。読み取れない場合や一致しない場合はトランザクションを巻き戻し、ディスクの復元は上記の外部編集保護に従う。
- 作業記録は `BeginIndexWrite`（`index_mutation.go`）、`readMutationRecord`・`startMutationRecord`・`removeMutationRecord`（`mutation_interruption.go`）。回復は `clearPublishedMutationRecord`（`mutation_interruption.go`）、`BuildWithRecovery`・`buildIncremental`・`invalidateBuildState`（`build_incremental.go`）、`prepareBuild`（`build_prepare.go`）、`buildPrepared`（`build.go`）。

現行モデルとの照合対象は、基点 `1ab22ab391d3479c6d0fe0b866e865841e8d226a` に、この照合記録と同じコミットで加えた前進書き込みの競合後の復元処理を適用したコード。書き込み開始前の権限エラーは [読み取り専用ファイルの回帰テスト](../../../internal/core/mutation_write_test.go) で、先に変更した本文が元に戻り、索引を保持して作業記録を消すことまで確認する。対象コードが変わったら、[中断通知と巻き戻し](../../../internal/core/mutation_interruption_test.go)、[前進書き込みと別名](../../../internal/core/mutation_write_test.go)、[候補不足と保存後の競合](../../../internal/core/mutation_rewrite_verification_test.go) の該当経路をモデルと照合する。

## 実行

リポジトリ直下から実行する。Java 17 と [TLA+ 1.7.4 の tla2tools.jar](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.4) を使う。jar の既定位置は `~/.local/share/tlaplus/1.7.4/tla2tools.jar`。別の位置に置いた場合は `TLC_JAR` で指定する。スクリプトは jar の SHA-256 を照合する。TLC はローカルの管理用ソケットを開くため、それを許可する環境で実行する。

```sh
sh specs/mutation-interruption/check.sh
sh specs/mutation-interruption/replay-current.sh
```

現行モデルの全不変条件と、次の mutation の拒否を表す action 性質 `NextMutationNoEffect` が `PASS` になり、故障注入32件と到達確認23件で期待した反例が出ると、1本目は終了コード0になる。現行モデルは異なる7,838状態で確認した。期待した反例は不変条件または action 性質を一つずつ指定して確認する。モデルの終端では以後の変化を想定しないため、TLC のデッドロック検査を無効にする。2026-12-03 に `c04c2bf` の上でモデルの検査を更新し、1本目を再実行して上の件数と状態数を確認した。macOS arm64 で TLC の全検査は約47秒だった。

2本目は、`line-shift` と `commit-after-save` を通常の Go 回帰テストから実行する。行ずれは書き込み前に拒否し、旧リンクの外部再保存は索引更新を拒否して中断記録を残すことを確かめる。索引コミットと回復 build の公開直後の中断は [実プロセスの回帰テスト](../../../cmd/mdhop/concurrent_index_replay_test.go) の `TestReplayInterruptedIndexPublication` で確かめる。

```sh
sh specs/mutation-interruption/check.sh current
TRACE=1 sh specs/mutation-interruption/check.sh mutations
TRACE=1 sh specs/mutation-interruption/check.sh coverage
```

`TRACE=1` で期待した反例の状態列を出す。

## 故障注入と到達確認

当初の修正前モデル（`5e28eb4`）は、通知漏れ、書き込み・巻き戻し時の外部編集の消失、候補作成・コミット時の置換漏れの6件を再現した。作業記録と内容比較を導入し、確認済みの経路を現行モデルへ順次反映した。

| 修正前の反例 | 現行の回帰検査 |
| --- | --- |
| 次の build・mutation の通知漏れ | [中断通知](../../../internal/core/mutation_interruption_test.go) の `TestInterruptedMove`（`notification`・`next-mutation`） |
| 書き込み直前の外部編集が消える、先行書き込みが残る、または復元中の競合後も書き続ける | [前進書き込み](../../../internal/core/mutation_write_test.go) の `TestMoveChecksRewriteContent`・`TestMoveStopsRollbackAfterForwardConflict` |
| 巻き戻し直前の外部編集が消える | [巻き戻し](../../../internal/core/mutation_interruption_test.go) の `TestMoveRollbackProtectsExternalEdit` |
| 候補作成時の行ずれやコミット時の置換漏れを成功とする | [置換の検証](../../../internal/core/mutation_rewrite_verification_test.go) の `line-shift`・`commit-after-save`。各経路がエラーになり、索引が保持されることを確認する。 |

故障注入では、作業記録を作らない、build または mutation が通知しない、通知後も増分経路を使う、正常終了時に記録を残す、索引の公開後に処理を中断したときに記録を消す、曖昧さで拒否したときに記録を消す、巻き戻し時の競合で記録を消す、前進書き込みの競合で先に書いたノートを戻さない、前進書き込みの競合で巻き戻した後に競合以外の結果を返す、元の内容に戻っているノートを競合とする、巻き戻しで元の内容のノートを書き直す、候補作成時の拒否・最初の書き込みでの競合・巻き戻し完了・成功のそれぞれで記録を残す、次の mutation が本文・ノートの場所・索引・索引の再利用可否・記録のそれぞれを変える、増分経路で署名が変わったノートの以前の解析結果を使う、曖昧さで拒否した索引を公開する、前進書き込みと巻き戻しのそれぞれで内容比較を外す、切り詰め後に終了する前進書き込みと巻き戻しのそれぞれで内容比較を外す、初回・部分更新後それぞれの競合を成功扱いする、候補作成・コミットそれぞれの置換確認を外す、置換漏れの拒否時に索引を部分更新する、という変更を一つずつ入れる。

到達確認では、各コマンドの通常コミット、書き込みや rename の途中での終了、前進書き込みと巻き戻しそれぞれで切り詰めた後の終了、通知後の phantom 登録、曖昧さによる build 拒否、新索引の公開後に記録が残る中断点、署名が変わった外部編集を通常の増分 build と中断後の全量復旧が索引に反映すること、初回の書き込み競合、部分更新後の書き込み競合からの全件巻き戻し、その巻き戻し中の競合による停止、巻き戻し時の競合、元の内容に戻っているノートの受け入れ、候補作成時の拒否、コミット時の拒否、リンクを保つ外部保存によるコミット拒否を確認する。

曖昧さで拒否された回復 build と、索引公開後に再中断した回復 build のそれぞれから、記録を見つけた次の mutation が通知して拒否される遷移に到達する。`NextMutationNoEffect` は、どちらの遷移でも本文、ノートの場所、索引、再利用可否、記録が変わらないことを検査する。一時コピーで片方ずつ遷移を外すと、対応する到達確認が失敗した。切り詰めの到達確認は、前進書き込みと巻き戻しそれぞれの開始段階と中断時の本文変化を観測する。前進側だけを外した一時コピーでは、巻き戻し側に到達したうえで前進側の到達確認が失敗した。

## 検査範囲と保守

- 3〜4ノート、書き換え対象リンク2件、各実行で本処理に進む mutation 1回と外部保存最大1回。前進書き込みの競合で巻き戻している間だけ、2回目の外部保存を許す。外部保存には、書いたノートを元のバイト列に戻す操作を含める。mtime とサイズを保つ外部保存は、リンクの意味を保つ本文変更に限る。外部保存でリンクや行位置が変わるモデル入力では署名も変わる。mtime だけが変わる操作も含む。索引はノートのパス、リンクの表記・行ずれ・解決先に絞る。全量 build の基準値はキャッシュや書き換え計画を使わず、ディスク本文とパスから求める。増分経路では保存済みの解析結果を使う場合も、モデル上の全リンクを再解決する。実装が再評価する依存の選定、構文ごとの解析、メタデータ、追加ノート内のリンク、ディスクのみのファイル、外部で rename 済みの move、`set`、`disambiguate --scan` は抽象化した範囲の外にある。
- 実装は作業記録を検知すると全量再生成するため、静止した Vault でリンクの宛先が変わり mtime とサイズが元と同じ場合も、残っている本文を索引に反映する。[TestInterruptedMove](../../../internal/core/mutation_interruption_test.go) の `notification` は、同じサイズの宛先変更を中断後に残し、mtime を元に戻してから build する。復旧後のリンクが phantom を指し、全量 build と索引が一致することを確認する。
- 内容確認から書き込み開始までの割り込みは範囲外とする。モデルでは個々の上書きの途中で終わり、本文が切り詰められ得る。通知後にディスクから索引を作り、本文の復元は利用者が Git で行う。モデルはコミット時の本文確認と SQLite の公開を一つの動作で表す。実装は保存ファイルを順次再読するため、各再読から索引の公開までに起きた外部保存は検査範囲外となる。
- 停止後の build 中に vault が変わらないことを前提とする。複数 writer の競合、強制終了後のロック解放、後続 writer の通知は [並行索引アクセスの検証](../verify-formal-concurrent-index/SKILL.md) が扱う。電源断、rename の巻き戻し自体の故障、利用者の手動修復はこのモデルの範囲外とする。回復 build の索引公開（`buildPrepared`）と記録消去（`clearPublishedMutationRecord`）を分けて検査する。公開から消去の間で止まった場合は公開済みの索引と記録の両方を保持し、静止した Vault で再度 build に進める。ファイル名や rename の永続化方式は実装と回帰テストで確認する。作業記録と一時ファイルの走査除外は、DB 本体と同じく開始時に確定した実名で照合する（[索引と書き換えの決定](../../../decisions/0058-persisted-wikilink-mode-and-index-build.md#索引設定の独立配置と公開)）。
- 新しい反例は状態列を元に実際のコマンドか再現用テストで確かめる。起こり得ない順序ならコードに合わせてモデルを直す。仕様を変える場合は旧規則・新規則・根拠を示して利用者の確認を得る。規則・モデル・故障注入の変更は別担当の点検を受ける。
