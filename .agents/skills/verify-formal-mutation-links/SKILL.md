---
name: verify-formal-mutation-links
description: move・add・disambiguate がノートへのリンクを保持し、全量 build と同じ索引を作るかをランダムな vault で検査する。mutation の書き換え候補、リンク解決、索引更新を変更するときに使う。
---

# mutation 後のリンクと索引を検証する

検査は `internal/core/mutation_links_random_test.go` の `TestRandomMutationLinks`。次のファイル・関数を変更したら実行する。

- 入口: `Move`（`move.go`）、`MoveDir`・`executeMoves`・`prepareMoveRewrites`（`move_dir.go`）、`Add`（`add.go`）、`Disambiguate`（`disambiguate.go`）
- 書き換えの計画: `adjustMapsForDirMove`・`collectIncomingRewritesForDir`・`collectCollateralRewritesForDir`・`buildMovedFileRewrites`・`queryCollateralRewrites`（`move_rewrite.go`）、`parseRelativeLink`（`move_link.go`）、`rewriteRawLink`・`replaceBodyLinks`（`rewrite.go`）、`rewrite_frontmatter.go`
- ディスクと索引の更新: `applyPreparedFileRewrites`（`rewrite.go`）、`updateExternalEdgesAndMtimes`・`promotePhantom`（`move_apply.go`）
- 期待値と比較の基準: `parseLinks`（`parse.go`）、`resolveLinkWithBackend`（`link_resolver.go`）、`BuildFull`（`build_incremental.go`）。両側で同じものを使うため、これらの誤り自体は検出しない。変更したときは、mutation との食い違いが生じていないかを確かめるために実行する。

守る規則と、破れたときの害は次のとおり。

- 操作後も各リンクが元のノートを指す。移動したノートについては新しいパスを指す。リンクの出現と subpath も維持する。破れると、参照が消えたり別のノートや見出しが開いたりする。
- 操作後の全量 build で新たな曖昧さエラーが出ない。破れると、索引を再生成できない。
- 操作直後の索引と、同じディスクの内容から全量 build した索引が一致する。破れると、書き換えで実際に保存された内容と検索や backlink の結果が食い違う。

## 実行

リポジトリ直下で実行する。Go 1.27.3 で確認した。

```sh
MDHOP_MUTATION_SEEDS=400 GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^TestRandomMutationLinks$' -count=1
```

約35秒で seed 0〜399 を検査し、既知の反例（次節）以外の違反がなければ `PASS` になる。`FAIL` は新しい違反である。違反は、入力ノート、操作列、違反した操作、観測した差を表示する。違反した操作の後は操作直後の索引をディスクから作り直し、残りの操作も検査する。作り直すので、違反が後の操作に及ぼす影響（壊れた索引のまま次の操作をした結果）はこの実行では見えない。既知のラベルの反例についての影響は再現モードで見る（次節）。操作の拒否と全量 build の失敗（曖昧さエラーなど）は、その seed をそこで打ち切る。最後に、到達した書き換えの経路の一覧（`-v` で表示）と、到達しなかった必須の経路が出る。

通常の `go test` では seed 0〜31 を約3秒で検査する。`requiredMutationReaches` の経路（basename が変わる移動、同じ basename のまま同名がある移動、移動しないノートへの巻き添え書き換え、移動したノート自身のリンク、他のノートから移動したノートへ入る、表示に wikilink を含む Markdown リンク、ディレクトリ移動、add と disambiguate の書き換え、phantom の昇格）に一つでも届かなければ失敗する。経路は違反のなかった手だけで数える（除外した既知の違反の手も数えない）。`MDHOP_MUTATION_SEEDS` が32未満のときは、通常の suite より少ないので到達を確認しない。

1つの seed だけを再実行するには、`MDHOP_MUTATION_SEEDS` にその番号より大きい値を指定して絞る。通常の suite の seed なら環境変数は不要。

```sh
MDHOP_MUTATION_SEEDS=400 GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^TestRandomMutationLinks$/^seed-305$' -count=1 -v
```

`-run` で絞ったときは、到達と既知の反例の集計は行わない。

## 既知の反例

次の構文は backlog の仕様検討のタスクに記録した反例を起こす。

