# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.27.1

- [x] fresh-review

以下は 2026-12-02 の全体レビュー（fresh-review）で確かめた指摘から起票した。

- [x] インラインコードを含む wikilink の見出し指定・表示文字を、move・convert で空白に潰さない
  - 目的: `[[Old#Run `make test`]]` を含むノートがあるとき Old.md を move すると、成功したうえで見出し指定のコード部分が空白に置き換わる。`[[B|`code`]]` を `convert --to markdown` すると表示文字のコードが空白になる。同じリンクは、位置付き query が返した raw_link と行を `resolve --line` に渡しても見つからない。成功した操作でノートの文字が失われ、再 build でも戻らない。
  - 完了条件: 上の move・convert・query から `resolve --line` の3例が、テストで原文どおりになる。
  - 索引の更新: 解釈版を 14 に更新した。アップグレード後の通常の `mdhop build` で、未変更のノートも再解析する。英日 CHANGELOG に更新手順を記載した。
  - 手がかり: `parse.go:57` はインラインコードを空白にした文字列から raw_link と見出し指定を作る。`rewrite.go:281` は alias だけ原文から戻す。「本文の解析結果に出現位置を持たせ、各機能の組み直しをなくす」と同じ根だが、文字を失うので先に直す。

- [x] 行頭の三連バッククォートで閉じた1行のインラインコードを、コードフェンスとみなさない
  - 目的: 行頭から ```` ```ls``` ```` のように同じ行で閉じたインラインコードを書くと、ノートの残りのリンク・タグ・見出しがすべて索引から消える。実在する見出しへのリンクを `diagnose --fields anchors` が切れていると報告することもある。CommonMark では、バッククォートのフェンスの info string にバッククォートを含められないので、この行はフェンスではない。
  - 完了条件: 上の入力で、後続のリンク・タグ・見出しが索引に入るテストが通る。parse の fuzz が通る。
  - 手がかり: `parse.go:120` の `walkBodyLines`。見出しの抽出も同じ走査を使う。該当するノートは再 build で関係が増える。

- [x] 中断の後の `build --full` で、旧 DB のロールバックジャーナルが新しい索引に当たらないようにする
  - 目的: 索引の書き込み中にプロセスが強制終了した後、`build --full`（または中断記録を検出した build）は成功して中断記録も消す。しかしその後の最初の query が `database disk image is malformed (11)` で失敗するか、旧ページの混じった索引を読む。中断からの復旧手順そのものが索引を壊す。
  - 完了条件: 旧 DB のホットなジャーナルが残った状態から `build --full` を実行した後、query が正しい件数を返すテストが通る。公開手順を定める現行 ADR と食い違わない。
  - 手がかり: 全量の経路（`build.go:134`）は旧 DB を SQLite で開かず、一時 DB の本体だけを置き換える。同じパスに残った旧 DB のジャーナルを、次の接続が新 DB に当てて復旧し得る。

- [x] README・Agent Skill・help の記述を今の挙動に合わせる
  - 目的: 文書どおりに操作すると、誤った復旧・見落とし・実行時エラー・不要な編集に進む。
  - 完了条件: 次の各所の記述が今の挙動と一致し、README の英日で内容がそろう。挙動は変えない。
    - README の復旧節（README.ja.md:188 と英語版）: 明示 `--config` の再指定が書かれておらず、案内どおり build すると除外していたノートが索引に入る。basename の曖昧さで復旧 build が止まった後に `disambiguate --scan` へつないでいない。
    - コマンド表（README.ja.md:105）: diagnose が見出しアンカー切れを検出すると書くが、`--fields anchors` が要ることを書いていない。
    - 共通フラグの説明（README.ja.md:117）: `--vault` が cache-list にも使えるように読めるが、cache-list は `--vault` を拒否する。
    - Agent Skill（examples/skills/mdhop/SKILL.md:208, 215）: move が書き換えられる括弧 title 付きの参照定義にも、事前の手編集を指示している。索引を使う disambiguate が参照リンクのラベル内の wikilink を書き換えることに触れていない。
    - `query --help`: `--path` でもパスのないタグ・phantom がページに入って件数に数えられること、`--file`・`--name` で asset を入口にできることが書かれていない。

