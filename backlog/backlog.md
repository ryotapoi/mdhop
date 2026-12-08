# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.29.2

リポジトリ全体のレビュー（要素ごとの調査と、指摘ごとの検証・実現性の確認）で見つけた、確認済みの問題。

- [x] 整数フラグを十進数として読む
  - 目的: `resolve --line 010` が 10 行目のリンクを選び、`--line 08` が 8 行目を選ぶ。修正前は先頭が 0 の値を八進数として読むため、別の行のリンクを黙って選ぶか、エラーになっていた。
  - 完了条件: `--line 010`・`--line 08`・`--line 10` がいずれも十進の行番号として扱われるテストが通る。他の整数フラグ（`--limit`・`--offset`・`--include-head` など）も十進として読まれる。
  - 決定: 全 11 件の整数フラグを `cmd/mdhop/flag.go` の `decimalIntFlag` で登録する。`0x10` などの非十進表記は入力エラーとする。

- [x] 4 空白以上で字下げしたフェンス記号でコードフェンスを開かない
  - 目的: 本文に「4 空白 + `~~~`」の行があり、後ろに閉じの `~~~` がないノートでも、その後のリンク・タグが索引・検索・move の書き換えの対象に残る。修正前はそこから EOF までをコードフェンスの中とみなし、リンクを黙って落とす。
  - 完了条件: 上の例で後続の `[[Target]]` が索引されるテストが通る。3 空白以下で字下げした有効なフェンスの中のリンクは、引き続き無視される。リスト・引用の中のフェンス（既存の `container_fence_test.go` の例を含む）の結果が変わらない。
  - 決定: 4 桁以上で字下げした開始記号は通常の本文として扱う。索引解釈 version を 22 に更新し、通常の build で保存済みのモードを引き継いで全量再生成する。
  - 手がかり: `internal/core/parse_block.go` の `processLine` と `listOpensFence`、および ADR 0057 の解釈 version の扱い。

- [x] init-meta が読み込めない TOML を書かないようにする
  - 目的: frontmatter の値に CR などの制御文字が含まれていても、`init-meta --scan --write` が書いた設定ファイルを、その後の `build` などが読み込める。修正前は候補値をそのままコメントに出すため、成功と報告した後に設定ファイルが TOML として壊れていた。
  - 完了条件: `label: "a\rb"` を含むノートで `init-meta --scan --write` を実行した後、`build` が成功するテストが通る。標準出力に出す場合も、出力が TOML として読み込める。通常の値のコメントの表示は変わらない、または読みやすさを保つ。
  - 決定: サンプル値と候補値を同じ形式で引用する。コメントの生成時に制御文字をエスケープすることで対応する。
  - 手がかり: `internal/core/init_meta_toml.go` の `buildTypeComment` と `formatQuotedValues`。回帰テストは `cmd/mdhop/init_meta_test.go` の `TestRunInitMeta_ScanWithControlCharacter`。

- [x] 直接書き換えの後に出す索引再構築の案内を、選んだ Vault・索引・設定に合わせる
  - 目的: 次のコマンドで実際に変更があったとき、利用者が同じ Vault・索引・設定を対象に build し直せるよう、stderr に案内を出す。対象は convert、repair、simplify、disambiguate `--scan`。
  - 完了条件:
    - `--vault`・`--db`・`--config` を明示して書き換えた後の案内から、同じ対象で build し直す方法が分かる。
    - disambiguate `--scan` で実際に書き換えたときも、同じ案内が出る。
    - dry-run の場合と、書き換えが 0 件の場合は、案内が出ない。
    - stdout の JSON は単独で parse できる。
  - 決定: 元の実行で指定した `--vault`・`--db`・`--config` の値を `mdhop build` に再指定するよう、共通の文で案内する。
  - 手がかり: cmd/mdhop/format.go の `buildIndexHint`、convert.go・repair.go・simplify.go・disambiguate.go の出力の後ろ、main.go の既存の文言

- [x] init-meta の出力コメントで、既存の型宣言と推定・preset の由来を区別する
  - 目的: `init-meta --scan` や `--preset` の出力で、設定に既にあった型には、推定や preset の根拠を付けない。根拠は、実際に推定や preset から採用した型にだけ付ける。
  - 完了条件:
    - 既存の宣言が date で、スキャンでは number が最もよく一致するキーに、`inferred: date` とその件数が表示されない。
    - preset を指定していない実行では、既存のキーに `preset` と表示されない。
    - 推定から新たに追加したキーと preset から追加したキーには、今と同じ根拠が表示される。
    - `--no-comment` の出力と、型の値そのものは変わらない。
  - 決定: 既存の宣言にはコメントを付けない。スキャン結果との不一致を知らせる出力は追加しない。
  - 手がかり: internal/core/init_meta_toml.go の `buildTypeComment`・`generateMetaTOML`、internal/core/init_meta.go の `mergeMetaConfig`（skipped を返している）

- [ ] （承認待ち）init-meta の ordered 型の提案で、制御文字を含むキーを安全に表示する
  - 目的: frontmatter に `"a\rb": draft` があると、`init-meta --scan --write` は成功するが、提案コメントにキーの CR がそのまま入り、続く `build` が `toml: invalid character in comment` で失敗する。
  - 完了条件: 上のノートを含む Vault で、`init-meta --scan` の標準出力が TOML として読め、`--scan --write` の後に `build` が成功する。
  - 手がかり: `internal/core/init_meta_toml.go` の `buildTypeComment` にある `consider:` のキーの整形。TOML の型宣言自体ではキーがエスケープされているため、提案コメントの局所変更で対処できる見込み。

- [x] meta-validate の空の `--require` をエラーにする
  - 目的: `--require ''` のように空のキーを渡したとき、設定のプロファイルを黙って置き換えて検査を通すのではなく、入力エラーで止める。
  - 完了条件:
    - `meta-validate --require ''` が、空のキーを示すエラーで失敗する。違反の一覧は出ない。
    - 空でないキーを指定した場合の上書きと、指定しない場合に設定のプロファイルを使う動作は、今と同じ。
  - 決定: 設定ファイルの `meta.profiles[].require` と同じく、空文字列を拒否する。空白だけのキーはそのまま扱う。
  - 手がかり: cmd/mdhop/meta_validate.go、internal/core/meta_validate.go、internal/core/config.go の profiles の検証

- [x] Markdown の宛先の文字参照の復号で、同じ区間を繰り返し走査しない（結果を変えない高速化）
  - 目的: セミコロンを含まずアンパサンドを多数含む長い Markdown の宛先でも、復号にかかる時間を宛先の長さに比例させる。
  - 完了条件:
    - 既存の文字参照の復号結果（名前付き・10 進・16 進、長さの上限ちょうど・上限超え、セミコロンなし）が、今と同じ。
    - セミコロンのないアンパサンドの列の長さを 2 倍にしたとき、復号の時間がおおむね 2 倍に収まる。ベンチマークかテストで確認する。
  - 未決: なし
  - 手がかり: internal/core/markdown_destination.go の `markdownEntity`・`decodeMarkdownLexical`

- [x] convert で、wikilink にすると表示が変わる Markdown リンクを変換しない
  - 目的: `convert --to wikilink` が、表示文字を保てない Markdown リンク（例: `[See [label]](Target.md)`）を書き換えずに残す。表示を保てるリンクだけを wikilink にする。
  - 完了条件:
    - `[See [label]](Target.md)` は変換されず、元の表記のまま残る。
    - 通常のラベル、ラベルの途中に角括弧を含むリンク、表の中のリンク、自ノートの見出しへのリンクは、今と同じに変換される。変換後の表示と宛先が元と一致する。
  - 出力: `rewritten` に変換したリンクだけを返す。
  - 手がかり: internal/core/convert.go の `convertMarkdownToWikilink`・`wikilinkRepresentable`、internal/core/parse.go の `wikiLinkSpans`

- [x] 移動しないノートのリンクを書き換えたとき、索引の行数も更新する
  - 目的: move などが移動しないノートのリンクを書き換えて索引を更新したとき、そのノートの行数を、保存した本文の行数と一致させる。
  - 完了条件:
    - build の後に、第三者のノートの末尾に外部で行を追加する。その後、そのノートが参照するファイルを move する。このとき、search が返すそのノートの行数が、ファイルの実際の行数と一致する。
    - そのあとで全量 build をしても、そのノートの行数は変わらない。
  - 未決: なし
  - 手がかり: internal/core/move_apply.go の `updateExternalRewriteIndex`、internal/core/shared_rewrite.go の同等の UPDATE

- [x] status が同じディレクトリの一覧をファイルごとに読み直さないようにする
  - 目的: 1 つのディレクトリに多くのノートがある Vault で、`status` が遅い。生成した 3000 ノートの Vault では 3.5 秒かかった。原因は、登録ファイルごとに親ディレクトリの一覧を読み直すことで、同じディレクトリに N 件あると O(N²) になる。
  - 完了条件: 同じ Vault で status が 0.1 秒未満で終わる。追加・変更・削除の判定（NFC の綴り違い、大文字小文字だけの rename、外部編集を含む）が今と同じであることを、既存テストと追加した計測で確認する。
  - 効果の測り方: 1 ディレクトリに 3000 ノートを置いた Vault を build し、`status` の時間を変更前後で比べる（scratchpad の複製での予備計測は 3.5 秒 → 0.023 秒）。
  - 未決: なし。
  - 手がかり: `internal/core/status.go` のパス解決の作り方。キャッシュ付きの解決は `internal/core/util.go` にあり、search・mentions が使っている。T49 の update・disambiguate も同じ形。

