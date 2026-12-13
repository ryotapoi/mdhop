package main

import (
	system "os"
	"testing"
)

func TestDirectOutputReplacement(t *testing.T) {
	system.Stdout = nil
}

func TestIndirectOutputReplacement(t *testing.T) {
	var stream **system.File
	stream = (**system.File)(&system.Stderr)
	*stream = nil
}

func TestUnrelatedOutputReplacement(t *testing.T) {
	local := struct{ Stdout *system.File }{}
	local.Stdout = nil
}