- [x] 現行 ADR・検証手順の記述を今の挙動に合わせる
  - 目的: 開発者や担当エージェントが文書に従うと、復旧手順が行き止まりになる、正しい挙動を検証で不合格にする、反例を CLI で再現できない。
  - 完了条件: 次の各所の記述が今のコード・テストと一致する。挙動は変えない。現行 ADR の判断を変える場合は、追記か新しい ADR かを [情報管理](../docs/information-management.md) に従って選ぶ。
    - ADR 0005:29: ディスク削除の後に SQL が失敗したら `--rm` なしで再実行すれば復旧できると書く。実際は中断記録が残るので、再実行は終了コード 1 で拒否される。
    - ADR 0027:20 と ADR 0012: 行ずれで置換が空振りしても索引だけ更新し得ると書く。今の move は候補を作る時点で拒否し、何も変えない。
    - docs/verification.md:32: mutation の失敗で部分更新を一律に残さないことを求める。ディレクトリの `delete --rm` は、後処理に失敗すると確定済みの変更と中断記録を残す（回帰テストが求める挙動）。
    - ADR 0011:28: 未登録の非 Markdown ファイルも単独で move・delete できると読める。単独指定は `ErrFileNotRegistered` で拒否され、処理するのはディレクトリ指定のときだけ。
    - ADR 0001:18: 最低 Go 1.21 と書くが、go.mod は 1.27.1 を要求する。
    - .agents/skills/verify-formal-move-body/SKILL.md:34, 38: fuzz の skip を製品の拒否のように説明し、括弧 title 付きの参照定義を誤って分類する。CLI での再現手順に、fuzz が本文の前に足す `# Source` と空行が書かれていない。
  - 未決: ADR 0005 の復旧手順を「中断記録の後の build」に書き換える形でよいか。

- [x] 一括 update・一括 delete の JSON が、最終の索引にない phantom を報告しないようにする
  - 目的: A.md だけが B.md を参照しているとき、B.md・A.md の順で一括 update（両方をディスクから消した後）または一括 delete を実行すると、結果の `phantomed` に B.md が入る。最終の索引に B.md の phantom はない。引数を逆順にすると、同じ最終状態なのに両方が `deleted` になる。安定させている JSON が最終状態と食い違い、引数の順で変わる。
  - 完了条件: 両方の引数順で同じ結果になるテストが、update と delete で通る。
  - 結果: 削除対象の発リンクを先に除去し、参照が残る対象を `phantomed`、完全に消える対象を `deleted` に入れる。各配列は正規化パスの昇順で返す。

- [x] ドットを含む短い wikilink（`[[Design.v2]]`）を、参照先の変わらない移動で書き換えない
  - 目的: Inbox/Start.md の `[[Design.v2]]` が一意の Project/Design.v2.md を指すとき、Start.md だけを Archive/ へ move すると、参照先は同じなのにリンクが `[[Project/Design.v2]]` に書き換わる。要件（docs/requirements.md:15）は、意味が変わる場合だけ書き換えて短い表記を保つとしている。
  - 完了条件: 上の例で本文が変わらないテストが通る。move-body の fuzz が通る。
  - 結果: 移動後も解析済みの名前 `Design.v2` で照合し、同じノートを指す場合は短い表記を保つ。移動後の本文を比較する回帰テストと move-body fuzz が通った。

- [x] ディレクトリ delete で、未登録ファイルだけが残っていたディレクトリも消す
  - 目的: `sub/A.md` を登録した後に `sub/extra/image.png` を足し、再 build せずに `delete --file sub/ --rm` を実行すると、成功するが空の `sub/extra` が残り、そのため `sub` も残る。
  - 完了条件: 上の例で `sub` が消えるテストが通る。指定範囲の外のディレクトリは消えない。
  - 結果: 後片付けで消した未登録ファイルの親からも空ディレクトリをたどり、指定ディレクトリまでを削除する。指定範囲の外にある親ディレクトリや、混合指定した単独ファイルの範囲外の親を保持する。

- [x] diagnose のアンカー診断で、同じディレクトリのノートが多いときに親ディレクトリを読み直さない
  - 目的: 同じディレクトリに数千件のノートがあると、`diagnose --fields anchors` がノート数の二乗で遅くなる。宛先ごとにキャッシュのない解決器を作り、毎回親を読み直すため。
  - 完了条件: 同じディレクトリに N 件があるとき、親の列挙が1回になるテストが通る。
  - 手がかり: `diagnose.go:250` が宛先ごとに解決器を作る。読み取り専用の経路向けに、キャッシュ付きの `newReadVaultDiskPathResolver`（`util.go:60`）が既にある。書き込み側の同じ問題は「add・move・索引を使わない走査で、同じディレクトリのノートが多いときに親ディレクトリを読み直さない」で扱う。
  - 結果: アンカー検査ごとに読み取り用の解決器を共有する。同じ親にある2件の宛先で診断結果を照合し、親の列挙が1回になることを回帰テストで確認した。

