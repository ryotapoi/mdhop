# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### 全体レビュー（2026-12-06）の指摘

リポジトリ全体のレビュー（要素ごとの調査と、指摘ごとの検証・実現性の確認）で見つけた、確認済みの問題。

- [ ] 整数フラグを十進数として読む
  - 目的: `resolve --line 010` が 10 行目のリンクを選び、`--line 08` が 8 行目を選ぶ。現在は先頭が 0 の値を八進数として読むため、別の行のリンクを黙って選ぶか、エラーになる。
  - 完了条件: `--line 010`・`--line 08`・`--line 10` がいずれも十進の行番号として扱われるテストが通る。他の整数フラグ（`--limit`・`--offset`・`--include-head` など）も十進として読まれる。
  - 未決: `0x10` のような十六進表記を、エラーにするか十進の解析失敗として扱うか（どちらもエラーで良いか）。全整数フラグを一括で変えるか、`--line` だけにするか。
  - 手がかり: `cmd/mdhop/resolve.go:75`、`cmd/mdhop/flag.go` の `parseFlags`。整数フラグは `cmd/mdhop/` で `fs.Int(` を検索すると 11 個。

- [ ] 4 空白以上で字下げしたフェンス記号でコードフェンスを開かない
  - 目的: 本文に「4 空白 + `~~~`」の行があり、後ろに閉じの `~~~` がないノートでも、その後のリンク・タグが索引・検索・move の書き換えの対象に残る。現在はそこから EOF までをコードフェンスの中とみなし、リンクを黙って落とす。
  - 完了条件: 上の例で後続の `[[Target]]` が索引されるテストが通る。3 空白以下で字下げした有効なフェンスの中のリンクは、引き続き無視される。リスト・引用の中のフェンス（既存の `container_fence_test.go` の例を含む）の結果が変わらない。
  - 未決: 4 空白以上で字下げしたフェンス記号の行そのものを、普通の段落の文字として扱ってよいか（mdhop は字下げコードブロックを扱っていない）。索引の解釈 version を上げるか。
  - 手がかり: `internal/core/parse_block.go` の `startFence`（`processLine` 内）と `blockIndent`。ADR 0055 の解釈 version の扱い。

- [ ] init-meta が読み込めない TOML を書かないようにする
  - 目的: frontmatter の値に CR などの制御文字が含まれていても、`init-meta --scan --write` が書いた設定ファイルを、その後の `build` などが読み込める。現在は候補値をそのままコメントに出すため、成功と報告した後に設定ファイルが TOML として壊れる。
  - 完了条件: `label: "a\rb"` を含むノートで `init-meta --scan --write` を実行した後、`build` が成功するテストが通る。標準出力に出す場合も、出力が TOML として読み込める。通常の値のコメントの表示は変わらない、または読みやすさを保つ。
  - 未決: 候補値の表示を `formatSamples` と同じ引用形式に揃えるか、制御文字だけをエスケープするか。書き込み前の再読込検査も入れるか（入れると他の原因の破損も防げる）。
  - 手がかり: `internal/core/init_meta_toml.go` の `buildTypeComment`（`im.UniqueValues` の連結）と `formatSamples`、`generateMetaTOML`。書き込みは `cmd/mdhop/init_meta.go`。

- [ ] 直接書き換えの後に出す索引再構築の案内を、選んだ Vault・索引・設定に合わせる
  - 目的: 次のコマンドで実際に変更があったとき、利用者が同じ Vault・索引・設定を対象に build し直せるよう、stderr に案内を出す。対象は convert、repair、simplify、disambiguate `--scan`。
  - 完了条件:
    - `--vault`・`--db`・`--config` を明示して書き換えた後の案内から、同じ対象で build し直す方法が分かる。
    - disambiguate `--scan` で実際に書き換えたときも、同じ案内が出る。
    - dry-run の場合と、書き換えが 0 件の場合は、案内が出ない。
    - stdout の JSON は単独で parse できる。
  - 未決:
    - 指定した値をそのまま入れたコマンド例を示すか。それとも既存の案内と同じく「同じ Vault と索引で」と文で伝えるか。値を入れる場合は、shell のための quote をどう扱うか。
  - 手がかり: cmd/mdhop/format.go の `buildIndexHint`、convert.go・repair.go・simplify.go・disambiguate.go の出力の後ろ、main.go の既存の文言

