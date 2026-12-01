# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.27.0 モデルの確認と残りの整理

TLA+ モデルが決めている動きを確かめ、v0.26.0 から移した残りを片付け、最後に fresh-review をする。モデルの確認で、書き込み途中の競合で先に書いたノートを戻す仕様変更が決まったので、版を v0.27.0 に上げた（2026-12-01）。

- [x] TLA+ モデルが決めている動きを確かめる
  - 目的: [ConcurrentIndex](../specs/concurrent-index/ConcurrentIndex.tla) と [MutationInterruption](../specs/mutation-interruption/MutationInterruption.tla) は、mdhop の動きを決めるために作り、実装と ADR（0038 など）をそれに合わせた。検査は通っているが、モデルが決めている動きを確かめていない。意図しない動きや確かめていない前提がモデルにあれば、それが実装と ADR にも入っている。formal-verification skill は、モデルを作ったときと動きの決まりを変えたときに、formal-model-review skill で確認資料を作り、動きを確かめることを求める（2026-12-01 追加）。2つのモデルはこの規則より前に作った。
  - 完了条件: 2つのモデルが決めている動きを formal-model-review skill で確認資料にし、動きを確かめた。意図と違う動きや、確かめていない前提が見つかれば、モデル・ADR・実装を直すタスクをこの版に起票した。
  - 手がかり: 各モデルの `check.sh`、`specs/mutation-interruption/replay-current.sh`、`decisions/` の関連 ADR。「構造の整理」の「mutation の実行順を1つの実行機構にまとめる」は、mutation 系モデルの検査を合格条件にする。

- [x] 書き換えの途中で外部編集に気づいたら、先に書いたノートを戻す
  - 目的: 今のコードは、前進書き込みの2件目以降で外部編集に気づくと、先に書いたノートを残したまま止まり、作業記録を残す。利用者は一部だけ書き換わったノートを手で直すことになる。2026-12-01 のモデル確認で、先に書いたノートを本文復元と同じ確認付きで戻すと決め、[MutationInterruption](../specs/mutation-interruption/MutationInterruption.tla) はその動きに更新済み。
  - 完了条件: 2件目以降の競合で、先に書いたノートが元に戻り、作業記録が消え、競合エラーで終わることをテストで確かめる。戻す途中でも競合したら、止まって作業記録が残ることをテストで確かめる。エラー文の "Earlier writes were kept" を今の動きに合わせて直す。[検証 skill](../.agents/skills/verify-formal-mutation-interruption/SKILL.md) の「コードとの既知の違い」の節を消し、照合した commit を進める。両モデルの `check.sh` と `specs/mutation-interruption/replay-current.sh` が通る。
  - 手がかり: `internal/core/rewrite.go` の `applyPreparedFileRewrites` と `forwardRewriteConflict`、`internal/core/mutation_interruption.go` の `finishMutationRecord`（`conflict.partial` の分岐を除く）、`restoreBackupFiles`、`failedMutationRollback`。move は外部ノートの後に移動対象ノートを書くので、後者の最初の競合も2件目以降として扱う。

- [x] text 出力で端末の制御文字を escape する
  - 目的: ファイル名などに U+009B などの C1 制御文字があると、query・mentions の text 出力と search の text の path に生のまま出る。端末によっては制御シーケンスとして働き、表示が乱れる。search meta とエラー表示は escape するが、ここはしない。escape の方式も5種類ある。一般的な CLI（`ls`、`git` など）は、端末向けの出力で制御文字を escape する。
  - 完了条件: text 出力の escape 方式を1つに決め、制御文字（C0・C1）を含むパスや値を出す text 出力すべてに使う。query・mentions・search の text 出力で、C1 制御文字が escape される回帰テストがある。JSON 出力は変えない。
  - 手がかり: `cmd/mdhop/main.go` の `commandErrorTextReplacer`、search meta の escape。

- [x] 位置付き query で同じ段落を最大3回走査するコストを測り、遅ければ直す
  - 目的: 位置付きの query では、本文の位置を探す処理が同じ段落に `scanMarkdownBoundaries` を最大3回かける。長い段落で遅くなりうるため、その影響を確かめる。
  - 完了条件: 「位置付き query の性能を改善する」と同じ条件（2-hop・同じ段落に2,048経由先など）で、今の処理と走査を1回にまとめた場合を計測し、記録する。差が大きければ1回にまとめ、出力がバイト単位で変わらないことを確かめる。差が小さければ計測値を残して閉じる。
  - 手がかり: `internal/core/query_location.go` の位置探索（`findSpan` 周辺）。本文の解析を一本化するタスクをやると、自然に1回になる。
  - 計測結果（2026-12-01、基準 `68fa48a`）: 40,960バイトの同一段落に Wiki・Markdown・単層タグの2,048経由先を置いた2-hopで、候補の段落境界走査は3回から1回になった。31組のCLI経過時間中央値は、現行から候補の順に69.53 → 69.85 ms。対ごとの短縮率の中央値は−0.29%、95%ブートストラップ区間は−0.86%〜+0.52%。5%短縮の目安に届かず、現行の実装を維持した。
  - 元の3条件（各7組）のCLI経過時間中央値は、同じ段落の2,048経由先が69.16 → 69.02 ms、100対象×33経由先が36.86 → 36.24 ms、400 backlink の位置・冒頭・抜粋が231.64 → 233.36 ms。400 backlink のピークRSS中央値は22.11 → 22.50 MiB。1,024個の単一種類段落では再計測でもピークRSS中央値が40.33 → 106.25 MiBに増えた。両版のstdout・stderr・終了コードは全比較で一致した。再現手順と全試行は作業領域の `.tmp/workflow/query-paragraph-scan-20261201/changes/positioned-query/performance/report.md` に保存した。