- [x] frontmatter のブロックスカラー内の字下げした `---` で、frontmatter を終わらせない
  - 目的: `note: |` のブロックスカラー内に字下げした `---` があると、そこで frontmatter が終わる。説明文の `[[Example]]` や後続の `related: "[[Target]]"` が本文のリンクになり、`related`・`status` が属性から消える。この状態で `set` を使うと、古いキーを残したまま同名のキーを足す。
  - 完了条件: 上の例で、属性とリンクが正しく索引に入るテストが通る。
  - 手がかり: `parse_frontmatter.go:36` が字下げを除いてから `---` と比べる。

- [x] convert で、Markdown リンクのラベル内にある wikilink を変換しない
  - 目的: `[See [[B]]](C.md)` を含むノートに `convert --to markdown` を実行すると成功するが、次の build で B への参照が消える。参照形式の `[See [[B]]][ref]` と `[ref]: C.md` では B と C の両方が消える。move・disambiguate は v0.26.0 で同じ形を直したが、convert が残った。
  - 完了条件: ラベル内の wikilink は変換せず、そのまま残す。inline 形式と参照形式で、変換の前後で参照先が一致するテストが通る。
  - 結果: `rewritten` には実際に変換したリンクだけを載せる。

- [x] テンプレート move で、未解決の wikilink が曖昧になる移動を拒否する
  - 目的: `Outside.md` の `[[Meeting]]` が未解決のとき、`src/A.md`（folder=one）と `src/B.md`（folder=two）をテンプレート `{folder}/Meeting.md` で一括 move すると、move は成功する。その後は通常の build も `build --full` も、`one/Meeting.md` と `two/Meeting.md` の曖昧さで失敗し、リンクを直すまで索引を作り直せない。
  - 完了条件: 上の例で、move がファイルや索引を変える前に拒否され、Vault と索引が変わらないテストが通る。今は通る移動の一部が拒否になるので、CHANGELOG に書く。
  - 手がかり: `move_rewrite.go:344`。巻き添えの検査は、実在する宛先への辺だけを見る。

- [x] DB と設定ファイルが同じパスのとき、build で設定を上書きせずに拒否する
  - 目的: `build --full` の `--db` に既定の `mdhop.toml` を誤って指定する、または `--db` と `--config` に同じファイルを指定すると、build は終了コード 0 で設定を SQLite に置き換える。既定 DB でも、`origin.json` の位置にある TOML を明示設定にすると JSON に置き換わる。以後のコマンドは TOML の解析エラーになる。引数の取り違えだけで手書きの設定が失われる。
  - 完了条件: 上の2経路で、ファイルを変える前に拒否されるテストが通る。
  - 結果: build は DB・既定の `origin.json`・SQLite の補助ファイルと実効設定が衝突する場合、ロック作成前に拒否する。既存ファイルの別綴りと symlink を含む。
  - 手がかり: `locations.go:18`、`build.go:134`、`acquireIndexLock`。`origin.json` との重なりは既定 DB の build だけで起きる。

- [x] 大文字小文字を区別しないボリュームで、`.md` 拡張子の明示 DB を別の綴りで `add` できないようにする
  - 目的: macOS などで、`.md` 拡張子の明示 DB を別の綴りで `add` するとノートとして登録され、`delete --rm` で DB 本体が消える。ADR 0039 の「選択 DB を副作用の前に拒否する」範囲の取りこぼしで、データを失う。
  - 完了条件: 大文字小文字を区別しないボリュームで、別の綴りの `add` が拒否されるテストが通る。
  - 手がかり: `index_files.go:233` が入力の綴りのまま文字列で比べる。同じ根の残りの件は「論理パスとディスク上の綴りを別の型にする」で扱う。

- [x] WHERE の等価比較で、値の種類が違う保存値を一致させない
  - 目的: 型を宣言していない `checked` に今日の日付の文字列があると `--where 'checked=today'` に一致する。`ordered = ['low', 'high']` のキーに宣言外の `'00000'` が残っていると `rank=low` に一致する。`!=` からは漏れる。検索結果と件数が誤り、`mentions --where` の候補にも渡る。
  - 完了条件: 上の例で誤った一致がなくなるテストが通る。索引の再 build が要る場合は版の注記に書く。
  - 手がかり: `where_sql.go:97` で `=`・`!=` が `sort_value` だけを比べる。値の種類（日付・順位・文字列）も比べる。

