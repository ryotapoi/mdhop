package main

import (
	process "os"
	"testing"
)

func reserveProcessOutput(t *testing.T) {
	t.Setenv("REPLACES_OUTPUT", "1")
}

func TestProtected(t *testing.T) {
	(reserveProcessOutput)(t)
	process.Stderr = nil
}

func TestUnprotected(t *testing.T) {
	reserveProcessOutput := func(*testing.T) {}
	reserveProcessOutput(t)
	process.Stderr = nil
}

func TestUnrelatedField(t *testing.T) {
	process := struct{ Stdout *osFile }{}
	process.Stdout = nil
}

type osFile = process.File
