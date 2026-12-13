package core

import (
	"github.com/ryotapoi/mdhop/internal/testutil"
	tt "testing"
)

type localF struct{}

func (localF) Fuzz(any) {}

func FuzzBodyParseConsistency(f *tt.F) {
	var register func(any)
	register = f.Fuzz
	register(func(t *tt.T, value string) {})
	_ = func() { testutil.FuzzText(f, func(t *tt.T, value string) {}) }
	localF{}.Fuzz(nil)
}

func FuzzMoveBodyRewritten(f *tt.F) {
	testutil.FuzzTextByte(f, func(t *tt.T, value string, n uint8) {})
}

func FuzzCovered(f *tt.F) {
	(testutil.FuzzText)(f, func(t *tt.T, value string) {})
}
