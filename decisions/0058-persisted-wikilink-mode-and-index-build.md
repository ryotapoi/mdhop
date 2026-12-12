---
status: current
---

# ADR 0058: build と部分更新で使う索引単位の wikilink モード

## 背景

設定の生成・編集に使う形式を TOML に統一する。build の登録除外と探索時のフィルタは用途が異なり、query では表示を隠す条件と two-hop の経由点を選ぶ条件も分ける。Vault・索引・設定の位置は独立して指定できる。既定索引はユーザーのキャッシュに置き、完成した索引を原子的に公開する。ファイル別の保存情報とリンク依存で繰り返し build の本文読み取り・解析を省く。索引と補助ファイルが異なる綴りで指定されても、実際のディレクトリエントリを照合して走査から除く。ファイルシステムが同一とみなす綴りは、大小文字の区別や Unicode の扱いによって異なる。索引資源の名前からその規則を推定せず、実際のファイルを照合する。

新しい索引では曖昧な裸名があっても既定で解決を続けられるよう、保存モードも明示設定もない場合は nearest を選ぶ。既定キャッシュを失った場合や Vault を移動して別の既定キャッシュを使う場合も同じである。strict を続ける場合は Vault の `mdhop.toml` に `[build] wikilink_mode = "strict"` を設定する。明示 DB を継続利用する場合は、上位の指定がなければ保存モードを選ぶ。

## 自動差分 build