- [ ] init-meta の出力コメントで、既存の型宣言と推定・preset の由来を区別する
  - 目的: `init-meta --scan` や `--preset` の出力で、設定に既にあった型には、推定や preset の根拠を付けない。根拠は、実際に推定や preset から採用した型にだけ付ける。
  - 完了条件:
    - 既存の宣言が date で、スキャンでは number が最もよく一致するキーに、`inferred: date` とその件数が表示されない。
    - preset を指定していない実行では、既存のキーに `preset` と表示されない。
    - 推定から新たに追加したキーと preset から追加したキーには、今と同じ根拠が表示される。
    - `--no-comment` の出力と、型の値そのものは変わらない。
  - 未決:
    - 既存の宣言には、「既存」と分かるコメントを付けるか、何も付けないか。
    - 既存の宣言とスキャン結果が食い違うとき、それを知らせるか。
  - 手がかり: internal/core/init_meta_toml.go の `buildTypeComment`・`generateMetaTOML`、internal/core/init_meta.go の `mergeMetaConfig`（skipped を返している）

- [ ] meta-validate の空の `--require` をエラーにする
  - 目的: `--require ''` のように空のキーを渡したとき、設定のプロファイルを黙って置き換えて検査を通すのではなく、入力エラーで止める。
  - 完了条件:
    - `meta-validate --require ''` が、空のキーを示すエラーで失敗する。違反の一覧は出ない。
    - 空でないキーを指定した場合の上書きと、指定しない場合に設定のプロファイルを使う動作は、今と同じ。
  - 未決:
    - 空白だけのキーも拒否するか。設定ファイル側の規則と揃える。
  - 手がかり: cmd/mdhop/meta_validate.go、internal/core/meta_validate.go、internal/core/config.go の profiles の検証

- [ ] Markdown の宛先の文字参照の復号で、同じ区間を繰り返し走査しない（結果を変えない高速化）
  - 目的: セミコロンを含まずアンパサンドを多数含む長い Markdown の宛先でも、復号にかかる時間を宛先の長さに比例させる。
  - 完了条件:
    - 既存の文字参照の復号結果（名前付き・10 進・16 進、長さの上限ちょうど・上限超え、セミコロンなし）が、今と同じ。
    - セミコロンのないアンパサンドの列の長さを 2 倍にしたとき、復号の時間がおおむね 2 倍に収まる。ベンチマークかテストで確認する。
  - 未決: なし
  - 手がかり: internal/core/markdown_destination.go の `markdownEntity`・`decodeMarkdownLexical`

- [ ] convert で、wikilink にすると表示が変わる Markdown リンクを変換しない
  - 目的: `convert --to wikilink` が、表示文字を保てない Markdown リンク（例: `[See [label]](Target.md)`）を書き換えずに残す。表示を保てるリンクだけを wikilink にする。
  - 完了条件:
    - `[See [label]](Target.md)` は変換されず、元の表記のまま残る。
    - 通常のラベル、ラベルの途中に角括弧を含むリンク、表の中のリンク、自ノートの見出しへのリンクは、今と同じに変換される。変換後の表示と宛先が元と一致する。
  - 未決:
    - 変換しなかったリンクを、出力の skipped などで知らせるか。
  - 手がかり: internal/core/convert.go の `convertMarkdownToWikilink`・`wikilinkRepresentable`、internal/core/parse.go の `wikiLinkSpans`

- [ ] 移動しないノートのリンクを書き換えたとき、索引の行数も更新する
  - 目的: move などが移動しないノートのリンクを書き換えて索引を更新したとき、そのノートの行数を、保存した本文の行数と一致させる。
  - 完了条件:
    - build の後に、第三者のノートの末尾に外部で行を追加する。その後、そのノートが参照するファイルを move する。このとき、search が返すそのノートの行数が、ファイルの実際の行数と一致する。
    - そのあとで全量 build をしても、そのノートの行数は変わらない。
  - 未決: なし
  - 手がかり: internal/core/move_apply.go の `updateExternalRewriteIndex`、internal/core/shared_rewrite.go の同等の UPDATE

