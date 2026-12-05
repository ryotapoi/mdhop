---
status: superseded
superseded_by: 0051-markdown-and-wikilink-rewrites.md
---
# ADR 0048: Markdown の元ノート相対解決と wikilink のモード

## 背景

一般的な Markdown 文書とリポジトリ内 Markdown に合わせ、Markdown の裸名とパスを元ノート相対に統一する。リンク生成・書き換えと索引も同じ意味に揃える。ADR 0045 の Markdown・wikilink・frontmatter の解決規則を引き継ぎ、ノートを移動しても Vault 外への参照の意味を保つ。

## Markdown の解決と索引

- inline / reference 定義 / 画像 / asset の `to.md` と `./to.md` は同じ元ノート相対パスとする。`path/to.md`・`./path/to.md`・`../to.md` も元ノート相対、先頭 `/` だけ Vault ルート基準とする。basename 探索とルートへの fallback を行わない。
- 外部 URI、同一ノートの fragment、URL decode と escape、alias / embed / subpath の解釈を維持する。全文法対応、互換モード、自動 wikilink 変換は追加しない。
- Markdown・参照リンク・wikilink・frontmatter のリンクは、それぞれの基準から正規化した論理パスが Vault 外になる場合、build・update・add・move で警告せずに索引から除外する。意図した外部参照で Vault 全体の索引を止めないためである。除外する範囲は edge・phantom・増分 build の記録までとする。本文と frontmatter の参照先を保つ。Vault 外の実体の有無は調べない。
- inline Markdown の宛先と任意の単一行 title は原文から解析する。成立したリンクの宛先・title にある `[[…]]` は独立した wikilink にせず、参照定義の宛先・title も同じように扱う。たとえば `[aa](bb[[cc]]dd.md)` は `bb[[cc]]dd.md` への Markdown リンク一件を作る。ラベルとリンク外の本文にある wikilink は引き続き解析する。裸の宛先に空白があるなど、wikilink を含む inline リンクが成立しない場合は内側の wikilink を解析する。
- 宛先に空白の区切りを挟んで続く一重・二重引用符または括弧の title を分離する。inline の末尾に続く括弧の title は、裸の宛先にも空白がある場合に分離する。裸の宛先では釣り合った括弧を許す。括弧の title 内に括弧を書く場合はエスケープする。括弧の title が閉じない場合やエスケープせずに入れ子にした場合、外側の Markdown リンクは成立しない。山括弧の内側の空白は宛先に含める。title のない裸の宛先の空白を許す既存の解釈は、wikilink も独立した inline リンクも含まない表記で維持する。
- fragment に直書きしたバッククォートは subpath に含める。リンクの開始位置と表示文字の括弧はコードを除外して判定する。認識した宛先・title のバッククォートは後続のコード範囲に影響しない。title に埋め込まれたリンク・タグは索引化せず、宛先の書き換え時は title の原文を保持する。
- 本文のインラインコードは同じ段落内で同数のバッククォートが閉じる位置までを対象とし、改行をまたげる。対応する閉じがなければ開始列は普通の文字として扱う。空行、コードフェンス、参照定義に加え、CommonMark の ATX 見出し、リスト項目と引用の開始、区切り線、HTML ブロック、および GFM の表の行でコード範囲を区切る。setext 見出しは下線の直前の段落全体を一つの見出しとして扱う。引用のマーカーを省略した継続行は同じ段落に含める。本文のリンク・タグの索引と言及の検索に同じコード範囲を使い、原文の物理行と列を保つ。
- 元ノート相対の解釈と抽出規則を導入した際は index の解釈 version を更新した。v0.25.0 以前の索引は通常の `mdhop build` で解釈 version 13 に再生成する。旧 index の参照・差分 mutation を拒否し、in-place の移行を行わず全再生成する仕組みは引き続き使う。
- Vault 外の参照の除外は解釈 version を更新しない。これらの参照がある索引は従来公開できず、正常に公開できた既存索引では解釈が同じである。

## 生成・書き換えと wikilink

書き換えの規則は strict に適用する。

