package conventions

import "testing"

func TestSkipReasonsRejectFixtures(t *testing.T) {
	root := violationFixtureRoot(t, "skips-have-reasons")
	want := map[lintLocation]string{
		{"internal/core/reasons_test.go", 15, ""}:        "skips a test without a local, nonempty reason",
		{"internal/core/reasons_test.go", 13, ""}:        "skips a test without a local, nonempty reason",
		{"internal/core/reasons_test.go", 14, ""}:        "skips a test without a local, nonempty reason",
		{"internal/core/reasons_test.go", 17, ""}:        "skips a test without a local, nonempty reason",
		{"internal/core/reasons_test.go", 19, ""}:        "uses runtime.GOOS without a reason",
		{"internal/core/reasons_test.go", 25, ""}:        "uses runtime.GOOS without a reason",
		{"internal/core/missing_windows_test.go", 1, ""}: "platform-selected test file needs",
		{"internal/core/tagged_test.go", 3, ""}:          "platform-selected test file needs",
		{"internal/core/reasons_test.go", 33, ""}:        "skips a test without a local, nonempty reason",
		{"internal/core/reasons_test.go", 34, ""}:        "uses runtime.GOOS without a reason",
	}
	expectSourceDiagnostics(t, root, want, testSkipViolations(typedSources(t, root, true, "internal"), testPlatforms(t, root)))
}

func TestOracleBoundariesRejectFixtures(t *testing.T) {
	root := violationFixtureRoot(t, "oracles-avoid-production")
	want := map[lintLocation]string{
		{"internal/core/semver_oracle_test.go", 11, ""}:   "oracle references compareSemver",
		{"internal/core/semver_oracle_test.go", 10, ""}:   "oracle references compareSemver",
		{"internal/core/move_body_oracle_test.go", 0, ""}: "missing oracle moveBodyDestinationOracle",
	}
	expectSourceDiagnostics(t, root, want, oracleViolations(root, typedSources(t, root, true, "internal"), oracleForbids[:2]))
}

func TestChildCommandRejectsFixture(t *testing.T) {
	root := violationFixtureRoot(t, "child-command")
	want := map[lintLocation]string{
		{"internal/core/child_test.go", 11, ""}: "use testutil.ChildCommand",
		{"internal/core/child_test.go", 13, ""}: "use testutil.ChildCommand",
		{"internal/core/child_test.go", 14, ""}: "use testutil.ChildCommand",
		{"internal/core/dot_test.go", 5, ""}:    "use testutil.ChildCommand",
	}
	expectSourceDiagnostics(t, root, want, childCommandViolations(typedSources(t, root, true, "internal")))
}

func TestFuzzHarnessRejectsFixture(t *testing.T) {
	root := violationFixtureRoot(t, "fuzz-harness")
	want := map[lintLocation]string{
		{"internal/core/targets_test.go", 12, ""}: "fuzz target must register",
		{"internal/core/targets_test.go", 14, ""}: "references testing.F.Fuzz outside",
		{"internal/core/targets_test.go", 20, ""}: "fuzz target must register",
		{"internal/testutil/fuzz.go", 0, ""}:      "missing fuzz target FuzzMoveBodyRewrite",
	}
	required := map[string]fuzzHarnessTarget{
		"FuzzBodyParseConsistency": requiredFuzzHarness["FuzzBodyParseConsistency"],
		"FuzzMoveBodyRewrite":      requiredFuzzHarness["FuzzMoveBodyRewrite"],
		"FuzzCovered":              {coreTestPackage, "FuzzText"},
	}
	expectSourceDiagnostics(t, root, want, fuzzHarnessViolations(root, typedSources(t, root, true, "internal"), required))
}

func TestRejectionHarnessRejectsFixture(t *testing.T) {
	root := violationFixtureRoot(t, "rejection-harness")
	want := map[lintLocation]string{
		{"internal/core/rejections_test.go", 12, ""}: "must run inside testutil.AssertVaultUntouched",
		{"internal/core/rejections_test.go", 16, ""}: "must run inside testutil.AssertVaultUntouched",
		{"internal/core/rejections_test.go", 29, ""}: "must run inside testutil.AssertVaultUntouched",
		{"internal/core/rejections_test.go", 39, ""}: "must run inside testutil.AssertVaultUntouched",
		{"internal/core/rejections_test.go", 51, ""}: "must run inside testutil.AssertVaultUntouched",
		{"internal/core/rejections_test.go", 67, ""}: "must run inside testutil.AssertVaultUntouched",
		{"internal/core/rejections_test.go", 79, ""}: "must run inside testutil.AssertVaultUntouched",
		{"internal/core/rejections_test.go", 87, ""}: "must run inside testutil.AssertVaultUntouched",
		{"internal/core", 0, ""}:                     "missing pre-write rejection test TestRejectionMissing",
	}
	required := map[string]rejectionCoverage{
		"TestRejectFakeHelper":               {guarded: []string{"operation"}},
		"TestRejectEmptySnapshot":            {guarded: []string{"operation"}},
		"TestRejectCovered":                  {guarded: []string{"operation"}},
		"TestRejectUncalledClosure":          {guarded: []string{"operation"}},
		"TestRejectUnrelatedRun":             {guarded: []string{"operation"}},
		"TestRejectInsideSubtest":            {guarded: []string{"operation"}},
		"TestRejectUnreachableBranch":        {guarded: []string{"operation"}},
		"TestRejectImmediatelyInvoked":       {guarded: []string{"operation"}},
		"TestRejectPreviewOnly":              {guarded: []string{"run", "run"}},
		"TestRejectBothScanPaths":            {guarded: []string{"run", "run"}},
		"TestRejectTwoCallsInOneSnapshot":    {guarded: []string{"run", "run"}},
		"TestRejectAdditionalUnguardedApply": {guarded: []string{"run", "run"}},
		"TestRejectionMissing":               {guarded: []string{"operation"}},
	}
	expectSourceDiagnostics(t, root, want, rejectionHarnessViolations(root, typedSources(t, root, true, "internal"), required))
}

func TestProcessOutputViolationsForFixtures(t *testing.T) {
	root := violationFixtureRoot(t, "process-output")
	want := map[lintLocation]string{
		{"cmd/mdhop/alias_test.go", 9, ""}:  "takes the address of os.Stdout",
		{"cmd/mdhop/alias_test.go", 14, ""}: "takes the address of os.Stderr",
		{"cmd/mdhop/dot_test.go", 5, ""}:    "takes the address of os.Stdout",
	}
	expectSourceDiagnostics(t, root, want, processOutputViolations(typedSources(t, root, true, "cmd")))
}
