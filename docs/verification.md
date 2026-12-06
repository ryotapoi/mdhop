# 変更時の検証

変更を完了とみなすための project 固有 gate を定める。対象に複数の条件が当てはまる場合は、該当する gate をすべて満たす。

## 変更条件ごとの必須 gate

| 変更条件 | 必須の検証 |
| --- | --- |
| ドキュメント・agent 指示だけを変更した | 記載した path、command、設定を repository の実物と照合し、差分を読む。Go の build / test は不要。 |
| Go の本番コード、`go.mod`、`go.sum` を変更した | 変更した package または振る舞いの集中 test を実行した後、`go test ./...` と `go build ./...` を実行する。 |
| test code または `testdata/` だけを変更した | 対象 test を集中実行した後、`go test ./...` を実行する。本番コードや build 設定を変えていなければ `go build ./...` は不要。 |
| flag 解析、help、出力形式、error、終了コード、または CLI から見える副作用を変更した | Go 本番コードの gate に加え、`go build -o bin/mdhop ./cmd/mdhop` で実バイナリを作り、影響する正常系と異常系を実行する。stdout、stderr、終了コード、および file / DB の副作用を確認する。 |
| DB、link parse / resolve、path 操作、file mutation を変更した | 関連する `internal/core` の test を集中実行し、Go 本番コードの gate も通す。CLI の観測可能な振る舞いが変わる場合は実バイナリ確認も行う。 |
| 増分 build の変更検出・依存の再評価・索引更新・警告の保存を変更した | 上記に加えて、[増分 build と全量 build の比較](../.agents/skills/verify-formal-incremental-build/SKILL.md)の400 seed の検査を実行する。 |
| 本文のリンク解析（`internal/core/` の `parse.go`、`parse_block.go`、`parse_code.go`、`parse_html.go`、`parse_reference.go`、`parse_table.go`、`markdown_destination.go`）、または move の本文リンク書き換え（`rewrite.go`、`move_rewrite.go`）を変更した | 上記に加えて、[move の本文リンク書き換えの検証](../.agents/skills/verify-formal-move-body/SKILL.md)の fuzz を実行する。あわせて、parse・位置の照合・convert の self-link 判定を突き合わせる [FuzzBodyParseConsistency](../internal/core/body_parse_consistency_fuzz_test.go) を実行する。seed は `GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^FuzzBodyParseConsistency$' -v` で skip なく通ることを確かめ、fuzz は `GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^$' -fuzz '^FuzzBodyParseConsistency$' -fuzztime=30s -parallel=2` で実行する。 |
| mutation の書き換え・索引更新、またはリンク解決を変更した | 上記に加えて、下記の mutation と全量 build の比較を strict と nearest で実行する。strict の旧反例の入力は通常の検査で照合する。 |
| mutation の本文書き込み・rename・巻き戻し・索引コミット、または中断後の build を変更した | 上記に加えて、[mutation の中断と外部編集の検証](../.agents/skills/verify-formal-mutation-interruption/SKILL.md)の TLC 検査を実行する。 |
| build の索引公開・書き手の共通ロック・索引読み取りトランザクション・SQLite の書き込み待機を変更した | 上記に加えて、[並行索引アクセスの検証](../.agents/skills/verify-formal-concurrent-index/SKILL.md)の TLC 検査と並行索引の回帰テストを実行する。 |
| `go vet` が検査する構造を変更した | 上記に加えて `go vet ./...` を実行する。典型例は format 呼び出し、struct tag、build tag、test signature、copylock を含む変更。 |

集中 test は失敗を早く特定するためのものであり、`go test ./...` の代わりにはしない。例として package 単位なら `go test ./internal/core/`、test 単位なら `go test ./internal/core/ -run TestBuild` の形を使う。

増分 build と全量 build は、strict と nearest それぞれ seed 0〜399 を比較する。

```sh
MDHOP_INCREMENTAL_BUILD_SEEDS=400 GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^TestRandomIncrementalBuild(Nearest)?$' -count=1
```

両モードで索引のモード・元綴りの記録・ノード・エッジ・メタデータ・警告を比較する。strict は曖昧エラーからの回復とルート優先、nearest は同じ裸名が異なる起点から異なる宛先に解決することも確かめる。全量の準備は `prepareBuild`、通常経路のモード選択と実行は `BuildWithMode` を通る。

nearest と off で読み飛ばした入力は次の build で再試行し、その回のスキップ警告を索引に保存しない。すでに登録したノートが権限変更だけで読めなくなり、mtime とサイズが同じ場合、通常の差分 build は既存行を使い、全量 build はそのノートを飛ばす。これらの経路、読めるようになった後の再登録、スキップ対象だけが変わった場合の DB 同一性を `TestBuildLocalFaults` と `TestBuildUnreadableNotes` で確かめる。`TestBuildNearestUnsearchableDirectory` は名前を列挙できるディレクトリで子エントリの探索を OS が拒否した場合を確かめる。権限の検査は実際に OS がアクセスを拒否する実行ユーザーで行う。Unicode 衝突は `TestBuildUnicodeCollision` と `TestBuildUnicodeCollisionSkips` が別々の NFC・NFD エントリを列挙できる環境で実行し、Linux の CI ではその条件を必須とする。`TestBuildUnicodeCollisionPolicy` は擬似ディレクトリエントリを使い、strict の拒否と nearest・off の警告および読み飛ばしを確かめる。

