package core

import (
	"reflect"
	"testing"
)

func assertOutputOrder[T any](t *testing.T, field string, got, want []T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s in result order = %+v, want %+v", field, got, want)
	}
}
