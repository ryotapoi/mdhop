# 機械で強制している規則

規則を足す・直すときはこの表も更新する。文章だけの規則が破られたら、表の段より上（構造・型・検査）で直す。

| 規則 | 強制しているもの |
| --- | --- |
| CLI は index の操作とパス解決を持たない | `depguard`（`cli-index-and-paths`）、`TestSourceBoundariesOutsideLintCoverage` |
| core はプロセスの終了・端末入出力・flag 解析を持たない | `depguard`（`internal-flag-parsing`）、`forbidigo`、`TestSourceBoundariesOutsideLintCoverage` |
| testutil は本番コードから使わない | `depguard`（`test-helpers`）、`TestSourceBoundariesOutsideLintCoverage` |
| `internal/disk` の読み取りハンドルは読み取り専用。Vault の書き込みは `internal/mutation/internal/vaultfs`、索引の書き込みは `Locations` に由来する `indexfs.Path` を使う | Go の型検査と `internal` の import 境界、`TestFilesystemBoundaries` |
| OS のファイル操作は用途ごとに許可する。低水準の OS import は `internal/disk` 配下に置く | `TestFilesystemBoundaries` |
| ディスクパスへの変換は `internal/disk`、`internal/vaultpath`、`Locations` を通す。既定の cache は `DefaultCacheDir`、旧 `.mdhop` は migrate と build の走査除外でのみ扱う | `TestFilesystemBoundaries` |
| 有効な lint 抑制に linter 名と理由を書き、抑制自体の検査を無効にしない | `nolintlint`、`TestLintSuppressionGuard` |
| 定数の書式で値を `%q` で埋め込むエラーは `diagnostic.Errorf` で作る | `TestQuotedErrorValuesUseDiagnosticErrorf` |
| ADR への具体的な参照は現行の決定を指し、文書と Go ソースは規則や挙動を名前で示す | `TestNoReferencesToSupersededDecisions`、`TestNoUndefinedShorthand` |
| `move --force` は未知の flag として拒否し、通常の書き換え対象の link type はコマンド間の共通判定を使う | `TestMoveRejectsForceAsUnknownFlag`、`TestRewriteCommandsUseSharedLinkTypes` |
| リンク種別の判定は属性表を使う。LinkType は比較できず、保存名や書き換え箇所の外で Syntax を比較することも禁止する | Go の型検査、`TestLinkTypeTraitsPinned`、`TestLinkTypesAreClassifiedByTraits` |
| 補助検査が走査する `cmd` と `internal` には、それぞれ検査対象の Go ファイルが存在する | `internal/conventions/source_test.go` のソース収集 |
| `AGENTS.md`、`docs`、`.agents/skills` にはそれぞれ検査対象の Markdown が存在し、agent 向け文書が名指すファイル・識別子・リンク先は実在する | `TestAgentInstructionsReferenceExistingCode` |
| `cmd/mdhop` の main パッケージには `reserveProcessOutput` が存在し、`os.Stdout` / `os.Stderr` を差し替えるテストは並列にしない | `reserveProcessOutput`、`TestProcessOutputReplacementsRejectParallelTests` |
| CLI のコマンド・flag と JSON の出力フィールド・型を golden で固定する | `TestCLIFlagsGolden`、`TestJSONOutputGolden` |
| index の schema と実 build の結果を固定する。既存ケース（Vault 外の参照の除外を含む）の結果や schema が変わったら `indexInterpretationVersion` を上げる | `TestIndexSchemaChangeRaisesInterpretationVersion`、`TestInterpretationPinsMatchCurrentBuild`、`TestInterpretationPinsPreserveHistory` |
| 解釈版は追記順を保ち、既存の版行とケース名を保持する | `TestInterpretationPinsPreserveHistory` |
| Go のコメント行数をファイルごとの上限と一致させ、基準コミットから上限を増やさない | `TestCommentBudget` |
| 増分 build と mutation 後の index は、全量 build と全列で一致する | `buildSemantics`（新しい表は比較対象か増分用の状態かの分類を求める） |
| fuzz の seed は skip せずに検査まで届く | `failSkippedSeed` |
| ルートの module 定義は Go が読み取る依存と一致し、cgo を無効にして動作する | `scripts/verify.sh` の `tidy` と `test-without-cgo` |
| テストは TMPDIR にファイルを残さない | `scripts/verify.sh`（CI も同じ script を実行する） |

基準コミットを参照する検査はローカルで `MDHOP_COMMENT_BUDGET_BASE` を優先し、未指定なら upstream を使う。CI は PR の base または push 前のコミットを渡す。新しい ref の全ゼロ SHA では `origin/main` との merge-base を使う。mutation links と incremental build の 400 seed 検査は、同じ基準からの変更パスに応じて strict と nearest を実行する。rename は旧名と新名の両方を判定する。

Go の宣言や参照先は `go/types` で照合する。lint の対象外になった別 OS のソースと、lint が見落とす import literal の綴りは、補助検査が既存の lint 設定に沿って検査する。
