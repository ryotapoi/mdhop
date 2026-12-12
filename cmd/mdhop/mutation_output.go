package main

import (
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk/platform"
)

func printMutationResult(applied bool, printResult func() error) error {
	if !applied {
		return printResult()
	}

	restoreSignal := platform.CatchBrokenPipe()
	defer restoreSignal()
	if err := printResult(); err != nil {
		return fmt.Errorf("changes applied. Writing the result to stdout failed: %w", err)
	}
	return nil
}

func printScanMutationResult(applied bool, printResult func() error) error {
	err := printMutationResult(applied, printResult)
	if applied {
		fmt.Fprintln(os.Stderr, buildIndexHint)
	}
	return err
}