### 優先度低

困ってはいないが、残しておく。急がない。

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

- [ ] ノートの集合が変わらない増分 build で依存の再評価を省く
  - 優先度が低い理由: 損失は増分 build の余分な処理時間だけで、結果は正しい。
  - 目的: `Project.md` と `Project/Note.md` のように、フォルダと同名のノートがある Vault で、本文だけを編集して build したとき、既存リンクの依存の再評価が走らない。現在は、ファイル一覧の並び順の違いだけで、集合が同じでも毎回全リンクの依存を調べ直している。
  - 完了条件: 上の構成で本文だけを編集した増分 build で、依存の再評価が行われないことをテストで確かめられる。ノートや asset を追加・削除した増分 build の索引が、全量 build と同じになるテストが引き続き通る。
  - 未決: 実 Vault で、依存の再評価が増分 build の時間のどれだけを占めるか（直す前後で計測するか）。
  - 手がかり: `internal/core/build_incremental.go:484`（比較）、`statePaths`（並べ替えあり）、`internal/core/build.go` の `collectVaultFiles`（並べ替えなし）、`sortLogicalPaths`（`internal/core/util.go`）。

- [ ] 位置付き query で、選んだリンクだけ行・列を計算する
  - 優先度が低い理由: 長い 1 行に同じ宛先のリンクが大量に並ぶ入力でしか効かない。
  - 目的: 長い 1 行に同じ宛先へのリンクが N 件あるノートで `query --include-location` を実行したとき、位置の計算が O(N) で済む。現在は候補ごとに段落先頭から行・列を数え直すので O(N²) になる。
  - 完了条件: 同じ行に複数の候補がある場合と、マルチバイト文字を含む場合で、返る位置が変更前と同じであるテストが通る。候補数を増やしたとき、処理時間がほぼ線形に増えることを確かめる。
  - 未決: 直す前に、実際の生成ノートでの遅延を計測して必要性を確かめるか。
  - 手がかり: `internal/core/query_location.go` の `locate` と `bodyLocations.find`、`bodyParagraphSource.location`。

- [ ] ディレクトリ move の移動先 `/` を絶対パスとして拒否する
  - 優先度が低い理由: `--to /` の結果は正規の `--to .`（ルートへの移動）と同じで、実害が小さい。
  - 目的: `move --from sub/ --to /` が、他の絶対パス（`--to /abs/dir/`）と同じく「Vault 相対で指定する」旨のエラーになり、ファイル・索引を変更しない。現在は末尾の `/` を除いた結果が空になり、Vault ルートへの移動として実行される。
  - 完了条件: `--to /` がエラーになり、ファイルと索引が変わらないテストが通る。`--to .` と `--to ./` による Vault ルートへの移動、通常の相対パスへの移動は従来どおり動く。
  - 未決: `/` を「Vault ルート」の別名として正式に受け付ける選択肢もある。拒否と受け付けのどちらにするか。
  - 手がかり: `cmd/mdhop/move.go` のディレクトリ移動の分岐（`strings.TrimSuffix(*to, "/")`）、`internal/core/move_load.go` の `validateMoveDirOptions`。

- [ ] ディレクトリ delete の後片付けで、削除済みの登録 asset を再び消さない
  - 優先度が低い理由: 削除を指示したディレクトリ内の同じパスに、短い時間差でファイルが現れた場合に限る。
  - 目的: `delete --rm` でディレクトリを削除するとき、登録済み asset のパスを削除するのは一度だけになる。現在は登録済み asset をコミット前に消した後、コミット後の掃除でも同じパスを消すので、その間に同期などで同じ名前のファイルが作られると、それも黙って消える。
  - 完了条件: 登録済み asset を含むディレクトリの `delete --rm` で、コミット後の掃除が登録済み asset のパスを対象にしないことをテストで確かめられる。未登録の asset の掃除と、空になったディレクトリの削除は従来どおり動く。
  - 未決: 同期で現れたファイルのせいでディレクトリが空にならない場合、従来どおりディレクトリの削除をエラーとして報告すればよいか。
  - 手がかり: `internal/core/delete.go` の `planDeletedDirectoryCleanup` と `directoryDeleteCleanup.remove`、`plan.removals` の作成箇所。

