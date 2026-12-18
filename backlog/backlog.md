# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.33.1

- [x] macOS の build が別綴りで指定された設定ファイルを索引で置き換えるのを防ぐ

  索引と設定ファイルに同じディレクトリエントリを指す Unicode の別綴りを指定し、同じ inode の別ハードリンクがあると、`F_GETPATH` がその別エントリ名を返す場合がある。build は設定と索引の衝突を見逃し、設定ファイルがあったパスを索引で置き換える。

  完了条件: macOS の `TestBuildRejectsAlternateConfigSpellings/combining-marks` の条件で、索引と設定のパスが同じエントリなら build を副作用前に拒否する。別のハードリンクを指定したときの挙動を維持し、OS が別エントリ名を返す場合も回帰テストで確かめる。変更範囲の見当は build の出力先衝突判定とテスト。

- [x] `scripts/verify.sh` で、`specs/` に未コミットの変更があるときだけ TLC を実行する

  TLC は今、`verify-formal-concurrent-index` と `verify-formal-mutation-interruption` の手動の skill からしか実行されず、`scripts/verify.sh` にも CI にも入っていない。モデルを書き換えても、skill を呼び忘れると検査されない。TLC はモデルだけを読むので、commit 済みの `specs/` はその commit の前の検査で確かめ済みとみなせる。Markhop は同じ考えで、`specs/` に未ステージ・ステージ済み・未追跡の変更があるときだけ実行する形にした（Markhop 5d5070e）。

  完了条件: `scripts/verify.sh` が、`specs/` に未ステージ・ステージ済み・未追跡の変更があるときだけ `specs/concurrent-index/check.sh` と `specs/mutation-interruption/check.sh` を実行する。変更がなければ、実行しなかったことを出力する。Git で判定できない場合は実行する。手動の skill と `docs/verification.md` の表の行はそのまま残し、自動で回る条件を `docs/verification.md` に書き足す。CI で Java や TLA+ tools がない場合の扱いも決めて書く。

- [x] （本人確認）TLC が必要なときに検査環境の不足で CI を失敗させる運用を確認する

  モデルの検査が必要なときに未検査のまま CI が成功しないよう、Java や TLA+ tools がなければ失敗させる。クリーンなチェックアウトでは TLC 検査を省略する。

  一時チェックアウトを用意し、`CI=true` と存在しない `TLC_JAR` を指定して `scripts/verify.sh` を実行する。クリーンな状態で `Skipping TLC checks` が出ること、`specs/` に変更を作ると両検査が失敗して `verify failed` が出ることを確かめ、この運用でよければ完了にする。依存不足で TLC を省略して CI を成功させる運用が必要なら、省略条件と表示を見直す作業を起票する。

- [x] コードフェンスの中の 4 スペース以上字下げした ``` で、フェンスが閉じないようにする

  `internal/linkparse/parse_block.go` は、フェンスの閉じ判定で前後の空白を落とすため、4 スペース以上字下げした ``` でもフェンスが閉じる。開く側は字下げ 4 以上を拒否している。コード例の中のリンクを索引し、フェンスの外の本物のリンクが黙って索引から落ちる（ede0b44 のバイナリで再現済み）。

  完了条件: フェンス内の 4 スペース以上字下げした ``` で閉じず、フェンス外のリンクが索引される。解釈が変わるので索引の解釈版を上げる。CommonMark に従い、4 スペース以上字下げした ``` は閉じるフェンスとして扱わない（0〜3 スペースの字下げは今のまま）。Obsidian での確認はしない。

- [x] convert・repair・simplify・disambiguate --scan が、索引ロックも中断記録も使わずに複数ファイルを書き換える問題を確かめて直す

  変更前は走査による書き換えで索引ロックを使わず、途中でプロセスが止まると書いたファイルだけが残っていた。

  完了条件: convert（または simplify）と move を同じ Vault で重ね、移動前のパスへのリンクが成功として書かれる場面を作れるかと、途中停止後の再実行で収束するかを確かめる。確認は手元の macOS で行い、Linux や CI での検証は完了条件にしない。どちらも起きないなら直さずに完了にする。起きるなら、索引ロック・書く直前の前提の再確認・中断記録のうち必要なものを入れ、回帰テストで確かめる。

  結果: macOS で走査中に move を重ねると両操作が成功し、移動済みの `/old/Target.md` が本文に残った。4 操作の実書き込みで設定読み取り前から選択した索引のロックを保持し、競合時に書き手が終了コード 1 で拒否されることを確認した。1 件目の保存後に途中停止した実験では、再実行で残り 1 件を書いて通常完了と一致し、再々実行は 0 件だったため、中断記録は追加しなかった。

