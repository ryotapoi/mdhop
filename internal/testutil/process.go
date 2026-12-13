package testutil

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
)

type ProcessStream int

const (
	Stdout ProcessStream = iota
	Stderr
)

func ChildCommand(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, os.Args[0], args...)
}

func WithProcessOutput(t *testing.T, stream ProcessStream, replacement *os.File, run func() error) error {
	t.Helper()
	t.Setenv("MDHOP_TEST_REPLACES_PROCESS_OUTPUT", "1")
	target := &os.Stdout
	if stream == Stderr {
		target = &os.Stderr
	}
	original := *target
	*target = replacement
	defer func() { *target = original }()
	return run()
}

func CaptureProcessOutput(t *testing.T, stream ProcessStream, run func() error) (captured string, err error) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		return "", err
	}
	var output bytes.Buffer
	done := make(chan error, 1)
	go func() {
		_, err := output.ReadFrom(reader)
		done <- err
	}()
	defer func() {
		err = errors.Join(err, writer.Close(), <-done, reader.Close())
		captured = output.String()
	}()
	return "", WithProcessOutput(t, stream, writer, run)
}