mutation と全量 build は、strict と nearest それぞれ seed 0〜399 を比較する。strict の規則・生成範囲は [mutation 後のリンクと索引の検証](../.agents/skills/verify-formal-mutation-links/SKILL.md) を参照する。

```sh
MDHOP_MUTATION_SEEDS=400 GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^TestRandomMutationLinks(Nearest)?$' -count=1
```

nearest の生成検査は次の規則を確かめる。

1. パス付き wikilink と Markdown リンクは元のノートを指し、そのノートが移動した場合は新しいパスを指す。
2. 裸名のリンクは原文を保ち、操作後のファイル配置から規則どおりの宛先を選ぶ。disambiguate は宛先を明示して固定する。
3. 操作直後の索引は、同じ Vault を別 DB に全量 build した索引と意味的に一致する。生成 ID と増分用キャッシュは比較対象から除く。
4. 移動したノート自身の裸名リンクも、移動後の位置から規則どおりの宛先を選ぶ。

nearest は複数の起点と同名候補を持つ Vault を生成し、update・add・delete・set・ファイル／ディレクトリ／テンプレート移動・索引版 disambiguate を実行する。書き換え後の宛先を検査側のフォルダ探索で照合し、モード・元綴り・ノード・エッジ・メタデータを全量 build と比べる。

全量 build との比較には build の走査・登録対象となるノートや asset を使う。個別操作と build の除外の関係は [ADR 0056](../decisions/0056-persisted-wikilink-mode-and-index-build.md) に従う。全量 build との比較では `delete --rm` またはディスク上ですでに消えた対象を使う。`--rm` なしの delete は、ディスク上に対象が残っていれば拒否する。

並行索引の別プロセス回帰テストは `go test ./...` で実行する。対象を絞る場合は `go test ./cmd/mdhop -run '^TestReplay(ConcurrentIndex|PendingWriter)$' -count=1` を使う。

## 非自明な制約と例外

- 調査・検証用の使い捨て Go source は package directory ではなく `.tmp/_go/` に置き、関連作業後に破棄する。先頭が `_` の directory は `go test ./...` の探索対象外になる。
- CI の自動 gate は `go.mod` の Go version を使い、Ubuntu と macOS の両方で `go build ./...`・`go vet ./...`・`go test ./...` を実行する。path、Unicode 正規化、file operation に関わる変更は platform 差を test で固定し、CI が動く変更では両 OS の結果を確認する。
- `cmd/mdhop` の CLI test は主に `runQuery` などの run 関数を直接呼ぶため、process の終了コードや main で付与する error prefix までは保証しない。CLI contract に触れる変更では実バイナリ確認を省略しない。
- `delete --rm`、`move`、`set`、rewrite 系など disk を変更する確認は、`testdata/vault_*` を一時 directory へコピーした vault または `.tmp/` 配下の使い捨て vault で行う。repository の共有 fixture や利用者の vault を直接変更しない。file と DB の双方を確認し、dry-run がある command は無変更であることも確認する。
- `convert`、`repair`、`simplify` はモード判定後に file を直接走査する。実際に書き換える確認の後は同じ一時 vault で `build` を実行し、index と書き換え後の file が整合することを確認する。
- schema や index の永続形式を変えた場合は、既存 DB の in-place migration ではなく `build` による再生成を確認する。
- mutation の失敗系を変えた場合は、操作と失敗段階の契約に沿って、file、DB、一時 file、中断記録の状態を確認する。
  - 書き換え候補の生成中に move が拒否した場合は、既存 file と索引が変わらず、移動先や中断記録が作成されていないことを確認する。[`TestMutationRejectsMissingRewrite`](../internal/core/mutation_rewrite_verification_test.go)を参照。
  - 巻き戻しが成功する失敗では、操作による file と DB の部分更新が残っていないことと、操作の一時 file や中断記録が片付いていることを確認する。
  - `delete --rm` で file を削除した後に SQL 処理が失敗した場合は、削除済み file が復元されず、DB の未確定の変更が巻き戻され、中断記録が残ることを確認する。
  - ディレクトリ指定の `delete --rm` が未登録 asset や空ディレクトリの後処理で失敗した場合は、登録済み file が削除された状態とコミット済みの DB 更新が保持され、中断記録が残ることを確認する。[`TestDelete_DirRm_*ErrorAfterDBUpdate`](../internal/core/delete_test.go)を参照。
- JSON contract の変更では [要件](requirements.md)の出力契約に対し、stdout を単独で parse でき、付加情報が stderr に分離されることを確認する。
- CLI test は process-wide の `os.Stdout` / `os.Stderr` を差し替えるものがあるため、それらを使う test は `t.Parallel()` にしない。
- repository root の `mdhop.toml` は `testdata/**` と `examples/**` を build 対象外にする。また root 全体には用途の異なる同名 file が多いため、mdhop 自身で文書を確認するときは `--path` で対象 subtree を限定し、root 全体の basename conflict を検証失敗として扱わない。
- Go、SQLite、TOML、YAML の依存 API の仕様が実装判断や期待値に影響する変更では、その一次資料と実装・test を照合する。外部 API に依存しない変更では不要。