- [x] nearest の update と disambiguate が、同じディレクトリの一覧をファイルごとに読み直さないようにする
  - 目的: 既定の nearest の索引で、1 つのディレクトリに多くのノートがあると、一件だけの `update` が遅い。生成した 3000 ノートの Vault では 3.5 秒かかった（全量 build は 0.86 秒）。実体を共有する別パスを探すときに、パスごとに親ディレクトリの一覧を読み直すため、同じディレクトリに N 件あると O(N²) になる。索引版の `disambiguate` も同じ。
  - 完了条件: 同じ Vault で nearest の一件 update が 0.5 秒未満で終わる。実体を共有するパスの検出と、外部でファイルが入れ替わったときの拒否が今と同じであることを、既存テストで確認する。
  - 効果の測り方: 1 ディレクトリに 3000 ノートを置いた Vault を nearest で build し、1 ノートを編集して `update` の時間を変更前後で比べる（scratchpad の複製での予備計測は 3.55 秒 → 0.44 秒）。disambiguate も同じ Vault で比べる。
  - 未決: なし。
  - 手がかり: `internal/core/update.go` と `internal/core/disambiguate.go` のパス解決の作り方。set・add・move はキャッシュ付き（`internal/core/util.go`）を使っている。T40 の status も同じ形。

- [x] 参照リンクを含むノートがあっても simplify が失敗しないようにする
  - 目的: 実在するノートを指す Markdown の参照リンク（`[see][ref]` と `[ref]: docs/Target.md`）が 1 本でもあると、`simplify` は wikilink モードや `--dry-run` に関係なく `could not find planned link` で止まり、ほかのリンクも短縮しない。
  - 完了条件: 上の例を含む Vault で simplify（`--dry-run` を含む）が成功し、同じ実行にある他のリンクを短縮する。参照リンクの表示と参照先が simplify の前後で変わらないことをテストで確認する。
  - 対応: 参照リンクを短縮対象から外し、使用箇所と定義行をそのまま残す。
  - 手がかり: `internal/core/simplify.go` の短縮計画で、参照リンクも inline リンクと同じに扱っている箇所。move の参照定義の書き換えは ADR 0055。

- [x] 引用やコールアウトの中の表で、表の中の wikilink を正しく解析する
  - 目的: 引用（Obsidian のコールアウトを含む）の中に表を置き、セルに表の中の alias の書き方 `[[X\|shown]]` を書くと、リンクが `X` ではなく、`X` にバックスラッシュが付いた別の名前の phantom（またはそのノート）を指す。書き換えの対象もその誤った宛先になる。引用の外の表では正しく `X` を指す。
  - 完了条件: コールアウトの中の上の表で、リンクが `X.md` を指す。表の別々の行にあるバッククォートが一つのコード範囲として結ばれない。引用の外の表と、表を含まない引用の結果は変わらない。それをテストで確認する。
  - 決定: 明示的な引用マーカーが同じ深さまで続く行を表に含める。入れ子の引用にも適用し、引用マーカーを省いた継続行で表を閉じる。
  - 手がかり: `internal/core/parse_block.go` の表の判定を呼ぶ箇所と、`internal/core/parse_table.go` の `admit`・`tableBlockBoundary`。

- [x] init-meta の型推定で、本文のリンクを解析しない
  - 目的: `init-meta --scan` は frontmatter の値だけから型を推定するが、各ノートの本文のリンクも解析している。推定に必要な frontmatter だけを解析する。
  - 完了条件: `init-meta --scan` の推定処理が本文のリンク解析を行わない。既存の init-meta のテストの出力が変わらない。
  - 決定: ファイルは全量読み込み、既存の frontmatter パーサーで型推定に使うメタデータを得る。
  - 実装: `internal/core/init_meta_infer.go` の `scanMetaTypes`。

- [x] 単一ファイルの move で、移動元を引くためだけに索引全体を読まない
  - 目的: 単一ファイルの move と dry-run は、移動元一件の ID を得るために、全ノード・全 asset と解決用の表を読み込んでいる。テンプレートの move は同じことを 1 件の照会で済ませており、やり方が揃っていない。
  - 完了条件: 単一ファイルの move が、移動元を引く段階で索引全体を読まない。登録されていないパスのエラー、ノートと asset の区別、移動の結果は変わらない。既存のテストが通る。
  - 決定: テンプレートの move は登録済みノートを要求し、専用のエラーを返すため、専用の照会を使う。
  - 実装: `internal/core/move_load.go` の `loadSingleMoveFromDB` が、移動元のパスで登録済みのノートまたは asset の ID・種別・ファイル署名を取得する。

- [x] 索引版の disambiguate で、登録済みのノートを一度だけ読む
  - 目的: 索引版の disambiguate は、候補を選ぶために登録済みのノートを読み、続けて名前解決の表を作るためにもう一度読む。二つの読み込みでパスの表し方が違うので、パスの正規化を変えたときに、選んだ候補と書き換える対象がずれるおそれがある。
  - 完了条件: 索引版の disambiguate が登録済みのノートを一度だけ読み、候補の選択と書き換えに同じ情報を使う。候補が複数あるときのエラーメッセージの候補の並びが、実行ごとに変わらない。既存のテストが通る。
  - 決定: 対象を省略して複数の候補がある場合は、正規化した Vault 相対パスを辞書順で表示する。
  - 実装: `internal/core/disambiguate.go` の `IndexMutation.Disambiguate` が、名前解決用の表から候補のパスと対象の ID を取得する。

- [x] 回復 build の公開後に中断記録の削除が失敗した場合の挙動を、テストで固定する
  - 目的: 新しい索引の公開後に中断記録を削除できない場合に、build がエラーを返し、公開した索引と記録が残るという要件を回帰テストで確かめる。
  - 完了条件: 記録の削除を失敗させた回復 build が、エラーを返し、新しい索引を公開したまま、記録を残すことをテストで確認できる。
  - 決定: 形式検証のモデルでは `InterruptBuild` が公開済み索引と中断記録の残る状態を表す。エラー終了は実プロセスの回帰テストで確かめる。
  - 実装: `cmd/mdhop/concurrent_index_replay_test.go` の `TestReplayRecoveryBuildRecordRemovalFailure` が、終了コードと削除エラー、回復後の索引内容、中断記録のバイト列を確認する。

- [x] 増分 build の孤立 tag・phantom の削除を、mutation と同じ共通処理にまとめる
  - 目的: 孤立した tag と phantom を削除する条件が、増分 build と mutation の 2 か所に別々に書かれている。片方だけを変えると、同じ孤立ノードが経路によって残ったり消えたりする。
  - 完了条件: 削除条件の定義が 1 か所になる。既存の増分 build と mutation のテストで、削除されるノードの集合が変わらない。
  - 決定: 既存の共通処理で同じノードを削除できるため、T41（孤立ノードの掃除の性能改善）は別件とする。
  - 実装: `internal/core/build_incremental.go` の `buildIncremental` が、mutation と同じ `cleanupOrphanedNodes` を呼ぶ。

- [x] 2 本の TLC ラッパーで重複している jar と一時ディレクトリの準備を、1 か所にまとめる
  - 目的: 2 つの形式検証の実行スクリプトに、TLA+ の jar の既定の位置と SHA、一時ディレクトリの扱いが同じ内容で重複している。TLA+ の版を上げるときに片方だけ直すと、2 つのモデルを同じ jar で検査できなくなる。
  - 完了条件: jar の位置と SHA の定義が 1 か所になる。両方のスクリプトを単独で実行でき、各モデルの検査結果は今と変わらない。`specs/check-relative-tmpdir.sh` も通る。
  - 実装: 両ラッパーが `specs/tlc-common.sh` を読み込む。各ラッパーの全ケースと `specs/check-relative-tmpdir.sh` が通った。

- [x] 索引の一時ファイル名を、予約する側と作成する側で同じ定義から作る
  - 目的: 索引の一時ファイルを作る 3 か所が、予約名の判定に使う接頭辞を、定数を使わず同じ文字列で直接書いている。片方だけを変えると、一時 DB が予約名から外れ、Vault 内に置いた場合に asset として走査されうる。
  - 完了条件: 一時ファイルの接頭辞の定義が 1 か所になる。生成される名前は今と同じで、既存のテストが通る。
  - 未決: なし。
  - 手がかり: `internal/core/index_files.go` の `indexTempSuffix`、`internal/core/build.go`・`mutation_interruption.go`・`cache.go` の一時ファイルの作成。

- [x] 未解決パスから phantom 名を作る規則を、build と resolve で 1 つにする
  - 目的: リンク先が見つからないパスから phantom 名を作る規則（末尾の `.md` を除く）が、build と resolve の DB fallback に別々に書かれている。片方だけを変えると、build が作った phantom を resolve が見つけられなくなる。
  - 完了条件: 規則の定義が 1 か所になる。既存の build と resolve のテストで、phantom 名と解決結果が変わらない。
  - 未決: なし。
  - 手がかり: `internal/core/build.go` の `unresolvedPathName`、`internal/core/resolve.go` の `resolvePathFromDB`。

- [x] 新しい版の索引を開いたとき、strict として扱わず拒否する
  - 目的: 将来の版が索引の形式を変えて版番号を上げても、この版以降の mdhop が、その索引を古い形式の strict と取り違えて build や書き換えをしないようにする。現在は、保存されたモードを持つ版 22 以上の索引でも、版番号だけを見て strict を返す。すでに配布した古い版は直せないので、今の版に防止策を入れる。
  - 完了条件: この版が対応していない新しい版の索引を開く操作が、変更を加えずに、新しい版の mdhop を使うよう案内するエラーで止まるテストが通る。対応済みの版の索引の挙動は変わらない。
  - 未決: なし。現在の索引解釈版より新しい索引を拒否する。旧形式のモード探査では strict を引き継ぐ。
  - 手がかり: `internal/core/db.go` のモード探査（29–35、187–207、248 行付近）。索引の版を上げる変更より前に入れておく必要がある。