- [x] `scripts/test-human-review.sh` を `scripts/verify.sh` から実行する

  変更前は、verify.sh の検証に human-review.sh の回帰テストが含まれていなかった。作業時に macOS（Bash 3.2.57、Git 2.54.0）で個別に実行していた。

  完了条件: ローカルの `scripts/verify.sh` が `scripts/test-human-review.sh` を実行する。CI の結果は完了条件にしない。

- [x] `TestReplayPendingWriter/release` が壁時計の 5 秒に依存して、並列で混むと SQLITE_BUSY で落ちる問題を確かめて直す

  待機する reader が 5 秒の busy timeout の間に読めることを壁時計で求めている。並列の検証で混むと 5 秒を超える。1 回のログからは、原因が負荷だけか、SQLite のロックの取り方による競合かを分けられない。

  完了条件: CPU に負荷をかけて繰り返し実行し、再現するかを確かめる。負荷が原因なら、壁時計に依存しない待ち合わせにテストを組み直す。ロックの競合が原因なら、製品の不具合として扱い、判断を利用者に求める。再現しないなら直さずに完了にする。

  結果: 論理 CPU 14 個の macOS で `yes` を 28 プロセス動かしながら `release` を 50 回実行し、すべて成功した。今回の条件では再現しなかったため、コードは変更せず完了とした。以前の失敗の原因は未確認。

- [x] ディレクトリの move を中断させ、中断記録の引数を確かめるテストを足す

  実バイナリで中断を注入するテストはファイル単位の move だけで、ディレクトリの move（`fromDir` から記録まで）の経路には検査がない。

  完了条件: 既存の pause・kill の仕組みでディレクトリの move を中断させ、中断記録の引数を照合するテストがある。

- [x] Go の版の指定を一本化する

  go.mod は 1.27.1、CI の mutation-seeds ジョブと 3 つの verify-formal-* skill と `docs/verification.md` の fuzz コマンドは 1.27.3、ローカルは 1.27.4 で、3 種類ある。1.27.3 を直に書いた理由は commit に記録がない。

  完了条件: seed の結果が Go の版で変わらないと確かめられたら、1.27.3 の直書きをやめて go.mod を正本にする。確かめられなければ、1.27.3 を 1 か所に置き、固定する理由と一緒に書いて、ほかはそこを参照する。

- [x] Vault の綴りの確認が祖先ディレクトリの全エントリを毎回読むのをやめ、`TestQueryTwoHopPageAllocations` が TMPDIR の親のファイル数で落ちないようにする

  Vault の位置を決める `canonicalVault`（`diskSpelling`）は、Vault の祖先ディレクトリを根まで 1 階層ずつ `os.ReadDir` で全エントリ読み、ディスク上の綴りと一致するかを確かめる。このため `TestQueryTwoHopPageAllocations` の比率判定（上限 0.40）が、TMPDIR の親のファイル数に比例して悪化する。手元の既定の TMPDIR の親には 10747 件あり、`scripts/verify.sh` が CGO 有効・無効の両方で毎回落ちる（再現済み: 親に空ファイル 10700 個で比率 0.564。ファイルが少なければ 0.14）。製品も、`--db` を指定しない query のたびに同じ読み込みをする（体感への影響は未測定）。

  完了条件:
  - 綴りが一致しているときは、祖先ディレクトリの全エントリを読まずに済む。一致しないときだけ、今の全列挙に落とす。
  - macOS は、実際の表記を安く取れる既存の `disk.ExistingEntryName` を使う。Linux も同じ形で、OS・ファイルシステムごとの実装に分ける。Linux は、大文字小文字を区別しないディレクトリ（casefold）かを調べ、区別しないものは今の全列挙に落とす。調べられないファイルシステムも全列挙に落とす。
  - テスト側だけの特別対応は入れない。
  - 既存の綴りのテストが通り、`scripts/verify.sh` が TMPDIR の親のファイル数に左右されず通る。Linux の動作は、Linux の環境がないため手元では確かめず、Linux 向けのビルドと `go vet` が通ることまでを完了とする。ubuntu の CI で通ることは、リリース作業で確かめる。実際に TMPDIR の親が多い Linux での確認は求めない。

  未決の問い: Linux の判定の誤りは、大文字小文字を区別しない環境で別の索引を見てしまう害になりうる。macOS の実表記は OS が返すので、同じ誤りは起きない。

