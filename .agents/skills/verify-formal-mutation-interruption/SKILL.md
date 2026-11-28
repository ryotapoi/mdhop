---
name: verify-formal-mutation-interruption
description: move・add・disambiguate の中断通知、build による索引再生成、外部編集の保護、置換前後の索引コミットを TLA+ で検査する。mutation のディスク書き込み・rename・巻き戻し・索引コミットや、中断後の build を変更するときに使う。
---

# mutation の中断と外部編集を検証する

[モデル](../../../specs/mutation-interruption/MutationInterruption.tla)が検査する規則は次のとおり。

- 中断を次の build または mutation で通知する。作業記録を見つけた build は [ADR 0038](../../../decisions/0038-incremental-build-and-location-policy.md#vault-書き換えの中断通知と復旧) に従い、同一 mtime・size のファイルも読み直して残ったディスクから索引を全量生成する。曖昧さで拒否すれば旧索引と記録を保持し、公開できれば記録を消す。phantom は許す。通知なしだと、利用者が途中の書き換えに気づかない。索引が違うと、検索結果やバックリンクが残った本文と食い違う。
- 前進書き込みとエラー時の本文復元の直前に内容を比較し、期待していた内容と違えば上書きせずエラーで止める。復元時は直前に mdhop が書いた内容と比較する。部分更新後に止まった場合は中断の通知を残す。これが破れるとエディタや同期ツールの保存が消えたり、一部だけ変わったことに気づかなかったりする。
- 予定した置換をすべて保存済み本文で確認できたときにだけ、その mutation の索引更新を一括でコミットする。候補作成時の置換漏れも副作用前に拒否する。これが破れると、検索結果やバックリンクが、書かれていないリンクを示す。

## 対象コード

- 入口と事前確認は `Move`（`move.go`）、`MoveDir`・`prepareMoveRewrites`（`move_dir.go`）、`checkMovedFilesNotStale`（`move_load.go`）、`Add`（`add.go`）、`Disambiguate`（`disambiguate.go`）、`checkRewriteSourcesFresh`（`rewrite.go`）。
- 書き込みとコミットは `executeMoves`、`buildMovedFileRewrites`（`move_rewrite.go`）、`prepareMovedFileRewrites`・`applyMovedFileRewrites`・`updateExternalEdgesAndMtimes`（`move_apply.go`）、`prepareFileRewrites`・`rewriteContentCandidate`・`replaceBodyLinks`・`applyPreparedFileRewrites`・`restoreBackupFiles`（`rewrite.go`）。
- 前進書き込みの比較は `checkRewriteContent`（`rewrite.go`）。一括書き換えは、候補作成後の再読、比較、バックアップ登録、書き込みの順で進む。`Set`（`set.go`）も書き込み直前に同じ比較を使う。move は外部ノートを書いた後で移動対象ノートの書き込みに進むため、後者の最初の競合でも先に書いた内容と記録が残る。
- 巻き戻しは `restoreBackupFiles` が書き込みの逆順で進め、`writeRollbackContent` が復元対象の本文と直前に mdhop が書いたバイト列を比較する。`executeMoves` は rename を戻した後、移動対象と外部ノートの本文を一つの順序で復元する。比較不能か不一致なら以降の本文復元も止め、`finishMutationRecord` が記録を残す。`restoreSetBackup` も同じ比較を使う。
- 同じ実ファイルへの別名がある場合、前回の書き込みと今回の候補作成・再読が同じファイルを指し、候補作成時の元バイト列も一致したとき、前回書いたバイト列を期待値とする。巻き戻しでは各書き込みの直前のバイト列を逆順にたどる。モデルは実ファイルを別名で共有するケースを持たないため、通常の移動、別名経由の外部保存、パスの置き換え、異なる候補作成時点、別名への複数書き込みの巻き戻しを [回帰テスト](../../../internal/core/mutation_write_test.go) で確認する。
- 作業記録は `openMutationDB`・`startMutationRecord`・`finishMutationRecord`（`mutation_interruption.go`）。回復は `BuildWithRecovery`・`buildIncremental`・`invalidateBuildState`（`build_incremental.go`）、`prepareBuildWithout`（`build_prepare.go`）、`buildPrepared`（`build.go`）。

現行モデルは `8774ee5d815db0fa49ca3547d1e994e49a3cf813` を基準に、巻き戻し直前の本文確認を加えた差分まで照合した。対象コードが変わったら、[中断通知と巻き戻し](../../../internal/core/mutation_interruption_test.go)・[前進書き込みと別名](../../../internal/core/mutation_write_test.go) の回帰テストと [未修正の反例の再現用テスト](../../../specs/mutation-interruption/testdata/replay_test.go) の該当経路をモデルと照合する。

## 実行

リポジトリ直下から実行する。Java 17 と [TLA+ 1.7.4 の tla2tools.jar](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.4) を使う。jar の既定位置は `~/.local/share/tlaplus/1.7.4/tla2tools.jar`。別の位置に置いた場合は `TLC_JAR` で指定する。スクリプトは jar の SHA-256 を照合する。TLC はローカルの管理用ソケットを開くため、それを許可する環境で実行する。

```sh
sh specs/mutation-interruption/check.sh
sh specs/mutation-interruption/replay-current.sh
```

1本目は実測33秒。現行モデルの既知の反例2件と、前進書き込み・巻き戻しの外部編集保護、中断通知、全量復旧、記録保持と消去の `PASS`、修正後モデルの `PASS`、故障注入20件、到達確認21件（現行4件、修正後17件）がそろうと終了コード0になる。現行は異なる5,541状態、修正後は異なる4,593状態で確認した。反例を期待する実行は不変条件を一つずつ指定し、後続の検査が最初の反例で打ち切られることを避ける。修正後モデルは全不変条件を同じ実行で検査する。モデルの末尾では停止後の処理を検査し終えた状態を終端としているため、TLC のデッドロック検査を無効にする。

2本目は Python 3 とプロジェクトの Go を使う。Go overlay で使い捨て vault 用のテストを読み、現行コードの反例2件が再現できると `PASS` になる。前進書き込みの `write-overwrites` と巻き戻しの `rollback-overwrites` は実装側の回帰テストに移した。残る反例を修正するときも、そのテストを実装側の回帰テストに移し、ここで期待する現行動作を更新する。

```sh
TRACE=1 sh specs/mutation-interruption/check.sh current
sh specs/mutation-interruption/check.sh fixed
TRACE=1 sh specs/mutation-interruption/check.sh mutations
TRACE=1 sh specs/mutation-interruption/check.sh coverage
```

`TRACE=1` で各反例の状態列を出す。現行の反例を除外するフィルターは使っていない。修正後の `PASS` は作業記録、通知、内容比較、コミット条件を入れた手順についての結果。

## 反例と壊し方

| 現行の反例 | 再現用テスト | backlog の不具合修正 |
| --- | --- | --- |
| 行ずれで置換せずに進む。書き換え後に外から旧リンクを再保存した場合も索引をコミットする | `line-shift`、`commit-after-save` | 書き換える予定のリンクが本文に見つからないとき、成功として扱わない |

故障注入では、作業記録を作らない、build または mutation が通知しない、通知後も増分経路を使う、正常終了時に記録を残す、索引の公開後に処理を中断したときに記録を消す、曖昧さで拒否したときに記録を消す、部分更新後の競合または巻き戻し時だけの競合で記録を消す、増分経路で署名が変わったノートの以前の解析結果を使う、曖昧さで拒否した索引を公開する、前進書き込みと巻き戻しのそれぞれで内容比較を外す、切り詰め後に終了する前進書き込みと巻き戻しのそれぞれで内容比較を外す、初回・部分更新後それぞれの競合を成功扱いする、候補作成・コミットそれぞれの置換確認を外す、置換漏れの拒否時に索引を部分更新する、という変更を一つずつ入れる。

到達確認では、各コマンドの通常コミット、書き込みや rename の途中での終了、前進書き込みと巻き戻しそれぞれで切り詰めた後の終了、通知後の phantom 登録、曖昧さによる build 拒否、新索引の公開後に記録が残る中断点、署名が変わった外部編集を通常の増分 build と中断後の全量復旧が索引に反映すること、初回と部分更新後の書き込み競合、巻き戻し時の競合、コミット拒否を確認する。

## 検査範囲と保守

- 3〜4ノート、書き換え対象リンク2件、各実行で mutation 1回と外部保存最大1回。本文だけが変わって mtime とサイズを保つ保存、mtime だけが変わる操作を含む。索引はノートのパス、リンクの表記・行ずれ・解決先に絞る。全量 build の基準値はキャッシュや書き換え計画を使わず、ディスク本文とパスから求める。増分経路では保存済みの解析結果を使う場合も、モデル上の全リンクを再解決する。実装が再評価する依存の選定、構文ごとの解析、メタデータ、追加ノート内のリンク、ディスクのみのファイル、外部で rename 済みの move、`set`、`disambiguate --scan` は抽象化した範囲の外にある。
- 内容確認から書き込み開始までの割り込みは範囲外とする。修正後モデルも個々の上書きの途中で終わり、本文が切り詰められ得る。通知後にディスクから索引を作り、本文の復元は利用者が Git で行う。コミット時の本文確認と SQLite の公開は同一の動作で表し、実装ではその間の外部保存に対する根拠が必要になる。
- 停止後の build 中に vault が変わらないことを前提とする。複数プロセスが同時に索引を書き込む場合、電源断、rename の巻き戻し自体の故障、利用者の手動修復は別の範囲とする。回復 build の索引公開（`buildPrepared`）と記録消去（`clearPublishedMutationRecord`）を分けて検査する。公開から消去の間で止まった場合は公開済みの索引と記録の両方を保持し、静止した Vault で再度 build に進める。ファイル名や rename の永続化方式は実装と回帰テストで確認する。作業記録と一時ファイルの走査除外は DB 本体と同じ完全一致で照合し、別の綴りの `--db` は範囲外とする。
- 新しい反例は状態列を元に実際のコマンドか再現用テストで確かめる。起こり得ない順序ならコードに合わせてモデルを直す。仕様を変える場合は旧規則・新規則・根拠を示して利用者の確認を得る。規則・モデル・故障注入の変更は別担当の点検を受ける。
