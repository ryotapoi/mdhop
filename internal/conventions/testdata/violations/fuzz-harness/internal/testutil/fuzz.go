package testutil

import "testing"

func FuzzText(f *testing.F, check func(*testing.T, string))            { f.Fuzz(check) }
func FuzzTextByte(f *testing.F, check func(*testing.T, string, uint8)) { f.Fuzz(check) }