- [x] `string` 型を宣言したキーでは、WHERE の右辺の `today` などを日付に展開しない
  - 目的: `status` を `string` と宣言していても `status=today` が当日の日付に展開され、`status: today` のノートが結果から漏れる。
  - 完了条件: `string` 宣言のキーで `today` が文字列として一致するテストが通る。`date` 型と未宣言のキーは今どおり展開する。
  - 手がかり: `where_parse.go:184` がキーの型を読む前に右辺を相対日付と判定する。

- [x] head・snippet で、表示範囲の外の長い行のせいで query 全体を失敗させない
  - 目的: 冒頭に短いリンク行、後ろに 65,536 バイトを超える行（base64 の画像、長い JSON など）があるノートからも、プレビュー付きで関係の結果を得られるようにする。
  - 完了条件: 表示に要る行まで読んだら読み取りをやめる。範囲内の行が改行を除いて 65,536 バイトを超える場合は、`[line omitted]` の 1 行を返す。この扱いを CLI の help と README に書く。

- [x] 外部の保存との競合をどこまで検出するかを、利用者向けの文書に書く
  - 目的: mdhop の書き換え中に、照合の直後にエディタや同期ツールが保存すると、上書き・巻き戻しの食い違い・古い本文での索引登録などが成功の報告のまま起きる（move・set・init-meta --write・simplify・migrate・template の dry-run・ディレクトリ delete）。今の保証は書き込み・巻き戻し・コミットの直前の再読だけで、その後の窓は検出できない。この限界は `.agents/skills/verify-formal-mutation-interruption/SKILL.md:67` にしか書かれておらず、README・ADR 0039・CHANGELOG には書かれていない。要件（docs/requirements.md:45）は build についてだけ書いている。
  - 完了条件: README（英日）と ADR 0039 に、書き換えでは各書き込みの直前に再読して照合し、その後に入った外部の保存は検出しないことが書かれている。挙動は変えない。

- [x] status・snippet・位置で、同じ秒の編集を見落とさないようにする
  - 目的: 索引と同じ秒に行のリンクを書き換えると、query の snippet に別のリンクが backlink の根拠として出て、成功する。status の `modified` にもその編集が出ない。`--include-location` は同じ秒の編集でも位置を返す。build はナノ秒の mtime とサイズで変更を検出するのに、status・snippet・位置は秒単位の mtime で比べるため、これらだけが古い結果を返す。Agent Skill は status と位置を鮮度の判断に使うよう案内している。
  - 完了条件: 索引と同じ秒に書き換えたノートを、status が `modified` として出し、snippet と位置が古い結果を返さないテストが通る。索引の再 build が要るなら版の注記に書く。要件（docs/requirements.md:34 の「秒単位の更新時刻が一致」）を新しい判定に合わせる。
  - 結果: build と索引を更新する操作がノート・asset の索引行にナノ秒 mtime とサイズを保持する。status・head・snippet・本文位置は同じ値で鮮度を判定する。旧索引は通常の `mdhop build` で再生成する。

- [x] meta-check・meta-validate・diagnose が、報告があっても終了コード 0 を返すことを help と README に書く
  - 目的: 壊れた参照などを報告しても終了コードは 0 で、それを決めた記録も説明もない。CI やスクリプト、エージェントが終了コードで成否を判断すると誤る。
  - 完了条件: 3コマンドの help と README（英日）に、報告の有無にかかわらず終了コードは 0 で、件数は出力で判断することが書かれている。挙動は変えない。

- [x] update で、登録済みの asset を受け付ける
  - 目的: build で登録した image.png を差し替えて `update --file image.png` を実行すると、`file not registered: image.png` で失敗し、status に modified が残る。update --help は「登録済みのファイル」と書いており、asset も対象に読める。asset の中身はリンクの解釈に影響しないので、update では mtime などを更新すれば足りる。
  - 完了条件: 登録済み asset を update すると成功し、status の modified が消えるテストが通る。
  - 手がかり: `update.go:67` がノード用の pathToID だけを見る。ADR 0011 は登録を build に限るとし、add・update は既存の asset を解決に使うと書く。

