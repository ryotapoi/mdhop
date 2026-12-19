# 機械で強制している規則

規則を足す・直すときはこの表も更新する。文章だけの規則が破られたら、表の段より上（構造・型・検査）で直す。

| 規則 | 強制しているもの |
| --- | --- |
| CLI は index の操作とパス解決を持たない | `depguard`（`cli-index-and-paths`） |
| core はプロセスの終了・端末入出力・flag 解析を持たない | `depguard`（`internal-flag-parsing`）、`forbidigo` |
| 通常の読み取りは公開索引を `mode=ro` で開き、一つの読み取り用 transaction を使う | `OpenRead` の接続設定と `beginRead`、`TestExistingIndexLiteralPathSupportsReadsAndWrites`、`TestReplayConcurrentIndex` |
| `Reader` の接続と transaction は package 内に閉じる。`Reader` と `Querier` のメソッド集合には `Exec` を含めない。書き手も `Querier` を実装できる | Go compiler の package 境界と型検査 |
| 検索の一時表とプレビューの私有コピーは専用の操作を使う | `TestSearchSelectsFortyThousandMetadataKeysWithoutWritableTemp`、`TestPlanAddPreservesHotRollbackJournal` |
| 多数の ID・キーでも取得結果を保ち、検索のメタデータ取得でノード ID 索引を使う | `TestQueryFetchesFortyThousandLinkEdges`、`TestSearchSelectsFortyThousandMetadataKeysWithoutWritableTemp`、`TestSearchUsesNodeIDIndex` |
| testutil は本番コードから使わない | `depguard`（`test-helpers`） |
| `internal/disk` の読み取りハンドルは読み取り専用。Vault の書き込みは `internal/mutation/internal/vaultfs`、公開索引の書き込みは `Locations` に由来する `indexfs.Path` を使う。私有コピーの一時パスは `internal/indexdb` が作る | Go compiler の型検査と `internal` package の境界、`TestFilesystemBoundaries` |
| OS のファイル操作は用途ごとに許可する。低水準の OS import は `internal/disk` 配下に置く | `TestFilesystemBoundaries` |
| ディスクパスは `disk.Path` で表す。文字列を受け取る `disk.FromOS` は、Vault や設定の OS パス、symlink の参照先、一時ファイル名などを取り込む許可箇所で使う。索引の私有コピーを置く一時ディレクトリの取り込みは `internal/indexdb` に置く。既定の cache は `DefaultCacheDir`、旧 `.mdhop` は migrate と build の走査除外でのみ扱う | `TestFilesystemBoundaries` |
| 有効な lint 抑制に linter 名と理由を書く | `nolintlint` |
| 定数の書式で値を `%q` で埋め込むエラーは `diagnostic.Errorf` で作る | `TestQuotedErrorValuesUseDiagnosticErrorf` |
| 文書と Go ソースは廃止した ADR を参照しない | `TestNoReferencesToDecisions` |
| 却下した `move --force` は受け付けない。通常の書き換え対象の link type はコマンド間の共通判定を使う | `TestMoveRejectsForceAsUnknownFlag`、`TestRewriteCommandsUseSharedLinkTypes` |
| リンク種別の判定は属性表を使う。LinkType は比較できず、保存名や書き換え箇所の外で Syntax を比較することも禁止する | Go の型検査、`TestLinkTypeTraitsPinned`、`TestLinkTypesAreClassifiedByTraits` |
| リンクは `linkparse.Link` としてパーサーが作る。本文と frontmatter の字句・位置をそれぞれの構文で解釈する | Go の非公開フィールド、`FuzzBodyParseConsistency`、`TestParseFrontmatterWikilinkQuoted` |
| 引用やリストのコンテナを除いた位置からスペースやタブで 4 列以上字下げしたフェンス記号は、コードブロックを開閉しない | `unindentFenceLine`、`TestContainerFenceScopeAndDelimiters` |
| 解決順・basename 選択・Vault 外の判定を `resolution` に集める。登録済み map は検証した結果を使う。候補供給型は全量 build との比較で実行する | `CandidateSource`、`Builder.Seal`、`Validated`、`TestSelectBasenameTable`、`TestResolverBackendsAgree`、`TestResolverCandidateSourcesAreCovered` |
| basename の SQL は上位集合を取得し、Go のキーで一致を判定する。タグは正規化済みのノードキーで引く | `TestSQLCaseFoldingPreservesUnicodeCandidates`、`TestBasenameUnicodeAndLiteralCandidates`、`TestTagLookupIgnoresCase` |
| 補助検査が走査する `cmd` と `internal` には、それぞれ検査対象の Go ファイルが存在する | `internal/conventions/source_test.go` のソース収集 |
| `AGENTS.md`、`docs`、`.agents/skills` にはそれぞれ検査対象の Markdown が存在し、agent 向け文書が名指すファイル・識別子・リンク先は実在する | `TestAgentInstructionsReferenceExistingCode` |
| 文書が名指すテストは完全一致の実在テストを指す。契約・境界のテストは要件からコードスパンで名指す | `TestAgentInstructionsReferenceExistingCode`、`TestContractTestsNamedInRequirements` |
| プロセス出力を差し替える共通 helper は並列実行を拒み、処理終了時にストリームを復元する | `CaptureProcessOutput`、`WithProcessOutput`、`TestCaptureProcessOutputRestoresStreamOnErrorAndPanic` |
| CLI のコマンド・flag と JSON の出力フィールド・型を golden で固定する | `TestCommandFlagsPinned`、`TestJSONOutputGolden` |
| CLI の text formatter は最初の書き込み失敗を保持する writer を受け取り、端末用の値は制御文字・引用・不正 UTF-8 の扱いを保つ | `TestFormattersTakeTextErrorWriter`、`TestTextFormatterStopsAfterShortWrite`、`FuzzTerminalText` |
| index の schema と実 build の結果を固定する。既存ケース（Vault 外の参照の除外を含む）の結果や schema が変わったら `InterpretationVersion` を上げる | `TestIndexSchemaChangeRaisesInterpretationVersion`、`TestInterpretationPinsMatchCurrentBuild` |
| Go のソースに通常のコメントを置かない（`//go:` 指令、`//nolint`、生成コードの印を除く） | `TestGoSourcesHaveNoComments` |
| 書き換えは一つのセッションで全候補を検証してから一括で適用する。add・move・索引版 disambiguate のリンク意味保存の検査結果は適用する計画と索引に結び付ける | `Session.Prepare`、`Session.Execute`、`TestPlanRequiresCheckedLinkMeaningForItsPlanAndIndex` |
| scan の取得と適用は `scan_rewrite.go` に置く。索引 mutation の取得・設定 snapshot と計画の確定・適用は対応する入口に置く。build と migrate は用途ごとの回復 writer を使う | `TestFilesystemBoundaries` |
| 設定を使う書き手はロック内で設定を読み込む。移行と中断記録の消去は対応するロック、directory delete の掃除は索引コミットに従う。設定を兼ねるノートの set は、ファイル置換後・索引更新前に保存済みの候補 TOML を検査する | `TestRecoveryWritersRejectSideEffectsOutsideTheirLock`、`TestDelete_DirRm_AssetCleanupErrorAfterDBUpdate`、`TestSetRechecksConfigWhenTheNoteIsTheConfig` |
| query・search・mentions はオプションを検証した request で索引を開く。CLI の設定エラーと query の entry 診断の優先順位を保つ | `QueryRequest`、`SearchRequest`、`MentionsRequest`、`TestReadRequestsPreserveConfigErrorPriority`、`TestQueryEntryDiagnosticsFollowIndexValidation` |
| 増分 build と mutation の索引は、同じ登録集合を全量 build した索引と比較する。比較できない mutation テストには当該箇所に理由を書く | `buildSemantics`、`runMutation`、`TestMutationTestsUseRunMutation` |
| 設定項目ごとに build の fingerprint に含めるかと理由を検査する | `TestBuildFingerprintClassifiesConfigFields` |
| fuzz の seed は skip せずに検査まで届く。mutation の seed 一式は必須の書き換え経路すべてを通る | `failSkippedSeed`、`TestRandomMutationLinks` の `requiredReaches` |
| ルートの module 定義は Go が読み取る依存と一致し、cgo を無効にして動作する | `scripts/verify.sh` の `tidy` と `test-without-cgo` |
| 日英の変更履歴で、1 行の箇条書きに複数の文を含む項目を各言語で増やさない | `scripts/check-changelog.sh`（手元では HEAD、CI では seed 検査と同じ基準からの差分） |
| テストは TMPDIR にファイルを残さない | `scripts/verify.sh`（CI も同じ script を実行する） |

CI の mutation links と incremental build の 400 seed 検査は、PR の base または push 前のコミット（新しい ref の全ゼロ SHA では `origin/main` との merge-base）からの変更パスに応じて strict と nearest を実行する。rename は旧名と新名の両方を判定する。`internal/indexdb`、`internal/linkparse`、`internal/resolution` は単独の変更でも両方の検査を実行する。

Go の宣言や参照先は `go/types` で照合する。
