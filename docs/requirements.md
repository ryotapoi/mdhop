# mdhop の要件

## 目的と対象

mdhop は、Obsidian Vault 相当の Markdown リポジトリを事前解析し、Coding Agent と CLI 利用者が grep を乱用せず関連ノートへ辿るための CLI である。リンクグラフから次に読むべきノートを見つけ、必要な属性と最小限の本文だけを返して探索のコンテキストを抑える。

- 対象は Vault 配下の Markdown ノートと、画像・PDF 等の非 Markdown ファイル（asset）。wikilink、Markdown link・参照リンク、タグ、frontmatter による関係を扱う。
- 実在しないリンク先も phantom として扱い、未作成の概念への参照元を探索できるようにする。
- ローカルの SQLite で完結する。ノート・asset の識別と出力に使うパスは Vault 相対・forward slash・Unicode NFC に正規化し、OS のパス表現に依存させない。


asset はリンクの宛先になり得る。本文の解析と outgoing edge の生成はノートに限る。asset の登録は build で行い、登録済み asset は参照がなくても索引に残す。ディスク上にある未登録 asset を単独で move または delete に指定すると `ErrFileNotRegistered` を返す。ディレクトリを指定した場合、ディスク上の未登録 asset も処理対象になり得る。delete がディスクから消すには `--rm` を指定する。
検査は `TestContractAssetsAreTargetsAndNeverSources`、`TestAddNewAssetOnDiskResolvedAsPhantom`、`TestContractUpdateKeepsAssetsAfterRemovingLastLinks`、`TestContractMoveAndDeleteRejectUnregisteredAsset`、`TestMoveDirWithAssets`、`TestDeleteDirWithAssets`。

## 正しさと安全性

- Obsidian のリンク・タグの意味を保つ。空の alias を含む alias、subpath、embed を保ち、コードフェンス・インラインコード内のリンクやタグ等の誤検出を抑止する。本文タグは Obsidian の文字規則で認識し、不正 UTF-8 はバイトごとに置換文字にする。対応する文法の範囲と約束は実装・テスト、利用者向けの引数と使用例は CLI ヘルプが持つ。Obsidian / CommonMark 全文法への準拠は目標にしない。
  検査は `TestParseWikiLinkWithAlias`、`TestSplitWikilinkParts`、`TestParseFrontmatterWikilinkAliasAndSubpath`、`TestParagraphInlineCodeLinks`、`TestNormalizeAnchor`、`TestParseBodyTags`、`TestQueryIncludeLocationTagWithInvalidUTF8`、`TestMarkdownDestinationInterpretation`。
- 裸名の wikilink と設定でリンク化する frontmatter の裸名は、索引が持つモードで解決する。strict は明確なパスやルート優先で解決できない曖昧さをエラーにし、nearest は書いたノートから近い順で選ぶ。off は二重角括弧を含む wikilink 表記を普通の文字とし、frontmatter の裸名には近い順を使う。
  検査は `TestResolveBasenameBackendPriorityContract`、`TestResolveBasenameAmbiguousNoRoot`、`TestNearestWikilinkRoutesAndIncremental`、`TestNearestWikilinkDirectoryOrder`、`TestNearestWikilinkUsesOriginalSpellingAfterNFCTie`、`TestWikilinkOffModeSwitch`、`TestWikilinkOffMoves`、`TestWikilinkOffMovesLinksInsideAdjacentDecoration`、`TestWikilinkOffRawBasenameReevaluation`、`TestContractQueryByNameRejectsAmbiguityInNearestAndOff`。
- build のモードは CLI、TOML、選択した既存索引、nearest の順で決める。直接走査による書き換えは選択した既存索引、TOML、nearest の順で決める。モード未記録の旧形式の索引は strict として扱う。
  検査は `TestWikilinkModeSelectionAndFailedSwitch`、`TestNewAndExistingIndexWikilinkModes`、`TestMigrateKeepsLegacyWikilinkMode`、`TestBuildRepairsInvalidStoredWikilinkModeWithExplicitFull`、`TestContractFullBuildRecoversMissingModeWithExplicitNearestOrOff`、`TestConvertWithoutIndexUsesConfiguredModeOrNearest`、`TestWikilinkOffScanRewrites`。