- 裸名の wikilink、埋め込み、frontmatter wikilink、`meta.link_keys` の裸名は、索引生成時に選んだモードで解決する。[ADR 0047](0047-persisted-wikilink-mode-and-index-build.md) を参照する。
- strict は候補のうち root を優先し、root がない衝突では明示的なパスを要求する。strict で大小文字だけが異なる root ファイルを共存させる運用は対象外とする。
- nearest は書いたノートのフォルダから始め、直下の候補、名前順のサブフォルダの深さ優先探索、親フォルダへの繰り返しで最初の候補を選ぶ。各段の名前は NFC・大小文字を無視した順で比較し、同順位なら NFC 化する前のディレクトリエントリの綴りをコード順で比較する。ノートを asset より優先する。選択に起点がない `query --name` は複数候補を拒否する。
- 通常の wikilink rewrite は Vault 相対パス、Markdown rewrite は先頭 `/` 付き root パスを生成する。短縮を通常更新へ組み込まず、衝突が解消した際の Git 差分の揺れを避ける。
- move / move_dir / template では Vault 内を指す元ノート相対 outgoing link を移動後の起点で再計算する。両端移動時は移動後の target、未作成 target は元の path を維持する。
- move / move_dir / template では、移動前に Vault 外を指す元ノート相対の inline Markdown・wikilink・quoted frontmatter wikilink と使用中の参照定義の宛先を必要に応じて再計算する。参照定義は title の有無を問わない。外部宛先は移動前の起点で得た論理パスを保ち、Vault ルート基準の表記はそのまま残す。
- move は `--to` と `--to-template` の展開結果について、各移動先ノートのファイル名から大小文字を区別せず `.md` を除いた名前が空なら、ファイルと索引を変更する前に拒否する。テンプレートの dry-run でも同じ規則を適用する。
- convert は Markdown から明示相対 wikilink、wikilink から解決した target の root Markdown path へ変換する。曖昧な wikilink は推測せず不変とする。
- move は、実在するノートへの参照の意味を保つため、使用されている括弧 title 付き定義の宛先を必要に応じて書き換える。定義のラベル・区切り・title・改行と、参照の使用側を保つ。上記の書き換えで意味を維持できない操作は変更前に拒否する。
- move・add・索引を使う disambiguate は、inline または参照 Markdown リンクの表示を保つ。ラベル内に書き換え対象の wikilink がある場合は、その wikilink の表記だけ表示の変更を許し、外側の参照先を維持する。書き換えたノートを再解析し、外側の `raw_link` を含むすべての outgoing edge を操作後の名前解決で置き換える。再登録する移動しないノートの全リンクについて、索引にある実在の宛先を維持できることを確認する。移動するノートは、変更対象のラベルの外側について移動後の起点で確認する。宛先を維持できない場合は変更前に拒否する。
- simplify は wikilink の一意 basename / root 優先による短縮を維持する。Markdown は同じ target を指す短い元ノート相対パスだけに短縮する。
- repair は Vault 内の壊れた本文 wikilink と inline Markdown リンクを対象とする（[ADR 0049](0049-repair-in-vault-links-via-scan.md)）。Markdown は選択した実在候補の明示 root path に修復する。複数候補は選ばず、候補なしは Vault 内の明示未作成 path とする。

## frontmatter の独立した契約

- `meta.link_keys` で宣言した key の raw path のみ `frontmatter_path` edge にする。空値・外部 URI・wikilink 値を除き、`tags` の指定は設定エラーとする。parse は config 非依存で edge 生成箇所のみ link keys を渡す。
- raw path は裸名を basename、`./`・`../` を元ノート相対、それ以外を Vault 相対として解決する。Markdown の新規則には追従させず、値全体を path として fragment を分離しない。裸名は wikilink モードに従う。Vault 外参照は索引から除外する。
- raw path はリンク構文を持たないため rewrite 対象外とする。add / move / move_dir 前に差分後の状態で再解決し、意味が変わる操作は実行前に拒否する。移動前に Vault 外を指す raw path は、移動前後の論理パスを比べて意味を判定する。phantom の basename は一意解決時だけ promotion し、未解決 path は phantom を維持する。
- quoted frontmatter wikilink は本文 wikilink と同等の rewrite 対象とし、add / update / move / move_dir / disambiguate / simplify に適用する。bare YAML 値は edge 化せず rewrite しない。抽出方式は ADR 0023、YAML source の意味保存は ADR 0024 に従う。
- rewrite 対象と索引対象の判定を独立して持つ。Vault 外の除外と Vault 内の曖昧性検査には、書き換えない raw path と参照定義も含める。

## 帰結

従来の Markdown basename / Vault 相対リンクは参照先が変わるため、利用者は必要なリンクを修正して build する。Vault 内の frontmatter raw path の曖昧性や意味変更によって操作が拒否された場合は手動修正が必要になる。