- [ ] search の負の `--include-head` をエラーにする
  - 優先度が低い理由: 誤入力を黙って無視するだけで、害が小さい。
  - 目的: `search --include-head -1` が、`--limit -1` などと同じく入力エラーになる。現在は負数を黙って無視し、本文もエラーも返さない。`query` と `inspect` はすでにエラーにしている。
  - 完了条件: `--include-head -1` を単独で、また `--count` と併用して指定するとエラーになるテストが通る。`--include-head 0` と正数の挙動は変わらない。
  - 未決: なし（`0` を query・inspect と同じくエラーにするかは T10 と同じく互換性の問題があるので、扱わない）。
  - 手がかり: `internal/core/search.go` の `Search` 冒頭の負数検査、`cmd/mdhop/search.go`。

- [ ] strict の simplify で、名前が `.md` で終わるノートへの wikilink の参照先を保つ
  - 優先度が低い理由: `.md.md` で終わるノート名に限られる。
  - 目的: strict の Vault に `docs/N.md.md` と `other/N.md` があるとき、`docs/N.md.md` を指す wikilink を simplify しても、短縮後のリンクが引き続き `docs/N.md.md` を指す。現在は `[[N.md]]` に短縮され、`other/N.md` を指すように変わる。
  - 完了条件: 上の例で、短縮後のリンクを解決すると `docs/N.md.md` になる（または短縮しない）テストが通る。通常のノートの短縮結果は変わらない。
  - 未決: move など、strict の他の書き換えにも同じ表記の問題があるか。あれば同じ作業で直すか、別の作業にするか。
  - 手がかり: `internal/core/simplify.go` の短縮処理（nearest の分岐だけが `wikilinkTargetSpelling` を使う）、`internal/core/scan_rewrite.go` の `wikilinkTargetSpelling`、`internal/core/rewrite.go` の `buildRewritePath` と `rewriteRawLink`。

- [ ] set で `<<` キーを引用して書き、YAML の merge 指示に変えない
  - 優先度が低い理由: `<<` というキーは実質使われない。
  - 目的: `"<<": draft` を持つノートで `set --key '<<' --value done` を実行した後も、`<<` が普通の文字列キーとして残り、一般的な YAML ライブラリで frontmatter を読み込める。現在は引用のない `<<:` が書かれ、YAML の merge 指示として解釈される。
  - 完了条件: 上の例で、書き込み後の frontmatter の `<<` キーが文字列キーとして読まれるテストが通る。`<<` キーがないノートに追加する場合も同じ。他のキーの書き方は変わらない。
  - 未決: 引用で直すか、書き込み後の検証でキーの型（タグ）も照合して拒否するか、両方か。
  - 手がかり: `internal/core/set.go` の `formatSetYAMLLines`・`needsSetYAMLQuotes`、`validateSetFrontmatter` のキー照合（`name.Kind == yaml.ScalarNode && name.Value == key` の付近）。

- [ ] 変更のない差分 build での retargeted 比較を省く（結果を変えない高速化）
  - 優先度が低い理由: 結果は変わらない高速化で、効果は未計測。`--include-retargeted` を使うときに限られる。
  - 目的: 索引がすでに最新のとき、`build --include-retargeted` を繰り返しても、旧索引のリンクを全件読み込まない。出力は今と同じに保つ。
  - 完了条件:
    - 索引が最新の状態で `build --include-retargeted` を実行したとき、比較可能であることと、retargeted が空であることを、今と同じ形で出力する。
    - そのとき旧索引のリンクを全件読み込む処理が走らない。テストか計測で確認する。
    - 変更がある場合、全量 build の場合、旧索引と比較できない場合（版違い・schema 不一致・索引なし）の出力は今と同じ。
  - 未決:
    - 着手前に、大きな Vault で省ける時間を計測するか。効果が誤差なら取りやめるか。
  - 手がかり: internal/core/build_incremental.go の変更なし分岐、internal/core/build_retargeted.go の `populateBuildComparison`・`loadBuildBasenameLinks`、build_retargeted_test.go