- [x] init-meta --write で、設定ファイルが symlink なら書き込みを拒否する
  - 目的: Vault の `mdhop.toml` が共有の TOML を指す symlink のとき、`init-meta --preset --write` は成功を報告するが、共有先には型宣言が入らず、symlink が通常ファイルに置き換わる。以後、その Vault は共有設定の変更を受け取らない。
  - 完了条件: 設定ファイルが symlink のとき、ファイルを変えずにエラーになり、参照先を直接指定するよう案内するテストが通る。help に書く。
  - 結果: 設定を読み込む前に symlink を拒否し、`--config` で参照先を直接指定するよう案内する。既定・明示の両経路で symlink と参照先の内容を保持する回帰テストを追加した。

- [x] Codex の整形フックが Codex の編集で動き、別の clone・worktree でも動くようにする
  - 目的: 従来のフックは元の checkout の絶対パスを使い、`apply_patch` のイベントに含まれない `tool_input.file_path` を参照していた。別の clone や worktree では、その checkout のスクリプトを使って編集した Go ファイルを整形する。
  - 完了条件: Codex で Go ファイルを編集すると goimports が走ることを、実際の Codex セッションで確かめる。フックのパスが checkout に依存しない。
  - 手がかり: Koecho の `.codex/hooks.json` と `.codex/hooks/swift-format.sh` は、matcher を `^apply_patch$` にし、`git rev-parse --show-toplevel` でルートを求め、`apply_patch` の結果から編集したファイルを取り出して Claude 用の整形スクリプトに渡している。
  - 結果: `apply_patch` の成功応答から追加・更新された Go ファイルを取り出し、編集時の cwd と現在の checkout を使って整形する。別の一時 checkout の Codex セッションで、編集後に `import "fmt"` が追加されたことを確認した。

- [x] template move の dry-run が、実行では拒否する行き先を表示するかを今のコードで確かめる
  - 目的: 採用されなかった開発途中の版では、大文字小文字を区別しない APFS 上で、まだ存在しない作業記録の一時名の別綴りを行き先にすると、dry-run が終了コード 0 で行き先を表示し、実行は書き込み前に「選択した索引資源を変更できない」で拒否した。この例を現行版で確かめる。
  - 完了条件: 現行バイナリで指定例の dry-run と実行の出力を並べて記録する。再現すれば、dry-run が実行と同じ拒否を返すようにするタスクを起票する（優先度は低め）。再現しなければこのタスクを閉じる。
  - 検証: `e087cd2` からビルドしたバイナリを、大文字小文字を区別しない APFS 上の一時 vault の直下で実行した。`Dry.md` だけを置いて `mdhop build --db index.sqlite` で同じディレクトリに索引を作り、行き先が存在しない状態で `mdhop move --db index.sqlite --from Dry.md --to-template 'INDEX.SQLITE.MUTATION.JSON.TMP-{basename}'` を `--dry-run` 付き、次にフラグなしで実行した。

    | 操作 | 終了コード | stdout（上から順に 2 行） | stderr |
    | --- | --- | --- | --- |
    | dry-run | 0 | `from: Dry.md`<br>`to: INDEX.SQLITE.MUTATION.JSON.TMP-Dry.md` | 空 |
    | 実行 | 0 | `from: Dry.md`<br>`to: INDEX.SQLITE.MUTATION.JSON.TMP-Dry.md` | 空 |

  - 結果: この例で不一致は再現しなかった。dry-run の前後でノートと索引は変わらず、実行後は元のパスが消え、ノートと索引の登録パスが行き先に移った。