- [x] resolve で、元のノートに書かれていないリンクを拒否する
  - 目的: `Source.md` に `[shown](a/Missing.md)` があるとき、`resolve --link '[shown](b/Missing.md)'` や `--link '[[Missing]]'` のように、`Source.md` に書かれていないリンクを渡すと、現在は成功を返す。元のノートにないリンクとして、エラーにする。
  - 完了条件: 上の 2 例がエラーになるテストが通る。表示（alias）だけが違うなど、同じ宛先を指す書き方の違いは、今どおり受理される。原文が一致する場合と行を指定した場合の挙動は変わらない。
  - 未決: なし。未作成宛先は、集約前の裸名または Vault 内パスと fragment を照合する。原文優先と正規化照合の説明は README に記載済み。
  - 手がかり: `internal/core/resolve.go` の、原文が一致しなかったときの fallback。未作成の相対パスは、末尾の要素が同じなら同じ phantom にまとめられるため、別ディレクトリのパスも受理されている。

- [x] reachable の text 出力で、経路の区切りを含むノート名を引用符で囲む
  - 目的: `Start.md` が `Alpha -> Beta.md` へ直接リンクしているとき、`reachable --route` の text 出力は `- Alpha -> Beta.md: Start.md -> Alpha -> Beta.md` となり、途中に `Alpha` を経由する経路に見える。人や LLM が経路を取り違えないよう、区切りと名前を見分けられるようにする。JSON の出力はすでに区別できている。
  - 完了条件: 上の例の text 出力で、`Alpha -> Beta.md` が引用符で囲まれ、直接の経路だと読み取れるテストが通る。区切りを含まない名前の表示は変わらない。JSON の出力は変わらない。
  - 未決: なし。経路行では、` -> ` を含むパスを `quoteText` で二重引用する。`: ` だけを含むパスは従来の表示を保つ。
  - 手がかり: `cmd/mdhop/format_reachable.go` の `printReachableText` の routes の出力（57 行付近）。引用の既存の形は `cmd/mdhop/terminal_text.go` の `quoteText`。全体レビュー（2026-12-06）の指摘 `A2-r1-F3`。

- [x] migrate が読めない入力で止まり、旧資源を保持することを help・README・テストで明示する
  - 目的: nearest/off の build は壊れた symlink、読めない入力、ディレクトリを指す .md symlink、Unicode 正規化で衝突する名前を検出した場合、その入力を飛ばして警告する。migrate はどのモードでもこれらの入力で終了コード 1 で止まり、旧 YAML・`.mdhop/`・既存キャッシュ DB を保持し、新規 TOML を取り消す。この違いと復旧手順を利用者に示す。
  - 完了条件: nearest の旧索引を持つ Vault の壊れた .md symlink とディレクトリを指す .md symlink について、入力エラー・旧資源と既存キャッシュ DB の内容保持・新規 TOML の不在を確かめるテストが通る。読めないノートと Unicode 正規化で衝突する名前も再現可能な環境で検査する。help と README に build との違いと、原因を解消して再実行する手順を記載する。
  - 経緯: ビルドで入力を読み飛ばすようになった `4510e63` 以降も、migrate が停止するのは意図した挙動。全体レビュー（2026-12-06）の指摘 `A1-r1-F5` にある無警告の部分成功は再現しなかった。

- [x] DB の親ディレクトリを一覧できないときも、既存のロックファイルを指す `--config` を拒否する
  - 目的: DB の親ディレクトリを一覧できない権限で、既存のロックファイルを別の綴りで `--config` に指定すると、ReadDir の失敗が無視され、空のロックファイルを空の設定として読んで動く。失う設定はないが、ADR が拒否すると定めた配置が通る。
  - 完了条件: 上の条件で、設定の配置を示すエラーで止まるテストが通る。親を一覧できる通常の場合の挙動は変わらない。
  - 未決: なし。同じ親の一時ディレクトリで名前を照合し、照合できない場合は設定パスを示して止める。
  - 手がかり: `internal/core/index_lock.go` の `checkExistingLockPlacement`。全体レビュー（2026-12-06）の指摘 `B1-r1-F2`。

