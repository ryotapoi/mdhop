package core

import (
	system "os"
	"os/exec"
	"testing"
)

func TestChild(t *testing.T) {
	var args []string
	args = []string(system.Args)
	_ = exec.Command(args[0])
	_ = func() string { return system.Args[0] }
	executable := system.Executable
	_, _ = executable()
	other := struct{ Args []string }{[]string{"other command"}}
	_ = exec.Command(other.Args[0])
}