- [x] 全体レビューで見つかった小さな不具合・記述の誤りをまとめて直す
  - 目的: どれも直し方が一通りで、問題が起きる場面の外では挙動が変わらないことを、直す場所のコードを読んで確かめてある（2026-12-02）。1件ずつ起票するほどではないのでまとめる。
  - 完了条件: 次をすべて直し、挙動を変えるものには回帰テストを足す。
    - diagnose のアンカー診断で、宛先の祖先ディレクトリが通常ファイルに置き換わっていると（ENOTDIR）全体が失敗する。存在しない場合と同じく、壊れたアンカーとして数える（`diagnose.go:225`。`mentions.go:328` と `query_location.go:155` にも同じ判定がある）。
    - cache-list が容量を測る間に build の一時 DB が消えると、一覧全体が失敗しうる。消えた項目は数えない（`cache_disk_usage_nonwindows.go`）。
    - repair が、リンクの文字が NFD で実在ノートが NFC のとき、一意の候補を見落とす。照合キーを NFC にする（`repair.go:104`）。
    - template move の日付の部分指定（year・month・day）の誤記が、ノートにその属性がないと fallback で通る。属性の有無に関係なく拒否する（`move_template.go`）。
    - number 型が `+-5` を `-5` として受け付ける。符号は先頭の1文字だけ受け付ける（`meta.go`）。
    - タブで区切った ATX 見出し（`#` の後がタブ）を、アンカー診断が見出しと認めない。段落の判定と CommonMark はすでに見出しとして扱う（`heading.go:36`）。
    - `resolve --help` が、返ることのない `url` 型を挙げている（`cmd/mdhop/resolve.go:48`）。
    - `mentions --help` の冒頭が、outgoing だけを指定しても全ノートの本文を読むと書いている。incoming に限る文にする（`cmd/mdhop/mentions.go:13`）。
    - `specs/*/check.sh` が、相対パスの TMPDIR で TLC の検査を起動できない。jar と同じ形で絶対パスにする。
    - `move_rewrite.go:317` のコメントが、削除済みの関数を前提にしている。今の条件の説明に直す。
    - `.cursor/rules/subagent-routing.mdc` が、もうない原則ファイルを読むよう指示している。正本（dotfiles）からの写しが古いので、canon-sync で取り込み直す。

### 構造の整理

v0.27.0 の後に着手する。各タスクの前提（突き合わせの fuzz、`--db` の別の綴りの修正、set のコメントの修正）は v0.26.0 で済んでいる。この見出しの中のタスクどうしに順序の制約はない。ただし「形式モデルの検査が、モデルに入った不具合を捉えるようにする」は「mutation の実行順を1つの実行機構にまとめる」より前にやる。

- [ ] 本文の解析結果に出現位置を持たせ、各機能の組み直しをなくす
  - 目的: 本文の解析手順が parse・rewrite・query_location・convert・mentions の5か所に複製され、照合キーも2種類ある。構文の修正を1か所に入れても残りで漏れ、位置が黙って省かれたり書き換えがずれたりする。直近200 commit のうち20件が、構文の修正で5要素以上を同時に変えていた。
  - 完了条件: parse が段落の offset と開始・終了位置付きの出現を返し、query_location、rewrite の対象判定、convert の self-link 判定がそれを使う。複製した解析手順と2種類目の照合キーがなくなる。索引の再 build が要るかを確かめ、要るなら版の注記に書く。parse・位置・convert の fuzz と move-body fuzz が通る。
  - 完了条件（2026-12-02 の全体レビューで追加）: 引用（`> ~~~`）やリスト項目（`- ~~~text`）の中のコードフェンスをフェンスとして扱い、中のリンク・タグが索引に入らず、move や `convert --to markdown` で書き換わらない。リストの例で閉じ行の後ろの `[[Next]]` が索引から落ちない。これらを回帰テストにする。
  - 手がかり: `parse.go`、`rewrite.go` の `bodyRewriteKey`、`query_location.go` の `locationMatch`、`convert.go`、`mentions.go`。DB の行から作る rewriteEntry（`disambiguate.go`、`move_rewrite.go`）は linkOccur から作れないので対象外。`move_link.go` には既に constructor がある。

- [ ] 形式モデルの検査が、モデルに入った不具合を捉えるようにする
  - 目的: 2026-12-02 の全体レビューで、TLA+ モデルの一時コピーにわざと不具合を入れても、TLC の検査が通った。今のモデルの動きは正しいが、モデルを変えて同じ不具合が入っても検査が気づかない。「mutation の実行順を1つの実行機構にまとめる」は mutation 系の TLC 検査を安全網にしているので、先に穴を塞ぐ。
  - 完了条件: 次の各不具合を入れた一時コピーで検査が失敗し、元のモデルでは通る。
    - 先行コマンドの中断通知を、回復 build の通知として数える（共有の `noticedBy`）。回復 build が警告なしに公開する経路を見逃す。
    - 回復の失敗・再中断の後に、次の書き手が中断を通知して副作用の前に止まるかを確かめる遷移がない。
    - 回復 build が公開に失敗したときに作業記録を消す。
    - 前進側の書き込み中断が到達不能になる（今は巻き戻し側の反例で到達確認が成功してしまう）。
    - 無変更の build がロックを解放しない。
  - 手がかり: `specs/concurrent-index/ConcurrentIndex.tla:103, 223, 229`、`specs/mutation-interruption/MutationInterruption.tla:324, 410`。