- [x] 表の中で、バックスラッシュ 2 本の後の `|` を wikilink の alias 区切りとして読まない
  - 目的: 表のセルに、宛先の直後にバックスラッシュ 2 本と `|` を続けた wikilink の原文があると、表示上はセルに分かれてリンクになっていないのに、存在しない `X\` への phantom や edge が作られ、query の結果と書き換えの対象に混ざる。表のセル区切りの判定（`tableCells`）は、偶数個のバックスラッシュの後の `|` をセル区切りとしている。
  - 完了条件: セルをまたぐ wikilink と Markdown リンクから phantom も edge も作られず、convert は原文を保持する。別セルの未閉じ括弧・バッククォートに影響されず、セル内のリンクやタグ、言及を原文の物理位置で取得できる。奇数個のバックスラッシュでエスケープした alias（`\|`）を含む表の wikilink は引き続き認識する。
  - 未決: なし。表はセルごとに本文を解析する。索引の解釈 version は 24 とし、通常の build で保存済みのモードを引き継いで旧索引を再生成する。
  - 手がかり: `internal/core/parse.go` の `splitWikilinkParts`、`tableCellSpans`、生成側の `tableWikiAliasSafe` のコメント（この組み合わせは wikilink として表せないと定めている）。全体レビュー（2026-12-06）の指摘 `B3-r1-F2`。

- [x] move で、壊れた symlink が残る移動元を存在するものとして扱う
  - 目的: 外部で rename した直後に旧名へ壊れた symlink を置いてから move すると、移動元の存在判定が Stat なので欠落とみなされ、ADR が定める両端存在のエラーにならない。索引は次の build と同じになり失うものはないが、壊れた symlink が残る。宛先の判定は Lstat で、移動元とそろっていない。
  - 完了条件: 上の場合に、ADR どおり両端が存在するエラーで止まるテストが通る。移動元が本当にない場合の挙動は変わらない。
  - 手がかり: `internal/core/move_load.go:243`。全体レビュー（2026-12-06）の指摘 `B5-r1-F2`。

- [x] CLI で検証した設定を core に渡し、同じ目的での再読を省く
  - 目的: CLI の先行検証と core の処理で、読み取りと TOML の解析を共有する。
  - 完了条件: 既定・明示の設定で読み取りの重複を除き、先行エラーの順序、出力、ファイルと DB の結果を保つ。書き手はロック取得後に設定を読み、build と migrate は公開前に変更を検査する。init-meta の標準出力には読込済みの TOML を使い、`--write` は走査後に保存用の TOML を読む。set はノート置換後の索引更新で設定を読み直す。
  - 手がかり: 設定を先に検証する挙動は 229bc3c。全体レビュー（2026-12-06）の指摘 `A1-r1-F9`、`A2-r1-F8`。

- [x] diagnose の既定フィールドと opt-in フィールドの規則を 1 つの表にまとめる
  - 目的: どのフィールドが opt-in（anchors、rule_resolved_links）かという規則が、core の `Diagnose`、`printDiagnoseJSON`、`printDiagnoseText` の 3 か所（と `validDiagnoseFieldsCLI`）に写されている。今の出力は正しいが、片側だけを変えると食い違う。
  - 完了条件: opt-in の規則が 1 か所の表にあり、core と 2 つの formatter がそれを参照する。diagnose の出力は変わらない。
  - 手がかり: `cmd/mdhop/format_diagnose.go:42`、core の `Diagnose`、`fieldSet`。全体レビュー（2026-12-06）の指摘 `A2-r1-F9`。

- [x] build で、Vault の実体のパスを一度だけ求めて使い回す
  - 目的: symlink の `--vault` で build している間に、外部が symlink の指し先を A から B に切り替えると、A の cache に B の索引を公開するか、A の索引に B の生成元を記録する。`resolveDBPath`・`collectBuildInputs`・`writeCacheOrigin` がそれぞれ `canonicalVault` を呼んでいるため。1 回にすれば、この食い違いと写しが消える。
  - 完了条件: 1 回の build で `canonicalVault` を求めるのが 1 回になり、索引の場所・走査・origin の記録が同じ値を使う。通常の build の結果は変わらない。
  - 手がかり: `internal/core/locations.go:53`、`BeginIndexWrite`・`collectBuildInputs`・`writeCacheOrigin`。全体レビュー（2026-12-06）の指摘 `B1-r1-F3`。

- [x] Markdown リンクの `.md` を、パーサーで落とさずパス解決に任せる
  - 目的: Markdown リンクの宛先の `.md` を、パーサー（`normalizeBasename`）で落とし、`lookupPath`（`withSuffix`）で戻している。`...md` のようなドットで始まるノートや、大小文字だけ違う `F.MD` と `F.md` を同じフォルダに置いて明示パスでリンクすると、リンクが黙って索引から消えるか、別のノートへの edge として保存される。`.md` の扱いを 1 か所にすれば、この写しが消える。
  - 完了条件: 上の 2 例で、リンクが指定したノートへ解決されるテストが通る。通常の Markdown リンクの解決結果は索引解釈版24と一致する。move などの書き換えと convert は、従来表記で宛先と fragment を保てる場合に版24の出力を使う。repair は正常に解決するリンクの原文を保ち、修復対象の壊れたリンクでは宛先と fragment を保てる版24の表記を使う。
  - 手がかり: `internal/core/link_resolver.go:47`、`normalizeBasename`、`lookupPath` の exact / withSuffix。全体レビュー（2026-12-06）の指摘 `B4-r1-F1`。

- [x] strict の move で、書き換えのない移動先の索引を、移動後のパスから読んだ本文で作る
  - 目的: strict で相対 symlink のノートを、同じ名前の別の実体があるフォルダへ移すと、移動先の索引が旧参照先の本文で作られ、query が古い関係を正しい結果として返す。nearest と off は移動後のパスから読み直しているが、strict だけ外れている。
  - 完了条件: 上の場合に、移動後の索引が実際の本文の関係と一致し、status で modified にならないテストが通る。nearest・off の結果は変わらない。
  - 手がかり: `internal/core/move_dir.go:381`。nearest 側の読み直し処理を共通化する見込み。全体レビュー（2026-12-06）の指摘 `B5-r1-F6`。

- [x] move の計画で、参照定義を書き換える移動しないノートを一度だけ読む
  - 目的: 移動するノートを括弧 title 付きの参照定義から参照する外部ノートがあると、そのノートを計画中に 2 回読み、分割・解析している。同じファイルの 2 つのスナップショット（計画用と照合用）を 1 つにする。
  - 完了条件: 上の場合に、外部ノートの読み込みが 1 回になる。move の結果と、読んだ後にファイルが変わった場合の検出は変わらない。
  - 手がかり: `internal/core/move_reference.go:46`、`prepareFileRewrites`（複数の書き換え元が共有する）。全体レビュー（2026-12-06）の指摘 `B5-r1-F9`。

- [x] search の表示用の集計式を、sort 用の式から作る
  - 目的: outgoing_count・incoming_count の SQL が、ORDER BY 用の `computedSortColumn` と表示用の `computedSelect` に別々に書かれている。ADR 0017 は同じ式を使うと定めている。今は同じ意味だが、片側だけを変えると食い違う。
  - 完了条件: `computedSelect` が `computedSortColumn` の式から組み立てられ、search と mentions の出力・並び順が変わらない。
  - 手がかり: `internal/core/search.go:203`、ADR 0017。全体レビュー（2026-12-06）の指摘 `B8-r1-F11`。

- [x] 増分 build の計測スクリプトで、全体の時間上限と実際の挙動を揃える
  - 目的: 計測スクリプトのコメントと記録は「最大 8 分」と書いているが、上限の直前に始まったケースは上限を超えて走る。測った値は正しい。
  - 完了条件: 記述と挙動が一致する。
  - 対応: コメントと計測記録に、ケースの準備前に 8 分超過を判定し、開始済みのケースは 8 分を超えて実行できると明記した。
  - 手がかり: `cache/measure-build-incremental.py:67` ほか各スクリプトの timeout。全体レビュー（2026-12-06）の指摘 `C1-r1-F5`。

- [x] 計測の dry-run 検査で、新しいディレクトリと DB の隣のファイルも見る
  - 目的: dry-run の無変更を確かめる `state()` が、Vault 配下の空のディレクトリや、DB の隣の作業記録を見ていない。dry-run が副作用を残す回帰が入っても、確認が成功として通る。
  - 完了条件: dry-run が空のディレクトリや DB の隣のファイルを残した場合に、検査が失敗する。副作用がない場合は今どおり通る。
  - 手がかり: `cache/a1-03/measure.py:51` の `state()`。全体レビュー（2026-12-06）の指摘 `C1-r1-F6`。

- [x] search --fields meta.<key> で、要求されたキーの属性だけを索引から読む（実測してから着手する性能改善）
  - 目的: `search --fields meta.status` は、結果ノートの全属性を読んでから formatter で 1 キーを選ぶ。frontmatter の多いノートが多数ある Vault では、1 ノートあたりのキー数の倍だけ読み取りと中間メモリが重い。
  - 完了条件: 着手前に、該当する操作の時間を変更前後で測る（手順は improve-performance に従う）。着手した場合は、要求されたキーだけを読み、search の出力が変わらない。
  - 効果の測り方: frontmatter の多いノートが多数ある Vault で `search --fields meta.status` の時間を測る。改善効果がない、または読みやすさが悪化するなら直さない。
  - 結果: 1,000 ノート × 40 属性で単一キー検索の中央値が 64.00 ms から 32.24 ms に短縮し、40 キーの全指定に後退が見られなかったため採用した。[計測条件と結果](../cache/search-meta-fields-performance.md)
  - 手がかり: `cmd/mdhop/format_search.go:92`、core の属性の取得（`key IN (...)` で絞る見込み）。全体レビュー（2026-12-06）の指摘 `A2-r1-F7`。

- [x] simplify で、曖昧なリンクごとに候補一覧を作り直さない（実測してから着手する性能改善）
  - 目的: simplify は、短縮すると曖昧になるリンク 1 本ごとに候補一覧を作ってソートする。曖昧なリンクが L 本、候補が V 件あると O(L×V) になる。
  - 完了条件: 着手前に、該当する操作の時間を変更前後で測る（手順は improve-performance に従う）。着手した場合は、候補一覧を報告するときだけ、または名前ごとに 1 回だけ作り、スキップの報告が変わらない。
  - 効果の測り方: 同名ノートが多く、パス付き wikilink で区別している Vault で `simplify --dry-run` の時間を測る。改善効果がない、または読みやすさが悪化するなら直さない。
  - 結果: 620 ファイル、曖昧なリンク 4,800 本の合成 Vault で、nearest の `simplify --dry-run` の中央値が 447 ms から 36 ms、候補一覧の生成が 4,800 回から報告件数と同じ 96 回に減った。8 組すべてで短縮し、報告も一致したため、報告時だけ列挙する変更を採用した。
  - 手がかり: `internal/core/simplify.go`。全体レビュー（2026-12-06）の指摘 `B6-r1-F9`。

- [x] A1-03 の計測スクリプトで、反復ごとに過去のコマンドログを全件書き直さない（実測してから着手する性能改善）
  - 目的: 計測の反復ごとに、それまでの全コマンドログを書き直すため、書き出し量がコマンド数 N に対して O(N²) で増え、`--repeats` を大きくすると作業全体の時間が延びる。計測した時間の値には影響しない。
  - 完了条件: 着手前に、該当する操作の時間を変更前後で測る。着手した場合は、ログを 1 件ずつ追記し、記録される内容が変わらない。
  - 効果の測り方: `--repeats` を大きくして計測全体の時間を測る。改善効果がない、または読みやすさが悪化するなら直さない。
  - 結果: A1-03 の過去の実バイナリを使って 64 反復ずつ測り、全 4 組で短縮した。全体の中央値は 44.78 秒から 41.44 秒、ログへ渡す累計は 1.80 GB から 11.47 MB になった。記録を照合し、1 件ずつ JSON Lines に追記する変更を採用した。
  - 手がかり: `cache/a1-03/measure.py` の `log_command()`。全体レビュー（2026-12-06）の指摘 `C1-r1-F8`。

- [x] 診断の整形で、メッセージより長い offset を渡されても panic しない
  - 目的: 警告やエラーを整形する経路で、offset がメッセージの長さを超えると panic し、コマンドがスタックトレース付きで止まる。今の呼び出し元では起きないが、メッセージより長い接頭辞の長さを渡す呼び出し元を足すと起きる。
  - 完了条件: offset がメッセージより長い場合のテストが通り、panic しない。今の呼び出し元の出力は変わらない。
  - 手がかり: `internal/diagnostic/error.go:61`。全体レビュー（2026-12-06）の指摘 `A1-r1-F4`。

- [x] convert で、末尾の `]` により wikilink の alias が切れて表示が変わる Markdown リンクを変換しない
  - 目的: `[Foo [draft]](x.md)` のように表示文字が `]` で終わるリンクを wikilink に変換すると、alias が `Foo [draft` で切れて `]` がリンクの外に残る。宛先は保たれるが、表示が変わる。
  - 完了条件: 上の例が変換されず、そのまま残るテストが通る。表示文字が `]` で終わらないリンクの変換は変わらない。
  - 手がかり: `internal/core/convert.go:241`。既存のタスク「convert で、wikilink にすると表示が変わる Markdown リンクを変換しない」と近い。全体レビュー（2026-12-06）の指摘 `B6-r1-F4`。

- [x] ブロックスカラーで書いたリンクの属性で、snippet に値の行を含める
  - 目的: link_keys の属性を `related: >-` などのブロックスカラーで書き、その宛先の backlinks を `--include-snippet 0` で読むと、根拠の snippet が `related: >-` の 1 行になり、実際の値 `Target` が入らない。リンク関係は正しい。
  - 完了条件: 上の場合に snippet に値の行が含まれるテストが通る。1 行で書いた属性の snippet は変わらない。
  - 手がかり: `internal/core/query_preview.go:163`、`internal/core/parse_frontmatter.go`（ブロックスカラーの値の行の範囲を記録する見込み）。全体レビュー（2026-12-06）の指摘 `B8-r1-F3`。

- [x] set の書き込みと巻き戻しで、特殊モードビットを保つか、保証の範囲を文書に書く
  - 目的: setuid・setgid・sticky などの特殊モードビットを付けた Markdown ノートを set で編集すると、ビットが黙って外れ、索引更新の失敗で巻き戻した場合も戻らない。修正前の CHANGELOG は set で権限が保たれると述べていた。
  - 完了条件: 特殊モードビットが保たれるテストが通る。または、保証の対象が基本の 9 ビットであることが文書に書かれる。
  - 結果: 日英 CHANGELOG の v0.27.2 に、保存と索引更新失敗後の巻き戻しで保持を保証するのは基本の 9 ビット（`0777`）であり、setuid・setgid・sticky は保証の対象外であると明記した。
  - 手がかり: `internal/core/mutation_plan.go:294,301` の `Perm()`。全体レビュー（2026-12-06）の指摘 `B9-r1-F6`。

- [x] テストの fixture のコピーで、シンボリックリンクをシンボリックリンクとして写す
  - 目的: `CopyDir` は symlink を通常ファイルとしてコピーする。symlink を含む fixture を足すと、symlink の挙動を試すつもりのテストが通常ファイルに対して黙って通る。今の fixture に symlink はない。
  - 完了条件: symlink を含むディレクトリを `CopyDir` でコピーすると、コピー先も同じ指し先の symlink になるテストが通る。今のテストは変わらず通る。
  - 手がかり: `internal/testutil/copy.go:24`（`os.Readlink` と `os.Symlink` で写す見込み）。全体レビュー（2026-12-06）の指摘 `C1-r1-F3`。

- [x] meta-check で、ブロックスカラー内の `[[...]]` を未解決の wikilink として報告しない
  - 目的: frontmatter のキーに `|`・`|-`・`>-` などのブロックスカラーで単一の `[[Missing]]` を書き、該当ノートがないと、`meta-check --key related --kind auto`（または `wikilink`）が `not_found` を出す。索引ではリンクとして扱わない値である。ADR 0023 はブロックスカラー内のリンク表記を meta-check の対象外としている。利用者は help からこの扱いを判断できない。
  - やること:
    1. help と README に、今の扱い（ブロックスカラーの値もリンクとして検査する）を書く。
    2. meta-check が frontmatter を読み直して書き方（style）を知る直し方で、ADR 0023 どおりブロックスカラーを検査から除く。
  - 完了条件: 1 が済み、help から今の扱いが分かる。2 をやった場合は、上の例で報告が出ないテストが通り、引用符付き・裸の値の検査結果は変わらない（2 の後は 1 の記述を合わせて直す）。
  - やめる条件: 2 が meta-check の中の 1 か所に収まらず、索引の schema や解釈の版（indexInterpretationVersion）の更新が要るなら、2 はやらず、1 で完了とする。害は誤った報告が出るだけで、索引は正しいため。
  - 手がかり: `cmd/mdhop/meta_check.go:12` の help、`meta_check.go:158`、ADR 0023。meta テーブルは style を保存せず、索引には復号した値だけが入る。全体レビュー（2026-12-06）の指摘 `A2-r1-F4`、`B3-r1-F5`、`B9-r1-F8`。

- [x] 引用の中で改行した参照リンクのラベルを定義と照合する
  - 目的: 引用（`>`）の中で、参照リンクの使用側のラベル `[alpha` と `beta]` を 2 行に分けて書くと、トップレベルの定義 `[alpha beta]: Target.md` と一致せず、リンクが索引に入らない。そのため、行を指定した resolve でも、move での参照先の保護でも使えない。引用の外では同じ書き方が成立する。
  - 完了条件: 上の例で、リンクが `Target.md` への参照リンクとして索引に入り、記録する原文と開始・終了行は書いたとおりになる。引用の外の複数行ラベルと、単一行のラベルの結果は変わらない。それをテストで確認する。
  - 範囲: `>` が 1 段の引用だけを直す。引用の印を省いた継続行（lazy continuation）と入れ子の引用（`> >`）は今のままにする。
  - やめる条件: ラベルの照合に使う文字列から引用の印を除く処理を、段落の組み立てとラベルの正規化の間の 1 か所に置けないなら（複数の経路に足す必要があるなら）直さない。
  - 手がかり: `internal/core/parse_reference.go` のラベルの切り出しと `normalizeReferenceLabel`。段落のまとめ方は `internal/core/parse_block.go`。

- [x] ノートの集合が変わらない増分 build で依存の再評価を省く
  - 目的: `Project.md` と `Project/Note.md` のように、フォルダと同名のノートがある Vault で、本文だけを編集して build したとき、既存リンクの依存の再評価が走らない。現在は、ファイル一覧の並び順の違いだけで、集合が同じでも毎回全リンクの依存を調べ直している。
  - 完了条件: 上の構成で本文だけを編集した増分 build で、依存の再評価が行われないことをテストで確かめられる。ノートや asset を追加・削除した増分 build の索引が、全量 build と同じになるテストが引き続き通る。
  - 未決: 実 Vault で、依存の再評価が増分 build の時間のどれだけを占めるか（直す前後で計測するか）。
  - 手がかり: `internal/core/build_incremental.go:484`（比較）、`statePaths`（並べ替えあり）、`internal/core/build.go` の `collectVaultFiles`（並べ替えなし）、`sortLogicalPaths`（`internal/core/util.go`）。

- [x] 位置付き query で、選んだリンクだけ行・列を計算する
  - 目的: 長い 1 行に同じ宛先へのリンクが N 件あるノートで `query --include-location` を実行したとき、位置の計算が O(N) で済むようにする。変更前は候補ごとに段落先頭から行・列を数え直していた。
  - 完了条件: 同じ行に複数の候補がある場合と、マルチバイト文字を含む場合で、返る位置が変更前と同じであるテストが通る。候補数を増やしたとき、処理時間がほぼ線形に増えることを確かめる。
  - 計測結果: 1 行に異なる alias を持つ同宛先リンクを 16,384 件並べた生成ノートで、位置付き query の中央値が 2.53 秒から 42.7 ミリ秒に短縮した。位置を計算した回数は 16,384 回から 1 回に減った。
  - 手がかり: `internal/core/query_location.go` の `locate` と `bodyLocations.find`、`bodyParagraphSource.location`。

- [x] ディレクトリ move の移動先 `/` を絶対パスとして拒否する
  - 目的: `move --from sub/ --to /` が、他の絶対パス（`--to /abs/dir/`）と同じく「Vault 相対で指定する」旨のエラーになり、ファイル・索引を変更しない。変更前は末尾の `/` を除いた結果が空になり、Vault ルートへの移動として実行された。
  - 完了条件: `--to /` がエラーになり、ファイルと索引が変わらないテストが通る。`--to .` と `--to ./` による Vault ルートへの移動、通常の相対パスへの移動は従来どおり動く。
  - 決定: 通常実行と `--dry-run` のどちらでも、宛先は Vault 相対とし、`/` を拒否する。Vault ルートは `.` または `./` で指定する。
  - 実装: `cmd/mdhop/move.go` から宛先をそのまま渡し、`internal/core/move_load.go` の `validateMoveDirOptions` で正規化と検証を行う。

- [x] ディレクトリ delete の後片付けで、削除済みの登録 asset を再び消さない
  - 目的: `delete --rm` でディレクトリを削除するとき、登録済み asset のパスを削除するのは一度だけになる。現在は登録済み asset をコミット前に消した後、コミット後の掃除でも同じパスを消すので、その間に同期などで同じ名前のファイルが作られると、それも黙って消える。
  - 完了条件: 登録済み asset を含むディレクトリの `delete --rm` で、コミット後の掃除が登録済み asset のパスを対象にしないことをテストで確かめられる。未登録の asset の掃除と、空になったディレクトリの削除は従来どおり動く。
  - 決定: 同期で現れたファイルが入っているディレクトリは残し、従来どおり正常終了する。その他の後片付けエラーは報告する。
  - 手がかり: `internal/core/delete.go` の `planDeletedDirectoryCleanup` と `directoryDeleteCleanup.remove`、`plan.removals` の作成箇所。

- [x] strict の simplify で、名前が `.md` で終わるノートへの wikilink の参照先を保つ
  - 目的: strict の Vault に `docs/N.md.md` と `other/N.md` があるとき、`docs/N.md.md` を指す wikilink を simplify しても、短縮後のリンクが引き続き `docs/N.md.md` を指す。修正前は `[[N.md]]` に短縮され、`other/N.md` を指すように変わった。
  - 完了条件: 上の例で、短縮後のリンクを解決すると `docs/N.md.md` になる（または短縮しない）テストが通る。通常のノートの短縮結果は変わらない。
  - 決定: `[[N.md.md]]` に短縮する。strict の move でも二重拡張子の移動先への書き換えが拒否されることを確認し、別件として扱う。

- [ ] （承認待ち）strict の move で、名前が `.md` で終わる移動先への wikilink を保つ
  - 目的: `[[docs/A]]` が指す `docs/A.md` を `new/N.md.md` に移せるようにする。`new/N.md` と `other/N.md` がある Vault では、現在の `move --dry-run` は書き換え候補が移動先を指さないというエラーになる。
  - 完了条件: 上の例で `move --dry-run` が参照先を保つ表記を提案し、実行後に書き換えた wikilink を解決すると `new/N.md.md` を得る。
  - 手がかり: `internal/core/rewrite.go` の `rewriteRawLink` が wikilink の候補を出すときに最終拡張子を外している。候補の表記を選ぶ処理の局所変更で対処できる見込み。

- [x] set で `<<` キーを引用して書き、YAML の merge 指示に変えない
  - 目的: `"<<": draft` を持つノートで `set --key '<<' --value done` を実行した後も、`<<` が普通の文字列キーとして残り、一般的な YAML ライブラリで frontmatter を読み込める。現在は引用のない `<<:` が書かれ、YAML の merge 指示として解釈される。
  - 完了条件: 上の例で、書き込み後の frontmatter の `<<` キーが文字列キーとして読まれるテストが通る。`<<` キーがないノートに追加する場合も同じ。他のキーの書き方は変わらない。
  - 決定: `<<` キーを引用し、保存前の検証で文字列キーとして読み戻せることを確かめる。同じ mapping に実際の merge 指示がある場合は `<<` への書き込みを拒否する。

- [x] 既存の索引を開く操作で、索引がないときに空の DB を作らない
  - 目的: status・query などが既存の索引を開く途中で索引のファイルが消えても、空の DB を作らずに「索引がない」エラーで止まる。
  - 完了条件:
    - 存在を確認した直後に索引のファイルを消して開く操作を行っても、そのパスにファイルが作られない。エラーは、索引がないときの既存のエラーと同じ種類になる。
    - 既存の索引を読み書きする操作、build による新規作成と置き換えは、今と同じに動く。
  - 決定: 既存索引は作成権限を付けずに開く。作成済みの空 DB を旧形式と判断する規則は今回の対象外とする。

- [x] ディレクトリを指す登録済みの asset の symlink を、delete で単独で指定して消せるようにする
  - 目的: ディレクトリを指す symlink が asset として登録されているとき、`delete --rm --file <そのパス>`（末尾の `/` なし）で、その symlink と索引の登録を消せる。リンク先のディレクトリは残る。
  - 完了条件:
    - ディレクトリを指す登録済みの asset の symlink を `delete --rm --file` で指定すると、symlink が消え、索引からその asset がなくなる。リンク先のディレクトリと中身は残る。
    - 末尾に `/` を付けた指定と、通常のディレクトリの指定は、今と同じにディレクトリとして扱われる。
  - 決定: ディレクトリを指す `.md` 以外の symlink は引き続き asset として登録する。`--rm` なしでも同じ対象を選び、リンク先が現存する場合は削除を促す既存のエラーを返す。symlink を手動で削除した後に索引から除外できる。
  - 手がかり: internal/core/delete.go の `isDeleteDirectoryArg`・`expandDeletePaths`・`deleteDiskPath`、internal/core/build_input_skips.go の `unavailableBuildSymlink`

- [x] リンク先が消えた登録済みの .md symlink を、update で削除扱いにする
  - 目的: 登録済みのノートが symlink で、そのリンク先だけがなくなったとき、`update --file <そのノート>` がエラーで止まらず、ディスクにない登録ファイルと同じく削除として扱う。
  - 完了条件:
    - リンク先が消えた登録済みの .md symlink を update すると成功する。そのノートが索引から消え、そこへのリンクは phantom か別の候補に解決し直される。
    - symlink 自体はディスクに残る。
    - 読み取り権限がないなど、リンク先が消えたこと以外のエラーは、今と同じく失敗する。
    - 正常なノートを複数まとめて update した場合の結果は、今と同じ。
  - 決定: strict でも、明示 update は登録済みの欠落ノートとして扱う。strict build は入力走査で壊れた symlink を検出すると失敗する。
  - 手がかり: internal/core/update.go の missing の判定と `statUpdateAsset`、internal/core/util.go の `existingPath`、internal/core/build_input_skips.go の壊れた symlink の扱い

- [x] 相対日付の式で、表現できない日付をエラーにする
  - 目的: `set --date` と `search --where` の相対日付（`today+Nd` など）は、極端に大きい数を受け付ける。その結果、`today+9223372036854775807y` は 1 年前の日付を、`today+2635249153387078803w` は 5 日後の日付を、エラーを出さずに保存する。検索も、その別の日付で判定する。`today+100000000d` は 6 桁の年（`275817-08-19`）を保存する。
  - 完了条件: 上の 3 例が set と search の両方でエラーになる。通常の式（`today-90d`、`today+1y` など）の結果は変わらない。それをテストで確認する。
  - 決定: 絶対日付の受理条件に合わせて、`YYYY-MM-DD` の年は 0000〜9999 とする。
  - 手がかり: `internal/core/date_expr.go` の相対日付の展開。呼び出し元は set の CLI と where の解析。

- [x] 形式検証の回帰再生で、対象の 2 経路を実行しなかったら失敗させる
  - 目的: 形式検証の照合手順は、`line-shift` と `commit-after-save` の 2 つの Go サブテストを再生する。テストを改名・移動して名前が一致しなくなると、どちらも実行されないまま成功（終了コード 0）と扱われる。
  - 完了条件: 2 つのサブテストがどちらも pass したときだけ、スクリプトが終了コード 0 で終わる。片方の名前を変えた状態で実行すると、0 以外で終わる。
  - 未決: なし。
  - 手がかり: `specs/mutation-interruption/replay-current.sh`、`.agents/skills/verify-formal-mutation-interruption/SKILL.md` の実行の節。

- [x] 表の中でも、`#` が 7 個以上の行を見出しとして扱わない
  - 目的: 表の本文行が `####### ` で始まると、その行で表が終わったと解釈される。その結果、エスケープした `\|` を含む wikilink の宛先や、インラインコードの範囲が変わりうる。表の外の見出し判定と、診断用の見出し抽出は、`#` が 6 個までの行だけを見出しとする。
  - 完了条件: `#` が 7 個以上で始まる行は、表を終わらせない。`#` が 1〜6 個の見出しは、今どおり表を終わらせる。どちらもテストで確認する。索引の解釈が変わる場合は、旧索引に再生成を求める。
  - 決定: 表と本文で ATX 見出しの判定を共有し、開始記号が 1〜6 個なら直後の空白・タブ・行末を認める。診断用の見出し抽出は既存の判定を使う。索引解釈 version 28 でこの変更を導入し、旧索引は通常の build で再生成する。
  - 手がかり: `internal/core/parse_table.go` の表の境界判定、`internal/core/parse_block.go` の `isATXHeading`、`internal/core/heading.go`。