- [ ] resolve の fallback での edge の有無の確認を、件数の数え上げから存在の判定に替える（結果を変えない高速化）
  - 優先度が低い理由: 数える対象は同じ起点と宛先の組に限られ、効果はほぼない。
  - 目的: resolve の fallback で、同じ起点・宛先・fragment の出現が多数あっても、最初の 1 件で判定を終える。
  - 完了条件:
    - 一致する出現が 0 件・1 件・複数件のいずれでも、resolve の結果は今と同じ。
    - 判定に使う SQL が、一致する行を全件数えない。
  - 未決: なし
  - 手がかり: internal/core/resolve.go の `edgeExists`

- [ ] 書き換えの確定後に結果を出力できなかったとき、変更が適用済みであることを伝える
  - 優先度が低い理由: 発生がまれ。
  - 目的: ノートと索引の変更が確定した後に stdout への書き込みに失敗したとき、利用者や agent が「操作は適用済み」だと判別できる。
  - 完了条件:
    - set・move・add・delete・update など、書き換えを行うコマンドで、確定後に stdout へ書けないとき、変更が適用済みであることが stderr か終了コードから分かる。
    - 確定前の失敗には、その表示が付かない。
    - そのときのノートと索引は、変更を確定した状態のまま。
  - 未決:
    - 区別をメッセージだけで伝えるか、専用の終了コードを足すか。
    - stdout が閉じたパイプ（broken pipe）の場合も対象にするか。対象にするなら、参照系コマンドで `| head` などを使ったときの振る舞いをどうするか。
    - build・migrate・`init-meta --write` も対象にするか。
  - 手がかり: cmd/mdhop/main.go のエラー処理と終了コード、各コマンドの core 呼び出し後の出力処理（例: cmd/mdhop/set.go、move.go）

- [ ] 既存の索引を開く操作で、索引がないときに空の DB を作らない
  - 優先度が低い理由: 競合の時間幅がごく短い。
  - 目的: status・query などが既存の索引を開く途中で索引のファイルが消えても、空の DB を作らずに「索引がない」エラーで止まる。
  - 完了条件:
    - 存在を確認した直後に索引のファイルを消して開く操作を行っても、そのパスにファイルが作られない。エラーは、索引がないときの既存のエラーと同じ種類になる。
    - 既存の索引を読み書きする操作、build による新規作成と置き換えは、今と同じに動く。
  - 未決:
    - 後続の build が空の DB を strict の旧形式として扱う動作を、ここで確かめるか。確かめた結果、別のタスクにするか。
  - 手がかり: internal/core/db.go の `openExistingIndexWithAccess`・`indexSQLiteURI`・`requireExistingIndex`

- [ ] ディレクトリを指す登録済みの asset の symlink を、delete で単独で指定して消せるようにする
  - 優先度が低い理由: 発生がまれで、ディレクトリを指す symlink を asset として登録すること自体の是非が先に残る。
  - 目的: ディレクトリを指す symlink が asset として登録されているとき、`delete --file <そのパス>`（末尾の `/` なし）で、その symlink と索引の登録を消せる。リンク先のディレクトリは残る。
  - 完了条件:
    - ディレクトリを指す登録済みの asset の symlink を `delete --rm --file` で指定すると、symlink が消え、索引からその asset がなくなる。リンク先のディレクトリと中身は残る。
    - 末尾に `/` を付けた指定と、通常のディレクトリの指定は、今と同じにディレクトリとして扱われる。
  - 未決:
    - ディレクトリを指す `.md` 以外の symlink を asset として登録すること自体を続けるか。続けない場合、このタスクは build 側の扱いの変更に置き換わる。
    - `--rm` なしの delete（索引からの除外だけ）でも同じ選び方にするか。
  - 手がかり: internal/core/delete.go の `isDeleteDirectoryArg`・`expandDeletePaths`・`deleteDiskPath`、internal/core/build_input_skips.go の `unavailableBuildSymlink`