- strict では wikilink の basename をできるだけ短く使いながら、衝突や移動で意味が変わる場合だけ書き換えて元の参照先を維持する。表記が一意に戻った際の短縮は明示操作とし、通常の更新で Git 差分を揺らさない。
  検査は `TestContractStrictMovePinsAmbiguousWikilinksUntilExplicitSimplify`、`TestMoveDir_BatchMultipleCollateralCollisions`、`TestMoveDir_CollateralRootPriority`、`TestAddAutoDisambiguateNewFileWithRootPriority`、`TestMoveDir_ConsecutiveWithCrossLinks`、`TestMoveRejectsForceAsUnknownFlag`。
- nearest と off ではファイルの追加・移動・削除で裸名の表記を保ち、新しい候補集合と書いたノートの位置で解決し直す。候補がなければ phantom にする。パス付き wikilink と Markdown リンクの宛先は移動に追従させ、書き換えには同じ宛先を指す最短の表記を使う。nearest の wikilink は disambiguate で明示的に固定できる。
  検査は `TestNearestAndOffScopedMutationMatchesFullBuild`、`TestNearestMutationUsesIndexedSources`、`TestUpdateSharesObservedDirectorySpelling`、`TestUpdateOrdersThreeBranchesByOriginalDirectorySpelling`、`TestMoveNearestPreservesSpellingAndFollowsPaths`、`TestDisambiguateNearestPinsScopedLinksToRoot`、`TestDisambiguateScanNearestUsesDiskScopeAndLeavesIndex`。
- Markdown link・参照リンク定義・画像・asset は元ノート相対で解決し、先頭 `/` は Vault ルート基準とする。裸名の Vault 全体探索やルートへのフォールバックを行わず、wikilink と frontmatter raw path の解釈は独立して維持する。
  検査は `TestMarkdownSourceRelativeResolution`、`TestMarkdownDotMDFallbackAndPhantom`、`TestMarkdownMoveAndConversionKeepTargets`、`TestRootMarkdownRewriteKeepsLegacySpellingWhenItResolves`、`TestMutationsRetargetExplicitMarkdownFallback`、`TestMovePreservesMarkdownPriorityTargets`、`TestMoveKeepsMarkdownFallbackTargetInMovedSource`。
- 本文の inline / reference Markdown リンクは同一段落内の複数行表示文字・使用側 label を扱い、原文の改行（LF/CRLF）と開始・終了物理行を保持する。位置指定 resolve は開始行と完全原文で選択する。参照 label の改行は空白へ正規化する。空行・fence・定義行を越えず、inline の宛先・title と参照定義は単一行に限る。nested / escaped reference label、多行 wikilink、任意の Markdown block 文法への拡張は行わない。
  検査は `TestMarkdownMultilineOccurrences`、`TestQuotedMultilineReferenceOccurrences`、`TestMarkdownRecoveryAndParagraphBoundaries`、`TestMarkdownOpeningBracketEscapes`、`TestMarkdownRejectsMalformedParenthesizedTitles`。
