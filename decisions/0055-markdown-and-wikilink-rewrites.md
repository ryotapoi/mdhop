---
status: current
---
# ADR 0055: Markdown の元ノート相対解決とモード別のリンク書き換え

## 背景

一般的な Markdown 文書とリポジトリ内 Markdown に合わせ、Markdown の裸名とパスを元ノート相対に統一する。リンク生成・書き換えと索引も同じ意味に揃える。ADR 0045 の Markdown・wikilink・frontmatter の解決規則を引き継ぎ、ノートを移動しても Vault 外への参照の意味を保つ。

## Markdown の解決と索引

- inline / reference 定義 / 画像 / asset の `to.md` と `./to.md` は同じ元ノート相対パスとする。`path/to.md`・`./path/to.md`・`../to.md` も元ノート相対、先頭 `/` だけ Vault ルート基準とする。basename 探索とルートへの fallback を行わない。
- デコードした Markdown 宛先は拡張子と大小文字を保って論理パスに解決する。ノートの完全一致を優先する。完全一致がなければ、デコードした宛先の末尾から先に拡張子を外し、元の相対・ルート相対の基準で正規化したパスを従来の fallback に使う。Vault 外になる fallback は使わない。
- 裸の `.md#Heading` は、同じディレクトリに綴りが完全一致するノートがあればそのノートを指す。なければ従来どおり元ノートの fragment を指す。宛先ノートの追加・削除は、元の本文が変わらない場合も差分 build および `add`・`delete` で再評価する。
- 外部 URI、同一ノートの fragment、URL decode と escape、alias / embed / subpath の解釈を維持する。全文法対応、互換モード、自動 wikilink 変換は追加しない。
- Markdown・参照リンク・wikilink・frontmatter のリンクは、それぞれの基準から正規化した論理パスが Vault 外になる場合、build・update・add・move で警告せずに索引から除外する。意図した外部参照で Vault 全体の索引を止めないためである。除外する範囲は edge・phantom・増分 build の記録までとする。本文と frontmatter の参照先を保つ。Vault 外の実体の有無は調べない。
- inline Markdown の宛先と任意の単一行 title は原文から解析する。成立したリンクの宛先・title にある `[[…]]` は独立した wikilink にせず、参照定義の宛先・title も同じように扱う。たとえば `[aa](bb[[cc]]dd.md)` は `bb[[cc]]dd.md` への Markdown リンク一件を作る。ラベルとリンク外の本文にある wikilink は引き続き解析する。裸の宛先に空白があるなど、wikilink を含む inline リンクが成立しない場合は内側の wikilink を解析する。
- 宛先に空白の区切りを挟んで続く一重・二重引用符または括弧の title を分離する。inline の末尾に続く括弧の title は、裸の宛先にも空白がある場合に分離する。裸の宛先では釣り合った括弧を許す。括弧の title 内に括弧を書く場合はエスケープする。括弧の title が閉じない場合やエスケープせずに入れ子にした場合、外側の Markdown リンクは成立しない。山括弧の内側の空白は宛先に含める。title のない裸の宛先の空白を許す既存の解釈は、wikilink も独立した inline リンクも含まない表記で維持する。
- fragment に直書きしたバッククォートは subpath に含める。リンクの開始位置と表示文字の括弧はコードを除外して判定する。認識した宛先・title のバッククォートは後続のコード範囲に影響しない。title に埋め込まれたリンク・タグは索引化せず、宛先の書き換え時は title の原文を保持する。
- 本文のインラインコードは同じ段落内で同数のバッククォートが閉じる位置までを対象とし、改行をまたげる。対応する閉じがなければ開始列は普通の文字として扱う。空行、コードフェンス、参照定義に加え、CommonMark の ATX 見出し、リスト項目と引用の開始、区切り線、HTML ブロック、および GFM の表の各セルでコード範囲を区切る。setext 見出しは下線の直前の段落全体を一つの見出しとして扱う。引用のマーカーを省略した継続行は同じ段落に含める。本文のリンク・タグの索引と言及の検索に同じコード範囲を使い、原文の物理行と列を保つ。
- 元ノート相対の解釈と抽出規則の導入時に索引の解釈 version を更新した。現在の解釈 version と旧索引の扱いは [ADR 0057](0057-persisted-wikilink-mode-and-index-build.md) を参照する。
- Vault 外の参照の除外は解釈 version を更新しない。これらの参照がある索引は従来公開できず、正常に公開できた既存索引では解釈が同じである。

## 生成・書き換えと wikilink

