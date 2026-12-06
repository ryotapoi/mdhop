---
name: verify-formal-mutation-links
description: move・add・disambiguate がノートへのリンクを保持し、全量 build と同じ索引を作るかをランダムな vault で検査する。mutation の書き換え候補、リンク解決、索引更新を変更するときに使う。
---

# mutation 後のリンクと索引を検証する

検査は `internal/core/mutation_links_random_test.go` の `TestRandomMutationLinks`。次のファイル・関数を変更したら実行する。

- 入口: `Move`（`move.go`）、`MoveDir`・`executeMoves`・`prepareMoveRewrites`（`move_dir.go`）、`Add`（`add.go`）、`Disambiguate`（`disambiguate.go`）
- 書き換えの計画: `adjustMapsForDirMove`・`collectIncomingRewritesForDir`・`collectCollateralRewritesForDir`・`buildMovedFileRewrites`・`queryCollateralRewrites`（`move_rewrite.go`）、`parseRelativeLink`（`move_link.go`）、`rewriteRawLink`・`replaceBodyLinks`（`rewrite.go`）、`rewrite_frontmatter.go`
- ディスクと索引の更新: `mutationPlan.execute`・`writeMutationRewrites`（`mutation_plan.go`）、`indexExternalRewrites`・`promotePhantom`（`move_apply.go`）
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

seed 0〜399 を検査し、違反がなければ `PASS` になる。違反は、入力ノート、操作列、違反した操作、観測した差を表示する。違反した操作の後は操作直後の索引をディスクから作り直し、残りの操作も検査する。作り直すので、違反が後の操作に及ぼす影響（壊れた索引のまま次の操作をした結果）はこの実行では見えない。操作の拒否と全量 build の失敗（曖昧さエラーなど）は、その seed をそこで打ち切る。最後に、到達した書き換えの経路の一覧（`-v` で表示）と、到達しなかった必須の経路が出る。

通常の `go test` では seed 0〜31 とラベルの回帰用 seed 305 を検査する。seed 29 は通常範囲に含まれる。`requiredMutationReaches` の経路（basename が変わる移動、同じ basename のまま同名がある移動、移動しないノートへの巻き添え書き換え、移動したノート自身のリンク、他のノートから移動したノートへ入る、表示に wikilink を含む Markdown リンク、ディレクトリ移動、add と disambiguate の書き換え、phantom の昇格）に一つでも届かなければ失敗する。経路は違反のなかった手だけで数える。`MDHOP_MUTATION_SEEDS` が32未満のときは、通常の suite より少ないので到達を確認しない。

1つの seed だけを再実行するには、`MDHOP_MUTATION_SEEDS` にその番号より大きい値を指定して絞る。通常の suite の seed なら環境変数は不要。

```sh
MDHOP_MUTATION_SEEDS=400 GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^TestRandomMutationLinks$/^seed-305$' -count=1 -v
```

`-run` で絞ったときは、到達を集計しない。

## nearest の検査

`internal/core/mutation_links_nearest_random_test.go` の `TestRandomMutationLinksNearest` は、nearest の索引で同じく seed 0〜399 を検査する。

```sh
MDHOP_MUTATION_SEEDS=400 GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^TestRandomMutationLinksNearest$' -count=1
```

複数の起点と同名候補を持つ Vault を生成し、update・add・delete・set・ファイル／ディレクトリ／テンプレート移動・索引版 disambiguate を実行する。書き換え後の宛先を検査側のフォルダ探索で照合し、モード・元綴り・ノード・エッジ・メタデータを全量 build と比べる。守る規則は次のとおり。

1. パス付き wikilink と Markdown リンクは元のノートを指し、そのノートが移動した場合は新しいパスを指す。
2. 裸名のリンクは原文を保ち、操作後のファイル配置から規則どおりの宛先を選ぶ。disambiguate は宛先を明示して固定する。
3. 操作直後の索引は、同じ Vault を別 DB に全量 build した索引と意味的に一致する。生成 ID と増分用キャッシュは比較対象から除く。
4. 移動したノート自身の裸名リンクも、移動後の位置から規則どおりの宛先を選ぶ。

全量 build との比較には、build の走査・登録対象となるノートや asset を使う。個別操作と build の除外の関係は [ADR 0056](../../../decisions/0056-persisted-wikilink-mode-and-index-build.md) に従う。delete は `delete --rm` か、ディスク上ですでに消えた対象を使う。`--rm` なしの delete は、ディスク上に対象が残っていれば拒否する。

## 回帰検査

旧反例の除外と再現モードは `8177452` までに廃止した。現行の生成器は次の入力を通常モードで検査する。

表示に wikilink を含む Markdown リンクは、4で割って0・1・3余る seed の最初のノートに生成し、すべての差を通常検査で照合する。過去に外側の `raw_link` が残った seed 29（add）・305（disambiguate）も通常検査に含む。

同じ seed では、`/0[[…]]0.md` を宛先にした inline Markdown リンクと実際の wikilink を同じ行に生成する。未作成の外側の宛先と原文を維持し、本文側の wikilink に変更が必要な場合も操作直後と全量 build の索引を照合する。