- [ ] リンク先が消えた登録済みの .md symlink を、update で削除扱いにする
  - 優先度が低い理由: エラーで止まって気づけ、build で復旧できる。
  - 目的: 登録済みのノートが symlink で、そのリンク先だけがなくなったとき、`update --file <そのノート>` がエラーで止まらず、ディスクにない登録ファイルと同じく削除として扱う。
  - 完了条件:
    - リンク先が消えた登録済みの .md symlink を update すると成功する。そのノートが索引から消え、そこへのリンクは phantom か別の候補に解決し直される。
    - symlink 自体はディスクに残る。
    - 読み取り権限がないなど、リンク先が消えたこと以外のエラーは、今と同じく失敗する。
    - 正常なノートを複数まとめて update した場合の結果は、今と同じ。
  - 未決:
    - strict の索引でも削除扱いにするか。build の strict が壊れた symlink で止まることと揃えて、エラーのままにするか。
  - 手がかり: internal/core/update.go の missing の判定と `statUpdateAsset`、internal/core/util.go の `existingPath`、internal/core/build_input_skips.go の壊れた symlink の扱い

- [ ] 相対日付の式で、表現できない日付をエラーにする
  - 優先度が低い理由: 極端に大きな値を入力したときに限られる。
  - 目的: `set --date` と `search --where` の相対日付（`today+Nd` など）は、極端に大きい数を受け付ける。その結果、`today+9223372036854775807y` は 1 年前の日付を、`today+2635249153387078803w` は 5 日後の日付を、エラーを出さずに保存する。検索も、その別の日付で判定する。`today+100000000d` は 6 桁の年（`275817-08-19`）を保存する。
  - 完了条件: 上の 3 例が set と search の両方でエラーになる。通常の式（`today-90d`、`today+1y` など）の結果は変わらない。それをテストで確認する。
  - 未決: 受け付ける年の範囲を `YYYY-MM-DD` の 4 桁（0001〜9999）にするか。
  - 手がかり: `internal/core/date_expr.go` の相対日付の展開。呼び出し元は set の CLI と where の解析。

- [ ] 形式検証の回帰再生で、対象の 2 経路を実行しなかったら失敗させる
  - 優先度が低い理由: 対象のテストは通常の `go test` でも実行されるので、実害が小さい。
  - 目的: 形式検証の照合手順は、`line-shift` と `commit-after-save` の 2 つの Go サブテストを再生する。テストを改名・移動して名前が一致しなくなると、どちらも実行されないまま成功（終了コード 0）と扱われる。
  - 完了条件: 2 つのサブテストがどちらも pass したときだけ、スクリプトが終了コード 0 で終わる。片方の名前を変えた状態で実行すると、0 以外で終わる。
  - 未決: なし。
  - 手がかり: `specs/mutation-interruption/replay-current.sh`、`.agents/skills/verify-formal-mutation-interruption/SKILL.md` の実行の節。

- [ ] 表の中でも、`#` が 7 個以上の行を見出しとして扱わない
  - 優先度が低い理由: `#` が 7 個以上で始まる表の行に限られる。解析の修正は索引の解釈 version を上げるので、ほかの解析の修正と同じ版にまとめたい。
  - 目的: 表の本文行が `####### ` で始まると、その行で表が終わったと解釈される。その結果、エスケープした `\|` を含む wikilink の宛先や、インラインコードの範囲が変わりうる。表の外の見出し判定と、診断用の見出し抽出は、`#` が 6 個までの行だけを見出しとする。
  - 完了条件: `#` が 7 個以上で始まる行は、表を終わらせない。`#` が 1〜6 個の見出しは、今どおり表を終わらせる。どちらもテストで確認する。索引の解釈が変わる場合は、旧索引に再生成を求める。
  - 未決: 見出しの判定 3 か所のほかの差（`#` の後のタブを認めるか）も同時に揃えるか。解釈 version を上げる、ほかの解析の修正（例：字下げしたチルダのフェンス）と同じ版にまとめるか。
  - 手がかり: `internal/core/parse_table.go` の表の境界判定、`internal/core/parse_block.go` の `isATXHeading`、`internal/core/heading.go`。

