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
- モードの記録を増分用の build 状態から独立させる。mutation が増分用の状態を無効にしても、読み手と次の build は記録されたモードを引き継げる。version 21 以降では未知または欠落した値を strict とみなさない。モードを読み出せない索引は `build --full --wikilink-mode strict` に加え、`nearest` と `off` を明示して再生成できる。一般 I/O エラーは返す。
- build は CLI、TOML、選択した既存 DB、nearest の順でモードを決める。全量方式にも同じ優先順位を使う。migrate は移行元の旧索引のモードを優先し、記録のない旧索引は strict とする。モード切替は全量再生成で原子的に公開し、失敗時は以前の公開済み世代を保つ。再生成する索引では対応する version 21 以降の保存済みの strict・nearest・off を引き継ぎ、モードを記録しない version 20 以前は strict とする。増分の再評価は source とリンク依存の組ごとに行い、同じ名前の行き先が書いたノートごとに異なっても全量の結果に揃える。nearest と off の同順位で使うディレクトリエントリの元綴りは、NFC の論理パスと別に索引へ保存する。ファイルの署名を保った綴りの変更も、リンク依存の再評価と公開前の入力確認に含める。
- 読み手と索引を更新するコマンドはデータと同じ索引世代のモードを使う。nearest と off の部分更新は、操作後の索引候補と書いたノートの位置で影響を受けるリンクを再評価する。対象と無関係なディスク上の変更を部分更新へ取り込まないため、公開済みの索引を基準にする。書き換えの規則は [ADR 0055](0055-markdown-and-wikilink-rewrites.md) に従う。
- strict の部分更新では、操作前後の索引候補で Markdown の宛先が変わる edge を再評価する。明示パスに候補が加わったときと、明示パスの候補が消えて fallback が選ばれるときの両方で、同じファイル配置を全量 build したときの宛先に揃える。move で移動先が元の実ノートを隠す場合は ADR 0055 に従って元の宛先を保つ。
- 本文の直接走査による書き換えは、選択 DB、設定、nearest の順でモードを選ぶ。`disambiguate --scan`・`simplify`・`convert`・`repair` はそのモードで現在の Vault を直接走査する。候補を古い索引の edge から取ると、build 前やディスクを編集した後の宛先と食い違うためである。書き換え後は build で索引へ反映する。

署名は内容の完全一致を証明しないが、限界と全量化を明示することで恒常的な hash I/O を導入せず、静止 Vault の意味一致と完成済み索引の公開を両立する。

ナノ秒単位の更新時刻とバイト数の組は、ノート・asset の現在の索引行に保持する。差分 build の再利用情報とは寿命が異なるため、mutation が再利用情報を無効化しても、索引と対応する署名は同じ transaction で確定する。処理の対象外のファイルと、再解析せずに移動する asset は、以前の索引の署名を引き継ぐ。status と query の本文プレビュー・リンク位置は、この署名をディスクと照合する。リンク位置はさらに [ADR 0040](0040-line-qualified-resolve.md) の本文出現を照合する。位置照会と本文編集をまたぐ snapshot は保証しない。

## Vault 書き換えの中断通知と復旧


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