- 書き換え時は、モードと操作で維持する宛先および表示を保つ。move・add・索引を使う disambiguate が inline または参照 Markdown リンクのラベル内の wikilink を書き換える場合は、その wikilink の表記だけ表示の変更を許す。書き換えたノートの edge は保存した内容の再解析結果で更新する。再登録する移動しないノートでは、維持すべき実在の宛先を保てない操作を書き換え前に拒否する。移動するノートでも、変更するラベルの外側の宛先を移動後の起点で検査する。自動書き換えできない参照定義やパス付きの frontmatter raw 値の意味を変える操作、予定した YAML source と値の対応を証明できない操作は、変更前に拒否する。strict では frontmatter の裸名の raw 値にも宛先の保護を適用する。
  検査は `TestMutationReindexesMarkdownLabels`、`TestMutationProtectsShadowedMarkdownLabelTarget`、`TestMoveDirPreservesBothMovedTargetsInMarkdownLabel`、`TestMoveDirPreservesMarkdownLabelTargetInMovedSource`、`TestMovePreservesMarkdownDestinationWikilinks`、`TestAddRejectsRetargetingAnotherLinkInReindexedNote`、`TestMoveLinkKeysRelativeRawInMovedFileFails`、`TestMoveLinkKeysUnresolvedRelativeRawMeaning`、`TestReferenceMutationMeaningGuard`。
- ノート操作の範囲は、正規化した Vault 相対の指定パスで判定する。`../a.md` 等で論理的な Vault 範囲を脱出する指定と、意図しない上書きは拒否する。ファイルとディレクトリは通常の filesystem の操作規則に従って扱い、symlink に独自の許可・拒否規則を設けない。symlink 参照先の物理的な位置は操作範囲の判定に使わない。ただし Vault 外の実体を消さないよう、`delete --rm` は削除対象の親を symlink で解いた物理的な位置が Vault 外なら拒否する。復元失敗は報告する。
  検査は `TestContractMoveRejectsEmptyDestinationBasename`、`TestMove_VaultEscape`、`TestMoveDestinationAllowsExternalAncestor`、`TestDeleteRemoveFiles_VaultEscape`、`TestMoveAndSetRejectStaleSignatures`。


- frontmatter の wikilink は、引用された YAML スカラー値の全体が一つの wikilink のときにリンクとして扱う。裸の値、block scalar、説明の一部に現れる表記はリンクとして扱わない。
  検査は `TestParseFrontmatterWikilinkQuoted`、`TestParseFrontmatterWikilinkBare`、`TestParseFrontmatterWikilinkBlockScalarIgnored`、`TestIndexedWikilinksKeepFrontmatterGrammar`。
- 移動時は相対 outgoing link を移動後の位置から再計算する。両端が移動するリンクは新しい宛先を、未作成宛先は元のパスを保つ。Vault 外を指す相対 inline Markdown・wikilink・引用した frontmatter wikilink・使用中の参照定義も同じ宛先を保つ。参照定義では title の有無を問わず、宛先以外を保つ。Vault ルート基準の外向け表記はそのまま残す。
  検査は `TestMarkdownMoveAndConversionKeepTargets`、`TestMoveDir_MutualRelativeLinksMoveTogether`、`TestMove_RelativeSelfLinksKeepPointingToMovedNote`、`TestMoveTemplateKeepsMarkdownTargetWhenLegacySpellingSelectsAnotherNote`、`TestMovePreservesOutsideLinks`、`TestMoveRewritesActiveParenthesizedReferenceDefinitions`。
- move は単一指定とテンプレートの展開結果のどちらでも、拡張子を除いた移動先ノートの名前が空なら変更前に拒否する。第三者ノートは mtime だけのずれを許す。予定した出現を検証できないときはファイル・索引・中断記録を変えずに拒否する。
  検査は `TestContractMoveRejectsEmptyDestinationBasename`、`TestMove_CollateralRewriteWithStaleFile`、`TestMutationRejectsMissingRewrite`。
- nearest と off では、共有実体の本文を書き換えたときに各ノートの論理パスから索引を更新し、同じ実体を指す asset の署名も更新する。書き換えずに移動する場合は移動先から読める実体を索引に使う。明示宛先を両立できない書き換えは適用前に拒否し、直接走査の dry-run も同じ判定を使う。
  検査は `TestMoveNearestReindexesSharedWrites`、`TestMoveNearestReindexesSharedOutgoingRewrite`、`TestMoveTemplateNearestIndexesDestinationSymlinkContent`、`TestMoveTemplateNearestRejectsIncompatibleSharedRewrite`、`TestNearestUpdateReindexesRegisteredAliasesOfSelectedFile`、`TestScanNearestRejectsConflictingSharedRewrites`、`TestContractOffScanRejectsIncompatibleSharedRewrites`、`TestConvertNearestAppliesAgreedSharedRewrites`。