バッククォートを直書きした fragment（例 ``[shown](/B.md#`Heading`)``）は、4で割って2余る seed の最初のノートに生成する。seed 2 を単独で確認するには次を実行する。

```sh
GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^TestRandomMutationLinks$/^seed-2$' -count=1 -v
```

新しい除外は、反例を backlog に記録したときだけ加え、反例の形だけに一致する判定にする。

## 検査範囲

- 3種類の名前（`A`、`B note`、`C%`）とルートを含む5種類のディレクトリ（ルート、`one`、`two`、`one/deep`、`two/deep`）を使い、3〜6ファイルから開始する。ファイル移動またはディレクトリ移動（`one` と `two` の入れ替え）、既定の自動曖昧性解消を使う1ファイルの add、ファイル限定あり・なしの disambiguate を各ラウンドで並べ替え、最大9操作を実行する。操作の拒否は違反として扱う。
- basename、Vault 相対、元ノート相対の wikilink、quoted frontmatter wikilink、表内や隣接した wikilink、ルート絶対と元ノート相対の Markdown リンクを生成する。未作成ノートへのリンクはルート絶対の Markdown リンクにし、そのパスにノートが現れたときの昇格も確かめる。
- 操作前の全量 build が解決した宛先に移動のパス対応を反映し、操作後の全量 build で元の出現と照合する。出現の対応には元ノートのパス・行・同じ行での登録順を使う。比較用の build は別の DB に出力する。索引の比較対象はノード・エッジ・メタデータで、生成 ID と増分 build 用の内部状態を除く。
- 届きが薄い範囲: disambiguate が書き換えるのは実行した手の約3%（`79058e9` の 400 seed で 1061 手中 35 手）。ディレクトリ移動は `one` と `two` の間だけなので、ルートとの間の移動による巻き添え書き換えと、ディレクトリ移動での basename リンクの書き換えには届かない。
- 範囲外: 大小文字だけで異なるファイル（ADR 0037）、アセット、元ノート相対の未作成リンク、wikilink の未作成リンク、参照定義、frontmatter raw path、既に曖昧な vault、外部編集、同時実行、中断。検査結果は実行した seed に対応する。

## 失敗の扱い

- 表示された初期ファイルと操作を使い捨て vault に再現する。`go build -o` で作ったバイナリで、実際のコマンドと `build --full` を `--vault` と `--db` を明示して実行し、操作前、操作直後、全量 build 後のリンクと索引を確認する。
- 実際のコマンドで再現しない失敗は、生成条件・出現の対応・期待値の作り方の誤りとして検査を直す。再現する反例は backlog に起票し、既存タスクと原因や未決の問いが同じ場合は再現手順を追記する。必要なら上の除外に加える。
- 失敗を通すために規則や期待値を弱めない。規則や検査を変えるときは変更前後と理由を明示し、規則の変更は確認を得てから反映する。規則・検査・壊し方を変えたら、別の担当が規則と壊し方を点検する。

## 壊して確かめる

2026-11-28 に使い捨てコピーで以下の故障を注入し、通常の suite が失敗して変更を戻すと元の結果に戻ることを確かめた。関数名は当時のままとし、括弧内に失敗した seed を記す。現在は `indexExternalRewrites` に渡すファイルの書き換え前の内容を解析すると、外側の `raw_link` が全量 build と食い違うことを確認できる。

- `collectIncomingRewritesForDir` で、basename が変わる移動の basename リンクを書き換えない（seed 0・3 など11件）。
- 同じ basename のまま同名がある移動（`!(preRoot && postRoot)` の分岐）で書き換えない（seed 5・13）。
- `collectCollateralRewritesForDir` が巻き添えの書き換えを返さない（seed 11・18・20・28）。
- `updateExternalEdgesAndMtimes` で新しい `raw_link` の代わりに `re.rawLink` を保存する（索引差分）。
- `Add` で `allRewrites` への追加を外す（seed 3・8・21 など10件。全量 build の曖昧さや、意図しないルートへの付け替え）。
- `Disambiguate` で誤ったパスに書き換える、または索引を更新しない。
- `promotePhantom` が何もしない（索引差分）。
- 移動したノートの書き換え後の本文を書かない（移動したノート自身のリンクが別のノートを指す）。
- `rewriteRawLink` で、表示に `[[` を含む Markdown リンクを書き換えずに返す（seed 5・15・31）。
- `updateExternalEdgesAndMtimes` で、`[see [[` の外側のリンクの宛先を付け替える、または古い `raw_link` を保存する（seed 15・31）。

上の故障注入を確認した基準コミットは `79058e9194c1ca3b1344990c0c44520145eb96c0`。共通ロックの導入時は `13b1ddc315d1e08e6b58517210cf049f67ccd133` に対し、既定設定先とロックの衝突修正を含む差分で 400 seed と必須経路の到達を確認した。対象コードを変更したら再実行する。