- 裸名の wikilink、埋め込み、frontmatter wikilink、`meta.link_keys` の裸名は、索引生成時に選んだモードで解決する。[ADR 0057](0057-persisted-wikilink-mode-and-index-build.md) を参照する。
- off では wikilink 専用の構文認識とマスクを無効にする。二重角括弧を含む Markdown のラベル・宛先・title は Markdown の規則で解析し、修正対象の宛先以外の原文を保つ。残った本文は言及検索の対象になる。wikilink を含む frontmatter の文字列はメタデータに保持する。
- strict は候補のうち root を優先し、root がない衝突では明示的なパスを要求する。strict で大小文字だけが異なる root ファイルを共存させる運用は対象外とする。
- nearest は書いたノートのフォルダから始め、直下の候補、名前順のサブフォルダの深さ優先探索、親フォルダへの繰り返しで最初の候補を選ぶ。各段の名前は NFC・大小文字を無視した順で比較し、同順位なら NFC 化する前のディレクトリエントリの綴りをコード順で比較する。ノートを asset より優先する。off の `meta.link_keys` の裸名にも同じ規則を使う。nearest と off で、選択に起点がない `query --name` は複数候補を拒否する。
- 部分更新では、指定ファイルから得た親ディレクトリエントリの実綴りを、同じ論理親を通る登録済みの候補に反映する。論理親の各段は NFC に揃え、大小文字を区別する。これにより、親の実綴りが変わっても同じ親を一つの枝として順位付けする。
- strict の move は、移動後に曖昧になる第三者ノートと、移動で宛先が変わる移動ノート自身の裸名 wikilink を、移動前の索引で解決した宛先へのフルパスに書き換える。add の自動書き換えと同じく、移動前の宛先が分かるリンクは操作だけで保護できる。通常の strict の wikilink rewrite は Vault 相対パス、Markdown rewrite は先頭 `/` 付き root パスを生成する。衝突が解消したリンクの短縮は明示操作とし、Git 差分の揺れを避ける。
- Markdown の通常の書き換え・変換は、従来の表記で宛先と fragment を保てる場合、その表記を使う。保てない場合は指定した宛先に解決する明示表記を使う。
- nearest と off の追加・削除・移動は裸名の表記を保ち、操作後のファイル配置と書いたノートの位置で宛先を決める。delete・update で宛先が消えたときは次の候補を選び、候補がなくなれば phantom とする。パスを持つ wikilink と Markdown リンクを移動に合わせて書き換えるときは、宛先を維持できる最短の表記を使う。裸名とパスに異なる意図を持たせることで、近さで選びたい宛先と、固定したい宛先をファイルに記述できる。
- nearest と off の update や索引付き書き換えが、登録済みの別パスと実体を共有するファイルを対象とする場合は、変更後の本文を各ノートの位置から索引に反映し、同じ実体を指す asset の署名も更新する。同一の本文に必要な移動後の明示宛先を維持できない場合は、その移動を拒否する。書き換えのない移動先の索引は、その論理パスから実際に読む内容と署名を使う。symlink の移動でも通常のファイルシステム解決に従う。明示リンクの書き換えが必要な移動では、移動後の参照実体を共通計画で確認する。別の実体に有効な表記がすでにある場合は、移動元の本文を変更せず rename する。
- nearest の索引版 `disambiguate --file` は、指定元の該当する裸名を、現在の宛先によらず指定候補を指すパスへ書き換える。Vault 直下を指定した場合もパスとして固定する。索引版で `--file` を省略した場合は、索引ですでに指定候補を指す裸名だけを書き換える。`--scan` は選択範囲の該当する裸名を書き換え、`--file` を省略すると Vault 全体の走査対象を調べる。索引は書き換えない。
- move / move_dir / template では Vault 内を指す元ノート相対 outgoing link を移動後の起点で再計算する。両端移動時は移動後の target、未作成 target は元の path を維持する。
- 移動先ノートの明示パスが、Markdown リンクから従来の fallback で参照されていた別の実ノートを隠す場合も、元の宛先へ書き換える。
- move / move_dir / template では、移動前に Vault 外を指す元ノート相対の inline Markdown・wikilink・quoted frontmatter wikilink と使用中の参照定義の宛先を必要に応じて再計算する。参照定義は title の有無を問わない。外部宛先は移動前の起点で得た論理パスを保ち、Vault ルート基準の表記はそのまま残す。
- move は `--to` と `--to-template` の展開結果について、各移動先ノートのファイル名から大小文字を区別せず `.md` を除いた名前が空なら、ファイルと索引を変更する前に拒否する。テンプレートの dry-run でも同じ規則を適用する。
- convert は Markdown から明示相対 wikilink、wikilink から解決した target の root Markdown path へ変換する。strict で曖昧な wikilink はそのまま残す。nearest は、書いたノートの位置とディスク上の元綴りで宛先を選び、次の build と同じ宛先を明示する。
- move は、実在するノートへの参照の意味を保つため、使用されている括弧 title 付き定義の宛先を必要に応じて書き換える。定義のラベル・区切り・title・改行と、参照の使用側を保つ。上記の書き換えで意味を維持できない操作は変更前に拒否する。
- move・add・索引を使う disambiguate は、inline または参照 Markdown リンクの表示を保つ。ラベル内に書き換え対象の wikilink がある場合は、その wikilink の表記だけ表示の変更を許し、外側の参照先を維持する。書き換えたノートを再解析し、外側の `raw_link` を含むすべての outgoing edge を操作後の名前解決で置き換える。維持する契約のある実在の宛先を、再登録する移動しないノートのリンクと、移動するノートの変更対象ラベルの外側について検証する。移動するノートでは移動後の起点を使う。宛先を維持できない場合は変更前に拒否する。
- move で第三者ノートを書き換えるときは、内容を伴わない mtime 更新で連続 move が止まるのを避けるため、DB とディスクの mtime を照合しない。移動するファイル自身の stale 検査は維持する。行ずれなどで予定位置に必要な数の対象リンクを見つけられなければ、ファイル・索引・中断記録を作業前の状態に保ったまま拒否する。[ADR 0012](0012-remove-external-rewrite-stale-check.md) を参照する。
- simplify は strict で一意 basename / root 優先による短縮を維持する。nearest で短縮するのは、build の走査対象全体で候補となるノートと asset を合わせて名前が一意のときに限る。現在の近さで短縮すると、明示されていた宛先が別の候補へ切り替わり得るためである。Markdown は同じ target を指す短い元ノート相対パスだけに短縮する。
- repair は Vault 内の壊れた本文 wikilink と inline Markdown リンクを対象とする（[ADR 0049](0049-repair-in-vault-links-via-scan.md)）。Markdown は選択した実在候補の明示 root path に修復する。元の宛先や Vault 内の従来の fallback に実ファイルがあれば、索引から除外されていても原文を保つ。実ファイルを調べるときはパスと従来の `.md` 補完を確認する。ノート候補を優先する。nearest は wikilink でも同名ノートがなければ asset 候補を調べ、同じ解決名前空間に複数候補がある場合はルートや近さで推測せず原文を保つ。候補なしの表記は従来どおりとする。
- Markdown の repair 候補名は、従来どおり元の宛先から `.md` を外してから basename を取る。
- nearest の simplify・convert・repair と off の simplify・repair は、同じ実体を共有するノートについて、書き換えの指定範囲外も含めて各論理パスから計画する。本文の候補が一致しないときは dry-run と適用の両方で拒否する。一つの実体に異なる本文を書き込むと、いずれかのノートで意図した宛先を保てないためである。

