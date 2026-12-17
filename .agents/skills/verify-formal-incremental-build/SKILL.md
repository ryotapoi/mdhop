---
name: verify-formal-incremental-build
description: 静止した vault の増分 build と全量 build が同じ索引と警告を作ることを、ランダムなファイル編集で検査する。build の変更検出、リンク依存の再評価、索引更新、警告の保存を変更するときに使う。
---

# 増分 build と全量 build を比較する

守る規則は、静止した vault で編集・追加・削除・名前変更をどの順で続けても、各手順の後の増分 build が全量 build と同じ索引と警告を作ること。索引が違えば、ディスクの内容と検索結果や backlink が食い違う。警告が違えば、利用者が無効な frontmatter を見落としたり、修正済みの値に警告が出続けたりする。

- 対象は `internal/core/build_incremental.go` の `BuildWithRecovery`、`collectBuildInputs`、`loadBuildState`、`saveBuildFile`、`buildIncremental`、`buildWarnings`、`dependencyResolution`、`affectedBuildSources`、`loadBuildLinks`、`refreshBuildVirtualNames`。
- 比較の基準は `BuildFull`、`prepareBuild`（`build_prepare.go`）、`buildPrepared`（`build.go`）。`internal/linkparse`、`internal/resolution`、共通のメタデータ処理の変更時も、増分と全量の差が出ていないかを確かめる。両方が同じ形で誤る場合は検出できない。

## 実行

リポジトリ直下で実行する。Go の最低版はルートの [go.mod](../../../go.mod) の `go` 行に従う。手元ではその版以上が使われる。strict（`TestRandomIncrementalBuild`）と nearest（`TestRandomIncrementalBuildNearest`）の両方を検査する。通常のテストは各 seed 0〜31 を検査する。変更時は各 seed 0〜399 を検査する。

```sh
MDHOP_INCREMENTAL_BUILD_SEEDS=400 go test ./internal/core -run '^TestRandomIncrementalBuild(Nearest)?$' -count=1
```

`ok` は、実行した手順で差がなく、両モードで編集・追加・削除・名前変更、警告あり、大小文字の異なる basename、ノートとアセットの同名候補に到達したことを示す。strict では曖昧さからの回復とルート優先、nearest では同じ裸名が異なる起点から異なる宛先に解決する場合にも到達する。既知の反例の除外はない。失敗した seed には、初期ファイルの内容、操作列、差が出た手順を表示する。単一 seed の確認では全体の到達判定を省く。seed 32 以降を選ぶときは seed 番号より大きい値を環境変数に指定する。

```sh
MDHOP_INCREMENTAL_BUILD_SEEDS=400 go test ./internal/core -run '^TestRandomIncrementalBuild$/^seed-37$' -count=1 -v
```

## 検査範囲

- 2つの初期ノートと固定設定から始め、ルートと深さ2までの候補パスで、各 seed につき16手を実行する。設定で `rank` を数値型、`related` をリンクにする。ノートのリンク・タグ・メタデータの変更、絶対パスの Markdown リンク・画像・参照定義、basename の wikilink と frontmatter のリンクを含む。大小文字だけが異なるファイル名は別のディレクトリで使う。
- ファイル編集は build と直列に行い、書き込みや rename の更新時刻を一手ごとに1秒進める。同一 mtime・size の変更、並行編集、設定変更、ファイルシステムの異常は範囲外。
- 増分側は同じ DB を引き継ぐ。全量側は同じディスクから別 DB に再生成する。`assertBuildMatchesFull` と共通の比較で、索引のモード・元綴りの記録・ノード（更新時刻・行数を含む）・エッジ・メタデータと警告列を照合する。全量の準備は `prepareBuild`、通常経路のモード選択と実行は `BuildWithMode` を通る。生成 ID と増分用の内部状態は直接比較しない。
- 両方が曖昧リンクで失敗した手では、拒否が一致したことを確認し、編集を続ける。各診断の詳細と失敗直後の旧索引の保持はこの比較の対象外。予期しない失敗や差があっても、同じ seed の残りの手順を行う。増分 DB を全量 build で作り直さないので、索引のずれが後続の手にも現れることがある。

## 読み飛ばした入力の検査

nearest と off で読み飛ばした入力は次の build で再試行し、その回のスキップ警告を索引に保存しない。すでに登録したノートが権限変更だけで読めなくなり、mtime とサイズが同じ場合、通常の差分 build は既存行を使い、全量 build はそのノートを飛ばす。ランダム検査はファイルシステムの異常を範囲外とするので、これらは次の回帰テストで確かめる。

- `TestBuildLocalFaults` と `TestBuildUnreadableNotes`: 上の経路、読めるようになった後の再登録、スキップ対象だけが変わった場合の DB 同一性。
- `TestBuildNearestUnsearchableDirectory`: 名前を列挙できるディレクトリで、子エントリの探索を OS が拒否した場合。
- 権限の検査は、実際に OS がアクセスを拒否する実行ユーザーで行う。
- `TestBuildUnicodeCollision` と `TestBuildUnicodeCollisionSkips`: 別々の NFC・NFD エントリを列挙できる環境で実行し、Linux の CI ではその条件を必須とする。`TestBuildUnicodeCollisionPolicy` は擬似ディレクトリエントリを使い、strict の拒否と nearest・off の警告および読み飛ばしを確かめる。

## 失敗の扱い

ログの初期ファイルと操作を使い捨て vault に再現し、明示した別々の `--db` で `build` と `build --full` を比較する。両方が読むファイルと更新時刻が同じか、操作後も vault が静止しているかを確認する。実際の差は backlog に起票し、同じ仕様上の問いがある場合はそのタスクに再現手順を追記する。除外が必要なら、記録済みの反例だけに一致させ、除外を外して再現するコマンドと、隠れうる範囲を書く。

規則に変更が必要なら旧文言・新文言・根拠を示して利用者の確認を得る。確認までは変更した規則での結果を仮とする。規則、検査、故障の入れ方を変えたら、別の担当が規則と故障の入れ方を点検する。

## 壊して確かめる

使い捨てコピーの `buildIncremental` で、一つずつ次の変更を入れ、seed 0〜7（`MDHOP_INCREMENTAL_BUILD_SEEDS=8`）で差が出ることを確かめる。各変更を戻し、最後に同じコマンドで成功することを確かめる。

- パス集合が変わっても `affectedBuildSources` を呼ばない。既存リンクの解決先に差が出る。
- `upsertNote` に `note.lines+1` を渡す。ノードの行数に差が出る。
- `indexParsedLinks` に空のリンク列を渡す。エッジに差が出る。
- `insertMetaEntries` に空のメタデータ列を渡す。メタデータに差が出る。
- 増分 build の返す `Warnings` を空にする。警告に差が出る。

実コードとの対応を確認した当初の基準コミットは `227a3fdb557b2bbbc8ef6c114be8e70800073cdd`。`4557c9b` で400 seed を再実行し、索引・警告・拒否が一致し、必須の経路に到達した。対象コードが変わったら再実行し、比較する範囲と手順が現行コードに合っていることを確認する。
