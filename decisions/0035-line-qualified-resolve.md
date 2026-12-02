---
status: superseded
superseded_by: 0040-line-qualified-resolve.md
---

# ADR 0035: 行番号による resolve の索引出現選択

## 判断

クリックした本文リンクの出現文脈を指定するため、resolve に任意の `--line` を追加する方針を採用する。列位置・文字オフセットは追加しない。利用者向けの引数と利用条件は `mdhop resolve --help`、出現選択の契約は [core のテスト](../internal/core/resolve_test.go)と [CLI のテスト](../cmd/mdhop/resolve_test.go)が持つ。

位置を指定する経路は、元ノート・索引の原文・元ファイルの物理行が一致する索引出現だけを選ぶ。同じ行で異なる解決先や subpath が残れば拒否し、一致しない場合も別行や原文再解釈へフォールバックしない。位置を省略する既存の解決契約と出力形は維持する。行指定は任意の出現を一意に識別する API ではなく、既存索引の文脈を選択するための条件である。

## 理由

同じノートの `[[x\|表示文字列]]` は、表内で `x.md`、表外で `x\.md` を指し得る。現状維持では元ノートと原文だけでクリックした側を選べない。呼び出し元で原文を変換する案は、表構文の意味を再実装し、索引の原文との対応を失うため採らない。

`parse.go` の `walkBodyLines` は frontmatter・空行・コードフェンスを含む元ファイルの 1 始まりの物理行番号を保ち、`parse_table.go` の表判定は行単位である。[TestTableWikilinkContext](../internal/core/link_interpretation_test.go)は表内外の同一 raw、異なる target、元の行番号を確認している。`db.go` の edges は raw_link・target_id・subpath・line_start・line_end・in_table を保持する。この要求は既存の行情報で区別でき、列・オフセットのために parser・schema・呼び出し元の座標定義を広げる必要がない。同一行の異なる意味を選び分ける保証は付けず、曖昧として拒否する。

[TestExactRawTableResolveSnapshotAndAmbiguity](../internal/core/link_interpretation_test.go)は、本文編集後も更新前は旧索引の結果を返すこと、表内外の意味が混在すれば曖昧となることを確認している。本文を再解析してクリック文脈を推定するのでなく、この索引 snapshot を利用する方針を維持する。

## 責任境界と限界

CLI は行指定の解析・検証・help、core は索引の出現選択と feature SQL を所有する（[ADR 0032](0032-module-and-sql-ownership.md)）。schema・parser・[既存 dispatcher](0031-typed-link-resolver-backends.md)は変更しない。未指定時の再解析経路はそのまま維持する。

呼び出し元は同じ Vault / DB と索引作成時の保存済み本文から原文・物理行を取得し、位置取得から解決まで本文と索引を変更しない。保存・索引更新後は位置を取得し直す。参照定義や表境界の編集も原文が同じまま意味を変え得る。未保存 buffer、原文へ逆対応できない renderer、古い索引との組み合わせに正しいクリック先を保証しない。

行と原文の一致は同一世代の証明にならない。resolve に本文再読・mtime/hash 検査・世代 token・自動更新・排他制御を追加せず、並行編集・更新をまたぐ snapshot 保証は付けない（[要件](../docs/requirements.md)、[ADR 0039](0039-index-entry-spellings.md)）。呼び出し元の UI / renderer の実装はこの判断に含まない。

本文の inline / reference Markdown リンクは、同一段落内で表示文字・使用側 label が複数物理行にわたる場合も対象とする。この場合は開始物理行と改行（CRLF を含む）を保持した原文で一致させる。参照リンクの位置は定義行でなく使用箇所とする。frontmatter の座標は YAML scalar に由来する。

`query --include-location` は、索引で対象へのリンクが最初に現れる物理行から候補を選ぶ。本文では一致する出現のうち左端のリンクを `raw_link` として返す。frontmatter リンクは YAML scalar の行・列順に登録し、左端のリンクを `raw_link` として返して `location` を省略する。v0.25.0 以前の索引では通常の `mdhop build` でこの登録順を反映する。

本文の位置は、秒単位の更新時刻が一致するファイルを再解析し、種類・開始物理行・索引上の `raw_link` が一致する出現から求める。参照リンクでは、定義の宛先の綴りも fragment を含めて索引の `reference_target` と照合する。同じ秒の編集でも、出現が一致すれば現在の列を返す。一致する候補がなければ索引の関係と `raw_link` を返して `location` を省く。mutation 直後の扱いは [ADR 0039](0039-index-entry-spellings.md) に従う。

本文タグは内部の空の階層を保持し、末尾の `/` を除いた上で各階層を索引する。`#a//b` の葉の `raw_link` は認識した本文タグの綴り `#a//b` とし、祖先の `raw_link` は生成した prefix `#a`・`#a/` とする。位置は、その葉または祖先を実際に索引した本文タグの対応範囲を返す。