- build はファイル別 nanosecond mtime と size で変更を検出し、未変更本文の読み取り・解析を省く。保存した完全リンク情報を共通 dispatcher で分類し、追加・削除で解決先や曖昧性が変わる既存ソースだけを再評価する。basename 依存なしではその再評価を省く。変更ソースの node / edge / meta を更新し、孤立 tag / phantom を除く。
- `build --full`、初回、旧形式、保存情報欠落、canonical root・索引実効設定変更、既存 mutation 後は全量再生成する。設定のコメント・キー順・パスだけの変更と query / search 専用設定は再生成条件にしない。mutation は同じ transaction 内で再利用情報を無効化する。migrate は全量経路を保ち次回全量化する。
- 差分も完成済み DB を固有一時 DB に複製し変更後に公開する。無変更時は DB を置換せず警告・既定 origin を維持する。複製 I/O と保存リンク容量を受け入れ、性能比較に検出・複製・依存再評価を含める。
- 除外後の Markdown パスは symlink の参照先を含めて通常ファイルだけを索引に採用する。名前付きパイプなどを検出した場合、nearest と off の build は元の相対パスで警告して除外し、strict の build と全モードの migrate は失敗する。Unix では本文の読み取り時に接続を待たずに開き、開いたファイルの種別と署名を読む前に確かめる。
- 読み取り前後と公開前の一覧・署名で検知した入力変動はエラーとし旧 DB を保つ。同一 mtime / size の編集・復元、filesystem 時刻分解能以下の同サイズ変更、最終確認後の編集の完全検知は保証せず `--full` で復旧する。filesystem snapshot / lock / 全本文 hash / watcher は追加しない。
- コードフェンスはタブを展開し、有効なコンテナ接頭辞を除いた時点で字下げが 3 桁以内の行で開く。4 桁以上の開始記号は通常の本文として扱う。明示的な引用内の表は同じ深さの行に限る。認識済みの表ではセルごとに本文を解析し、リンク、インラインコード、タグ、言及の範囲はセルを越えない。位置は元のファイルの物理行と列を使う。直前の連続バックスラッシュが 0 本または偶数本の `|` はセルを区切り、奇数本の直後の `|` はセル内に残す。この抽出規則は索引解釈 version 24 で導入した。
- Markdown の明示パスは、拡張子と大小文字を保持し、正規化した論理パスと一致するノートを優先する。この変更は索引解釈 version 25 で導入した。version 26 では、YAML ブロックスカラーで書いた frontmatter のパスリンクについて、開始行から値の最終内容行までを出現範囲に保存する。version 27 では、1 段の明示的な引用内で物理行をまたぐ参照ラベルを、継続行の引用マーカーを除いて定義と照合する。索引にはリンクの原文と物理行範囲を保存する。version 28 では、表を終わらせる ATX 見出しの開始記号を 1〜6 個の `#` に限る。version 29 では、YAML 固有の改行を含む frontmatter でも、メタデータとリンクの出現に元ファイルの物理行を保存する。読み取り・差分 mutation は古い解釈の索引を再生成するまで拒否する。通常の build で未変更のノートも解析して全量再生成する。in-place migration は行わない。
- build の `--include-retargeted` は同じ解釈版の索引と比較する。解釈版が違う場合は、本文で認識したリンクの出現が変わり得るため比較しない。
- モードの記録を増分用の build 状態から独立させる。mutation が増分用の状態を無効にしても、読み手と次の build は記録されたモードを引き継げる。version 21 以降では未知または欠落した値を strict とみなさない。モードを読み出せない索引は `build --full --wikilink-mode strict` に加え、`nearest` と `off` を明示して再生成できる。一般 I/O エラーは返す。
- build は CLI、TOML、選択した既存 DB、nearest の順でモードを決める。全量方式にも同じ優先順位を使う。migrate は移行元の旧索引のモードを優先し、記録のない旧索引は strict とする。モード切替は全量再生成で原子的に公開し、失敗時は以前の公開済み世代を保つ。再生成する索引では対応する version 21 以降の保存済みの strict・nearest・off を引き継ぎ、モードを記録しない version 20 以前は strict とする。増分の再評価は source とリンク依存の組ごとに行い、同じ名前の行き先が書いたノートごとに異なっても全量の結果に揃える。nearest と off の同順位で使うディレクトリエントリの元綴りは、NFC の論理パスと別に索引へ保存する。ファイルの署名を保った綴りの変更も、リンク依存の再評価と公開前の入力確認に含める。
- 読み手と索引を更新するコマンドはデータと同じ索引世代のモードを使う。nearest と off の部分更新は、操作後の索引候補と書いたノートの位置で影響を受けるリンクを再評価する。対象と無関係なディスク上の変更を部分更新へ取り込まないため、公開済みの索引を基準にする。書き換えの規則は [ADR 0055](0055-markdown-and-wikilink-rewrites.md) に従う。
- strict の部分更新では、操作前後の索引候補で Markdown の宛先が変わる edge を再評価する。明示パスに候補が加わったときと、明示パスの候補が消えて fallback が選ばれるときの両方で、同じファイル配置を全量 build したときの宛先に揃える。move で移動先が元の実ノートを隠す場合は ADR 0055 に従って元の宛先を保つ。
- 本文の直接走査による書き換えは、選択 DB、設定、nearest の順でモードを選ぶ。`disambiguate --scan`・`simplify`・`convert`・`repair` はそのモードで現在の Vault を直接走査する。候補を古い索引の edge から取ると、build 前やディスクを編集した後の宛先と食い違うためである。書き換え後は build で索引へ反映する。

署名は内容の完全一致を証明しないが、限界と全量化を明示することで恒常的な hash I/O を導入せず、静止 Vault の意味一致と完成済み索引の公開を両立する。

ナノ秒単位の更新時刻とバイト数の組は、ノート・asset の現在の索引行に保持する。差分 build の再利用情報とは寿命が異なるため、mutation が再利用情報を無効化しても、索引と対応する署名は同じ transaction で確定する。処理の対象外のファイルと、再解析せずに移動する asset は、以前の索引の署名を引き継ぐ。status と query の本文プレビュー・リンク位置は、この署名をディスクと照合する。リンク位置はさらに [ADR 0040](0040-line-qualified-resolve.md) の本文出現を照合する。位置照会と本文編集をまたぐ snapshot は保証しない。

## Vault 書き換えの中断通知と復旧