- [x] `--version` の出力に失敗したら、終了コード 1 で終える
  - 目的: `mdhop --version` は、stdout に書けなくても終了コード 0 で終わる。そのため、呼び出したスクリプトは、バージョン情報を得られていないのに成功と判断する。ほかのコマンドは、出力に失敗すると終了コード 1 で終わる。
  - 完了条件: `mdhop --version 1</dev/null` で stdout への書き込みに失敗すると、stderr にエラーを出して終了コード 1 で終える。通常の実行では、従来どおりバージョンを stdout に出し、stderr は空のまま終了コード 0 で終える。
  - 決定: `help` と usage の出力の扱いは従来どおりとする。
  - 手がかり: `cmd/mdhop/main.go` の `--version` の分岐と `printVersion`。

- [x] 未知のフラグや不正なフラグ値のエラーを 1 回だけ表示する
  - 目的: `mdhop build --unknown` などを実行すると、同じ原因が usage の前後に 2 回、違う書式で stderr に出る。
  - 完了条件: 未知のフラグと不正なフラグ値のエラーが、stderr に 1 回だけ出る。usage は今どおり出る。終了コードは今どおり 1。`--help` の出力と終了コードは変わらない。
  - 決定: usage に続けて `error: <command>: <cause>` を 1 行出す。
  - 手がかり: `cmd/mdhop/flag.go` の `parseFlags`、`cmd/mdhop/main.go` のエラーの表示。

