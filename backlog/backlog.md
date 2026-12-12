# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.31.0 ADR・コメント削減の土台

v0.31.0〜v0.33.0 は、ADR とコードコメントをなくす作業である。設計・順番・各段の完了条件は [adr-comment-removal.md](adr-comment-removal.md)。上から順に行う。どのタスクも、設計の 4.2 節の段の完了条件（ADR の文の対応表、違反の例で検査が落ちること、重い検証、コメントの上限の引き下げ）を満たす。消せるようになった ADR とコメントは、そのタスクで消す。

- [x] golangci-lint を入れる

  設計の横断 E。今 convention test と ADR・コメントが持つ禁止を、理由と代わりを示す lint の失敗文にする土台。

  完了条件:
  - `scripts/verify.sh` から golangci-lint が走り、CI でも同じ script で走る。版は go.mod の tool 指定で固定する。
  - 抑制は `//nolint:<linter> // <理由>` の形だけが通る（nolintlint で linter 名と理由を必須にする）。
  - `internal/conventions/boundaries_test.go` の禁止の一覧のうち、lint で置き換えられるものが `.golangci.yml` に移り、違反の例で落ちる。

  `depguard`、`forbidigo`、`nolintlint` を有効にした。Go 1.27.4 の export data を読める v2.14.0 を `tools/go.mod` で固定し、製品の依存バージョンを維持した。比較用の `LinkType` で `exhaustive` が報告したのは `switch` の欠落 case の 1 件だった。比較不能な struct では、同じ inline の `==`、`switch`、map の key の 3 件をコンパイラが拒否した。個別の比較も防ぐため、案 0 では比較不能な struct を採用する。

- [x] convention test を型付きにし、違反の例で効くことを示す

  設計の横断 C。名前ではなく型で判定し、抜け道を塞ぐ。後の段の検査の土台になる。

  完了条件: `internal/conventions` の検査が `go/types` で判定する。検査ごとに違反を書いた小さな Go の source があり、検査がそれで落ちることをテストで確かめている。

  macOS arm64、Go 1.27.4 で `go test -count=1 ./internal/conventions` を変更前後で各 3 回実行した。温まった同じ Go キャッシュでの実時間は、変更前の中央値 4.91 秒（4.64〜5.14 秒）から変更後の 8.91 秒（8.73〜9.05 秒）に延びた。

- [x] コメントの上限を置き、消してよいコメントを消す

  設計の横断 B と 1.1 節。消した後に戻らないよう、上限を先に置く。

  完了条件: ファイルごとのコメント行数の上限があり、超えると落ち、下回ると上限を下げるよう落ちる（`//go:`、生成コードの印、`//nolint` は数えない）。1.1 節の D の分類のコメント（約 900 件）が、分類ごとの commit で消えている。

  上限の表は `internal/conventions/testdata/comment-budget.golden` にあり、パスと上限をタブ区切りで記録する。

- [ ] 古い ADR を引く道を塞ぎ、superseded の ADR を消す

  設計の 4.1 の段 1（案 13、案 7）。

  決まっていること（利用者、2026-12-11）: superseded の ADR は消す。退けた案を網羅した一覧は作らない。消す前にやるのは、current の ADR が superseded の内容を引いている 16 か所を写すことと、current の ADR が否定していない古い案 2 件（`move --force` の拒否、コマンドごとの filter の禁止）の検査を入れることだけにする。

  完了条件: 上の 2 つが済み、案 13 の参照の整理が済んでいる。`go mod tidy -diff` と `CGO_ENABLED=0 go test ./...` が `scripts/verify.sh` にある。`testdata/` に mattn/go-sqlite3 で DB を開く小さな module があり、cgo なしのテストが失敗することを確かめている。superseded の ADR 38 件と ADR 0001 が消えている。

- [ ] `scripts/human-review.sh` の拾い漏れと拾いすぎを直す

  版を切るときの確認一覧に、ツールの依存変更と、検査対象のソースにある例外を正しいパスで出す。

  完了条件:
  - `tools/go.mod` の変更が Surfaces に出る。`testdata/` 配下の `go.mod` は出ない。
  - OS file と Exceptions は `testdata/` 配下を対象にしない。
  - Exceptions の見出しはパス 1 つ。通常は差分の `+++ b/` 行から取り、ファイルを丸ごと削除した場合は `+++ /dev/null` に対応する `--- a/` 行から取る。削除されたファイルの例外もパス付きで出る。