- [ ] mutation の実行順を1つの実行機構にまとめる
  - 目的: 検証・書き込み・巻き戻し・索引コミットの実行順が add・disambiguate・move_dir に複製され、移動するノートは move_apply の別系統で処理される。検証の段を足すたびに各所へ手で入れることになり、入れ漏れた操作だけ書き換えの安全性が落ちる。writer の入口も3つあり、どれも resolve・lock・記録の読み取りを自分で行う。`dabce48`・`13b1ddc`・`10719c3` は同じ段を複数箇所へ入れた。
  - 完了条件: 各 mutation は計画（Plan）を作るだけにし、実行順は共通の実行機構が持つ。writer の入口は方針を引数に取る1関数になる。mutation 系の TLC 検査と400 seed の検査、増分 build のテストが通る。書き換えで索引を確定した直後（作業記録を消す前）と、build で索引を置き換えた直後（作業記録を消す前）に強制終了するテストがあり、次の書き換えコマンドが中断を通知して止まり、次の build が作業記録を消すことを確かめる（2026-12-01 のモデル確認で追加）。
  - 手がかり: `add.go`、`disambiguate.go`、`move_dir.go`、`move_apply.go`、`BeginIndexMutation`。
  - 一緒に扱う（2026-12-02 の全体レビュー）: `set` が既存ファイルを切り詰めた後の書き込みで失敗すると（ディスクフルなど）、途中までのノートが残り、巻き戻しも build も元に戻せない（`set.go:116`）。共通の実行機構で、書き込みに失敗しても原本が残ることをテストで確かめる。この機構で扱えないと分かった場合は、`set` の書き込みを一時ファイルへの書き込みと rename にする対処を別に行う。

- [ ] 論理パスとディスク上の綴りを別の型にする
  - 目的: NFC に正規化した論理パスを os 操作に渡す、またはその逆の誤りが繰り返し入る（11 commit、2026-11-29 に4件）。CI の Unicode 回帰は既知のテスト名を並べただけで、新しい箇所の漏れを検出できない。
  - 完了条件: 論理パスとディスクの綴りを別の named type にし、os 操作はディスクの型だけを受ける wrapper を通す。論理パスを os 操作に渡すとコンパイルが通らない。macOS と Ubuntu の CI が通る。
  - 手がかり: 先に「索引を使わない走査で、別の綴りの `--db` を書き換え対象から除く」を直す。ADR 0039。
  - 回帰例（2026-12-02 の全体レビュー）: 次をテストにし、型の分離で一緒に直す。
    - 大文字小文字を区別しないボリュームで、入力の綴りのまま文字列で比べて保護をすり抜ける。`XDG_CACHE_HOME` を旧 `.mdhop` の別の綴りにして移行すると、新旧の索引と `origin.json` が消える（`migrate.go:57`）。同じ Vault を別の綴りで指定すると既定 DB とロックが分かれる（`locations.go:53`）。実名が `MDHOP.yaml` の旧設定を移行で消しても新索引に asset として残る（`migrate.go:128`）。
    - 小文字化と NFC 正規化の順序が場所ごとに違う（`query_filter.go:70`、`build_incremental.go:188, 371`、`update.go:106`、`resolve_maps.go:63`）。タグ `#J̌` で `--hide-tag` などが一致しない。未解決の `[[d/J̌]]` に `d/J̌.md` を足しても増分 build で解決しない。大小文字と NFC/NFD が混在すると、片方を消した増分 build でリンクが消えたノードを指したまま。大文字小文字を区別する FS で `docs/A.md` と `docs/a.md` があると、明示パスが同じノートを指す。照合キーを作る関数を1つにし、増分と全量の結果が一致することを確かめる。
    - 索引を使わない走査（convert・repair・simplify）が、Vault 内に明示した DB を添付の候補に入れ、添付へのリンクを壊す（`convert.go:33` の `collectAssetFiles(vaultPath, nil)`）。上の `--db` の除外と同じ箇所を触る。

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
  - 回帰例（2026-12-02 の全体レビュー）: `set` は次の2つで YAML を壊す。全キーが2スペース字下げの frontmatter（キーを行頭に書く）と、`---` の間が `null` だけの frontmatter（`null` の直後にキーを足し、`created: true` を返すが索引に値がない）。まとめる作業の書き込み後の検査で、この2つが拒否されることを確かめる。
  - 未決: まとめないと決めた場合、この2つを防ぐ手当てを別に入れるか。

### 性能