- [x] ディレクトリ単位の delete で、途中のディレクトリが先に消えていても空の親を片付ける
  - 目的: 登録済みのノートが `a/b/Note.md` だけの状態で、先に `a/b` を手で消してから `delete --rm --file a/` を実行する。すると、索引は更新されるが、選んだ空のディレクトリ `a` が残る。
  - 完了条件: 上の例で `a` が消える。`a` の中に削除対象外の未登録 Markdown ファイルがある場合は、`a` もそのファイルも残る。どちらもテストで確認する。
  - 未決: なし。
  - 手がかり: `internal/core/fs_cleanup.go` の空ディレクトリの片付け。

- [x] off モードの disambiguate の挙動と README の記述を揃える
  - 目的: README は、off モードの `disambiguate` は無変更で完了すると書いている。修正前は、名前に該当するノートがない場合や、候補が複数あって `--target` がない場合に、索引を使う経路でも `--scan` でもエラー（終了コード 1）になっていた。
  - 完了条件: off モードで、存在しない名前、`--target` のない曖昧な名前、候補外の `--target` は無変更で終了コード 0 を返す。text の標準出力は空、JSON の `rewritten` は空配列になる。索引を使う経路と `--scan` の両方で確認する。strict と nearest の候補診断と書き換えは従来どおりとする。
  - 方針（2026-12-07 決定）: コードを直し、off では名前や `--target` の誤りがあっても無変更で完了させる。README は変えない。
  - 決定: off でも `--file` を検証する。索引に未登録のファイルは `file not registered`、走査対象にないファイルは `file not found` を返す。
  - 手がかり: `internal/core/disambiguate.go` の off の判定（索引を使う経路と scan の経路）、`README.ja.md` の off の段落。

- [x] set で、タグ付きの引用値の中の `#` をコメントと誤認しない
  - 目的: `status: !!str "a # b" # note` のノートで `status` を `done` にすると、`status: done # b" # note` になる。旧値の後半がコメントに残り、元のコメントが変わる。
  - 完了条件: 上の例が `status: done # note` になる。タグのない引用値、タグ付きの値で引用しないもの、コメントのない行の結果は変わらない。どれもテストで確認する。
  - 決定: 既存の単一行の値をリストに置き換える場合も、本来の行末コメントを先頭行に引き継ぐ。
  - 手がかり: `internal/core/set.go` の `yamlCommentStart` と `yamlCommentSuffix`。

- [x] nearest と off の一件 update・add が、関係しないリンクまで解決し直す時間を減らす
  - 着手前は arm64 macOS・Go 1.27.4 で測った。1 ディレクトリの 3000 ノートで、対象への依存と編集内容の差を揃え、無関係なリンクを増やした。索引の全 edge は 26,966・53,930・107,858。各条件はウォームアップ後 7 回、build を除いた実 CLI の中央値。strict の update は 12.69・13.21・13.09 ms、nearest は 117.73・209.70・394.37 ms。nearest の計測区間の最小–最大は 116.15–141.25、205.96–213.26、386.32–429.08 ms。
  - strict との差が nearest の待ち時間の 89–97% を占め、試行のばらつきを超えて増加した。別計測で nearest の書き手ロック保持は約 110・201・381 ms、うちリンク収集が約 52・103・206 ms、再解決が約 38・76・152 ms。別タスクの 0.5 秒は参考にとどめ、一件の待ち時間と他の書き手を拒否する時間を既存索引で減らせるため着手した。
  - 同時期の新旧交互の計測で nearest の update は 117.89・216.31・402.10 ms から 26.86・27.09・27.99 ms、off は 117.26・211.65・399.99 ms から 26.83・27.17・27.60 ms。未作成リンクを一件昇格させる add は nearest で 120.36・221.74・419.96 ms から 50.23・76.99・129.89 ms、off で 118.10・219.50・419.34 ms から 51.80・78.11・129.25 ms。add は候補を調べるため索引のリンクの走査が残る。無関係なリンクには同じ宛先と表記を使った。
  - update は削除対象への参照と変わった仮想ノードを、add は新しい候補に届き得る既存リンクと変わった仮想ノードを調べる。どちらも従来の索引をそのまま使える。nearest と off で、同名候補の追加・削除後の宛先、および仮想ノードの表示名の先頭が同じノート内や別のノートへ移る場合が独立した全量 build と一致することをテストした。

