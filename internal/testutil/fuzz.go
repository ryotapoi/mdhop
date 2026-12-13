package testutil

import (
	"flag"
	"testing"
)

func FuzzText(f *testing.F, check func(*testing.T, string)) {
	f.Helper()
	f.Fuzz(func(t *testing.T, text string) {
		failSkippedSeed(t)
		check(t, text)
	})
}

func FuzzTextByte(f *testing.F, check func(*testing.T, string, uint8)) {
	f.Helper()
	f.Fuzz(func(t *testing.T, text string, value uint8) {
		failSkippedSeed(t)
		check(t, text, value)
	})
}

func failSkippedSeed(t *testing.T) {
	t.Helper()
	if flag.Lookup("test.fuzz").Value.String() != "" {
		return
	}
	t.Cleanup(func() {
		if t.Skipped() {
			t.Errorf("seed skipped instead of reaching the checks")
		}
	})
}
