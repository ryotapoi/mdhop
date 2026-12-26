# mdhop

mdhop の目的・制約は `docs/requirements.md` にある。

## 言語

コード・コメント・commit message は英語で書く。`AGENTS.md`、`.agents/`、`docs/`、`backlog/`、README 等の文書は日本語で書く。英語版 README / CHANGELOG と、外部依存の通知原文はその成果物の言語を保つ。

## README

README は基本的に変えない。記述が実際と食い違ったときは直してよい。それ以外の追記・書き換え（特記事項を含む）は、書く前に利用者に聞く。

## コードと検査の書き方

- コードの意味と書き方の制約は、名前・型・可視性と検査の失敗文で示す。
- 検査の失敗文に、何が違反か、なぜ問題か、代わりに何を使うかを示す。例外は該当箇所に理由だけを付ける。
- 外部仕様が判断に必要な場合は、該当する要件や検査に出典を添える。
- 規則を破る変更をしたとき、どの境界や検査で止まり、どこに直し方が現れるかを確かめる。

## 検証

変更後にリポジトリ直下で `scripts/verify.sh` を実行する。変更したファイルに応じた seed・fuzz・TLC の検査も verify が選んで走らせ、失敗したときは開く skill を表示する。版を切るときは `MDHOP_VERIFY_BASE=<前の tag> scripts/verify.sh` で前の版からの変更すべてを対象にする。

文書・agent 指示だけの変更では、記載した command と設定を実物と照合して差分を読み、`go test ./internal/conventions` を実行すれば足りる。

verify が判定できない確認:

- mutation の本文書き込み・rename・巻き戻し・索引コミット・中断後の build を変えたら `.agents/skills/verify-formal-mutation-interruption/SKILL.md`、build の索引公開・書き手の共通ロック・索引読み取りトランザクション・SQLite の書き込み待機を変えたら `.agents/skills/verify-formal-concurrent-index/SKILL.md` の対象コードとモデルを照合する。ずれていれば `specs/` のモデルを直す（verify が TLC を走らせる）。
- DB、link parse / resolve、path 操作、file mutation の変更で CLI の観測可能な振る舞いが変わる場合は、実バイナリでも確かめる。
- path、Unicode 正規化、file operation に関わる変更は platform 差を test で固定し、両 OS の CI 結果を確認する。大文字小文字だけが違うファイル名を共存させるテストは macOS では Skip されるので、macOS の結果だけで完了としない。
- `cmd/mdhop` の run 関数を直接呼ぶ test は、process の終了コードと main が付ける error prefix を保証しない。これらは `runMainProcess`（`cmd/mdhop/main_exit_test.go`）で子プロセスとして確かめる。
- `convert`、`repair`、`simplify` はモード判定後に file を直接走査する。実際に書き換える確認の後は同じ一時 vault で `build` を実行し、index と書き換え後の file が整合することを確認する。
- mutation の失敗系を変えた場合は、操作と失敗段階の契約に沿って、file、DB、一時 file、中断記録の状態を確認する。
  - 書き換え候補の生成中に move が拒否した場合は、既存 file と索引が変わらず、移動先や中断記録が作成されていないこと（`TestMutationRejectsMissingRewrite`）。
  - 巻き戻しが成功する失敗では、操作による file と DB の部分更新が残っておらず、操作の一時 file や中断記録が片付いていること。
  - `delete --rm` で file を削除した後に SQL 処理が失敗した場合は、削除済み file が復元されず、DB の未確定の変更が巻き戻され、中断記録が残ること。
  - ディレクトリ指定の `delete --rm` が未登録 asset や空ディレクトリの後処理で失敗した場合は、登録済み file が削除された状態とコミット済みの DB 更新が保持され、中断記録が残ること（`TestDelete_DirRm_AssetCleanupErrorAfterDBUpdate`、`TestDelete_DirRm_AssetWalkErrorAfterDBUpdate`、`TestDelete_DirRm_EmptyDirCleanupErrorAfterDBUpdate`）。
- JSON contract の変更では `docs/requirements.md` の出力契約に対し、stdout を単独で parse でき、付加情報が stderr に分離されることを確認する。
- `testdata/cgo-sqlite/` の独立 module は SQLite へ実接続する。fixture を確認するときは同ディレクトリで `CGO_ENABLED=1 go test -count=1 ./...` が成功し、`CGO_ENABLED=0 go test -count=1 ./...` が cgo を要求する stub の実行エラーで失敗することを確かめる。
- Go、SQLite、TOML、YAML の依存 API の仕様が実装判断や期待値に影響する変更では、その一次資料と実装・test を照合する。

## 作業の制約

- 調査・検証用の使い捨て Go source は package directory ではなく `.tmp/_go/` に置き、関連作業後に破棄する。先頭が `_` の directory は `go test ./...` の探索対象外になる。
- repository root 全体には用途の異なる同名 file が多いため、mdhop 自身で文書を確認するときは `--path` で対象 subtree を限定し、root 全体の basename conflict を検証失敗として扱わない。
