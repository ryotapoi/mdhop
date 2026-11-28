---
name: verify-formal-move-body
description: move の本文リンク書き換えを、本文パーサーと解決結果を基準に fuzz 検査する。本文のリンク解析、書き換え候補の生成、または move の本文リンク書き換えを変更するときに使う。
---

# move の本文リンク書き換えを検証する

対象は `internal/core/rewrite.go` の `rewriteRawLink`、`rewriteContentCandidate`、`replaceBodyLinks`、`findBodyReplacements` と、期待値を作る `parseLinks`・`wikiLinkSpans`（`parse.go`）、`parseBodyMarkdown`・`markdownSpans`（`parse_reference.go`）、`resolveLinkWithBackend`（`link_resolver.go`）。`collectIncomingRewritesForDir`（`move_rewrite.go`）が決める更新を想定し、書き換え予定の `raw_link` も再解析結果と照合する。実際の外部ソースの索引は `indexExternalRewrites`（`move_apply.go`）が再解析して登録する。検査は `internal/core/move_body_fuzz_test.go` の `FuzzMoveBodyRewrite`。

守る規則は、書き換え後に解析し直すと、選ばれたリンクは予定の移動先と元の subpath を指して表示が変わらず、他のリンクの原文・種類・行・表示・解決先が維持されること。表示は埋め込みの `!`、wikilink の alias、Markdown のラベルを指す。inline・参照 Markdown のラベル内に選ばれた wikilink がある場合は、その wikilink の表記だけが変わる。外側の宛先と残りの原文を保つ。破れると、move の直後は索引に残っているリンクが全量 build 後に消えたり、別のターゲットや fragment を指したり、本文の表示が失われたりする。

## 実行

リポジトリ直下で実行する。Go 1.27.3 で確認した。

```sh
GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^$' -fuzz '^FuzzMoveBodyRewrite$' -fuzztime=30s -parallel=2
```

違反が見つからない実行では約30秒で `PASS` が表示される。Go は最初の反例で停止し、最小化した入力を `internal/core/testdata/fuzz/FuzzMoveBodyRewrite/` に保存する。表示された `go test -run` の指定を使い、同じ package で再現する。保存した入力は通常の `go test` でも実行されるので、再現を確認したら作業用ディレクトリに移す。既知の反例として扱う場合は、該当する比較と再現用の seed を更新する（次節）。

通常の seed は次のコマンドで数秒で確認できる。`-v` を付けて、各 seed が skip せずに完走することも見る。

```sh
GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^FuzzMoveBodyRewrite$' -v
```

候補検査が除外する2入力を調べる場合は、同じコマンドの先頭に `MDHOP_REPLAY_MOVE_BODY_COUNTEREXAMPLES=1` を付ける。2つの seed が加わり、比較の例外を外すので、候補の差が失敗として表示される。

## 既知の反例の扱い

通常の fuzz は、追跡中の Markdown 宛先の反例について、関係するリンクと比較項目だけを除外する。

- 選択した wikilink が未選択の inline Markdown 宛先に含まれる場合、変更前後とも未解決で、置換した wikilink 以外の原文と残りのフィールドが一致するときだけ、外側の宛先の空白数の差を許す。
- 各判定は、タスクが述べる構造と比較項目に限る。同じ入力の他のリンクや比較項目は検査を続ける。
- タスクを修正または決定したら、その判定を消し、再現用の seed は通常の seed に移すか、決めた扱いに合わせて期待を変える。期待を変える場合は規則の変更として扱う（次節）。
- wikilink の alias 内のコード、書き換え対象の wikilink を含む Markdown ラベル、バッククォートを直書きした fragment と引用符付き title は通常の seed で検査する。ラベルの外側が inline・参照・未解決の各例を含む。

## 範囲と反例の確認

- 固定の小さな vault（`docs/Source.md`、`docs/old.md`、`docs/Kept.md`、`A.md`）を想定し、移動しない1ノートの本文を最大4,096バイトまで生成する。移動先は5種類で、basename が変わる4種類と、basename が同じで一意のまま残る `new/old.md`。`.md` のような空 basename の移動先は move の事前検証で拒否される。その規則は CLI の `TestRunMove_RejectsEmptyDestinationBasename` で検査する。
- 書き換え対象は、移動前にパーサーが認識して移動元に解決した wikilink と Markdown inline link。`new/old.md` への移動では、move と同じく basename の wikilink は書き換えず、そのまま移動先に解決することを確かめる。
- 検査から外れる入力は次のとおり。元から索引できない入力、書き換え対象がない入力、書き換えなしで解決が変わるリンクを含む入力、書き込み前に候補生成が拒否した入力（古い生リンクや出現数の不足を拒否する処理は [mutation の回帰テスト](../../../internal/core/mutation_rewrite_verification_test.go) で確認）、既知の反例の形。
  - 書き換えなしで解決が変わるリンクの例は、移動元を指す参照リンク（`[t][r]` と `[r]: old.md`）。move は書き込みの前に移動を拒否する。
  - `[[old]]]:` から `new/open[.md` へ移す候補では、行の唯一の wikilink が新たにできる参照定義に取り込まれる。この形の候補は消失したリンクを比較から外す。実際の move は `prepareReindexedRewrites` で参照先の消失を検知して、作業記録や本文を書き込む前に拒否する。[回帰テスト](../../../internal/core/mutation_markdown_label_test.go) はファイルと索引の保持を確認する。
- 範囲外は次のとおり。外部リンクなど索引に入らないリンクの表示、タグの元の綴り、frontmatter、移動したノートの相対 outgoing link の計画、ディスク書き込み、複数ノートの計画、同じ basename が複数ある場合のルート優先。
- 失敗の場合は、同じ本文を `docs/Source.md` に置き、`docs/old.md`、`docs/Kept.md`、`A.md` を作った使い捨て vault で `build`、`move --from docs/old.md --to <移動先>`、`build --full` を実行する。`.tmp/` 配下の vault を使い、`--vault` と `--db` を明示する。本文と、全量 build 前後の解決先・`raw_link`・subpath を照合する。通常の move に届かない入力は検査の前提を確認し、届く反例は backlog に記録する。
- 規則や検査を変えるときは、規則の変更前後と理由を明示して確認を得る。失敗を通すために期待値を変更しない。別の担当にも規則と壊し方を点検してもらう。
- 検査が失敗できるか確かめるには、使い捨てコピーで次のように壊し、通常の seed での失敗を確認する。
  - 選ばれたリンクの宛先を更新しない。
  - Markdown の fragment を落とす。
  - `rewriteRawLink` で wikilink の alias を落とす、または Markdown のラベルを固定の文字列にする。
  - 選ばれていないリンクの alias、埋め込み記号、コードを含む表示を変える。
  - 変更を戻し、seed が再び通ることを確認する。

実コードとの対応を確認した基準コミットは `748b5ba1567a2e666e93a3a6fed5b334048e0fee`。対象コードが変わったら検査を再実行する。fuzz の結果は実行した入力についての証拠であり、全入力を調べた結果ではない。
