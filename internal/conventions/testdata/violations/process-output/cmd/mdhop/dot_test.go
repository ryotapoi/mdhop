package main

import (
	. "os"
	"testing"
)

func TestDotImport(t *testing.T) {
	var replacement *File
	replacement = (*File)(nil)
	Stdout = replacement
}

func TestLocalStdout(t *testing.T) {
	var Stdout *File
	Stdout = nil
	_ = Stdout
}
