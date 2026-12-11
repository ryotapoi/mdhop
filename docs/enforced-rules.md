# 機械で強制している規則

規則を足す・直すときはこの表も更新する。文章だけの規則が破られたら、表の段より上（構造・型・検査）で直す。

| 規則 | 強制しているもの |
| --- | --- |
| CLI は index の操作とパス解決を持たない（ADR 0032） | `TestCLIDoesNotOwnIndexOrPathResolution` |
| core はプロセスの終了・端末入出力・flag 解析を持たない（ADR 0032） | `TestCoreDoesNotOwnProcessOrPresentation` |
| testutil は本番コードから使わない（ADR 0032） | `TestProductionCodeDoesNotUseTestutil` |
| ファイル操作は `internal/disk` と `disk.Path` を通す | `TestFilesystemAccessGoesThroughDiskPaths` |
| 値を `%q` で埋め込むエラーは `diagnostic.Errorf` で作る | `TestQuotedErrorValuesUseDiagnosticErrorf` |
| agent 向け文書が名指すファイル・識別子・リンク先は実在する | `TestAgentInstructionsReferenceExistingCode` |
| `os.Stdout` / `os.Stderr` を差し替えるテストは並列にしない | `reserveProcessOutput`、`TestProcessOutputReplacementsRejectParallelTests` |
| CLI のコマンド・flag と JSON の出力フィールド・型を golden で固定する | `TestCLIFlagsGolden`、`TestJSONOutputGolden` |
| index の schema を golden で固定し、変えたら `indexInterpretationVersion` を上げる | `TestIndexSchemaChangeRaisesInterpretationVersion` |
| 増分 build と mutation 後の index は、全量 build と全列で一致する | `buildSemantics`（新しい表は比較対象か増分用の状態かの分類を求める） |
| fuzz の seed は skip せずに検査まで届く | `failSkippedSeed` |
| テストは TMPDIR にファイルを残さない | `scripts/verify.sh`（CI も同じ script を実行する） |
