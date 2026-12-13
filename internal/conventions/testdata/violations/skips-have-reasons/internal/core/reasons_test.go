package core

import (
	rt "runtime"
	tt "testing"
)

type localT struct{}

func (localT) Skip(...any) {}

func TestNoReasons(t *tt.T) {
	t.Skip()
	t.Skipf("   ")
	t.SkipNow()
	var skip func(...any)
	skip = t.Skip
	skip("assigned too far from the branch")
	if rt.GOOS == "windows" {
		return
	}
	if rt.GOOS == "darwin" {
		t.Skip("requires a non-Darwin fixture")
	}
	platform := rt.GOOS
	if platform == "windows" {
		t.Log("too far from the runtime.GOOS reference")
	}
	localT{}.Skip()
}

func TestReasonsMustComeFromTheBranch(t *tt.T) {
	t.Skipf("%s", " ")
	if func() bool { return rt.GOOS == "linux" }() {
		t.Skip("an outer reason does not describe a decision hidden in a callback")
	}
}
