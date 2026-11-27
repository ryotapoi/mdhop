---
name: verify-formal-mutation-links
description: move・add・disambiguate がノートへのリンクを保持し、全量 build と同じ索引を作るかをランダムな vault で検査する。mutation の書き換え候補、リンク解決、索引更新を変更するときに使う。
---

# mutation 後のリンクと索引を検証する

対象は `Move`、`MoveDir`、`Add`、索引を使う `Disambiguate`。書き換えの計画は `move_rewrite.go`、`move_link.go`、`add.go`、`disambiguate.go`、ディスクと索引の更新は `move_dir.go`、`rewrite.go`、`rewrite_frontmatter.go`、`move_apply.go`。リンクの解釈に使う `parseLinks`、`resolveLinkWithBackend`、`BuildFull` を変更した場合も検査する。

- 操作後も各リンクが元のノートを指す。移動したノートについては新しいパスを指す。リンクの出現と subpath も維持する。破れると、参照が消えたり別のノートや見出しが開いたりする。
- 操作後の全量 build で新たな曖昧さエラーが出ない。破れると、索引を再生成できない。
- 操作直後の索引と、同じディスクの内容から全量 build した索引が一致する。破れると、書き換えで実際に保存された内容と検索や backlink の結果が食い違う。

## 実行

リポジトリ直下で実行する。Go 1.27.3 を使う。

```sh
MDHOP_MUTATION_SEEDS=400 GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^TestRandomMutationLinks$' -count=1
```

約1分で seed 0〜399 を検査する。各 seed が独立した subtest なので、反例が見つかった操作列を打ち切っても次の seed へ進む。全 seed に違反がなければ `PASS`、違反があれば `FAIL` になり、入力ノート、操作列、最初に違反した操作と観測した差が出力される。`-failfast` を付けると最初の反例で止まる。既知の反例は [backlog の仕様検討](../../../backlog/backlog.md#仕様検討)で追跡する。

`MDHOP_MUTATION_SEEDS` を指定しない通常の `go test` では seed 49 で、ファイル移動、ディレクトリ移動、add、disambiguate が実際に書き換えを行い、phantom の昇格も起きることを確認する。特定の seed を再実行するときは、環境変数にその番号より大きい値を指定し、`-run '^TestRandomMutationLinks$/^seed-29$'` のように絞る。

## 検査範囲と反例

- `internal/core/mutation_links_random_test.go` は3種類の名前とルートを含む5種類のディレクトリを使い、3〜6ファイルから開始する。ファイル移動またはディレクトリ移動、既定の自動曖昧性解消を使う1ファイルの add、ファイル限定あり・なしの disambiguate を各ラウンドで並べ替え、最大9操作を実行する。
- basename、Vault 相対、元ノート相対の wikilink、quoted frontmatter wikilink、表内や隣接した wikilink、ルート絶対と元ノート相対の Markdown リンクを生成する。一部の seed に入れ子の表示またはバッククォート付き fragment を加える。未作成ノートへのリンクはルート絶対の Markdown リンクにし、そのパスにノートが現れたときの昇格も確かめる。
- 操作前の全量 build が解決した宛先に移動のパス対応を反映し、操作後の全量 build で元の出現と照合する。出現の対応には元ノートのパス・行・同じ行での登録順を使う。比較用の build は別の DB に出力する。索引の比較対象はノード・エッジ・メタデータで、生成 ID と増分 build 用の内部状態を除く。
- 大小文字だけで異なるファイル、アセット、元ノート相対の未作成リンク、参照定義、frontmatter raw path、既に曖昧な vault、外部編集、同時実行、中断はこの生成範囲の外にある。検査結果は実行した seed に対応する。
- 失敗したら、表示された初期ファイルと操作を使い捨て vault に再現する。実際のコマンドと `build --full` で、操作前、操作直後、全量 build 後のリンクと索引を確認する。別の原因による反例は backlog に起票し、既存タスクと原因や未決の問いが同じ場合は再現手順を追記する。期待値を変更する前に、生成条件・出現の対応・実際の解決先を確かめる。
- 規則や検査を変えるときは変更前後と理由を明示し、規則の変更は確認を得てから反映する。別の担当が規則と壊し方を点検する。本番コードを壊す確認は使い捨てコピーで行う。`Add` で `allRewrites` への追加を外すと、seed 8 は全量 build の曖昧さ、seed 21 は意図しないルートへの付け替えを検出する。`updateExternalEdgesAndMtimes` で `re.rawLink` を保存すると seed 49 は索引差分を検出する。変更を復元して同じ seed を再実行する。

実コードとの対応を確認した基準コミットは `9f929a708d9f197d3237897fa82ca28054a109b6`。対象コードを変更したら再実行する。