- `set` は YAML を解析して値と書き換え範囲を決め、操作対象以外の値を保つ。`init-meta` は生成または更新した TOML に既存設定を残す。
  検査は `TestSetQuotesYAMLIndicators`、`TestRewriteFrontmatterRejectsAnchorAndAliasEdits`、`TestSetPreservesIndependentAnchorsAndAliases`、`TestInitMetaTOMLRoundTrip`、`TestRunInitMeta_WritePreservesConfigAndReportsSkipped`。

## 読み取りと書き換えの区分

区分の軸は Vault の Markdown ノートを書き換えるかどうかとする。build / update 等による内部 index DB への書き込みと、設定ファイルの変更はこの区分の対象外である。

- 参照系はノート本文を変更せず、索引から解決・探索・診断する。
- 未リンク言及の探索（`mentions`）は全ノートの本文を読むため、索引と限定的な読み取りで完結する query とは別コマンドにする。候補の名前とリンク済みかどうかは索引で判断し、本文は現在のファイルから読む。
  検査は `TestMentionsParagraphInlineCode`、`TestMentionsOutgoingBoundariesAndSharedNames`、`TestMentionsFilters`、`TestMentionsNFDSourceAndCRLFLocation`、`TestWikilinkOffModeSwitch`。
- ノートを書き換える操作は意味保存と安全性を優先し、必要なイベント時に明示的に実行する。


- meta-check は指定した frontmatter 参照の実在を調べる。meta-validate は必須キー・型・列挙値への適合を調べる。diagnose はリンク構造を診断する。
  検査は `TestMetaCheck_PathKind`、`TestMetaCheck_WikilinkKind`、`TestMetaValidate_Required`、`TestMetaValidate_TypeAndEnum`。
- `disambiguate --scan`、simplify、convert、repair はモードを選んで現在の Vault を走査する。書き換えを行う実行は、モード決定前から適用・巻き戻しまで選択索引の排他ロックを保持する。索引が未作成でもロックファイルは作成でき、`--dry-run` はロックを取得しない。索引パスの途中がディレクトリでない場合は、これまでどおり索引なしで走査する。結果の索引反映は build で行う。simplify は厳格モードの root 優先を保ち、nearest の裸名への短縮は Vault 全域で宛先が一意のときに限る。Markdown の短縮は同じ宛先を指す短い元ノート相対パスに限る。convert は Markdown から明示相対 wikilink、wikilink から解決した宛先の root Markdown path へ変換し、strict の曖昧な wikilink はそのまま残す。repair は Vault 内の壊れた本文リンクが対象で、実在の宛先と複数の有力候補が残る表記は保つ。
  検査は `TestScanRewriteExcludesConcurrentMove`、`TestScanRewriteExcludesNewDefaultLockFromAssets`、`TestScanRewriteDoesNotCreateMissingVault`、`TestScanRewriteResumesAfterInterruption`、`TestDisambiguateScanNearestUsesDiskScopeAndLeavesIndex`、`TestSimplifyRootPriority`、`TestSimplifyNearestRequiresVaultWideUniqueness`、`TestMarkdownRepairAndSimplifyKeepTarget`、`TestConvertAmbiguousWikilinkUnchanged`、`TestConvertExplicitAssetPath`、`TestConvertNearestUsesCurrentFilesAndSourceLocation`、`TestConvertNearestUsesOriginalDiskSpelling`、`TestRepairPreservesOutsideLinks`、`TestRepairFrontmatterWikilinkUntouched`、`TestRepairProtectsExcludedMarkdownFallback`、`TestRepairNearestSkipsMultipleCandidates`、`TestRepairNearestLeavesResolvedPathsUnchanged`、`TestRepairKeepsLegacyMarkdownCandidateKey`。