- [x] 多数のタグ・未作成リンクを持つノートの差分 build を計測し、最適化の要否を決める
  - 対象は運用に使った mdhop 自身の文書 Vault。旧索引には 142 ノート（うち `docs/` が 28 件）があり、現行データは `0cac55c2c963` の追跡対象を隔離して新規に索引化した。全体の計測には `mdhop.toml` の `testdata/**`・`examples/**` の除外を適用した。[過去の増分 build 計測](../cache/build-incremental-performance.md)と[索引対象の計測](../cache/index-files-performance.md)の代表入力と同じ範囲（`docs/`・`decisions/`・`README.ja.md`）の現行文書も計測した。
  - 索引から、ノートごとに異なるタグと未作成リンクの宛先を数えた。全体は 87 ノートで、タグ・未作成リンク・合計の最大値は順に 0・2・2。代表入力は 64 ノートで 0・7・7 だった。代表入力で合計が最大のノートには未作成リンクの宛先が 7 件あり、全体の索引ではそのうち 3 件がノート、2 件が asset に解決された。
  - arm64 macOS・Go 1.27.4 で既定の nearest と Vault 外の明示 DB を使った。各試行で元の文書を全量 build してから、合計が最大のノートの末尾に同じ文字列を追記した。実 CLI の差分 build と `build --full` を順序を交互に入れ替えて比較し、ウォームアップ後に各 7 回計測した。中央値［最小–最大］は、全体で差分 43.707［42.349–47.360］ms、全量 71.139［70.634–71.660］ms、代表入力で差分 14.435［13.934–15.093］ms、全量 29.594［28.148–30.067］ms。
  - 両方の入力で全試行の差分 build が全量 build より速かったため、実測した規模では最適化を見送る。この判断は他の Vault や極端な生成入力には一般化できない。1 ノートが異なる K 個のタグ・未作成リンクの最初の出現になると、仮想ノード名の更新は O(K²) になる。過去の K=8000 の生成ケースでは差分 build が 3.1 秒、全量が 0.29 秒だった。

- [x] 実 Vault で曖昧な明示リンクの本数と simplify の時間を測り、追加改善の要否を決める
  - mdhop 自身の文書 Vault を使った。`74811c9a4eb3` の追跡ファイルを `git archive` で隔離し、`mdhop.toml` で `testdata/**` と `examples/**` を除外した。Vault 外の専用 DB に build した索引は 87 ノート、346 asset で、モードは既定の `nearest`。
  - macOS arm64 で同じ版の実バイナリを使い、build 後に `mdhop simplify --dry-run --vault <隔離 Vault> --db <専用 DB>` を実行した。既定のテキスト出力で Vault 全体を対象とし、ウォームアップ後 7 回の起動から終了までの中央値は 32.352 ms（最小 30.280 ms、最大 56.376 ms）。別の `--format json` 実行で `skipped` は空で、曖昧で短縮できない明示リンクは 0 本だった。
  - 全試行が 1 秒未満だったため、この Vault では追加改善を見送った。過去の約 1 万ファイル・曖昧な明示リンク 4000 本の生成 Vault では 5.2 秒を記録した。現行版には候補一覧を報告するスキップ時だけ作る改善が入っている（`b41631226447`）。今回の測定で判断できるのは、上記の Vault と設定での待ち時間まで。

- [x] meta-check と meta-validate で、対象キーの属性だけを SQL から受け取る
  - macOS arm64、Go 1.27.4、SQLite 3.45.1。1,501 ノートの生成 Vault を同じ索引で読み、ウォームアップ後に実 CLI を順番を入れ替えて 9 回ずつ測った。120,000 属性中 2 キー・3,000 行の検査では、中央値が `meta-check` 159.75 → 38.87 ms、`meta-validate` 145.81 → 32.10 ms だった。
  - 4,500 属性中 2 キー・3,000 行では 19.92 → 18.81 ms と 13.21 → 12.24 ms で、計測範囲は重なった。80 キー・全 120,000 行では中央値が 199.95 → 215.69 ms と 145.42 → 164.82 ms で、両コマンドが全ペアで悪化した。
  - 少数キーで 100 ms 以上短縮し、全件検査での増加は中央値で 20 ms 弱だったため、既存の実行計画に任せて SQL で対象キーを選ぶ形を採用した。今回の索引はノート単位で属性を走査し、該当行だけを Go に返した。キー索引を強制すると全件検査で両コマンドが 100 ms 以上悪化した。式深さの上限に達するパス条件では従来の SQL を使う。境界入力も含めて CLI の出力・終了コード、Vault と DB の状態、診断の全項目と順序の一致を確認した。

- [ ] パスのパターン照合の最悪の探索量を抑える（実測してから着手する性能改善）
  - 目的: build の除外や経由先のフィルタで使うパスのパターン照合は、`*` を複数含み一致しないパターンで、探索量がパスの長さの `*` の個数乗（O(n^k)）まで増える。パターンの形によらず、パスとパターンの長さに比例する程度の時間で終わるようにする。
  - 完了条件: 上の 2 種類のパターンで照合時間を測った結果がある。着手する場合は、`*` と `?`・Unicode・`/` を含む既存の照合結果と、SQLite の GLOB との一致が変わらないことをテストで確認する。
  - 未決: どの程度の時間がかかれば着手するか。
  - 手がかり: `internal/core/pathfilter.go` の `globMatch`・`globMatchImpl`。利用箇所は `internal/core/config.go` の `filterBuildExcludes` と `pathMatchesFilters` の呼び出し元。

- [ ] search --sample で全候補の詳細を読む時間を測り、必要なら減らす
  - 目的: `search --sample 1` は一件だけ返すが、条件に合う全候補について行数とリンクの件数を数えて保持し、その後で一件を選ぶ。時間とメモリは候補の数に比例する。実時間はまだ測っていない。
  - 完了条件: 大きな Vault で `search --sample 1` と `search --limit 1` の時間と割り当て量を記録する。着手する場合は、抽出の結果の形と、条件に合う候補からだけ選ぶことが変わらず、時間が減ることを確認する。
  - 未決: どの程度の差なら着手するか。リンクの件数を全結果で数える指摘（T39）と一つの作業にまとめるか。
  - 手がかり: `internal/core/search.go` の検索本体で、結果を読み込んでからシャッフルするまでの部分。

- [ ] meta-check が壊れたシンボリックリンクを指す値を「実在しない」と報告する
  - 目的: nearest の Vault で、frontmatter の値が存在しない実体への symlink（例: `/Broken.md`）を指すと、`meta-check` は実在すると判定し、報告しない。meta-check は値が Vault 内に実在するかを確かめるコマンドなので、この判定は誤り。
  - 完了条件: 上の例で meta-check が `/Broken.md` を not_found と報告する。build の除外設定で索引に入らない通常ファイルを指す値は、今と同じく報告しない。両方をテストで確認する。
  - 未決: ディレクトリを指す symlink（`Directory.md` のような名前）を指す値をどう扱うか。
  - 手がかり: `internal/core/meta_check.go` の実在判定と、`internal/core/link_resolver.go` の解決表だけで判定する箇所。build 側の扱いは `internal/core/build_input_skips.go`。

- [ ] nearest で、綴りの正規化だけが違う同じフォルダを別の枝として扱わない
  - 目的: nearest の索引で、フォルダ名の綴りが NFC と NFD の間で変わった後に一部のファイルだけ `update` すると、同じフォルダが別の枝とみなされ、裸名のリンクの宛先が全量の build と違うノートになる。部分更新の後も、全量の build と同じ宛先を選ぶ。
  - 完了条件: 指摘の手順（`Café/N.md`・`Café/child/N.md`・`Source.md` の `[[N]]`、フォルダ名の正規化の変更、`Café/child/N.md` だけの update）で、宛先が `Café/N.md` のままであることをテストで確認する。大文字小文字だけが違うフォルダの順位と、既存の nearest のテストの結果は変わらない。
  - 未決: ADR 0055 の「NFC 化する前の綴りで比べる」という記述をどう改めるか。
  - 手がかり: `internal/core/nearest_basename.go` の `compareDirectoryTraversal`（`sharedDirectories` は NFC 化して比べている）。ADR 0055 の nearest の規則の段落。

- [ ] nearest の convert で、build が除く壊れた asset の symlink を変換後の宛先にしない
  - 目的: nearest の索引で実在する asset を指している裸名の wikilink を convert で Markdown リンクにするとき、同じ名前の壊れた symlink が近くにあると、そちらへの明示リンクに書き換える。変換の後も、変換前と同じ実在する asset を指すようにする。
  - 完了条件: `a/icon.svg` が壊れた symlink、`b/icon.svg` が通常の asset、`a/Source.md` に `[[icon.svg]]` がある Vault で、convert の後に build すると、リンクが `b/icon.svg` を指すことをテストで確認する。壊れた symlink がない場合の convert の結果は変わらない。
  - 未決: 同じ候補の集め方を使う repair・simplify・meta-check も、build と同じ条件に揃えるか。
  - 手がかり: `internal/core/convert.go` の候補の準備（`collectAssetFiles` の呼び出し）。build の除外は `internal/core/build_input_skips.go` の `unavailableBuildSymlink`。

- [ ] 共有ノートの再索引で、読んだ本文と違う版の署名を保存しない
  - 目的: nearest または off で、同じ実体を共有する登録済みノートの片方を update・set するとき、本文を読んだ後に外部の保存が入ると、共有している側の索引に、古い本文から作ったリンクと新しい署名を保存することがある。そうなると status が変更に気付かない。索引の署名とリンクが、必ず同じ版の本文に対応するようにする。
  - 完了条件: 本文を読んだ後、共有側の索引を書く前に実体を書き換えたとき、操作が競合として止まるか、新しい本文で索引を作ることをテストで確認する。外部の保存がない場合の結果は今と同じ。
  - 未決: 競合として止めるか、読み直して索引を作り直すか（同じ処理の流れの別の箇所は競合として止めている）。
  - 手がかり: `internal/core/shared_rewrite.go` の `indexSharedRewrites`（`Stat` の後の照合）。既存の照合は `internal/core/update.go` の共有側の本文を読む箇所。