| 構文 | 生成する seed | 既定の扱い | backlog のタスク |
| --- | --- | --- | --- |
| `[see [[A]]](/B.md)` のように、表示に wikilink を含む Markdown リンク | 4で割って0・1・3余る seed の最初のノート | 生成し、既知の形の違反だけを除外する | 書き換え対象の wikilink を表示に含む Markdown リンクの扱いを決める |
| ``[shown](/B.md#`Heading`)`` のように、バッククォートを直書きした fragment | 4で割って2余る seed の最初のノート | 生成しない | バッククォートを直書きした Markdown fragment の移動時の扱いを決める |

- 表示に wikilink を含む Markdown リンクは、違反なく書き換わる手も多いので、既定でも生成して検査する。除外するのは、索引の差が、外側のリンクの行の組（操作直後の索引の行と全量 build の行）だけで、組の間で `raw_link` 以外の列がすべて一致し、両方の `raw_link` が `[see [[` で始まり、宛先 `](...)` が同じ場合に限る。除外した違反は `excluded known counterexample: <タスク名>` として `-v` で表示し、その手の後は索引を作り直して続ける。
- バッククォート付き fragment は、書き換わると必ず違反になるので、既定では生成しない。乱数の消費は既定と同じなので、再現モードでも構文の行が加わる以外は同じ操作列になる。
- 既知と判定する形: バッククォート付き fragment のリンクで subpath だけが変わった場合と、索引の差のすべての行が、上の外側のリンクの組か、バッククォート付き fragment のリンクで subpath だけが違う組になる場合。どちらにも当てはまらない差が一つでもあれば新しい違反になる。

`MDHOP_REPLAY_MUTATION_LINK_COUNTEREXAMPLES=1` を付けると、除外を外し、バッククォートの構文を加え、再現用の seed 2・29・305 を足す。既知のラベルの差が検出されたら、古い `raw_link` を残す。移動しないソースの外側のリンクを付け替える move では、該当ファイル・行・生リンクを示して操作が拒否され、vault、索引、中断記録に差がないことを確認してから索引を作り直す。書き換え元も移動する場合、移動前に確認した同じラベルリンクが保存済みの旧宛先を保持し、その宛先が phantom を指す差は既知として報告する。

```sh
MDHOP_REPLAY_MUTATION_LINK_COUNTEREXAMPLES=1 GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^TestRandomMutationLinks$' -count=1
MDHOP_REPLAY_MUTATION_LINK_COUNTEREXAMPLES=1 MDHOP_MUTATION_SEEDS=400 GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^TestRandomMutationLinks$' -count=1
```

再現モードは既知の反例があるので `FAIL` になる。400 seed の実行では、既知の初回違反と、古いラベルによる拒否への到達を確認する。各違反と、seed を打ち切った失敗には、既知の形なら `known counterexample: <タスク名>`、そうでなければ `not a known counterexample` が付く。後者は新しい違反として扱う。どちらかのタスクの反例が一件も出なければ `known counterexample no longer reproduces` で失敗する。

- 既定の実行で隠れるのは、既知の形に一致する違反、既知の違反が後の操作に及ぼす影響、バッククォート付き fragment を含む vault でだけ起きる違反である。後の2つは再現モードで `not a known counterexample` を探して確かめる。外部ソースの古いラベルを付け替える move が成功する、別の理由で拒否する、または拒否後に状態が変わる場合も失敗する。
- タスクを修正または決定したら、再現モードでそのタスクの反例が消えたことを確かめ、除外を外す。ラベルのタスクは `knownMutationRowPair` の判定、`labelStale` と連鎖の判定を消し、バッククォートのタスクは構文を常に生成するようにして（`sweep.replay` の条件を外す）`knownMutationLinkTask` と `knownMutationRowPair` の判定を消す。あわせて定数と `knownMutationLinkSeeds` から外す。期待を変える場合は規則の変更として扱う。
- 新しい除外は、反例を backlog に記録したときだけ加え、反例の形だけに一致する判定にする。

## 検査範囲

- 3種類の名前（`A`、`B note`、`C%`）とルートを含む5種類のディレクトリ（ルート、`one`、`two`、`one/deep`、`two/deep`）を使い、3〜6ファイルから開始する。ファイル移動またはディレクトリ移動（`one` と `two` の入れ替え）、既定の自動曖昧性解消を使う1ファイルの add、ファイル限定あり・なしの disambiguate を各ラウンドで並べ替え、最大9操作を実行する。操作の拒否は、再現モードで照合する古いラベルの拒否を除き、違反として扱う。
- basename、Vault 相対、元ノート相対の wikilink、quoted frontmatter wikilink、表内や隣接した wikilink、ルート絶対と元ノート相対の Markdown リンクを生成する。未作成ノートへのリンクはルート絶対の Markdown リンクにし、そのパスにノートが現れたときの昇格も確かめる。
- 操作前の全量 build が解決した宛先に移動のパス対応を反映し、操作後の全量 build で元の出現と照合する。出現の対応には元ノートのパス・行・同じ行での登録順を使う。比較用の build は別の DB に出力する。索引の比較対象はノード・エッジ・メタデータで、生成 ID と増分 build 用の内部状態を除く。
- 届きが薄い範囲: disambiguate が書き換えるのは実行した手の約3%（`79058e9` の 400 seed で 1061 手中 35 手）。ディレクトリ移動は `one` と `two` の間だけなので、ルートとの間の移動による巻き添え書き換えと、ディレクトリ移動での basename リンクの書き換えには届かない。
- 範囲外: 大小文字だけで異なるファイル（ADR 0037）、アセット、元ノート相対の未作成リンク、wikilink の未作成リンク、参照定義、frontmatter raw path、既に曖昧な vault、外部編集、同時実行、中断。検査結果は実行した seed に対応する。

## 失敗の扱い

- 表示された初期ファイルと操作を使い捨て vault に再現する。`go build -o` で作ったバイナリで、実際のコマンドと `build --full` を `--vault` と `--db` を明示して実行し、操作前、操作直後、全量 build 後のリンクと索引を確認する。
- 実際のコマンドで再現しない失敗は、生成条件・出現の対応・期待値の作り方の誤りとして検査を直す。再現する反例は backlog に起票し、既存タスクと原因や未決の問いが同じ場合は再現手順を追記する。必要なら上の除外に加える。
- 失敗を通すために規則や期待値を弱めない。規則や検査を変えるときは変更前後と理由を明示し、規則の変更は確認を得てから反映する。規則・検査・壊し方を変えたら、別の担当が規則と壊し方を点検する。

## 壊して確かめる

使い捨てコピーで本番コードを次のように壊し、通常の suite が失敗することを確かめる。括弧内は 2026-11-28 に通常の suite で失敗した seed。変更を戻し、元の結果に戻ることも確かめる。

- `collectIncomingRewritesForDir` で、basename が変わる移動の basename リンクを書き換えない（seed 0・3 など11件）。
- 同じ basename のまま同名がある移動（`!(preRoot && postRoot)` の分岐）で書き換えない（seed 5・13）。
- `collectCollateralRewritesForDir` が巻き添えの書き換えを返さない（seed 11・18・20・28）。
- `updateExternalEdgesAndMtimes` で新しい `raw_link` の代わりに `re.rawLink` を保存する（索引差分）。
- `Add` で `allRewrites` への追加を外す（seed 3・8・21 など10件。全量 build の曖昧さや、意図しないルートへの付け替え）。
- `Disambiguate` で誤ったパスに書き換える、または索引を更新しない。
- `promotePhantom` が何もしない（索引差分）。
- 移動したノートの書き換え後の本文を書かない（移動したノート自身のリンクが別のノートを指す）。
- `rewriteRawLink` で、表示に `[[` を含む Markdown リンクを書き換えずに返す（seed 5・15・31）。
- `updateExternalEdgesAndMtimes` で、`[see [[` の外側のリンクの宛先を付け替える、または古い `raw_link` を保存する（seed 15・31。再現モードでは `not a known counterexample`）。

上の故障注入を確認した基準コミットは `79058e9194c1ca3b1344990c0c44520145eb96c0`。共通ロックの導入時は `13b1ddc315d1e08e6b58517210cf049f67ccd133` に対し、既定設定先とロックの衝突修正を含む差分で 400 seed と必須経路の到達を確認した。対象コードを変更したら再実行する。
