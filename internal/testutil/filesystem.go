package testutil

import (
	"os"
	"testing"
)

type FSNameObservation string

const (
	NameAbsent   FSNameObservation = "alternate spelling is absent"
	NameAliases  FSNameObservation = "both spellings name the same entry"
	NameCoexists FSNameObservation = "spellings name different entries"
)

func ObserveFS(t *testing.T, original, alternate string) FSNameObservation {
	t.Helper()
	first, err := os.Lstat(original)
	if err != nil {
		t.Fatal(err)
	}
	second, err := os.Lstat(alternate)
	if os.IsNotExist(err) {
		return NameAbsent
	}
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(first, second) {
		return NameAliases
	}
	return NameCoexists
}