## 関連探索と省コンテキスト

- 入口へのリンク元、入口からのリンク先、共通のリンク先を持つ別ノートを探索できるようにする。通常は一度に全件返し、必要なときだけ関係を選び、単一関係でページ取得する。既定上限や経由先ごとの件数制限で関連を落とさない。
- 関連対象の表示と、関連を発見する経由先の選択を分ける。経由先を表示から隠しても、そこを通じて発見した対象は残す。表示条件は構造化した対象・経由先に適用し、生の本文プレビューの全文検閲は行わない。
  検査は `TestRunQuery_PageAndHiddenVia`、`TestRunQuery_ViaMissKeepsDirectRelations`、`TestRunQuery_WhereWithNoConfigHideAndVia`、`TestQueryBacklinksWhere`、`TestQueryAssetViaFilter`。
- ノート一件の属性取得は関連探索から分ける。関連先の本文冒頭と関係の根拠箇所は、必要なときだけ追加する。
- DB に Markdown 本文を保存しない。query のタイトル（`--include-title`）と先頭プレビュー（`--include-head-lines` / `--include-head-chars`）は返すノートの現在のファイルから読む。先頭プレビューは空でも文字列で返す。行数版は本文の空行を数え、文字数版は連続する改行を半角空白 1 文字に変えてから Unicode の書記素クラスタを数える。根拠行のプレビューと inspect / search の先頭プレビューは、索引とナノ秒単位の更新時刻またはバイト数が異なる場合にエラーにする。根拠行が現在の本文の範囲を超える場合もエラーにする。リンク位置（`query --include-location`）は、ナノ秒単位の更新時刻とバイト数が一致し、今の本文で種類・開始物理行・`raw_link` が一致する索引出現を確認できる場合だけ返す。参照リンクは定義の宛先も照合する。mutation 直後も同じ条件で判断し、不一致なら索引の関係と `raw_link` を返して位置を省く。非表示・ページ外・先読み・未選択関係の不要本文を読まない。
  検査は `TestQueryIncludeLocationMatchesIndexedOccurrence`、`TestQueryIncludeLocationChangedSourcesKeepRawLink`、`TestQueryIncludeLocationAfterMovingNestedWikilink`。
- 関連探索の非目標は、query と inspect を束ねる一括 script、query の count 専用機能、複数関係への共通ページ、入口の見出し抽出・自動要約、実行間の index 同時更新保証である。


- 位置は 1 始まりの物理行と Unicode コードポイント列で返す。終了列は排他的で、本文を NFC 化する前の位置を使う。
  検査は `TestMentionsNFDSourceAndCRLFLocation`、`TestResolveAtLinePhysicalContextAndSnapshot`。
- graph は絞り込み後の実在ノートと asset の誘導部分グラフを出す。edge はリンクの出現ごとに返し、tag は出さない。phantom は明示指定時のみ加える。ID は出力内の端点を参照するために使う。
  検査は `TestGraphBasic`、`TestGraphPathFilterInduced`、`TestGraphIncludePhantoms`、`TestRunGraph_JSONOutput`。

## インターフェースと内部 index

- stdout の JSON は agent 向けの安定インターフェースとして扱い、単独で parse できるようにする。警告等の付加情報は stderr に出す。text は利用者や LLM が読みやすい出力とする。
  検査は `TestJSONOutputGolden`、`TestCommandFlagsPinned`、`TestDocumentedExamples`。
