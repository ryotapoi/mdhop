# 機械で強制している規則

規則を足す・直すときはこの表も更新する。文章だけの規則が破られたら、表の段より上（構造・型・検査）で直す。

| 規則 | 強制しているもの |
| --- | --- |
| CLI は index の操作とパス解決を持たない | `depguard`（`cli-index-and-paths`）、`TestSourceBoundariesOutsideLintCoverage` |
| core はプロセスの終了・端末入出力・flag 解析を持たない | `depguard`（`internal-flag-parsing`）、`forbidigo`、`TestSourceBoundariesOutsideLintCoverage` |
| SQLite の接続は `internal/indexdb` に置く。通常の読み取りは公開索引を `mode=ro` で開き、一つの読み取り用 transaction を使う | `TestOnlyIndexDBImportsSQL`、`OpenRead` の接続設定と `beginRead`、`TestExistingIndexLiteralPathSupportsReadsAndWrites`、`TestReplayConcurrentIndex` |
| `Reader` の接続と transaction は package 内に閉じる。`Reader` と `Querier` のメソッド集合には `Exec` を含めない。書き手も `Querier` を実装できる | Go compiler の package 境界と型検査 |
| 検索の一時表とプレビューの私有コピーは専用の操作を使う | `TestSearchSelectsFortyThousandMetadataKeysWithoutWritableTemp`、`TestPlanAddPreservesHotRollbackJournal` |
| SQL に埋め込む enum の値は Go の正本から導き、`IN` の断片は `internal/indexdb/sqlfrag.go` に集める。多数の ID・キーでも取得結果を保ち、検索のメタデータ取得でノード ID 索引を使う | `TestNoEnumLiteralsInStrings`、`TestQueryFetchesFortyThousandLinkEdges`、`TestSearchSelectsFortyThousandMetadataKeysWithoutWritableTemp`、`TestSearchUsesNodeIDIndex` |
| testutil は本番コードから使わない | `depguard`（`test-helpers`）、`TestSourceBoundariesOutsideLintCoverage` |
| `internal/disk` の読み取りハンドルは読み取り専用。Vault の書き込みは `internal/mutation/internal/vaultfs`、公開索引の書き込みは `Locations` に由来する `indexfs.Path` を使う。私有コピーの一時パスは `internal/indexdb` が作る | Go compiler の型検査と `internal` package の境界、`TestFilesystemBoundaries` |
| OS のファイル操作は用途ごとに許可する。低水準の OS import は `internal/disk` 配下に置く | `TestFilesystemBoundaries` |
| ディスクパスへの変換は `internal/disk`、`internal/vaultpath`、`Locations` を通す。索引の私有コピーを置く一時ディレクトリの変換は `internal/indexdb` に置く。既定の cache は `DefaultCacheDir`、旧 `.mdhop` は migrate と build の走査除外でのみ扱う | `TestFilesystemBoundaries` |
| 有効な lint 抑制に linter 名と理由を書き、抑制自体の検査を無効にしない | `nolintlint`、`TestLintSuppressionGuard` |
| 定数の書式で値を `%q` で埋め込むエラーは `diagnostic.Errorf` で作る | `TestQuotedErrorValuesUseDiagnosticErrorf` |
| 文書と Go ソースは廃止した ADR を参照せず、規則や挙動を名前で示す | `TestNoReferencesToDecisions`、`TestNoUndefinedShorthand` |
| 却下した `move --force` と `query --exclude` は登録しない。通常の書き換え対象の link type はコマンド間の共通判定を使う | `TestRejectedFlagsAbsent`、`TestMoveRejectsForceAsUnknownFlag`、`TestRewriteCommandsUseSharedLinkTypes` |
| リンク種別の判定は属性表を使う。LinkType は比較できず、保存名や書き換え箇所の外で Syntax を比較することも禁止する | Go の型検査、`TestLinkTypeTraitsPinned`、`TestLinkTypesAreClassifiedByTraits` |
| リンクは `linkparse.Link` としてパーサーが作る。本文と frontmatter の字句・位置をそれぞれの構文で解釈する | Go の非公開フィールド、`FuzzBodyParseConsistency`、`TestParseFrontmatterWikilinkQuoted` |
| 解決順・basename 選択・Vault 外の判定を `resolution` に集める。登録済み map は検証した結果を使う。候補供給型は全量 build との比較で実行する | `CandidateSource`、`Builder.Seal`、`Validated`、`TestSelectBasenameTable`、`TestResolverBackendsAgree`、`TestResolverCandidateSourcesAreCovered`、`TestLinkSemanticsPackagesStayPure` |
| basename の SQL は上位集合を取得し、Go のキーで一致を判定する。タグは正規化済みのノードキーで引く | `TestSQLCaseFoldingPreservesUnicodeCandidates`、`TestBasenameUnicodeAndLiteralCandidates`、`TestTagLookupIgnoresCase` |
| 補助検査が走査する `cmd` と `internal` には、それぞれ検査対象の Go ファイルが存在する | `internal/conventions/source_test.go` のソース収集 |
| `AGENTS.md`、`docs`、`.agents/skills` にはそれぞれ検査対象の Markdown が存在し、agent 向け文書が名指すファイル・識別子・リンク先は実在する | `TestAgentInstructionsReferenceExistingCode` |
| 文書が名指すテストは完全一致の実在テストを指す。契約・境界のテストは要件からコードスパンで名指す | `TestAgentInstructionsReferenceExistingCode`、`TestContractTestsNamedInRequirements` |
| meta-check の参照検査と meta-validate の schema 検査を分離し、diagnose にも schema 検査を入れない | `TestMetaCommandsStayApart` |
| プロセス出力を差し替えるテストは共通 helper で並列実行を拒み、処理終了時にストリームを復元する | `CaptureProcessOutput`、`WithProcessOutput`、`TestProcessOutputReplacementsRejectParallelTests`、`TestCaptureProcessOutputRejectsParallelTests` |
| 同じテストバイナリを子プロセスとして実行するときは共通の入口を使う | `ChildCommand`、`TestChildProcessesUseChildCommand` |
| ファイルシステムの性質は実際に観測する。残るテストの skip、OS 分岐、ビルド条件にはその箇所に理由を置く | `ObserveFS`、`TestSkipsHaveReasons` |
| semver、move の本文リンク、path glob の期待値を対応する本番実装から独立して求める | `oracleForbids`、`TestOraclesAvoidProductionFunctions` |
| 書き換え前に操作を拒否するケースは Vault と索引が変わらないことを確認する | `AssertVaultUntouched`、`TestRejectionTestsUseAssertVaultUntouched` |
| CLI のコマンド・flag と JSON の出力フィールド・型を golden で固定する | `TestCommandFlagsPinned`、`TestJSONOutputGolden` |
| CLI の JSON 結果は配列と選択状態を型で表現する | `TestJSONResultSlicesAreTyped` |
| CLI の text formatter は最初の書き込み失敗を保持する writer を受け取り、端末用の値は制御文字・引用・不正 UTF-8 の扱いを保つ | `TestFormattersTakeTextErrorWriter`、`TestTextFormatterStopsAfterShortWrite`、`FuzzTerminalText` |
| index の schema と実 build の結果を固定する。既存ケース（Vault 外の参照の除外を含む）の結果や schema が変わったら `InterpretationVersion` を上げる | `TestIndexSchemaChangeRaisesInterpretationVersion`、`TestInterpretationPinsMatchCurrentBuild`、`TestInterpretationPinsPreserveHistory` |
| 解釈版は追記順を保ち、既存の版行とケース名を保持する | `TestInterpretationPinsPreserveHistory` |
| Go の通常コメントは全ファイル 0 行。基準コミットから上限を増やさない | `TestCommentBudget` |
| 書き換えは一つのセッションで全候補を検証してから一括で適用する。add・move・索引版 disambiguate のリンク意味保存の検査結果は適用する計画と索引に結び付ける | `Session.Prepare`、`Session.Execute`、`TestPlanRequiresCheckedLinkMeaningForItsPlanAndIndex`、`TestMutationCapabilityViolationsForFixtures` |
| scan の取得と適用は `scan_rewrite.go` に置く。索引 mutation の取得・設定 snapshot と計画の確定・適用は対応する入口に置く。build と migrate は用途ごとの回復 writer を使う | `TestFilesystemBoundaries`、`TestMutationCapabilityViolationsForFixtures` |
| 設定を使う書き手はロック内で設定を読み込む。移行と中断記録の消去は対応するロック、directory delete の掃除は索引コミットに従う。設定を兼ねるノートの set は、ファイル置換後・索引更新前に保存済みの候補 TOML を検査する | `TestMutationStages`、`TestRecoveryWritersRejectSideEffectsOutsideTheirLock`、`TestDelete_DirRm_AssetCleanupErrorAfterDBUpdate`、`TestSetRechecksConfigWhenTheNoteIsTheConfig` |
| 確認済み build 入力の型は確認と公開を行うファイルに置く | `TestMutationStages` |
| query・search・mentions はオプションを検証した request で索引を開く。CLI の設定エラーと query の entry 診断の優先順位を保つ | `QueryRequest`、`SearchRequest`、`MentionsRequest`、`TestReadRequestsPreserveConfigErrorPriority`、`TestQueryEntryDiagnosticsFollowIndexValidation` |
| 増分 build と mutation の索引は、同じ登録集合を全量 build した索引と比較する。比較できない mutation テストには当該箇所に理由を書く | `buildSemantics`、`runMutation`、`TestMutationTestsUseRunMutation` |
| 設定項目ごとに build の fingerprint に含めるかと理由を検査する | `TestBuildFingerprintClassifiesConfigFields` |
| fuzz の seed は skip せずに検査まで届く。mutation の seed 一式は必須の書き換え経路すべてを通る | `TestFuzzTargetsUseHarness`、`failSkippedSeed`、`TestRandomMutationLinks` の `requiredReaches` |
| ルートの module 定義は Go が読み取る依存と一致し、cgo を無効にして動作する | `scripts/verify.sh` の `tidy` と `test-without-cgo` |
| テストは TMPDIR にファイルを残さない | `scripts/verify.sh`（CI も同じ script を実行する） |

基準コミットを参照する検査はローカルで `MDHOP_COMMENT_BUDGET_BASE` を優先し、未指定なら upstream を使う。CI は PR の base または push 前のコミットを渡す。新しい ref の全ゼロ SHA では `origin/main` との merge-base を使う。mutation links と incremental build の 400 seed 検査は、同じ基準からの変更パスに応じて strict と nearest を実行する。rename は旧名と新名の両方を判定する。`internal/indexdb`、`internal/linkparse`、`internal/resolution` は単独の変更でも両方の検査を実行する（`TestCISeedPathsForIndexAndResolverPackages`）。

Go の宣言や参照先は `go/types` で照合する。lint の対象外になった別 OS のソースと、lint が見落とす import literal の綴りは、補助検査が既存の lint 設定に沿って検査する。