### v0.27.1

- [ ] fresh-review

### 構造の整理

v0.27.0 の後に着手する。各タスクの前提（突き合わせの fuzz、`--db` の別の綴りの修正、set のコメントの修正）は v0.26.0 で済んでいる。この見出しの中のタスクどうしに順序の制約はない。

- [ ] 本文の解析結果に出現位置を持たせ、各機能の組み直しをなくす
  - 目的: 本文の解析手順が parse・rewrite・query_location・convert・mentions の5か所に複製され、照合キーも2種類ある。構文の修正を1か所に入れても残りで漏れ、位置が黙って省かれたり書き換えがずれたりする。直近200 commit のうち20件が、構文の修正で5要素以上を同時に変えていた。
  - 完了条件: parse が段落の offset と開始・終了位置付きの出現を返し、query_location、rewrite の対象判定、convert の self-link 判定がそれを使う。複製した解析手順と2種類目の照合キーがなくなる。索引の再 build が要るかを確かめ、要るなら版の注記に書く。parse・位置・convert の fuzz と move-body fuzz が通る。
  - 手がかり: `parse.go`、`rewrite.go` の `bodyRewriteKey`、`query_location.go` の `locationMatch`、`convert.go`、`mentions.go`。DB の行から作る rewriteEntry（`disambiguate.go`、`move_rewrite.go`）は linkOccur から作れないので対象外。`move_link.go` には既に constructor がある。

- [ ] mutation の実行順を1つの実行機構にまとめる
  - 目的: 検証・書き込み・巻き戻し・索引コミットの実行順が add・disambiguate・move_dir に複製され、移動するノートは move_apply の別系統で処理される。検証の段を足すたびに各所へ手で入れることになり、入れ漏れた操作だけ書き換えの安全性が落ちる。writer の入口も3つあり、どれも resolve・lock・記録の読み取りを自分で行う。`dabce48`・`13b1ddc`・`10719c3` は同じ段を複数箇所へ入れた。
  - 完了条件: 各 mutation は計画（Plan）を作るだけにし、実行順は共通の実行機構が持つ。writer の入口は方針を引数に取る1関数になる。mutation 系の TLC 検査と400 seed の検査、増分 build のテストが通る。書き換えで索引を確定した直後（作業記録を消す前）と、build で索引を置き換えた直後（作業記録を消す前）に強制終了するテストがあり、次の書き換えコマンドが中断を通知して止まり、次の build が作業記録を消すことを確かめる（2026-12-01 のモデル確認で追加）。
  - 手がかり: `add.go`、`disambiguate.go`、`move_dir.go`、`move_apply.go`、`BeginIndexMutation`。

- [ ] 論理パスとディスク上の綴りを別の型にする
  - 目的: NFC に正規化した論理パスを os 操作に渡す、またはその逆の誤りが繰り返し入る（11 commit、2026-11-29 に4件）。CI の Unicode 回帰は既知のテスト名を並べただけで、新しい箇所の漏れを検出できない。
  - 完了条件: 論理パスとディスクの綴りを別の named type にし、os 操作はディスクの型だけを受ける wrapper を通す。論理パスを os 操作に渡すとコンパイルが通らない。macOS と Ubuntu の CI が通る。
  - 手がかり: 先に「索引を使わない走査で、別の綴りの `--db` を書き換え対象から除く」を直す。ADR 0039。

- [ ] CLI のコマンド定義を1つの表にまとめる
  - 目的: 新しいコマンドを足すと、usage・テスト表・README への追加が漏れる（mentions、status、cache-list、過去には repair など）。`--vault` の宣言が24ファイル、`indexReadHelp` の連結が13か所など、一覧が手書きになっている。
  - 完了条件: `cmd/mdhop/main.go` の switch を、名前・実行関数・種類を持つコマンドの表にする。routing・usage・コマンド一覧のテストを表から導く。README の英日のコマンド表が表と一致することをテストで確かめる。
  - 手がかり: `cmd/mdhop/main.go`。

- [ ] 文書の `mdhop` 実行例が今の CLI で通ることを `go test ./...` で確かめる
  - 目的: CLI を変えた後も、help の Examples・README・`examples/skills` に古い flag が残る（`07cdcfa` の後の `--fields` など）。同期だけの commit が10件ある。
  - 完了条件: 文書中の `mdhop` 実行例を集め、今の flag 定義で解析できることを確かめるテストが `go test ./...` で走る。`07cdcfa` の直後の commit で失敗し、HEAD で通ることを確かめる。
  - 手がかり: 「CLI のコマンド定義を1つの表にまとめる」の後だと、flag 定義を表から引ける。

- [ ] frontmatter の decode と値の走査を1単位にまとめるかを決める
  - 目的: frontmatter の decode の入口が3つ（`parse_frontmatter.go`、`rewrite_frontmatter.go`、`set.go`）あり、値の走査も二重にある。片方だけ直すと build・書き換え・set で解釈がずれる。`b468438` は両方を同時に直した。
  - 完了条件: 「set で、引用符を含む plain scalar の値の後ろのコメントを消さない」を直した後に、まとめた場合の変更範囲を見積もり、まとめるかを決める。まとめるなら、その作業をタスクにする。まとめる作業には、`set` で書き込んだ後に frontmatter を読み直し、対象キー以外の意味が変わっていれば書き込みを拒否する検査を含める。この検査は、リンクの書き換えにある同種の検査を使い回す。

