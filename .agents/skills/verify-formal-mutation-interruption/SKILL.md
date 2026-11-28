---
name: verify-formal-mutation-interruption
description: move・add・disambiguate の中断通知、build による索引再生成、外部編集の保護、置換前後の索引コミットを TLA+ で検査する。mutation のディスク書き込み・rename・巻き戻し・索引コミットや、中断後の build を変更するときに使う。
---

# mutation の中断と外部編集を検証する

[モデル](../../../specs/mutation-interruption/MutationInterruption.tla)が検査する規則は次のとおり。

- 中断を次の build または mutation で通知する。中断後の build は [ADR 0038](../../../decisions/0038-incremental-build-and-location-policy.md#自動差分-build) の保証範囲（同一 mtime・size の編集・復元と、ファイルシステムの時刻分解能以下の同サイズ変更を除く）で、残ったディスクから全量 build と同じ索引を作る。全量 build が曖昧さで拒否するなら旧索引を保持して拒否し、phantom は許す。通知なしだと、利用者が途中の書き換えに気づかない。索引が違うと、検索結果やバックリンクが残った本文と食い違う。
- 前進書き込みとエラー時の本文復元の直前に内容を比較し、期待していた内容と違えば上書きせずエラーで止める。復元時は直前に mdhop が書いた内容と比較する。部分更新後に止まった場合は中断の通知を残す。これが破れるとエディタや同期ツールの保存が消えたり、一部だけ変わったことに気づかなかったりする。
- 予定した置換をすべて保存済み本文で確認できたときにだけ、その mutation の索引更新を一括でコミットする。候補作成時の置換漏れも副作用前に拒否する。これが破れると、検索結果やバックリンクが、書かれていないリンクを示す。

## 対象コード

- 入口と事前確認は `Move`（`move.go`）、`MoveDir`・`prepareMoveRewrites`（`move_dir.go`）、`checkMovedFilesNotStale`（`move_load.go`）、`Add`（`add.go`）、`Disambiguate`（`disambiguate.go`）、`checkRewriteSourcesFresh`（`rewrite.go`）。
- 書き込みとコミットは `executeMoves`、`buildMovedFileRewrites`（`move_rewrite.go`）、`prepareMovedFileRewrites`・`applyMovedFileRewrites`・`updateExternalEdgesAndMtimes`（`move_apply.go`）、`prepareFileRewrites`・`rewriteContentCandidate`・`replaceBodyLinks`・`applyPreparedFileRewrites`・`restoreBackupFiles`（`rewrite.go`）。
- 回復は `build`・`buildIncremental`・`invalidateBuildState`（`build_incremental.go`）、`prepareBuildWithout`（`build_prepare.go`）、`buildPrepared`（`build.go`）。

現行モデルを照合した基準コミットは `a3fb49bf266aaf63167064be962e12e1a429eb30`。モデルの動作名から対応するコードの行をたどれる。対象コードが変わったら、該当動作と [現行コードの再現用テスト](../../../specs/mutation-interruption/testdata/replay_test.go) を確認する。

## 実行

リポジトリ直下から実行する。Java 17 と [TLA+ 1.7.4 の tla2tools.jar](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.4) を使う。jar の既定位置は `~/.local/share/tlaplus/1.7.4/tla2tools.jar`。別の位置に置いた場合は `TLC_JAR` で指定する。スクリプトは jar の SHA-256 を照合する。TLC はローカルの管理用ソケットを開くため、それを許可する環境で実行する。

```sh
sh specs/mutation-interruption/check.sh
sh specs/mutation-interruption/replay-current.sh
```

1本目は約23秒。現行モデルの既知の反例6件と build 一致の `PASS`、修正後モデルの `PASS`、故障注入13件、到達確認14件がそろうと終了コード0になる。現行の build 一致は全3,095状態、修正後は全2,053状態で確認した。反例を期待する実行は不変条件を一つずつ指定し、後続の検査が最初の反例で打ち切られることを避ける。修正後モデルは全不変条件を同じ実行で検査する。モデルの末尾では停止後の処理を検査し終えた状態を終端としているため、TLC のデッドロック検査を無効にする。

2本目は Python 3 とプロジェクトの Go を使う。Go overlay で使い捨て vault 用のテストを読み、現行コードの反例6件が再現できると `PASS` になる。テスト本体の所要時間は約0.08秒。修正後の製品コードでは、修正した反例のテストを実装側の回帰テストに移し、ここで期待する現行動作を更新する。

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
| ファイル書き込み後に終了すると、次の build・mutation が中断を通知しない | `notification`、`next-mutation` | mutation が途中で止まったことを次の build・mutation で知らせる |
| 候補作成後の外部保存が書き込みで消える | `write-overwrites` | mutation の書き込み前に本文の外部編集を検知する |
| 書き込み後の外部保存がエラー時の復元で消える | `rollback-overwrites` | mutation の巻き戻し前に本文の外部編集を検知する |
| 行ずれで置換せずに進む。書き換え後に外から旧リンクを再保存した場合も索引をコミットする | `line-shift`、`commit-after-save` | 書き換える予定のリンクが本文に見つからないとき、成功として扱わない |

故障注入では、作業記録を作らない、build または mutation が通知しない、部分更新後の競合で記録を消す、署名が変わったノートを再解析せず以前の解析結果を使う、曖昧さで拒否した索引を公開する、書き込み・巻き戻しそれぞれの内容比較を外す、初回・部分更新後それぞれの競合を成功扱いする、候補作成・コミットそれぞれの置換確認を外す、置換漏れの拒否時に索引を部分更新する、という変更を一つずつ入れる。

到達確認では、各コマンドの通常コミット、書き込みや rename の途中での終了、切り詰め後の終了、通知後の phantom 登録と曖昧さによる build 拒否、署名が変わった外部編集を増分 build が索引に反映すること、初回と部分更新後の書き込み競合、巻き戻し時の競合、コミット拒否を確認する。

## 検査範囲と保守

- 3〜4ノート、書き換え対象リンク2件、各実行で mutation 1回と外部保存最大1回。索引はノートのパス、リンクの表記・行ずれ・解決先に絞る。全量 build の基準値はキャッシュや書き換え計画を使わず、ディスク本文とパスから求める。増分経路では保存済みの解析結果を使う場合も、モデル上の全リンクを再解決する。実装が再評価する依存の選定、構文ごとの解析、メタデータ、追加ノート内のリンク、ディスクのみのファイル、外部で rename 済みの move、`disambiguate --scan` は抽象化した範囲の外にある。
- 内容確認から書き込み開始までの割り込みは範囲外とする。修正後モデルも個々の上書きの途中で終わり、本文が切り詰められ得る。通知後にディスクから索引を作り、本文の復元は利用者が Git で行う。コミット時の本文確認と SQLite の公開は同一の動作で表し、実装ではその間の外部保存に対する根拠が必要になる。
- 停止後の build 中に vault が変わらないことを前提とする。複数プロセスが同時に索引を書き込む場合、電源断、rename の巻き戻し自体の故障、通知後の再試行や利用者の手動修復は別の範囲とする。モデルは作業記録の永続化・通知後の消去方式を定めない。
- 新しい反例は状態列を元に実際のコマンドか再現用テストで確かめる。起こり得ない順序ならコードに合わせてモデルを直す。仕様を変える場合は旧規則・新規則・根拠を示して利用者の確認を得る。規則・モデル・故障注入の変更は別担当の点検を受ける。