- [ ] strict の disambiguate --scan で、拡張子が重なるノート名を正しく選ぶ
  - 目的: strict の Vault で `notes/Topic.md.md` を指す `[[Topic.md.md]]` がある。`disambiguate --scan --name Topic.md.md` を実行してもリンクは書き換わらない。逆に `--name Topic.md` を実行すると、このリンクが別のノート `notes/Topic` を指すように書き換わる。
  - 完了条件: 上の例で、`--name Topic.md.md` ならリンクが `notes/Topic.md.md` を指す表記に書き換わり、`--name Topic.md` なら書き換わらない。nearest の `--scan` と索引版の disambiguate の結果は変わらない。それをテストで確認する。
  - 未決: なし。
  - 手がかり: `internal/core/disambiguate.go` の `DisambiguateScan` の strict の分岐で、指定名とリンクの名前を比べる箇所。nearest の分岐が使う名前の取り出し方と比べる。T77（索引版の候補選択の整理）と同じ関数群を触る。

- [ ] 値が変わらない set でファイルと索引を書き換えない
  - 目的: すでに `status: active` を持つノートに `set --key status --value active` を実行すると、内容は同じなのにファイルが置き換わり、更新時刻と inode が変わる。索引も更新され、次の `build` は差分ではなく全量の再生成になる。
  - 完了条件: 内容が変わらない set の後、ファイルの更新時刻と inode が変わらず、次の `build` が差分で済む。値が変わる set の結果は変わらない。それをテストで確認する。
  - 未決: 変更がなかったことを stdout の JSON・text に示すか（示す場合、結果の項目を増やすか）。索引が古い状態で内容が変わらない set を実行した場合は、今と同じくエラーでよいか。
  - 手がかり: `internal/core/set.go` の `Set`。新しい本文を作った直後から書き込みの計画を実行するまでの間。

- [ ] ordered 型で、宣言した順序と保存される順位の大小が食い違わないようにする
  - 目的: 設定で ordered 型に 100,001 件以上の値を宣言すると、100,000 番目以降の値が、手前の値より小さいものとして並べ替え・範囲検索される。宣言した順序のとおりにならない。
  - 完了条件: 100,001 件以上の宣言は、設定の読み込み時にエラーになるか、宣言どおりに並ぶかのどちらかになる。100,000 件以下の宣言の並び順と保存値は今と変わらない。テストで確認する。
  - 未決: 件数に上限を設けて拒否するか、順位の表現を広げて受け付けるか（後者は索引の再生成が必要）。
  - 手がかり: `internal/core/meta.go` の順位の正規化、`internal/core/config.go` の ordered 型の検査。

- [ ] 索引を変更するコマンドが、結果の出力を始める前に書き手のロックを解放する
  - 目的: add・move・update・delete・disambiguate は、変更を確定した後も、結果を出力し終えるまでロックを持つ。出力先のパイプが詰まると、その間に起動した別の書き手が「索引がロックされている」と拒否される。
  - 完了条件: 結果の出力が止まっている間でも、別の書き手が同じ索引への変更を完了できる。そのとき索引と中断記録が整合していることを確認できる。dry-run の出力とエラー時の挙動は変わらない。
  - 未決: なし。
  - 手がかり: `cmd/mdhop/` の add・move・update・delete・disambiguate の `defer ... Close()`、`internal/core/index_mutation.go`。

- [ ] `.md` の名前付きパイプなど、通常のファイル以外のノートで build が止まらないようにする
  - 目的: Vault に `.md` という名前の名前付きパイプ（またはそれを指す symlink）があると、build がそれを開いたまま待ち続ける。ロックを持ったままなので、同じ索引を使うほかのコマンドも拒否され続ける。
  - 完了条件: そのような入力があっても、build がすぐに終わる（警告して除外するか、エラーを返す）。通常のファイルと、通常のファイルへの symlink の扱いは今と変わらない。テストで確認する。
  - 未決: nearest では警告して除外し strict では拒否するか、全モードでエラーにするか。
  - 手がかり: `internal/core/build_input_skips.go` の `collectFileSignatures` と `unavailableBuildSymlink`、`internal/core/build.go` の走査。

- [ ] Unicode 正規化で衝突するファイルがあるとき、status が同じパスを重複表示したり失敗したりしないようにする
  - 目的: NFC と NFD の綴りを別のファイルとして保存できる filesystem（Linux など）で、同じ論理名になる 2 つの .md があるとする。build はそれらを警告して飛ばすが、status は同じ名前を Untracked に 2 回表示する。衝突した名前のノートがすでに索引にあると、status 全体がエラーで終わり、ほかのファイルの差分も出ない。
  - 完了条件: Linux で上の 2 つの状況を作ったとき、status が同じ論理名を重複して出さず、ほかのファイルの差分も報告する。衝突した入力をどう報告するかは T98 の決定に従う。どちらも Linux で実行されるテストで確認する。
  - 未決: 衝突した入力の報告方法（T98 の決定に従う）。
  - 手がかり: `internal/core/status.go`、`internal/core/util.go` の `existingPath`、`internal/core/build_unicode_collision_test.go` の衝突の作り方。

- [ ] status が、build がスキップするディレクトリ symlink を対象外として扱う
  - 目的: ディレクトリを指す `.md` の symlink を、build と同じく索引の対象外として扱う。現在は、索引済みの `A.md` をそのような symlink に差し替えると `Modified`、build 後は `Untracked` と報告する。
  - 完了条件: build がスキップするディレクトリ symlink を、status が `Untracked` として出さない。索引済みのノートを差し替えた場合は、次の build で索引から消えるものとして報告され、`Modified` にならない。ディレクトリを指す asset の symlink の扱いは変わらない。
  - 未決: 差し替えたノートを、既存の状態名のどれで報告するか。同じ入力の分類を使う T99 の修正と、一緒に直すか。
  - 手がかり: `internal/core/status.go`（65–88、99–127 行）、`internal/core/build_input_skips.go`。要件の nearest の build の節（スキップする入力）。

- [ ] strict の書き換えで、同じ実体を共有するノートの索引も更新する（実装が簡単な場合）
  - 目的: strict で、あるノートの本文を書き換えたとき、同じ実体を指す symlink のノートの索引（リンク・署名・位置）が古いままにならない。nearest と off ではすでに更新している。現在は、strict の disambiguate・set・move_dir で更新されず、位置の照会が省略され、snippet が stale を返す。
  - 完了条件: strict で、symlink を共有する片方を書き換えた後、もう片方の索引が実際の本文と一致する。nearest と off の挙動は変わらない。
  - 未決: 実装がごく簡単な場合だけ対処し、大きければ見送るか。build のときに、ノートとその symlink のノートを内部的に紐づけておく案が使えるか。strict で共有ノートの宛先を維持できない場合は、書き換えを拒否するか。
  - 手がかり: `internal/core/disambiguate.go`（132–155、163–214 行）、`internal/core/shared_rewrite.go`、ADR 0055 の 30 行目。

- [ ] search の負の `--include-head` をエラーにする
  - 目的: `search --include-head -1` が、`--limit -1` などと同じく入力エラーになる。現在は負数を黙って無視し、本文もエラーも返さない。`query` と `inspect` はすでにエラーにしている。
  - 完了条件: `--include-head -1` を単独で、また `--count` と併用して指定するとエラーになるテストが通る。`--include-head 0` と正数の挙動は変わらない。
  - 未決: なし（`0` を query・inspect と同じくエラーにするかは T10 と同じく互換性の問題があるので、扱わない）。
  - 手がかり: `internal/core/search.go` の `Search` 冒頭の負数検査、`cmd/mdhop/search.go`。

- [ ] 書き換えの確定後に結果を出力できなかったとき、変更が適用済みであることを伝える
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

- [ ] init-meta --write で、走査中に保存された設定の編集を消さない
  - 目的: `init-meta --scan --write` がノートを走査している間に利用者が設定ファイルを保存すると、その編集が書き込みで失われることがある。利用者の編集を残す。
  - 完了条件: 走査中に設定ファイルを書き換えたとき、書き換えた内容が失われないことをテストで確認する。外部の変更がない通常の実行の出力は変わらない。
  - 未決: 外部の変更を見つけたら、エラーで中断するか、読み直して生成をやり直すか（ほかの書き換え操作は、変更を見つけたら競合として拒否している）。
  - 手がかり: `internal/core/init_meta.go` の `InitMeta`（設定の読み込みと生バイト列の読み直し）、`cmd/mdhop/init_meta.go` の書き込み。ADR 0057 の書き込み前の照合の記述。

- [ ] move の巻き戻しで、移動元に新しく保存されたファイルを上書きしない
  - 目的: move の後に索引の更新が失敗して巻き戻すとき、その間にエディタなどが旧パスへ保存したファイルがあると、移動したファイルを戻す操作で黙って上書きされる。そのファイルを残し、巻き戻しの失敗として報告する。
  - 完了条件: rename の後に移動元へファイルを作り、索引の更新を失敗させたとき、作ったファイルと移動したファイルの両方が残ること、巻き戻しの失敗が報告されること、作業記録が残ることをテストで確認する。外部の保存がない場合の巻き戻しは今と同じ。
  - 未決: なし。
  - 手がかり: `internal/core/mutation_plan.go` の `rollbackMutationDisk`（逆向きの rename）と、前向きの rename の宛先確認（`checkMoveDestinationFree`）。内容の巻き戻しの競合検出は `internal/core/rewrite.go` の `restoreBackupFiles`。

- [ ] move で、宛先の最後の確認と rename の間に作られたファイルを上書きしない
  - 目的: mdhop が宛先が空いていると確かめた後、rename するまでの間に別のプロセスが同じ名前のファイルを作ると、その内容が黙って失われ、巻き戻しでも戻らない。要件は意図しない上書きを拒否するとしている。
  - 完了条件: rename の直前に宛先が作られた場合に、move が上書きせずエラーで止まる。宛先が空いている通常の move の結果は変わらない。
  - 未決: OS の置き換えない rename（Linux の renameat2 RENAME_NOREPLACE、macOS の renamex_np RENAME_EXCL など）を使うか、確認と rename の間を縮めるだけにするか。
  - 手がかり: `internal/core/move_dir.go:14`。巻き戻し側の同種の問題は「move の巻き戻しで、移動元に新しく保存されたファイルを上書きしない」。全体レビュー（2026-12-06）の指摘 `B5-r1-F7`。
