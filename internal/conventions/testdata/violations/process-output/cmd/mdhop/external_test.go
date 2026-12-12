package main_test

import (
	"os"
	"testing"
)

func reserveProcessOutput(*testing.T) {}

func TestExternal(t *testing.T) {
	reserveProcessOutput(t)

	os.Stderr = nil
}
