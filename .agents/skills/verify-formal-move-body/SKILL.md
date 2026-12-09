---
name: verify-formal-move-body
description: move の本文リンク書き換えを、本文パーサーと解決結果を基準に fuzz 検査する。本文のリンク解析、書き換え候補の生成、または move の本文リンク書き換えを変更するときに使う。
---

# move の本文リンク書き換えを検証する

対象は `internal/core/rewrite.go` の `rewriteRawLink`、`rewriteContentCandidate`、`replaceBodyLinks`、`findBodyReplacements` と、期待値を作る `parseLinks`・`wikiLinkSpans`（`parse.go`）、`parseBody`（`parse_body.go`）、`markdownSpans`（`parse_reference.go`）、`resolveLinkWithBackend`（`link_resolver.go`）。`collectIncomingRewritesForDir`（`move_rewrite.go`）が決める更新を想定し、書き換え予定の `raw_link` も再解析結果と照合する。実際の外部ソースの索引は `indexExternalRewrites`（`move_apply.go`）が再解析して登録する。検査は `internal/core/move_body_fuzz_test.go` の `FuzzMoveBodyRewrite`。

守る規則は、書き換え後に解析し直すと、選ばれたリンクは予定の移動先と元の subpath を指して表示が変わらず、他のリンクの原文・種類・行・表示・解決先が維持されること。表示は埋め込みの `!`、wikilink の alias、Markdown のラベルを指す。inline・参照 Markdown のラベル内に選ばれた wikilink がある場合は、その wikilink の表記だけが変わる。外側の宛先と残りの原文を保つ。破れると、move の直後は索引に残っているリンクが全量 build 後に消えたり、別のターゲットや fragment を指したり、本文の表示が失われたりする。

## 実行

リポジトリ直下で実行する。Go 1.27.3 で確認した。

```sh
GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^$' -fuzz '^FuzzMoveBodyRewrite$' -fuzztime=30s -parallel=2
```

違反が見つからない実行では約30秒で `PASS` が表示される。Go は最初の反例で停止し、最小化した入力を `internal/core/testdata/fuzz/FuzzMoveBodyRewrite/` に保存する。表示された `go test -run` の指定を使い、同じ package で再現する。保存した入力は通常の `go test` でも実行されるので、再現を確認したら作業用ディレクトリに移す。既知の反例として扱う場合は、該当する比較と再現用の seed を更新する（次節）。

通常の seed は次のコマンドで数秒で確認できる。`-v` を付けて、各 seed が skip せずに完走することも見る。例外は、書き換えたリンクが周囲の構文に取り込まれる2つの seed（`[[old]]]:` を `new/open[.md` へ、`[]([](old ))` を `new/Renamed.md` へ移す候補）で、次節の理由で skip する。

```sh
GOTOOLCHAIN=go1.27.3 go test ./internal/core -run '^FuzzMoveBodyRewrite$' -v
```

通常の seed には旧反例 `[](0[[old]]0)` と同じ行に独立した wikilink を置く。移動で後者を書き換えても宛先を含む外側の Markdown が保たれることを、比較の例外なしで検査する。山括弧で囲んだ宛先と title、空白のある不成立の裸の宛先、ラベル内の wikilink、バッククォートを直書きした fragment、書き換えたリンクが周囲の構文に取り込まれる上の2つの入力も通常の seed に含める。

## 範囲と反例の確認