## frontmatter の独立した契約

- `meta.link_keys` で宣言した key の raw path のみ `frontmatter_path` edge にする。空値・外部 URI・wikilink 値を除き、`tags` の指定は設定エラーとする。parse は config 非依存で edge 生成箇所のみ link keys を渡す。
- raw path は裸名を basename、`./`・`../` を元ノート相対、それ以外を Vault 相対として解決する。Markdown の新規則には追従させず、値全体を path として fragment を分離しない。裸名は wikilink モードに従う。Vault 外参照は索引から除外する。
- raw path はリンク構文を持たないため rewrite 対象外とする。add / move / move_dir 前に、パス付きの値と strict の裸名を差分後の状態で再解決し、意味が変わる操作は実行前に拒否する。移動前に Vault 外を指す raw path は、移動前後の論理パスを比べて意味を判定する。strict の phantom の basename は一意解決時だけ promotion する。nearest と off の裸名は宛先を再評価し、未解決の値は phantom として扱う。
- strict と nearest では quoted frontmatter wikilink を本文 wikilink と同等の rewrite 対象とし、add / update / move / move_dir / disambiguate / simplify に適用する。bare YAML 値は edge 化せず rewrite しない。抽出方式は ADR 0023、YAML source の意味保存は ADR 0024 に従う。off では quoted wikilink を raw path にも変換せず、前後のファイル移動で表記を保つ。
- rewrite 対象と索引対象の判定を独立して持つ。Vault 外の除外と Vault 内の曖昧性検査には、書き換えない raw path と参照定義も含める。

## 帰結

従来の Markdown basename / Vault 相対リンクは参照先が変わるため、利用者は必要なリンクを修正して build する。Vault 内の frontmatter raw path の曖昧性や意味変更によって操作が拒否された場合は手動修正が必要になる。
