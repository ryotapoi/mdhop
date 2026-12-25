package testutil

import (
	"bytes"
	"os"
	"testing"
)

const (
	GoldenUpdateFlag = "update"
	GoldenUpdateHelp = "update golden test data"
)

func CheckGolden(t *testing.T, path string, got []byte, update bool) {
	t.Helper()
	if update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs; run go test ./cmd/mdhop ./internal/core ./internal/linkmodel -update after reviewing the change\nwant:\n%s\ngot:\n%s", path, want, got)
	}
}