- Vault を変更する索引操作は、最初のディスク書き込み前に、選択 DB ごとの `<db>.mutation.json` に操作・引数・開始時刻・書き込み予定の Vault 相対パスを記録する。同じディレクトリに作った固有一時ファイルを rename で公開する。JSON の `kind` と必須項目で作業記録を識別する。対象は `move`・`add`・索引版 `disambiguate`・`delete --rm`・`set` で、索引だけの変更は記録を作らない。ディレクトリの `delete --rm` は索引コミット後に削除するファイルも最初の記録に含める。
- これらの索引操作で既存ノートの内容を書き換えるときは、ファイルごとに書き込みの直前に再読し、書き込み前に想定している内容とバイト単位で照合する。内容が異なれば競合として書き込みを拒否する。照合から書き込みまでの間にエディタや同期ツールが保存すると、競合が報告されないまま、その保存内容が上書きされることがある。
- 索引コミットとディスク操作の両方が完了した場合、書き込む前に拒否した場合、巻き戻しが完了した場合は操作自身の記録を残さない。操作途中の強制終了、部分変更を残した失敗、巻き戻し失敗では記録を残す。索引コミットから記録消去までに強制終了すると通知される場合がある。OS によるロック解放後、次の書き手は残っている記録から前回の中断を知らせる。
- 記録が残っている場合、書き手（`update`・`add`・`delete`・`move`・索引版 `disambiguate`・`set`）は副作用前に、前回の操作、変更された可能性のあるパス、Git で確認して同じ DB を `mdhop build` で再生成する案内を stderr に出し、終了コード 1 で拒否する。参照操作は記録を読まない。
- `build`・`build --full` と既定 DB の `migrate` は作業記録があれば、警告を出してから全量再生成する。静止した Vault の残った内容を採用し、phantom を許す。build と既定 DB の `migrate` は、新索引の公開後に読み取った作業記録を再確認して消去する。予約名と同名の別用途ファイルは保持する。公開前の失敗では旧索引と記録を保持し、公開後の消去失敗は新索引が公開済みと報告する。記録と固有一時ファイルは選択 DB の索引資源として扱い、Vault 内にある場合は索引・ファイル走査対象から除く。

## 判断と理由

- 既定の設定ファイルは Vault root の `mdhop.toml` とし、`--config` があれば指定した一ファイルだけを読む。任意名の明示指定を許可し、既定との併読・マージ・自動検出はしない。既定欠落のみ設定なしとし、明示欠落・読取失敗・不正内容はエラー。配置引数の相対パスは cwd 基準、設定内 glob は設定場所によらず Vault 基準とする。`github.com/pelletier/go-toml/v2` を使い、CLI は標準 `flag` のままにする。設定なしでも使える状態を保つ。通常操作は旧 `mdhop.yaml` を読まず、変換・削除もしない。ノートの YAML frontmatter は `yaml.v3` で引き続き扱う。
- `init-meta` は TOML を生成・更新し、既存の設定値と明示的な型宣言を優先する。通常の table / inline table と quoted key は同じ値として扱い、再生成時の書式や任意のコメントの完全保存は約束しない。型宣言は文字列、ordered は `ordered` 配列を持つ table、profiles は table array とする。設定に Vault / DB のパス指定は設けない。
- path 条件の glob は `*` が `/` を含む任意の文字に一致する規則を使い、`[` を含む pattern はエラーとする。SQLite GLOB と Go の比較を揃え、利用上の利益が小さい character class の二重実装を避ける。tag 条件は大小文字を区別しない完全一致とする。
- build は設定の `build.exclude_paths` に従い、索引登録前にファイルを除外する。探索用の `exclude.paths` と独立して指定する。build の除外を呼び出しごとの CLI flag や別の ignore 形式には分散させない。除外先へのリンクは phantom にし、除外ノートの tag を登録しない。`DisambiguateScan` も同じ除外を適用する。mutation commands (`add` / `update` / `delete` / `move`) は DB state を操作し、build 除外による不整合は次の build で解消する。
- query の hide は表示する note / tag target と via identifier を隠す条件であり、via 条件は two-hop の経由点の適格性を決める条件である。hidden via から target を発見することは妨げない。両者を一つの除外にまとめると、表示と探索の意味が混ざるため分離する。
- query は `query.hide`、`query.via.include`、`query.via.exclude` を使う。`query.via.exclude` が無指定の場合だけ、top-level `exclude` を via 除外の fallback とする。明示空 table は fallback を無効にする。config と呼び出し条件を合成し、via では包含に加えて除外を優先する。typed `--via` は type と完全な identifier で経由点を選び、glob や basename fallback として扱わない。
- query の呼び出し条件は `--hide-path` / `--hide-tag`、`--via-path` / `--via-tag`、`--exclude-via-path` / `--exclude-via-tag` とし、設定無効化は hide と via を別々に扱う。旧 query の `--exclude` / `--exclude-tag` / `--no-exclude` を現在の interface とはしない。
- search は top-level `exclude` と CLI の `--exclude` を合成し、`--no-exclude` で設定由来の除外を無効化する。top-level の query / search 除外設定は stats / diagnose の既定除外には使わない。各コマンド固有の明示的 path filter と、build の登録除外は別の用途である。
- filter は取得結果の LIMIT 後に適用せず、可視 target の集合を確定してからページを切る。search 等の SQL filter は parameterized query とし、query の hide / via 判定は Go 側でも行う。SQL だけに限定することより、除外で返却件数や target paging の意味を壊さないことを優先する。

