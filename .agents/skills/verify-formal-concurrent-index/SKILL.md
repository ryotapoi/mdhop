---
name: verify-formal-concurrent-index
description: build・mutation の共通ロックと、読み取りコマンドの索引トランザクションを TLA+ で検査する。build の索引公開、書き手のロックや中断時の解放、索引の読み取りトランザクション、SQLite の書き込み待機を変更するときに使う。
---

# 並行索引アクセスを検証する

[モデル](../../../specs/concurrent-index/ConcurrentIndex.tla)が検査する規則は次のとおり。

- 同じ索引に書き込む全コマンドは、事前の索引読み取りやファイル操作より前に共通ロックを取得し、公開・コミット・必要な巻き戻しまで保持する。取得できなければ待たずに副作用前にエラーを返す。強制終了でロックは解放され、部分更新が残った場合は次の書き手が[中断の規則](../verify-formal-mutation-interruption/SKILL.md)に従って知らせ、本文・索引・作業記録を変えずにエラーで止まる。回復 build は先行コマンドが通知済みでも中断を通知する。新しい索引を公開した後に作業記録を消し、公開に失敗した場合は記録を残す。前回の索引から変わっていない build は索引を置き換えずにロックを解放する。競合を成功として扱うと、後から古い索引が公開され、更新したメタ、消したノート、移動先へのリンクが黙って元に戻る。ロックが残ると中断後に書き込みを再開できない。
- 1回の読み取りコマンドの索引 SQL は1つの読み取りトランザクションで実行し、同じ公開済み世代の同じコミット済み状態から結果を作る。本文ファイルは時点保証の対象外とする。索引の読み取りが書き手のコミットを妨げた場合、書き手は有限の busy_timeout で待ち、読み取りが期限内に終われば続行し、期限を超えれば索引をコミットせずエラーを返す。読み取り時点が混ざると、どの時点でも条件を満たさないノートを返す。待機を省くと短い読み取りでも書き込みが失敗し、期限がなければ読み取りが続く間に書き手が戻らない。

## 対象コード

- 共通ロックは `acquireIndexLock`（`index_lock*.go`）。`WithIndexMutation`（`session.go`）が配置の事前確認後、作業記録の確認前に取得する。`IndexMutation` の各メソッド、`BuildWithRecovery`、`MigrateWithRecovery` は同じロックの保持中に実行する。
- 公開は `BuildWithRecovery`・`buildIncremental`・`verifyBuildInputs`（`build_incremental.go`）、`buildPrepared`・`confirmBuildInputs`・`publishBuildDB`（`internal/core/build.go`）、`StageBuild`・`copyBuildDB`・`BuildWriter.Publish`（`internal/indexdb/build.go`）、`prepareBuild`（`build_prepare.go`）、`MigrateWithRecovery`（`migrate.go`）。
- mutation の事前処理・ファイル書き込み・コミットは `Update`、`Delete`、`Move`・`MoveDir`・`MoveTemplate`、`Add`、`Disambiguate`、`Set` が計画を作り、`Session.Execute`（`plan.go`）が実行する。索引の再利用情報は `invalidateBuildState`（`build_incremental.go`）。
- 接続と SQLite 設定は `openDBWithAccess`・`OpenRead`・`checkIndex`（`internal/indexdb/connection.go`）。索引の読み取りは `Mentions`（`mentions.go`）、`Query`・取得とプレビューの補助関数（`query*.go`）、`Search`（`search.go`）、`Inspect`（`inspect.go`）など。
- 共通ロック・読み取りトランザクション・有限待機はモデルの規則を実装したもので、[索引アクセスの回帰検査](../../../cmd/mdhop/concurrent_index_replay_test.go) に記録した。TLC の `current` 変種は、この実装済みの規則を表す。下の「修正前の反例と現行の検査」の表は、これらを入れる前のコード（`5e28eb4d0bdb5b120f8ed9ced3c5fa960362095c`）で確かめた反例に由来する。

## 実行

リポジトリ直下で実行する。TLC は Java 17 と [TLA+ 1.7.4 の tla2tools.jar](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.4) を使う。jar の既定位置は `~/.local/share/tlaplus/1.7.4/tla2tools.jar`。別の場所に置いた場合は `TLC_JAR` を指定する。スクリプトは jar の SHA-256 を照合する。TLC がローカルの管理用ソケットを開ける環境で実行する。

```sh
sh specs/concurrent-index/check.sh
go test ./cmd/mdhop -run '^TestReplay(ConcurrentIndex|PendingWriter)$' -count=1
```

