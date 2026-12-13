package core

import (
	test "testing"

	harness "github.com/ryotapoi/mdhop/internal/testutil"
)

func AssertVaultUntouched(t *test.T, vault, index string, operation func()) { operation() }
func operation()                                                            {}

func TestRejectFakeHelper(t *test.T) {
	AssertVaultUntouched(t, "", "", operation)
}

func TestRejectEmptySnapshot(t *test.T) {
	harness.AssertVaultUntouched(t, "", "", func() { t.Log("unrelated snapshot") })
	operation()
}

func TestRejectCovered(t *test.T) {
	(harness.AssertVaultUntouched)(t, "", "", func() { operation() })
}

func TestRejectionRenamed(t *test.T) {
	harness.AssertVaultUntouched(t, "", "", func() { operation() })
}

func TestRejectUncalledClosure(t *test.T) {
	_ = func() {
		harness.AssertVaultUntouched(t, "", "", func() { operation() })
	}
}

type unrelatedRunner struct{}

func (unrelatedRunner) Run(string, func(*test.T)) {}

func TestRejectUnrelatedRun(t *test.T) {
	unrelatedRunner{}.Run("not testing.T.Run", func(t *test.T) {
		harness.AssertVaultUntouched(t, "", "", func() { operation() })
	})
}

func TestRejectInsideSubtest(t *test.T) {
	t.Run("real subtest", func(t *test.T) {
		harness.AssertVaultUntouched(t, "", "", func() { operation() })
	})
}

func TestRejectUnreachableBranch(t *test.T) {
	if false {
		harness.AssertVaultUntouched(t, "", "", func() { operation() })
	}
}

func TestRejectImmediatelyInvoked(t *test.T) {
	func() {
		harness.AssertVaultUntouched(t, "", "", func() { operation() })
	}()
}

type scanCommand struct {
	run func(bool)
}

func TestRejectPreviewOnly(t *test.T) {
	command := scanCommand{run: func(dryRun bool) {}}
	harness.AssertVaultUntouched(t, "", "", func() { command.run(true) })
	command.run(false)
}

func TestRejectBothScanPaths(t *test.T) {
	command := scanCommand{run: func(dryRun bool) {}}
	harness.AssertVaultUntouched(t, "", "", func() { command.run(true) })
	harness.AssertVaultUntouched(t, "", "", func() { command.run(false) })
}

func TestRejectTwoCallsInOneSnapshot(t *test.T) {
	command := scanCommand{run: func(dryRun bool) {}}
	harness.AssertVaultUntouched(t, "", "", func() {
		command.run(true)
		command.run(false)
	})
}

func TestRejectAdditionalUnguardedApply(t *test.T) {
	command := scanCommand{run: func(dryRun bool) {}}
	harness.AssertVaultUntouched(t, "", "", func() { command.run(true) })
	harness.AssertVaultUntouched(t, "", "", func() { command.run(false) })
	command.run(false)
}