## 帰結

設定の parse に失敗すれば build を含む利用コマンドは失敗する。build の除外先を含む basename collision は診断の対象外になる。表示だけ隠す操作と探索自体から外す操作を独立して指定できる。character class の拡張や旧設定の移行操作はこの判断に含めない。

## 索引・設定の独立配置と公開

`--vault`・`--db`・`--config` は独立した配置引数とする。Vault は未指定時 cwd、DB は未指定時 `<cache>/mdhop/vaults/<vault-hash>/index.sqlite`。core へ配置値を明示的に渡し、Vault を DB・設定から推定しない。書き換え scan が参照する DB の情報は wikilink モードに限る。設定生成は DB を開かない。明示 `--db` の scan は build と同じく DB の親を読み、実名と `os.SameFile` で DB と補助ファイル・一時ファイルを走査から除く。配置から実名を取得できない場合は、明示パスから組み立てた予約名を走査の除外に使う。索引のモードを確認できず、DB がないことも確認できない場合はファイルの書き換えを拒否する。書き込みを行わない dry-run は、配置を確認できない場合に設定のモードを使い、設定がなければ nearest として候補を調べる。設定生成は既定 DB の場所を調べない。`init-meta` の設定読込・raw TOML 読込・`--write` は同じ設定先を使い、書出しの一時ファイルもそのディレクトリに置く。

build は指定 DB の親ディレクトリで固有の一時 DB を作り、transaction の commit と接続 close の成功後に同一ディレクトリの rename で公開する。旧 DB は失敗時に保持し、外部 DB の利用では Vault 内へ書き込まない。選択 DB・SQLite 補助ファイル・build 一時 DB・`<db>.lock` は索引入力・status の走査候補・directory delete/move のディスク走査対象から除く。ノート操作で DB 保存先を削除・移動しない。

Ubuntu・macOS のローカル filesystem の rename では、置換前から接続済みの reader は旧ファイルを、置換後の新規 reader は新ファイルを参照する。一つの操作中に追加接続が別世代を開かないよう、DB pool は最大一接続・一 idle 接続を保持し、接続の有効期限を設けない。SQLite URI の予約文字は filesystem path として escape する。並行参照と build を実 SQLite integration test で確認する。ネットワーク filesystem・非 Unix OS の原子的置換は保証しない。

`status`・`stats`・`diagnose`・`query`・`search`・`mentions`・`inspect`・`graph`・`resolve`・`reachable`・`meta-check`・`meta-validate` は、版・スキーマ検査から最後の索引 SQL まで1つの読み取りトランザクションを使う。各呼び出しの索引情報は同じ公開世代の同じコミット済み時点から取得する。本文は現時点のディスクから読み、プレビューの stale 検査を維持する。