- 内部 index は再生成可能な派生物として扱い、通常はコミットしない。生成物を手編集せず、生成ロジックを変更する。
- 永続形式・リンク解釈を変える場合、既存 index の in-place migration は行わず build で再生成する。部分更新は公開済み索引のモードに従い、旧新の解釈を混在させない。
  検査は `TestBuildReparsesUnchangedNotesFromOldInterpretations`、`TestWikilinkModeSnapshot`、`TestNearestMutationUsesIndexedSources`。
- build は追加・変更・削除を自動検出し、未変更ノートの本文読み取り・解析を省く。静止した Vault では全量再生成と意味的に同じ索引を公開する。`build --full` は全量読み取り・解析・再生成を明示する。update は指定ファイルの差分更新とし、query / resolve は index と必要時の限定的なファイル読み取りで完結させる。
  検査は `TestBuildIncrementalBodyEditsSkipDependencyScan`、`TestBuildIncrementalSemanticMatrix`、`TestBuildIncrementalVirtualNamesMatchFull`、`TestBuildReusesUnreadableUnchangedNote`、`TestBuildRetargetsMarkdownFallbackFromOriginalSpelling`。
- build はファイル別 nanosecond mtime と size の等値比較を使い、前回 build 時刻との大小で判定しない。status は、索引を更新する操作の直後も、登録済みのノートと asset に同じ等値比較を使う。同一 mtime・size の編集・復元と filesystem の時刻分解能以下の同サイズ変更は保証せず、全量再生成で復旧する。
  検査は `TestBuildIncrementalSignatureAndFullRecovery`、`TestIndexedFileFreshnessAfterMutation`、`TestQueryIncludeLocationMatchesIndexedOccurrence`、`TestQueryIncludeLocationChangedSourcesKeepRawLink`。
- nearest と off の build は、読めないノート・走査できないディレクトリ・壊れた symlink・名前付きパイプやディレクトリなどの通常ファイル以外を指す .md パス・Unicode 正規化で衝突する入力を除いて索引を作る。ディレクトリの走査には名前の列挙と子エントリの探索が必要となる。警告は当回の stderr に元の Vault 相対パスごとに出し、ディレクトリは末尾に `/` を付けて配下をまとめる。次回の build で再試行し、スキップした入力だけが変わった通常の差分 build では DB を再公開しない。登録済みノートの mtime と size が同じまま読めなくなった場合、通常の差分 build は保存済みの内容を使い、全量 build で読み取りを試す。strict はこれらの障害で停止する。status は走査できないディレクトリの配下を報告から省く。
  検査は `TestBuildLocalFaults`、`TestBuildFIFOInputs`、`TestBuildFIFOAfterInputCollection`、`TestMigrateNearestInputFailureRetainsIndexes`、`TestBuildUnreadableNotes`、`TestBuildNearestUnsearchableDirectory`。
- status では、Unicode 正規化で衝突した論理パスを未登録なら報告から省き、索引に登録済みなら `Deleted` に一度だけ出す。親ディレクトリの綴りが衝突した場合も同じ規則を配下に適用する。
- status は、build の読み飛ばし対象となる入力を未登録なら報告から省き、登録済みなら `Deleted` に一度だけ出す。この規則は strict でも適用する。ディレクトリを指す asset の symlink は末端の入力として参照先の署名を比較する。
- 初回・旧形式・保存情報欠落・索引に影響する実効設定または canonical Vault root の変更・索引を書き込む mutation 後は全量再生成する。migrate は全量経路を使い、次の build も全量再生成する。編集結果が元の内容とバイト単位で同じ `set` は、ノート・索引・差分用の保存情報を保つ。追加・削除に影響される既存リンクは本文を解析し直さず再解決する。
  検査は `TestBuildIncrementalFallbacks`、`TestMigrateNextBuildRereadsNotes`、`TestMigrateFinalIndex`、`TestBuildFingerprintAndDependencies`、`TestBuildIncrementalBodyEditsSkipDependencyScan`。
