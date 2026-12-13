package conventions

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

const testutilPackage = mdhopPackage + "/internal/testutil"
const coreTestPackage = mdhopPackage + "/internal/core"

func TestChildProcessesUseChildCommand(t *testing.T) {
	reportSourceDiagnostics(t, childCommandViolations(repositorySources(t)))
}

func childCommandViolations(files []sourceFile) []sourceDiagnostic {
	var violations []sourceDiagnostic
	for _, file := range files {
		if !strings.HasSuffix(file.path, "_test.go") && !strings.HasPrefix(file.path, "internal/testutil/") {
			continue
		}
		for node := range ast.Preorder(file.ast) {
			expr, ok := node.(*ast.Ident)
			if !ok {
				continue
			}
			object := file.object(expr)
			if !packageObject(object, "os", "Args") && !packageObject(object, "os", "Executable") {
				continue
			}
			if file.path == "internal/testutil/process.go" {
				continue
			}
			violations = append(violations, file.diagnostic(expr, "obtains the current executable directly; use testutil.ChildCommand to re-run this test binary"))
		}
	}
	return violations
}

type oracleBoundary struct {
	file    string
	entry   string
	forbids map[string][]string
}

var oracleForbids = []oracleBoundary{
	{"internal/core/semver_oracle_test.go", "semverOracle", map[string][]string{
		coreTestPackage: {"compareSemver", "compareSortValues", "normalizeSemver", "NormalizeSortValue", "storedSortValue"},
	}},
	{"internal/core/move_body_oracle_test.go", "moveBodyDestinationOracle", map[string][]string{
		coreTestPackage:                      {"rewriteRawLink", "rewriteWikilinkPath", "rewriteMarkdownDestination", "rootMarkdownDestination", "rewriteContentCandidate"},
		mdhopPackage + "/internal/linkparse": {"EncodeMarkdownDestination", "EncodeMarkdownComponent"},
	}},
	{"internal/core/pathfilter_oracle_test.go", "sqliteGlobOracle", map[string][]string{
		coreTestPackage: {"globMatch", "validateGlobPatterns"},
	}},
}

func TestOraclesAvoidProductionFunctions(t *testing.T) {
	root := repoRoot(t)
	reportSourceDiagnostics(t, oracleViolations(root, repositorySources(t), oracleForbids))
}

func oracleViolations(root string, files []sourceFile, boundaries []oracleBoundary) []sourceDiagnostic {
	var violations []sourceDiagnostic
	for _, oracle := range boundaries {
		found := false
		for _, file := range files {
			if file.path != oracle.file || file.pkg.Path() != coreTestPackage {
				continue
			}
			for node := range ast.Preorder(file.ast) {
				switch node := node.(type) {
				case *ast.FuncDecl:
					found = found || packageObject(file.info.Defs[node.Name], coreTestPackage, oracle.entry)
				case *ast.Ident:
					object, ok := file.object(node).(*types.Func)
					if !ok || object.Pkg() == nil {
						continue
					}
					pkg := object.Pkg().Path()
					if packageObject(object, pkg, object.Name()) && slices.Contains(oracle.forbids[pkg], object.Name()) {
						violations = append(violations, file.diagnostic(node, "oracle references "+object.Name()+"; compute expected values independently of the production implementation"))
					}
				}
			}
		}
		if !found {
			violations = append(violations, missingSourceDiagnostic(root, oracle.file, "missing oracle "+oracle.entry+"; keep the independent expectation in its designated oracle file"))
		}
	}
	return violations
}

type fuzzHarnessTarget struct {
	pkg    string
	helper string
}

var requiredFuzzHarness = map[string]fuzzHarnessTarget{
	"FuzzBodyParseConsistency": {coreTestPackage, "FuzzText"},
	"FuzzMoveBodyRewrite":      {coreTestPackage, "FuzzTextByte"},
	"FuzzTerminalText":         {mdhopPackage + "/cmd/mdhop", "FuzzText"},
}

func TestFuzzTargetsUseHarness(t *testing.T) {
	root := repoRoot(t)
	reportSourceDiagnostics(t, fuzzHarnessViolations(root, repositorySources(t), requiredFuzzHarness))
}