SQLite の各物理接続に `busy_timeout=5000` を設定する。読み取りに阻まれたコミットは、待機中に読み取りが終われば成功し、期限を過ぎると索引をコミットせず `SQLITE_BUSY` を返す。コミット待機に阻まれた新規の読み取りも、版検査を含めて有限に待機し、期限を過ぎると `SQLITE_BUSY` を返す。

選択 DB の親ディレクトリを作り、隣の `<db>.lock` を非ブロッキングで排他取得する。
対象は増分・全量 build、migrate、update、delete、move、add、索引版 disambiguate、set とする。
中断記録や索引・設定・入力を調べる前から、公開・コミット・巻き戻し・作業記録の消去と後始末まで保持する。
set の索引更新も同じ取得区間で行う。競合した書き手はパスと再試行案内を stderr に出し、終了コード 1 で止まる。
読取・DB を使わない操作はこのロックを取らない。
migrate はロックを作る前に、DB とその親ディレクトリの既存部分のシンボリックリンクを解決する。そのパスが移行元・設定先と一致する場合や、旧 `.mdhop` またはその解決先と一致するか配下にある場合は拒否する。ロック取得前に存在した旧ディレクトリを、移行の後始末の対象とする。
設定先が同じロックファイルを指す配置は、シンボリックリンク経由やファイルシステムが同じとみなす別表記も含めて拒否する。既存のロックとの競合を先に報告する。ロックが未作成で名前の同一性を確かめる必要がある場合は、親と同じファイルシステム上の一時ディレクトリで照合し、衝突する配置をロック作成前に拒否する。DB の親ディレクトリを作成したときは、既存のシンボリックリンクが解決されるようになることがあるため、ロックを作る前に配置を確認し直す。設定パスの親はファイルシステムに解決させる。親のシンボリックリンクと `..` の順序を保って実体を照合する。

darwin・linux・freebsd・netbsd・openbsd・dragonfly は `Flock`、Windows は `LockFileEx` を使う。
他の OS では書き手にロック未対応エラーを返す。プロセスの強制終了時は OS が解放する。
解放後もファイルを保持し、書き手間で同じファイルを使う。Windows は CI と動作保証の範囲外とする。
ロックパスの末尾のシンボリックリンクは拒否する。同じ Vault を別の DB から並行操作する場合は範囲外とする。

DB を使う操作は開始時に DB の親ディレクトリを読み、DB と既存の補助ファイルの実名を確定する。ファイルシステムの照合で、一致するエントリ名を選ぶ。候補が複数ある場合はバイト一致する名前を優先する。指定名とバイト一致する候補がなければ、該当する候補をすべて走査対象から除く。この重なりでは、指定された綴りで DB にアクセスする。未作成の場合や、親を一覧する権限はないが指定パスにアクセスできる場合も、指定された名前を使う。末尾のシンボリックリンクはディレクトリエントリとして扱う。

既存の補助ファイルには実名を使う。未作成の補助ファイルと固有一時ファイルは DB の実名を基準に命名する。build と status を含む走査では、Vault パスを正規化する前に、同じ親ディレクトリにある実名と予約接頭辞に共通の判定で照合する。ハードリンクは別のファイルとして asset に登録する。一般ファイルの Vault 内の論理パスには従来の正規化を適用する。

DB が存在する場合は、実名解決時に親ディレクトリの一時ファイル名から接尾辞を外し、残った名前が DB 本体か作業記録と同じファイルを指せば、その一時ファイルを走査から除く。作業記録が未作成でも、その予約接尾辞も外した名前が DB 本体を指せば除く。