- [ ] 名前で対象を探す convention test を対象 0 件で失敗させる

  設計の横断 C。識別子やファイルが改名され、検査すべき対象が選ばれなくなった場合に検出する。

  完了条件: 名前で必須の検査対象を探す convention test は、対象が 1 件も見つからなければ失敗する。対象を見失う例で失敗を確かめる。

### v0.32.0 package の境界と型

- [ ] LinkType の扱いを属性表に集め、リンクの種類とパスを別 package にする

  設計の 4.1 の段 2（案 0 の小、案 1）。逆戻りの危険が大きい LinkType の扱いを compiler で止める。

  完了条件: `linkmodel` と `vaultpath` の package があり、LinkType の扱いが属性表に集まっている。ADR 0029 と ADR 0055:51-55 が消えている。

- [ ] schema の制約を入れてから、解釈 version を固定する

  設計の 4.1 の段 3（案 5 の schema の変更、案 6）。案 6 の後に schema を変えると version がもう一度上がるので、この順にする。

  決まっていること（利用者、2026-12-11）: Vault 外の参照の除外を変えたら、解釈 version を上げる（ADR 0055 の例外をやめる）。解釈のケースに Vault 外のリンクのケースも入れる。

  完了条件: 案 5 の schema の制約が入り、続けて案 6 の解釈 version の表とケースがある。ADR 0058:20-22 が消えている。

- [ ] disk の読み書きを分け、重い検証を CI の gate にする

  設計の 4.1 の段 4（案 8、横断 D）。後の段の型の囲いの土台になる。

  完了条件: 読み取り・vault への書き込み・index への書き込みが別 package に分かれている。対象のファイルを変えたときだけ、CI で strict と nearest の 400 seed が回る。ADR 0005 の CLI の部分と ADR 0020 が消えている。

  未決の問い: TLC を CI に入れるか（設計の 4.4 の 4）。

- [ ] vault を書き換える処理を mutation package にまとめ、入口を 1 つにする

  設計の 4.1 の段 5（案 3、案 4）。

  完了条件: `mutation` package があり、書き手の入口と事前・事後の確認が共通になっている。ADR 0003、0012、0028、ADR 0058:35-80 が消えている。

- [ ] リンクの解析と解決を別 package にする

  設計の 4.1 の段 6（案 0 の中、案 2）。分割の規模は中に決まっている（利用者、2026-12-11）。

  完了条件: 先に `TestResolverBackendsAgree` を入れ、それを安全網に `linkparse` と `resolution` を分けている。ADR 0011 の key の部分、0024、0040、0044、ADR 0055:12-22 が消えている。

### v0.33.0 残りの案と ADR の廃止

- [ ] DB への入口を 1 つにし、SQL の値を Go の定数から導く

  設計の案 5 の残り。

  完了条件: 案 5 の検査が入っている。

  未決の問い: `indexdb` まで分けるか（分割の規模の大。中を終えてから決める、利用者、2026-12-11）。

- [ ] JSON 出力の値の意味を型にする

  設計の案 9。

  完了条件: 案 9 の型と検査が入り、置き換えの前後で JSON 出力が byte 単位で同じである。

- [ ] テストの性質を harness と検査で守る

  設計の案 10。

  完了条件: 案 10 の helper と検査が入っている。

- [ ] 要求とテストを相互に参照させる

  設計の案 11。

  完了条件: 案 11 の検査が入っている。

  未決の問い: ADR 0055・0058 の契約テスト（約 60）を全部書くか（設計の 4.4 の 6）。meta-check と meta-validate を別 package にするか（4.4 の 7）。

- [ ] 性能の判断を割り当て回数で守る

  設計の案 12。

  完了条件: 案 12 の検査が入っている。

- [ ] 局所の規則を、名前・境界のテスト・書き方の置き換えに移す

  設計の案 14。

  完了条件: 案 14 の置き換えが済んでいる。

- [ ] 残りの ADR とコメントを消し、情報管理の決まりを改める

  設計の 4.1 の段 8。

  完了条件: 4.2 節の ADR の文の対応表がすべて埋まり、コメントの上限がすべて 0 になっている。`decisions/` が無い。`docs/information-management.md` が設計の 4.3 節のとおりに改まっている。`backlog/adr-comment-removal.md` が消えている。