TLC の `current` は製品の現行規則を表し、異なる2,413状態で不変条件、有限待機の進行性、次の書き手の拒否を表す action 性質 `NextMutationNoEffect` を検査する。故障注入25変種・30検査（進行性2件、action 性質3件）と到達確認26件も実行する。故障注入は `current` から安全装置を1つ外した変種で、狙う不変条件の反例が出れば成功とする。到達確認は目的の状態を否定する不変条件を与え、その反例が出れば成功とする。

2026-12-03 に `c04c2bf` の上でモデルの検査を更新し、TLC を再実行して上の件数と状態数を確認した。macOS arm64 で TLC の全検査は約45秒だった。

[回帰テスト](../../../cmd/mdhop/concurrent_index_replay_test.go)は `go test ./...` で実行する。テストバイナリを子プロセスとして起動し、停止点を設定してから使い捨て vault に対して CLI の `main` を呼ぶ。競合時の即時拒否、先行操作の公開・コミット、強制終了後のロック解放と中断通知を確認する。SQLite のテストは既存 reader・COMMIT 中の writer・新規 reader を使い、期限内の成功と期限超過時の結果、経過時間を確認する。新規 reader の timeout を測る試験では、試験側の writer に長い待機時間を設定する。

```sh
sh specs/concurrent-index/check.sh current
TRACE=1 sh specs/concurrent-index/check.sh mutations
TRACE=1 sh specs/concurrent-index/check.sh coverage
```

## 修正前の反例と現行の検査

| 修正前の反例 | 実 CLI の検査 | 現行の期待 |
| --- | --- | --- |
| 検査後の update が増分・全量 build の公開で消える。同一署名の編集を取り込んだ update も増分公開で消える。 | `update-before-rename`、`update-before-full-rename`、`update-same-signature` | update は拒否され、先行 build が公開する。 |
| 検査後の `--rm` なし delete で消したノート、または move で変えた移動先とリンクが、増分公開で元に戻る。 | `delete-before-rename`、`move-before-rename`、`move-after-copy` | delete・move は拒否され、先行 build が公開する。 |
| 最初の書き込みを済ませた update が rename をまたいで旧ファイルへ commit する。書き込み前に rename されると `SQLITE_READONLY_DBMOVED` になる。 | `update-after-write-across-rename`、`update-first-write-across-rename` | 増分・全量 build は拒否され、update がコミットする。次の build は全量再生成する。 |
| コピー後に update・delete がコミットすると、ノートの結果は一致しても無効化した再利用情報が復活する。 | `update-after-copy`、`delete-after-copy` | update・delete は拒否され、先行 build が公開する。 |
| 後続 build の公開後、先行 build が古い候補を公開する。 | `older-build-publishes-last` | 後続 build は拒否され、先行 build だけが公開する。 |
| mentions が異なるコミットのリンク済み判定とメタ条件を使い、前後どちらの時点でも対象外のノートを返す。 | `mentions-mixes-revisions` | 先行 reader が同じ時点を読み終えた後で update がコミットし、両方の時点で対象外のノートが除外される。 |
| 読み取り側が明示トランザクションを保持すると、update は commit で直ちに `SQLITE_BUSY` になる。 | `read-transaction-blocks-commit` | reader が期限内に終われば update はコミットする。5秒の期限を過ぎると `SQLITE_BUSY` を返し、索引は更新されない。 |

