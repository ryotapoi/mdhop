# 変更時の検証

変更を完了とみなすための project 固有 gate を定める。対象に複数の条件が当てはまる場合は、該当する gate をすべて満たす。

検証コマンドはリポジトリ直下で実行する。Go の最低版はルートの [go.mod](../go.mod) の `go` 行に従う。CI は同じファイルから版を選び、手元では最低版以上が使われる。

## 変更条件ごとの必須 gate

| 変更条件 | 必須の検証 |
| --- | --- |
| ドキュメント・agent 指示だけを変更した | 記載した command と設定を repository の実物と照合し、差分を読む。`go test ./internal/conventions` を実行する。ほかの Go の build / test は不要。 |
| Go の本番コード、`go.mod`、`go.sum` を変更した | 変更した package または振る舞いの集中 test を実行した後、`scripts/verify.sh` を実行する。 |
| test code または `testdata/` だけを変更した | 対象 test を集中実行した後、`scripts/verify.sh` を実行する。 |
| DB、link parse / resolve、path 操作、file mutation を変更した | 関連する `internal/core` の test を集中実行し、Go 本番コードの gate も通す。CLI の観測可能な振る舞いが変わる場合は実バイナリ確認も行う。 |
| 増分 build の変更検出・依存の再評価・索引更新・警告の保存、または build の入力の読み飛ばしを変更した | 上記に加えて、[増分 build と全量 build の比較](../.agents/skills/verify-formal-incremental-build/SKILL.md)の strict と nearest の400 seed の検査と、読み飛ばした入力の回帰テストを実行する。 |
| 本文のリンク解析（`internal/linkparse/` の `parse*.go`（`parse_frontmatter.go` を除く）と `markdown_destination.go`）、または move の本文リンク書き換え（`rewrite.go`、`move_rewrite.go`）を変更した | 上記に加えて、[move の本文リンク書き換えの検証](../.agents/skills/verify-formal-move-body/SKILL.md)の fuzz を実行する。あわせて、parse・位置の照合・convert の self-link 判定を突き合わせる [FuzzBodyParseConsistency](../internal/core/body_parse_consistency_fuzz_test.go) を実行する。fuzz は `go test ./internal/core -run '^$' -fuzz '^FuzzBodyParseConsistency$' -fuzztime=30s -parallel=2` で実行する。 |
| mutation の書き換え・索引更新、またはリンク解決を変更した | 上記に加えて、[mutation 後のリンクと索引の検証](../.agents/skills/verify-formal-mutation-links/SKILL.md)の strict と nearest の400 seed の検査を実行する。 |
| mutation の本文書き込み・rename・巻き戻し・索引コミット、または中断後の build を変更した | 上記に加えて、[mutation の中断と外部編集の検証](../.agents/skills/verify-formal-mutation-interruption/SKILL.md)の TLC 検査を実行する。 |
| build の索引公開・書き手の共通ロック・索引読み取りトランザクション・SQLite の書き込み待機を変更した | 上記に加えて、[並行索引アクセスの検証](../.agents/skills/verify-formal-concurrent-index/SKILL.md)の TLC 検査と並行索引の回帰テストを実行する。 |

通常の `scripts/verify.sh` はルートの `go mod tidy -diff` と `CGO_ENABLED=0 go test ./...` を実行する。直接依存の正本はルートの `go.mod` とする。`testdata/cgo-sqlite/` の独立 module は SQLite へ実接続する。fixture を確認するときは同ディレクトリで `CGO_ENABLED=1 go test -count=1 ./...` が成功し、`CGO_ENABLED=0 go test -count=1 ./...` が cgo を要求する stub の実行エラーで失敗することを確かめる。

`scripts/verify.sh` の `permissions` は umask を `077` にして、move、rewrite、set の復元、migrate、init-meta の権限を確認する。

並行索引の別プロセス回帰テストは `scripts/verify.sh` に含まれる。対象を絞る場合は `go test ./cmd/mdhop -run '^TestReplayConcurrentIndex$|^TestReplayPendingWriter$' -count=1` を使う。

`scripts/verify.sh` は `specs/` に未ステージ、ステージ済み、未追跡の変更がある場合、または Git で状態を判定できない場合に、`specs/concurrent-index/check.sh` と `specs/mutation-interruption/check.sh` を実行する。`specs/` に変更がなければ、TLC 検査を省略したことを表示する。

CI も同じ条件で実行する。クリーンなチェックアウトでは Java と TLA+ tools は不要。TLC 検査の実行が必要なときに Java または TLA+ tools がなければ、検証は失敗する。

## 非自明な制約と例外

- 調査・検証用の使い捨て Go source は package directory ではなく `.tmp/_go/` に置き、関連作業後に破棄する。先頭が `_` の directory は `go test ./...` の探索対象外になる。
- path、Unicode 正規化、file operation に関わる変更は platform 差を test で固定し、CI が動く変更では両 OS の結果を確認する。
- 大文字小文字だけが違うファイル名を共存させるテストは、大文字小文字を区別しない macOS では Skip される。これらは Ubuntu の CI が実行するので、macOS の結果だけで完了としない。
- `cmd/mdhop` の run 関数を直接呼ぶ test は、process の終了コードと main が付ける error prefix を保証しない。これらは `runMainProcess`（`cmd/mdhop/main_exit_test.go`）で子プロセスとして確かめる。
- `convert`、`repair`、`simplify` はモード判定後に file を直接走査する。実際に書き換える確認の後は同じ一時 vault で `build` を実行し、index と書き換え後の file が整合することを確認する。
- mutation の失敗系を変えた場合は、操作と失敗段階の契約に沿って、file、DB、一時 file、中断記録の状態を確認する。
  - 書き換え候補の生成中に move が拒否した場合は、既存 file と索引が変わらず、移動先や中断記録が作成されていないことを確認する。[`TestMutationRejectsMissingRewrite`](../internal/core/mutation_rewrite_verification_test.go)を参照。
  - 巻き戻しが成功する失敗では、操作による file と DB の部分更新が残っていないことと、操作の一時 file や中断記録が片付いていることを確認する。
  - `delete --rm` で file を削除した後に SQL 処理が失敗した場合は、削除済み file が復元されず、DB の未確定の変更が巻き戻され、中断記録が残ることを確認する。
  - ディレクトリ指定の `delete --rm` が未登録 asset や空ディレクトリの後処理で失敗した場合は、登録済み file が削除された状態とコミット済みの DB 更新が保持され、中断記録が残ることを確認する。[`TestDelete_DirRm_AssetCleanupErrorAfterDBUpdate`、`TestDelete_DirRm_AssetWalkErrorAfterDBUpdate`、`TestDelete_DirRm_EmptyDirCleanupErrorAfterDBUpdate`](../internal/core/delete_test.go)を参照。
- JSON contract の変更では [要件](requirements.md)の出力契約に対し、stdout を単独で parse でき、付加情報が stderr に分離されることを確認する。
- repository root 全体には用途の異なる同名 file が多いため、mdhop 自身で文書を確認するときは `--path` で対象 subtree を限定し、root 全体の basename conflict を検証失敗として扱わない。
- Go、SQLite、TOML、YAML の依存 API の仕様が実装判断や期待値に影響する変更では、その一次資料と実装・test を照合する。外部 API に依存しない変更では不要。