- 差分・全量とも完成した索引を原子的に公開し、失敗時は旧 DB を保持する。新索引の公開後に中断記録の後片付けが失敗した場合は、新索引を公開したままエラーを返す。読み取り前後と公開前の一覧・署名で検知した入力変動は失敗にする。filesystem snapshot / lock は保証せず、最終確認後の編集や同一署名への復元を完全検知しない。
  検査は `TestBuildInputChangesPreserveIndex`、`TestBuildIncrementalReaderGenerations`、`TestReplayConcurrentIndex`、`TestReplayPendingWriter`。

- Vault・索引・TOML 設定の位置は独立して選べる。索引資源の除外は指定文字列と比較するだけでなく、DB、補助ファイルと一時ファイルの実エントリを照合する。独立した hardlink は asset として扱う。Vault root の別表記は同じ実体に解決する。
  同じディレクトリの通常ファイルを設定と索引本体に指定し、両者が同じ inode を共有して実エントリの候補が重なる場合、異なるリンク ID で別エントリと確認できるときを除き、設定の上書きを防ぐため build は衝突として拒否する。
  検査は `TestExternalIndexAndConfig`、`TestBuildStatusRootSymlink`、`TestBuildDotVaultPathDoesNotTreatRootAsHidden`、`TestBuildProtectsAlternateIndexSpellings`、`TestIndexFileMatcherUsesActualAuxiliarySpellings`、`TestBuildKeepsIndexSpellingThatIsADifferentFile`、`TestBuildAndStatusIgnoreTemporaryFilesWithAlternateIndexSpellings`、`TestBuildAndStatusKeepHardLinkedIndexAsAsset`、`TestBuildAcceptsAlternateSpellingWithHardlinks`、`TestExternalIndexPathWorksWithoutListingItsParent`。
- 既定の索引は絶対パスの `XDG_CACHE_HOME` または `~/.cache` の下に、Vault の実体パスの SHA-256 で区別して置く。既定 build・migrate は生成元の実体パスを `origin.json` に記録する。明示 DB の相対パスは cwd 基準とし、既定キャッシュの記録は作成しない。
  検査は `TestDefaultCacheLocations`、`TestCacheVaultIdentityAndExplicitLocations`、`TestCacheRebuildAndLegacyPreservation`、`TestNewCacheWikilinkModeAfterLossOrMove`、`TestCacheHash`、`TestBuildCacheOriginAndExplicitDB`、`TestCacheOriginFailurePreservesBuildAndMigrate`、`TestCacheOriginInsideVaultProtected`。
- cache-list は現在の既定キャッシュだけを読み取り、対象のディレクトリを絶対パス順で列挙する。使用量は参照先を辿らずエントリごとの割当ブロック数から集計し、生成時の Vault を記録から示す。記録がなければ生成元は不明になる。text と JSON を返し、キャッシュや記録を作成・更新・削除しない。
  検査は `TestListCachesContentsAndLifecycle`、`TestListCachesEmptyAndOriginErrors`、`TestCacheListFormatsAndWriterErrors`、`TestCacheListCLIEmptyAndRejectedArguments`、`TestCacheListCLIReadOnlyAndJSON`。
  使用量の算出に使う外部仕様は [Go filepath.WalkDir](https://pkg.go.dev/path/filepath#WalkDir) の symlink の扱い、[Linux stat(2)](https://raw.githubusercontent.com/mkerrisk/man-pages/master/man2/stat.2) と [macOS stat(2)](https://developer.apple.com/library/archive/documentation/System/Conceptual/ManPages_iPhoneOS/man2/stat.2.html) の `st_blocks`。

## 契約の検証

CLI・JSON・索引 schema の面は、各 package の `testdata/*.golden` と契約テストで固定する。動作を保証する範囲は、CI workflow の対象 OS と、Git で管理する OS 名付きの Go ファイルの一覧から確認する。

契約・境界のテストは、この文書で実在するテスト名をコードスパンで参照する。検査は `TestContractTestsNamedInRequirements` と `TestAgentInstructionsReferenceExistingCode`。
