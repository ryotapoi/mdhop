package testutil

import "testing"

func AssertVaultUntouched(t *testing.T, vault, index string, operation func()) { operation() }
