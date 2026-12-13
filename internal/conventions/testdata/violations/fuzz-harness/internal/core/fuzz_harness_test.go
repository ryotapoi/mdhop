package core

import "testing"

func fuzzText(f *testing.F, check func(*testing.T, string))            { f.Fuzz(check) }
func fuzzTextByte(f *testing.F, check func(*testing.T, string, uint8)) { f.Fuzz(check) }
