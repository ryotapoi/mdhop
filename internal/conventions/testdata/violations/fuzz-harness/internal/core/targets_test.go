package core

import tt "testing"

type localF struct{}

func (localF) Fuzz(any) {}

func FuzzBodyParseConsistency(f *tt.F) {
	var register func(any)
	register = f.Fuzz
	register(func(t *tt.T, value string) {})
	_ = func() { fuzzText(f, func(t *tt.T, value string) {}) }
	localF{}.Fuzz(nil)
}

func FuzzMoveBodyRewritten(f *tt.F) {
	fuzzTextByte(f, func(t *tt.T, value string, n uint8) {})
}

func FuzzCovered(f *tt.F) {
	(fuzzText)(f, func(t *tt.T, value string) {})
}
