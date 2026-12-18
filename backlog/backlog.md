# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.33.2

- [x] sandbox の macOS で clang が TMPDIR に作る xcrun_db のために、`scripts/verify.sh` の TMPDIR 残留検査が落ちないようにする

  変更前の `tests_in_empty_tmpdir` は、ビルドを含む `go test` 全体に空の TMPDIR を渡していた。macOS の sandbox 内で `DARWIN_USER_CACHE_DIR` の取得に失敗し、`clang -c` と CGO を使う fixture の `go test -c` が TMPDIR に `xcrun_db` を残すことを確認した。sandbox 外で同じ操作をしたときは残留しなかった。sandbox 内では規約テストが起動する Apple Git でも同じファイルが残るため、その子プロセスにはテストが片付ける一時ディレクトリを渡す。守らせている規則は `docs/enforced-rules.md` の「テストは TMPDIR にファイルを残さない」。

  完了条件:
  - 空の TMPDIR をテストのバイナリにだけ渡し、ビルドには渡さない。
  - 直す前に、sandbox 以外でも xcrun_db が出るかを確かめる。出るなら、出どころを先に調べ直す。
  - `scripts/verify.sh` の所要時間が、変更の前後でほぼ変わらない。

- [x] status が、build が警告して索引しなかった入力を untracked と報告しないようにする

  nearest / off の build が警告して索引しない入力（FIFO、壊れた symlink、symlink の循環、読めないノート、参照先のない asset の symlink）を、直後の status が untracked と報告し続ける。登録済みのものを差し替えたときは、build 前の status は `deleted`、build 後は `untracked` と出て、status 自身も食い違う。build が索引しないディレクトリ symlink・Unicode の衝突・走査できないディレクトリは、すでに status から省いている。

  完了条件: build が警告して索引しなかった入力は、直後の status に untracked として出ない。登録済みなら Deleted に一度だけ出る。要件の status の節に、種類の列挙でなくこの形で 1 行書く。strict でも同じ規則にする。まず直してみて、同じ判定の新しい写しや回避の分岐が増えるなら取り込まず、入力判定を 1 か所にまとめるタスクの一部として扱う。

  利用者が受け入れた点: build が索引しなかったファイルは status に出なくなり、気づく手段は build の警告だけになる。status の JSON の untracked の件数も減る。

- [x] build の入力判定を、status・meta-check・update・convert で 1 か所にまとめる

  「build が索引する入力か」の判定が、build の `collectFileSignatures`、status の `skipNote`、meta-check の `skipCandidate`、update の `statUpdateAsset`、convert の一部の再利用に分かれている。

  完了条件: 通常ファイルか・symlink の参照先が使えるかの分類が 1 か所にあり、各コマンドは方針だけを渡す。コマンドごとに要件で決まった差を保つ。

- [x] リンクの綴りの候補を作って確かめる処理を、move・simplify・disambiguate・convert で共通にする

  「候補の綴りを並べ、書き換えた結果を解析し直して同じ宛先に解決するかを確かめ、短いものを選ぶ」処理が `simplifyMarkdownLink`、`pinDisambiguateLink`、`shortestMovedPathLink` などに分かれている。

  完了条件: 候補の列挙と再解析による宛先の確認が 1 つの部品にあり、各コマンドは候補の順と条件だけを渡す。strict の root 固定や simplify の最短の元ノート相対などの要件を保つ。

- [x] core のテストの生の SQL による確認を、公開 API 経由の確認に替える

  `internal/core` のテストに生の SQL が約 128 か所ある（数え漏れや、SQL 以外への一致を含む）。結果を SELECT で確かめるものを query・inspect・stats などの確認に替え、スキーマの変更だけで落ちるテストを減らす。壊れた索引を作るための UPDATE や DELETE は残す。

  完了条件: 結果の確認に使う生の SQL が、公開 API 経由の確認に替わっている。

- [ ] `disk.Path` を、任意の文字列から変換できない型にする

  `disk.Path` は `type Path string` で、任意の文字列から変換・代入できる。Vault 相対や清浄化していない文字列の取り違えを compiler が拒否せず、作り方が `diskPathFromOS`・`UncleanPath`・直接の変換に散らばっている。

  完了条件: 作り方が決まった入口に限られ、取り違えが compile error になる。

- [ ] query の頭出しプレビューで、指定した範囲を超えた本文の描画をやめる

  `queryHead` は返すノートごとに全行を plain text に描画してから、指定の行数・文字数で切る。解析は全体で要るが、描画は指定の範囲で止められる。測っていない。

  完了条件: 大きなノートを多数返し、`--include-head-lines` か `--include-head-chars` に小さい値を指定した query の時間を、変更の前後で測る（`improve-performance` に従う）。改善があり、読みやすさが悪くならなければ取り込む。なければ取りやめる。

- [ ] build の出力と設定の衝突判定を、リンク ID を取れない環境でどうするかを決める

  Darwin 以外と、拡張リンク ID が取れない Darwin では、設定と索引の独立したハードリンクを、名前の候補が重なると衝突として拒否する。build が止まるだけで、設定や索引は失わない。わざと作らないと起きない。

  完了条件: Linux の casefold ディレクトリなどで、名前の候補が実際に複数になるかを確かめる。ならないなら取りやめる。なるなら、ほかの手段で独立性を確かめるか、区別できないときの拒否を要件に例外として書くかを決める。

- [ ] 製品コードの書き込みで、電源断に対する永続化の方針を決める

  製品コードに fsync が 1 つもない。ノートの上書き、一時ファイルの rename、中断記録、公開する索引のどれも、同期しない。電源断や OS のクラッシュが重なると、成功と報告したノートが空や途中までになりうる。要件は電源断について定めていない。

  完了条件: APFS と ext4 で、同期しない上書きや rename が電源断の後に空や途中までのファイルを残しうるかを、資料で確かめる。残らないなら取りやめる。残りうるなら、書き込み経路に同期（macOS では F_FULLFSYNC）を入れるか、電源断の保証をしない範囲として要件に書くかを決める。入れるなら性能への影響も見る。

### 優先度低（時期未定）

- [ ] 【優先度低】`TestReplayPendingWriter/release` が、パッケージ全体の並列実行で混んだときに落ちるかを確かめる

  v0.33.1 で、`yes` を 28 プロセス動かしながら `release` だけを 50 回実行して再現せず、コードを変えず完了にした。その条件は `-run` で当該テストだけを走らせていて、元の失敗が出たパッケージ全体の並列実行とは違う。元の失敗ログは見ていない。落ちても再実行で通る。ただし本物の並行性の不具合と見分けにくい。急がない。

  完了条件: CPU に負荷をかけたうえで、`cmd/mdhop` のパッケージ全体を並列で繰り返し実行し、`release` が落ちるかを確かめる。落ちなければ直さずに完了にする。落ちて、原因が負荷なら壁時計に頼らない待ち合わせに組み直す。SQLite のロックの取り方による競合なら、製品の不具合として扱い、判断を利用者に求める。

### 環境改善（時期未定）

- [ ] 手元で Linux の検証を回せる環境を作る

  各変更を macOS だけで検証し、Linux は push 後の CI の ubuntu で初めて確かめる。Linux だけの失敗が push 後に見つかったことが 3 回ある（v0.29.0、v0.29.2、v0.32.0）。push して CI で見つかるのが今の運用で、問題は起きていないので急がない。

  完了条件: Apple の `container` で Linux の環境を用意し、`scripts/verify.sh` を回せる。先にディスクとメモリの使用量を実測し、少なければ入れる。多ければ取りやめる。