`reader-across-rename` では旧世代の reader が新世代の公開と更新後も旧索引を読了し、置換後の reader は新索引を読む。`TestReplayPendingWriter` では、COMMIT 待機中に始まった新規 reader がロックの解放後に読めることと、5秒の期限を過ぎると版検査で `SQLITE_BUSY` を返すことを確認する。書き手を強制終了する検査では、変更したディスク内容と作業記録が残った状態から、次の writer の通知と build・migrate の回復を確認する。 [SQLite のロック状態](https://www.sqlite.org/lockingv3.html#locking)

故障注入では、ロックを省く・取得を遅らせる・早く解放する、競合を成功扱いする、DB を完成させずに公開する、最終検査を無視する、強制終了後にロックを残す、中断通知を省く、再利用を無効化しない、読み取りトランザクションを外す・早く閉じる・別世代を開く・読み取りロックを無視する、待機を省く・期限で打ち切らない・解放後も commit しない・timeout 時に commit する、無変更の build が索引を置き換える、回復 build が公開後に作業記録を残す、記録が残る間の次の書き手が本文・索引（コミットを伴う）・作業記録のそれぞれを変える変種を検査する。遅延ロックは、move では競合エラー後に本文変更が残ること、update ではロック取得前に開いた旧世代への最初の書き込みが 1032 で失敗することから検出する。mutation のロックを省く変種は、update が rename をまたいで旧ファイルへ commit すること（`NoDetachedCommit`）からも検出する。ロックの漏れは後続 writer が取得を拒否されること、未完成 DB は直列期待値にある項目が欠けることから検出する。

到達確認は、増分・全量・無変更 build、入力変化による拒否、rename 失敗、writer の両順と競合拒否、旧・新世代の読み取り、待機後の成功と timeout、待機中の別 writer の拒否、旧世代の読み取り中の新世代への書き込み、強制終了後のロック再取得と中断通知を含む。ロック漏れの故障注入は、build の後の mutation と mutation の後の build で、後続がロックを取得できるかを照合する。直列実行の照合は、build と mutation の両方が完了する場合と、2つの build が完了する場合にも到達する。

先行 mutation が中断を通知して拒否された後、回復 build 自身が通知して公開する遷移に到達する。作業記録を読んだ回復 build が rename に失敗し、記録を保持してロックを解放する経路と、無変更 build が2件続けて完了してロックを解放する経路にも到達する。一時コピーでは、先行 mutation の通知を流用する変更を `RecoveryNotifies`、回復の rename 失敗で記録を消す変更を `RecoveryFailureKeepsRecord` の反例で検出した。無変更終了でロックを残す変更では `NoConsecutiveUnchangedBuilds` の反例が得られず、到達確認が失敗した。

## 範囲と保守

- build 1件、mutation 1件、reader 1件を基本とし、build 同士の競合と無変更 build のロック解放では build を2件にする。1件の変更対象と1件の追加ノートを抽象化し、外部編集・削除は最大1回に絞る。build が公開する物理世代と in-place commit の改訂を分け、各接続は開いた世代を保持する。コピー、最終検査、rename の間の割り込みを検査する。通常の参照コマンドは mentions の2文で、書き手は update・delete・move 相当で代表する。
- 索引の内容、再利用の可否、メタ条件・リンク済みの判定は抽象値で表す。直列実行の期待索引は成功した commit と公開の順に計算し、操作終了後に公開索引のノート・追加項目・再利用可否と比較する。外部編集は最終検査後にも許すため、他の書き込み成功が間に入らなければ最終検査時の入力を採用する。SQLite のページコピー・ジャーナル、複数ノートの走査中の競合、詳細なファイル更新・巻き戻し、電源断やネットワーク filesystem は範囲外。コピー開始と完了の間に割り込みを許し、完了時にコピー元の抽象値を一括で取得する。読取2文は実際に接続先世代を読む。同世代の commit を読み取りロックで抑える。新規 reader が待機中の writer に阻まれる挙動は2件目の reader を必要とするためモデルの範囲外とし、SQLite の再現テストで確認する。旧世代の reader と新世代の writer が共存できるという前提は、補助ファイルの扱いを含めて実装時に確認する。
- `OpenRead` は版・スキーマ検査から同じ読み取りトランザクションを使う。モデルは mentions の2つの業務 SQL に絞り、版検査の待機と本文走査前のトランザクション終了は実装側の回帰検査で確認する。同じ DB を指す別の綴りは、[索引アクセスの回帰検査](../../../cmd/mdhop/concurrent_index_replay_test.go) に従い DB を開く時点の実名に揃えて走査から除く。
- モデルの build は作業記録を見ずに全量・増分・無変更を選ぶ。今のコードは作業記録があれば必ず全量にする。全量化は[中断の検証](../verify-formal-mutation-interruption/SKILL.md)が検査し、このモデルが扱うロックと公開の順番には影響しないため、揃えない（2026-12-01 の確認資料で利用者が決定）。
- ロック解放と中断通知は、プロセスのロックと永続する作業記録が独立という前提。mutation の強制終了はディスク変更後の経路を対象にする。接続を開いた直後は部分変更がなく、中断のシナリオには待機を起こす reader がいない。中断後の詳細は [mutation の検証](../verify-formal-mutation-interruption/SKILL.md) を参照。待機は2回の抽象ステップとし、待機中に commit または期限確認が実行されるという弱公平性を仮定する。秒数や実際の呼び出しでの最大待ち時間は実装時に計測する。
- 新しい反例は状態列を元に実際のコマンドか再現テストで確かめる。起こり得ない順序ならモデルを直す。製品の経路が変わったら「対象コード」に挙げた経路との違いを読み、該当する動作と再現テストを確認する。修正が入った経路は回帰テストへ移し、現行モデルを実装に合わせる。規則は、意図した約束の変更だと示す根拠がある場合だけ変え、旧規則・新規則・根拠を書いて報告する。規則・モデル・故障注入は別担当の点検を受ける。