- [ ] `--version` の出力に失敗したら、終了コード 1 で終える
  - 優先度が低い理由: 失敗時の終了コードだけの問題で、害が小さい。
  - 目的: `mdhop --version` は、stdout に書けなくても終了コード 0 で終わる。そのため、呼び出したスクリプトは、バージョン情報を得られていないのに成功と判断する。ほかのコマンドは、出力に失敗すると終了コード 1 で終わる。
  - 完了条件: stdout を閉じて `mdhop --version` を実行すると、0 以外の終了コードになる。通常の実行では、今の出力と終了コード 0 が変わらない。
  - 未決: `help` や usage の出力（stderr への書き込み）の失敗も同じように扱うか。
  - 手がかり: `cmd/mdhop/main.go` の `--version` の分岐と `printVersion`。

- [ ] 未知のフラグや不正なフラグ値のエラーを 1 回だけ表示する
  - 優先度が低い理由: エラーが 2 回表示されるだけで、害が小さい。
  - 目的: `mdhop build --unknown` などを実行すると、同じ原因が usage の前後に 2 回、違う書式で stderr に出る。
  - 完了条件: 未知のフラグと不正なフラグ値のエラーが、stderr に 1 回だけ出る。usage は今どおり出る。終了コードは今どおり 1。`--help` の出力と終了コードは変わらない。
  - 未決: エラーを usage の前に出すか、後（ほかのエラーと同じ `error: <command>: ...` の形）に出すか。
  - 手がかり: `cmd/mdhop/flag.go` の `parseFlags`、`cmd/mdhop/main.go` のエラーの表示。

- [ ] ディレクトリ単位の delete で、途中のディレクトリが先に消えていても空の親を片付ける
  - 優先度が低い理由: 影響は delete 後に空ディレクトリが残ることだけ。
  - 目的: 登録済みのノートが `a/b/Note.md` だけの状態で、先に `a/b` を手で消してから `delete --rm --file a/` を実行する。すると、索引は更新されるが、選んだ空のディレクトリ `a` が残る。
  - 完了条件: 上の例で `a` が消える。`a` の中に登録していないファイルがある場合は、`a` もそのファイルも残る。どちらもテストで確認する。
  - 未決: なし。
  - 手がかり: `internal/core/fs_cleanup.go` の空ディレクトリの片付け。

- [ ] off モードの disambiguate の挙動と README の記述を揃える
  - 優先度が低い理由: README と実際の挙動の食い違いだけで、害が小さい。
  - 目的: README は、off モードの `disambiguate` は無変更で完了すると書いている。実際には、名前に該当するノートがない場合や、候補が複数あって `--target` がない場合に、索引を使う経路でも `--scan` でもエラー（終了コード 1）になる。
  - 完了条件: off モードで、存在しない名前と曖昧な名前を指定したときの終了コードと出力が、README と CLI ヘルプの記述と一致する。それを、索引を使う経路と `--scan` の両方のテストで確認する。strict と nearest の挙動は変わらない。
  - 未決: コードを直して、off では常に無変更で完了させるか。README を直して、指定の検証は off でも行うと書くか。登録されていない `--file` の扱いも、同じ方針に揃えるか。
  - 手がかり: `internal/core/disambiguate.go` の off の判定（索引を使う経路と scan の経路）、`README.ja.md` の off の段落。

- [ ] set で、タグ付きの引用値の中の `#` をコメントと誤認しない
  - 優先度が低い理由: タグ付きの引用値とコメントが同時にある書き方に限られる。
  - 目的: `status: !!str "a # b" # note` のノートで `status` を `done` にすると、`status: done # b" # note` になる。旧値の後半がコメントに残り、元のコメントが変わる。
  - 完了条件: 上の例が `status: done # note` になる。タグのない引用値、タグ付きの値で引用しないもの、コメントのない行の結果は変わらない。どれもテストで確認する。
  - 未決: 単一行の値のほかに、リストを書き込むときのコメントの引き継ぎ（同じ判定を使う）も対象に含めるか。
  - 手がかり: `internal/core/set.go` の `yamlCommentStart` と `yamlCommentSuffix`。