### v0.33.2

- [ ] sandbox の macOS で clang が TMPDIR に作る xcrun_db のために、`scripts/verify.sh` の TMPDIR 残留検査が落ちないようにする

  `scripts/verify.sh` の `tests_in_empty_tmpdir` は、ビルドを含む go test 全体に空の TMPDIR を渡す。agent の sandbox のように `DARWIN_USER_CACHE_DIR` を取れない macOS では、CGO 有効のビルドで clang が TMPDIR に `xcrun_db` を作り、「tests left files in TMPDIR」で終了 1 になる。通常の macOS では再現しない。原因は、出典のログにある confstr(3) の失敗の警告と再現しないことからの推論で、確かめていない。守らせている規則は `docs/enforced-rules.md` の「テストは TMPDIR にファイルを残さない」。

  完了条件:
  - 空の TMPDIR をテストのバイナリにだけ渡し、ビルドには渡さない。
  - 直す前に、sandbox 以外でも xcrun_db が出るかを確かめる。出るなら、出どころを先に調べ直す。
  - `scripts/verify.sh` の所要時間が、変更の前後でほぼ変わらない。

- [ ] status が、build が警告して索引しなかった入力を untracked と報告しないようにする

  nearest / off の build が警告して索引しない入力（FIFO、壊れた symlink、symlink の循環、読めないノート、参照先のない asset の symlink）を、直後の status が untracked と報告し続ける。登録済みのものを差し替えたときは、build 前の status は `deleted`、build 後は `untracked` と出て、status 自身も食い違う。build が索引しないディレクトリ symlink・Unicode の衝突・走査できないディレクトリは、すでに status から省いている。

  完了条件: build が警告して索引しなかった入力は、直後の status に untracked として出ない。登録済みなら Deleted に一度だけ出る。要件の status の節に、種類の列挙でなくこの形で 1 行書く。strict でも同じ規則にする。まず直してみて、同じ判定の新しい写しや回避の分岐が増えるなら取り込まず、入力判定を 1 か所にまとめるタスクの一部として扱う。

  利用者が受け入れた点: build が索引しなかったファイルは status に出なくなり、気づく手段は build の警告だけになる。status の JSON の untracked の件数も減る。

- [ ] build の入力判定を、status・meta-check・update・convert で 1 か所にまとめる

  「build が索引する入力か」の判定が、build の `collectFileSignatures`、status の `skipNote`、meta-check の `skipCandidate`、update の `statUpdateAsset`、convert の一部の再利用に分かれている。

  完了条件: 通常ファイルか・symlink の参照先が使えるかの分類が 1 か所にあり、各コマンドは方針だけを渡す。コマンドごとに要件で決まった差を保つ。

- [ ] リンクの綴りの候補を作って確かめる処理を、move・simplify・disambiguate・convert で共通にする

  「候補の綴りを並べ、書き換えた結果を解析し直して同じ宛先に解決するかを確かめ、短いものを選ぶ」処理が `simplifyMarkdownLink`、`pinDisambiguateLink`、`shortestMovedPathLink` などに分かれている。

  完了条件: 候補の列挙と再解析による宛先の確認が 1 つの部品にあり、各コマンドは候補の順と条件だけを渡す。strict の root 固定や simplify の最短の元ノート相対などの要件を保つ。

- [ ] core のテストの生の SQL による確認を、公開 API 経由の確認に替える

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
