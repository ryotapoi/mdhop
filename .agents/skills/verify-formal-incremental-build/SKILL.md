---
name: verify-formal-incremental-build
description: 静止した vault の増分 build と全量 build が同じ索引と警告を作ることを、ランダムなファイル編集で検査する。`scripts/verify.sh` の incremental-build-seeds が失敗したとき、またはこの検査を直すときに使う。
---

# 増分 build と全量 build を比較する

守る規則は、静止した vault で編集・追加・削除・名前変更をどの順で続けても、各手順の後の増分 build が全量 build と同じ索引と警告を作ること。索引が違えば、ディスクの内容と検索結果や backlink が食い違う。警告が違えば、利用者が無効な frontmatter を見落としたり、修正済みの値に警告が出続けたりする。

- 対象は `internal/core/build_incremental.go` の `BuildWithOptions`、`collectBuildInputs`、`loadBuildState`、`saveBuildFile`、`buildIncremental`、`buildWarnings`、`dependencyResolution`、`affectedBuildSources`、`loadBuildLinks`、`refreshBuildVirtualNames`。
- 比較の基準は `BuildWithOptions`（`Full`）、`prepareBuild`（`build_prepare.go`）、`buildPrepared`（`build.go`）。`internal/linkparse`、`internal/resolution`、共通のメタデータ処理の変更時も、増分と全量の差が出ていないかを確かめる。両方が同じ形で誤る場合は検出できない。

## 実行

リポジトリ直下で実行する。strict（`TestRandomIncrementalBuild`）と nearest（`TestRandomIncrementalBuildNearest`）の両方を検査する。通常のテストは各 seed 0〜31 を、`scripts/verify.sh` は増分 build に関わる未 commit の変更があるときに各 seed 0〜399 を検査する。

```sh
MDHOP_INCREMENTAL_BUILD_SEEDS=400 go test ./internal/core -run '^TestRandomIncrementalBuild(Nearest)?$' -count=1
```

`ok` は、実行した手順で差がなく、両モードで編集・追加・削除・名前変更、警告あり、大小文字の異なる basename、ノートとアセットの同名候補に到達したことを示す。strict では曖昧さからの回復とルート優先、nearest では同じ裸名が異なる起点から異なる宛先に解決する場合にも到達する。既知の反例の除外はない。失敗した seed には、初期ファイルの内容、操作列、差が出た手順を表示する。単一 seed の確認では全体の到達判定を省く。seed 32 以降を選ぶときは seed 番号より大きい値を環境変数に指定する。

```sh
MDHOP_INCREMENTAL_BUILD_SEEDS=400 go test ./internal/core -run '^TestRandomIncrementalBuild$/^seed-37$' -count=1 -v
```

