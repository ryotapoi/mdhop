# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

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