DB 複製は共通ロックの保持中に行い、SQLite 接続で完成済み DB を読んだ後に閉じてコピーする。raw file の複製は進行中の書込 transaction をまたがない（[SQLite の複製時の制約](https://www.sqlite.org/howtocorrupt.html#backup_or_restore_while_a_transaction_is_active)）。

判断は [SQLite URI filename](https://www.sqlite.org/uri.html)、[Go database/sql connection pool](https://pkg.go.dev/database/sql#DB.SetMaxOpenConns)、[Go os.Rename](https://pkg.go.dev/os#Rename) の仕様と実装・test に照合した。

## 既定キャッシュ

Vault へ内部ファイルを書き込まず使えるよう、既定索引はユーザーのキャッシュへ置く。`<cache>` は空でない絶対パスの `XDG_CACHE_HOME` を使い、未設定・空・相対パスなら `~/.cache` を使う。macOS でも同じ規則とし、OS 固有の cache directory は使わない。Vault root を絶対パス化し symlink を解決した実体パスの SHA-256（全長・小文字 hex）を識別子とする。同じ実体の別表記は同じ索引、移動した Vault は別の索引とする。設定内容・設定先は識別子に含めず、異なる索引設定の併用は `--db` で分ける。

明示 DB の相対パスは従来どおり cwd 基準で、既定 cache や home の取得には依存しない。Vault 実体パスや home の解決失敗は error として返し、旧保存先へ fallback しない。キャッシュ欠落は `build` による再生成を案内し、通常操作は旧 `.mdhop/` を利用・移行・削除しない。旧配置からの移行は別の明示操作で扱う。

## 既定キャッシュの一覧と生成元

既知の Vault を指定して実効パスを返す `paths` は設けない。必要なのは、元の Vault を指定せず、保存済みキャッシュの場所・使用量・生成元を比較して削除候補を選べる操作である。独立した配置指定と共通のパス解決は維持する。

`mdhop cache-list [--format json|text]` は Vault・DB・config・位置引数を受け付けず、現在の cache root の `mdhop/vaults/` 直下だけを読み取る。64 桁小文字 hex の実ディレクトリを絶対パス昇順に列挙し、hash 名の symlink は含めない。過去の cache root や外部 DB の registry・横断探索は持たない。

既定索引を生成する build / migrate は、hash と同じ絶対パス化・symlink 解決後の Vault root だけを `origin.json` の `{"vault":"/absolute/vault/path"}` に記録する。明示 DB は保存先によらず記録を作成・更新しない。記録は固有一時ファイルから rename で置換し、DB 公開前に書き込みを終える。記録失敗時にも旧 DB を保持するが、DB と記録の複数ファイル transaction は導入せず、DB 公開の失敗時には記録が先に残り得る。選択した既定索引の origin と固有一時ファイルも、索引資源として走査・mutation から除く。明示 DB 隣の同名ユーザーファイルは保護対象にしない。

容量・存在状態・日時・全体対応表は保存しない。Vault の移動・削除後も生成時のパスを保持し、旧キャッシュの記録欠落は既定再 build まで生成元不明とする。一覧は記録欠落以外の I/O・JSON 読込エラーを返し、保存された Vault の現在の存在は調べず、パスを再解決しない。

使用量は Ubuntu / macOS の filesystem が報告する割当ブロック数 × 512 bytes の合計とする。フォルダ自身と全子孫の file・directory・symlink entry を含み、symlink 参照先は辿らず、hardlink は entry ごとに数える。DB・SQLite 補助ファイル・一時ファイル・origin は一つのフォルダ項目に集計する。測定は一覧時に行い、共有 extent・圧縮や並行変更による削除時回収容量との完全一致は保証しない。

text は絶対フォルダパスの次行に `size: <IEC unit>  original: <vault or unknown>` を表示し、項目間を空行で区切る。JSON は `cache_path`・丸め前の `size_bytes`・`vault` の配列で、記録欠落の `vault` は null。空一覧は空 text / `[]`。一覧はディレクトリ・DB・記録を作成・更新しない（読取による OS の atime は対象外）。キャッシュは再生成可能で、mdhop が使用していないときにフォルダごと削除し、必要時に build で再生成できる。削除機能・監視は設けない。

測定は [Go filepath.WalkDir](https://pkg.go.dev/path/filepath#WalkDir) の非 symlink 追跡、[Linux stat(2)](https://raw.githubusercontent.com/mkerrisk/man-pages/master/man2/stat.2) と [macOS stat(2)](https://developer.apple.com/library/archive/documentation/System/Conceptual/ManPages_iPhoneOS/man2/stat.2.html) にある `st_blocks` の 512-byte 単位を実装・test と照合した。