func fuzzHarnessViolations(root string, files []sourceFile, required map[string]fuzzHarnessTarget) []sourceDiagnostic {
	const harnessFile = "internal/testutil/fuzz.go"
	var violations []sourceDiagnostic
	found := make(map[string]bool)
	for _, file := range files {
		for node := range ast.Preorder(file.ast) {
			switch node := node.(type) {
			case *ast.FuncDecl:
				if !strings.HasSuffix(file.path, "_test.go") {
					continue
				}
				parameter := testingEntryParameter(file, node, "Fuzz", "F")
				if parameter == nil {
					continue
				}
				target, registered := required[node.Name.Name]
				expectsHarness := registered && target.pkg == file.pkg.Path()
				if expectsHarness {
					found[node.Name.Name] = true
				}
				if !expectsHarness || !registersFuzzWithHarness(file, node, parameter, harnessFile, target.helper) {
					violations = append(violations, file.diagnostic(node, "fuzz target must register through the shared harness so seeds cannot skip the checks"))
				}
			case *ast.Ident:
				object := file.object(node)
				if file.path != harnessFile && testingMethod(object, "F", "Fuzz") {
					violations = append(violations, file.diagnostic(node, "references testing.F.Fuzz outside the shared seed harness; register through the harness"))
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(required)) {
		if !found[name] {
			violations = append(violations, missingSourceDiagnostic(root, harnessFile, "missing fuzz target "+name+"; keep its seed runner covered by the harness"))
		}
	}
	return violations
}

func registersFuzzWithHarness(file sourceFile, fn *ast.FuncDecl, parameter *types.Var, harnessFile, harness string) bool {
	for _, stmt := range fn.Body.List {
		expression, ok := stmt.(*ast.ExprStmt)
		if !ok {
			continue
		}
		call, ok := ast.Unparen(expression.X).(*ast.CallExpr)
		if !ok || len(call.Args) != 2 || file.object(call.Args[0]) != parameter {
			continue
		}
		helper := file.object(call.Fun)
		if packageObject(helper, testutilPackage, harness) && strings.HasSuffix(filepath.ToSlash(file.fset.Position(helper.Pos()).Filename), "/"+harnessFile) {
			return true
		}
	}
	return false
}

type rejectionCoverage struct {
	guarded              []string
	alsoExercisesSuccess bool
}

var requiredRejectionTests = map[string]rejectionCoverage{
	"TestNewerIndexOperationsPreserveFiles":                          {guarded: []string{"run"}},
	"TestMoveDirNearestProjectsParentTraversal":                      {guarded: []string{"runMutationMoveDir"}, alsoExercisesSuccess: true},
	"TestMoveTemplateNearestUsesExistingPostRenameReferent":          {guarded: []string{"PlanMoveTemplate", "runMutationMoveTemplate"}, alsoExercisesSuccess: true},
	"TestMoveTemplateRejectsNormalizedPhysicalDestination":           {guarded: []string{"PlanMoveTemplate", "runMutationMoveTemplate"}, alsoExercisesSuccess: true},
	"TestWikilinkOffScanRewrites":                                    {guarded: []string{"Convert"}},
	"TestBuildReparsesUnchangedNotesFromOldInterpretations":          {guarded: []string{"Stats", "runMutationUpdate"}, alsoExercisesSuccess: true},
	"TestMoveLinkKeysUnresolvedRelativeRawMeaning":                   {guarded: []string{"runMutationMove", "runMutationMoveDir"}, alsoExercisesSuccess: true},
	"TestMultilineReferenceMutationGuard":                            {guarded: []string{"runMutationMove"}},
	"TestMoveNearestKeepsNonRewritablePathGuard":                     {guarded: []string{"runMutationMove"}},
	"TestMoveNearestReindexesSharedWrites":                           {guarded: []string{"runMutationMove"}, alsoExercisesSuccess: true},
	"TestMoveNFDStale":                                               {guarded: []string{"runMutationMove"}},
	"TestMoveNFDDestinationRefused":                                  {guarded: []string{"runMutationMove"}},
	"TestScanNearestRejectsConflictingSharedRewrites":                {guarded: []string{"run", "run"}},
	"TestMovePreflightsExternalAndMovedFrontmatterCandidates":        {guarded: []string{"runMutationMove"}},
	"TestDeleteNFDDiskPaths":                                         {guarded: []string{"runMutationDelete"}, alsoExercisesSuccess: true},
	"TestDeleteNFDAncestorSymlinkEscapesVault":                       {guarded: []string{"runMutationDelete"}},
	"TestNFDSymlinkCollision":                                        {guarded: []string{"runMutationAdd", "runMutationMove"}},
	"TestWikilinkOffPreservesAdjacentShortcutReference":              {guarded: []string{"PlanMove", "runMutationMove"}},
	"TestMoveTemplateRejectsDuplicatePhysicalDestination":            {guarded: []string{"PlanMoveTemplate", "runMutationMoveTemplate"}},
	"TestWikiRewritePreflightRejectsWithoutMutation":                 {guarded: []string{"PlanMoveTemplate", "runMutationMove"}},
	"TestDisambiguateNearestRejectsUnrepresentablePinBeforeWriting":  {guarded: []string{"runMutationDisambiguate", "DisambiguateScan"}},
	"TestMoveTemplateNearestRejectsIncompatibleSharedRewrite":        {guarded: []string{"PlanMoveTemplate", "runMutationMoveTemplate"}},
	"TestSetRejectsMultipleHardLinks":                                {guarded: []string{"runMutationSet"}},
	"TestAddAutoDisambiguateNewFileAmbiguousNoRoot":                  {guarded: []string{"runMutationAdd"}},
	"TestAddRejectsNonMarkdownBeforeMutation":                        {guarded: []string{"runMutationAdd"}},
	"TestMutationProtectsShadowedMarkdownLabelTarget":                {guarded: []string{"runMutationAdd"}},
	"TestPlanMoveTemplate_PreflightsRewriteCandidatesLikeExecution":  {guarded: []string{"PlanMoveTemplate", "runMutationMoveTemplate"}},
	"TestSetRejectsUnsupportedFrontmatterWithoutChangingFileOrIndex": {guarded: []string{"runMutationSet"}},
	"TestAddAutoDisambiguateRejectsSameSecondEdit":                   {guarded: []string{"runMutationAdd"}},
	"TestAddRejectsRetargetingAnotherLinkInReindexedNote":            {guarded: []string{"runMutationAdd"}, alsoExercisesSuccess: true},
	"TestDirectoryMoveSecondCandidateFailureWritesNothing":           {guarded: []string{"runMutationMoveDir"}},
	"TestDisambiguateRejectsSizeChangeAtSameMtime":                   {guarded: []string{"runMutationDisambiguate"}},
	"TestMoveAndSetRejectStaleSignatures":                            {guarded: []string{"run"}},
	"TestMoveAssetReferenceBatchShadowRejected":                      {guarded: []string{"runMutationMoveDir", "runMutationMoveTemplate", "PlanMoveTemplate"}},
	"TestMoveAssetReferenceShadowRejected":                           {guarded: []string{"runMutationMove"}},
	"TestMoveOutsideRawPathGuard":                                    {guarded: []string{"runMutationMove"}, alsoExercisesSuccess: true},
	"TestMoveRejectsRewriteConsumedBySurroundingSyntax":              {guarded: []string{"runMutationMove"}},
	"TestMoveTemplateRejectsNewAmbiguousWikilink":                    {guarded: []string{"runMutationMoveTemplate", "PlanMoveTemplate"}},
	"TestMoveTemplateTypeChangeRejectsEntireBatch":                   {guarded: []string{"runMutationMoveTemplate", "PlanMoveTemplate"}},
	"TestMoveTemplate_RejectsFileAndParentConflict":                  {guarded: []string{"run"}},
	"TestMoveTypeChangeRejected":                                     {guarded: []string{"runMutationMove"}},
	"TestMutationRejectsMissingRewrite":                              {guarded: []string{"runMutationMove"}},
}

func TestRejectionTestsUseAssertVaultUntouched(t *testing.T) {
	root := repoRoot(t)
	reportSourceDiagnostics(t, rejectionHarnessViolations(root, repositorySources(t), requiredRejectionTests))
}

func rejectionHarnessViolations(root string, files []sourceFile, required map[string]rejectionCoverage) []sourceDiagnostic {
	var violations []sourceDiagnostic
	found := make(map[string]bool)
	for _, file := range files {
		if !strings.HasSuffix(file.path, "_test.go") || file.pkg.Path() != coreTestPackage {
			continue
		}
		for _, declaration := range file.ast.Decls {
			fn, ok := declaration.(*ast.FuncDecl)
			if !ok {
				continue
			}
			coverage, required := required[fn.Name.Name]
			if !required || testingEntryParameter(file, fn, "Test", "T") == nil {
				continue
			}
			found[fn.Name.Name] = true
			if !checksRejectionState(file, fn, coverage) {
				violations = append(violations, file.diagnostic(fn, "each pre-write rejection must run inside testutil.AssertVaultUntouched with its own vault and index comparison"))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(required)) {
		if !found[name] {
			violations = append(violations, missingSourceDiagnostic(root, "internal/core", "missing pre-write rejection test "+name+"; keep the rejection and untouched state covered"))
		}
	}
	return violations
}

func checksRejectionState(file sourceFile, fn *ast.FuncDecl, coverage rejectionCoverage) bool {
	remaining := make(map[string]int)
	for _, name := range coverage.guarded {
		remaining[name]++
	}
	unguarded := false
	file.visitExecutedTestCalls(fn.Body, func(call *ast.CallExpr) {
		object := file.object(call.Fun)
		if !packageObject(object, testutilPackage, "AssertVaultUntouched") {
			if !coverage.alsoExercisesSuccess && rejectionOperationName(object, remaining) != "" {
				unguarded = true
			}
			return
		}
		if len(call.Args) != 4 {
			return
		}
		operation, ok := ast.Unparen(call.Args[3]).(*ast.FuncLit)
		if !ok {
			return
		}
		guarded := make(map[string]bool)
		file.visitExecutedTestCalls(operation.Body, func(call *ast.CallExpr) {
			if name := rejectionOperationName(file.object(call.Fun), remaining); name != "" {
				guarded[name] = true
			}
		})
		for name := range guarded {
			remaining[name]--
		}
	})
	if unguarded {
		return false
	}
	for _, count := range remaining {
		if count > 0 {
			return false
		}
	}
	return true
}

func rejectionOperationName(object types.Object, expected map[string]int) string {
	if object == nil || object.Pkg() == nil || object.Pkg().Path() != coreTestPackage {
		return ""
	}
	name := object.Name()
	if _, ok := expected[name]; !ok {
		return ""
	}
	switch object := object.(type) {
	case *types.Func:
		if object.Parent() == object.Pkg().Scope() {
			return name
		}
	case *types.Var:
		if object.IsField() {
			return name
		}
	}
	return ""
}

func (file sourceFile) visitExecutedTestCalls(root ast.Node, visit func(*ast.CallExpr)) {
	ast.Inspect(root, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.IfStmt:
			value := file.info.Types[node.Cond].Value
			if value != nil && value.Kind() == constant.Bool {
				if node.Init != nil {
					file.visitExecutedTestCalls(node.Init, visit)
				}
				if constant.BoolVal(value) {
					file.visitExecutedTestCalls(node.Body, visit)
				} else if node.Else != nil {
					file.visitExecutedTestCalls(node.Else, visit)
				}
				return false
			}
		case *ast.CallExpr:
			visit(node)
			if immediate, ok := ast.Unparen(node.Fun).(*ast.FuncLit); ok {
				file.visitExecutedTestCalls(immediate.Body, visit)
			}
			if testingMethod(file.object(node.Fun), "T", "Run") && len(node.Args) == 2 {
				if callback, ok := ast.Unparen(node.Args[1]).(*ast.FuncLit); ok {
					file.visitExecutedTestCalls(callback.Body, visit)
				}
			}
		}
		return true
	})
}

func testingEntryParameter(file sourceFile, fn *ast.FuncDecl, prefix, receiver string) *types.Var {
	suffix, ok := strings.CutPrefix(fn.Name.Name, prefix)
	next, _ := utf8.DecodeRuneInString(suffix)
	if !ok || unicode.IsLower(next) || fn.Body == nil {
		return nil
	}
	object, ok := file.info.Defs[fn.Name].(*types.Func)
	if !ok {
		return nil
	}
	signature := object.Signature()
	if signature.Recv() != nil || signature.Params().Len() != 1 || signature.Results().Len() != 0 || signature.TypeParams().Len() != 0 {
		return nil
	}
	parameter := signature.Params().At(0)
	if testingPointer(parameter.Type(), receiver) {
		return parameter
	}
	return nil
}

func testingPointer(value types.Type, name string) bool {
	pointer, ok := types.Unalias(value).(*types.Pointer)
	if !ok {
		return false
	}
	named, ok := types.Unalias(pointer.Elem()).(*types.Named)
	return ok && packageObject(named.Obj(), "testing", name)
}

func testingMethod(object types.Object, receiver, name string) bool {
	return object != nil && object.Pkg() != nil && object.Pkg().Path() == "testing" &&
		object.Name() == name && methodReceiverName(object) == receiver
}

func (f sourceFile) diagnostic(node ast.Node, message string) sourceDiagnostic {
	return sourceDiagnostic{position: f.fset.Position(node.Pos()), message: message}
}

func missingSourceDiagnostic(root, path, message string) sourceDiagnostic {
	return sourceDiagnostic{position: token.Position{Filename: filepath.Join(root, path)}, message: message}
}

func reportSourceDiagnostics(t *testing.T, violations []sourceDiagnostic) {
	t.Helper()
	for _, violation := range violations {
		t.Errorf("%s: %s", violation.position, violation.message)
	}
}