- 固定の小さな vault（`docs/Source.md`、`docs/old.md`、`docs/Kept.md`、`A.md`）を想定し、移動しない1ノートの本文を最大4,096バイトまで生成する。移動先は5種類で、basename が変わる4種類と、basename が同じで一意のまま残る `new/old.md`。`.md` のような空 basename の移動先は move の事前検証で拒否される。その規則は CLI の `TestRunMove_RejectsEmptyDestinationBasename` で検査する。
- 書き換え対象は、移動前にパーサーが認識して移動元に解決した wikilink と Markdown inline link。`new/old.md` への移動では、move と同じく basename の wikilink は書き換えず、そのまま移動先に解決することを確かめる。
- 検査から外れる入力は次のとおり。元から索引できない入力、書き換え対象がない入力、未選択のリンクが書き換えなしでは移動後に無効になるか解決先が変わる入力、書き込み前に候補生成が拒否した入力（古い生リンクや出現数の不足を拒否する処理は [mutation の回帰テスト](../../../internal/core/mutation_rewrite_verification_test.go) で確認）、書き換えたリンクが周囲の構文に取り込まれる下記の候補。
  - 未選択リンクの解決が変わる場合に skip するのは、この fuzz が本文の書き換え候補単体を検査するためである。製品の move では、既存ノートを指す参照リンク（`[t][r]` と `[r]: old.md` など）の意味が移動で変わる場合、通常の参照定義では書き込み前に拒否する。`[r]: old.md (title)` のような有効な括弧 title 付きの参照定義では、索引上の参照と本文が一致し、移動後も意図した宛先と subpath を保てる場合に、定義の宛先を書き換える。[`TestReferenceMutationMeaningGuard` と `TestMoveRewritesActiveParenthesizedReferenceDefinitions`](../../../internal/core/reference_test.go) を参照。
  - `rewriteConsumedBySurroundingSyntax` は fuzz の除外条件を判定する。選ばれた書き換え後の行・`raw_link`・種類・表の中かが再解析結果に見つからず（同じ値は出現数で数える）、その `raw_link` が候補本文の元の行以降に書き込まれており、単独で解析すると同じ `raw_link`・種類のリンクがちょうど1つ得られる候補を、リンクの種類を問わず skip する。候補本文に書き込まれていない書き換えと、単独で解析しても自分に戻らない書き換え（エスケープ漏れなど）は違反として報告する。
  - 実際の move の拒否は、`[[old]]]:` で `new/open[.md` に移すと wikilink が新たにできる参照定義に取り込まれる例と、`[]([](old ))` で `new/Renamed.md` に移すと宛先の後ろの空白が消えて外側の `[]([](/new/Renamed))` が1つのリンクになる例で確かめている。どちらも `prepareReindexedRewrites` が索引済みのリンクを候補に見つけられず、作業記録や本文を書き込む前に拒否する。[`TestMoveRejectsRewriteConsumedBySurroundingSyntax`](../../../internal/core/mutation_markdown_label_test.go) は拒否とファイル・索引の保持を確認する。
- 範囲外は次のとおり。外部リンクなど索引に入らないリンクの表示、タグの元の綴り、frontmatter、移動したノートの相対 outgoing link の計画、ディスク書き込み、複数ノートの計画、同じ basename が複数ある場合のルート優先。
- 失敗の場合は `.tmp/` 配下に使い捨て vault を作る。`docs/Source.md` の先頭に `# Source\n\n`（見出しと空行）を書き、corpus の第1引数をデコードした本文のバイト列をそのまま続ける。`docs/old.md`、`docs/Kept.md`、`A.md` も作る。移動先は第2引数の `uint8` を 5 で割った余りで選ぶ（`0` は `new/Renamed.md`、`1` は `new/with space.md`、`2` は `new/open[.md`、`3` は `new/literal%#fragment.md`、`4` は `new/old.md`）。
- 同じ `--vault` と `--db` を明示して `mdhop build`、`mdhop move --from docs/old.md --to '<移動先>'` を実行する。move が成功したら本文と索引を確認し、`mdhop build --full` で全量 build した後の解決先・`raw_link`・subpath と照合する。通常の move に届かない入力は検査の前提を確認し、届く反例は backlog に記録する。
- 規則や検査を変えるときは、規則の変更前後と理由を明示して確認を得る。失敗を通すために期待値を変更しない。別の担当にも規則と壊し方を点検してもらう。
- 検査が失敗できるか確かめるには、使い捨てコピーで次のように壊し、通常の seed での失敗を確認する。
  - 選ばれたリンクの宛先を更新しない。
  - `replaceBodyLinks` で、書き換え後の `raw_link` を候補本文に書き込まず元の綴りを残す。
  - Markdown の fragment を落とす。
  - `rewriteRawLink` で wikilink の alias を落とす、または Markdown のラベルを固定の文字列にする。
  - 選ばれていないリンクの alias、埋め込み記号、コードを含む表示を変える。
  - 変更を戻し、seed が再び通ることを確認する。

実コードとの対応を確認した基準コミットは `748b5ba1567a2e666e93a3a6fed5b334048e0fee`。対象コードが変わったら検査を再実行する。fuzz の結果は実行した入力についての証拠であり、全入力を調べた結果ではない。