「mutation の実行順を1つの実行機構にまとめる」の後に着手する。

- [ ] add・move・索引を使わない走査で、同じディレクトリのノートが多いときに親ディレクトリを読み直さない
  - 目的: 同じディレクトリに数千件のノートがあると、1件だけの `add`、数千件の一括 `move`（テンプレート move を含む）、範囲を絞らない `convert`・`repair`・`simplify`・`disambiguate --scan` が、ノート数の二乗で遅くなる。2,000件が同居するとき、1件の `add` に数秒かかった。`add` と `move` は索引の書き手ロックを持ったまま列挙するので、同じ索引への他の書き込みもその間待つ。
  - 完了条件: これらの経路で親の列挙回数がノート数に比例するテストが通る。既存の衝突検査と Unicode の回帰テストが通る。
  - 未決: 自分の rename・作成のたびにキャッシュをどこで更新・破棄するか。調べた結果、書き込み側にキャッシュを入れると別の綴りの衝突検査をすり抜けるなどの問題が見つかった場合は、このタスクをやめ、diagnose 側の対処（v0.27.1）だけにするかを決める。
  - 手がかり: パス解決の `existingPath`／`componentNames`（`util.go:64`, `:101`）を操作中のキャッシュなしで呼び、呼ぶたびに親を `os.ReadDir` する。書き込み側は毎回読み直す前提にしている（`util.go:57` のコメント）。

### 優先度低

困ってはいないが、残しておく。急がない。

- [ ] 書き込み側の「索引より新しいか」の判定を、読み取り側と同じ基準にそろえる
  - 目的: status・snippet・位置の判定は秒未満の mtime とサイズで比べるが、move・set・リンク書き換えは秒単位の mtime で比べる。build した秒の中でノートを編集してから move すると、move は読み直さずに索引を更新し、`search --fields lines` が次の build まで古い行数を返す。status もこのずれを報告しない。v0.27.1 より前から起きている。
  - 完了条件: 上の手順で、move・set の後の索引が編集後の本文と一致するか、編集を検出して拒否するテストが通る。判定の基準が読み取り側と書き込み側で一つになっている。
  - 未決: 同じ秒の編集で足したリンクも索引に入らないかを確かめる（未確認）。
  - 手がかり: 書き込み側は `move_load.go:259`、`rewrite.go:94`、`set.go:86`。読み取り側は `signatureOf`（`db.go:177`）。再現手順は v0.27.1-19 の Change で確かめた。

- [ ] 本文を読む間に索引の読み取りトランザクションを持ち続けないようにする
  - 目的: `diagnose --fields anchors`、`inspect --include-head`、`search --include-head 1` は本文を読む間も索引の読み取りトランザクションを持つ。その間に同じ索引へ別ノートの `update` を実行すると、コミットを待ち、5 秒を超えると `SQLITE_BUSY`（終了コード 1）で失敗する。再実行すれば済む。
  - 完了条件: 本文の読み取り中に `update` がコミットできるテストが通る。
  - 未決: 大きな実 Vault で、待ちが 5 秒を超えるほどの時間がかかるか。超えないなら見送るか。
  - 手がかり: `diagnose.go:276`、`search.go:305`。

- [ ] meta-check で、ブロックスカラー内の `[[...]]` を未解決の wikilink として報告しない
  - 目的: `related: |-` の中身が `[[Missing]]` の1行で該当ノートがないと、`meta-check --key related --kind auto`（または `wikilink`）が `not_found` を出す。ADR 0023 はブロックスカラー内のリンク表記を対象外としている。
  - 完了条件: 上の例で報告が出ないテストが通る。または、既知の制限として help・README に書く。
  - 未決: 索引を変えて直すか、既知の制限として書くか。
  - 手がかり: `meta_check.go:158`。索引には復号した値だけが入り、引用符付きの値と区別できない。

- [ ] meta-validate で、宣言した型に合わないマッピング・深い配列の値を報告する
  - 目的: `meta.types.priority = 'number'` で、ノートに `priority: {estimate: 3}` があっても違反を出さない。深さ2以上の配列の要素も検査しない。
  - 完了条件: 上の例が違反として報告されるテストが通る。または、既知の制限として help・README に書く。
  - 未決: 索引を変えて直すか、既知の制限として書くか。「meta-check で、ブロックスカラー内の…」と同じく索引に情報を足す話なので、一緒に決める。
  - 手がかり: `meta_validate.go:190`。マッピング値と深い配列の要素は meta 行にならない。

