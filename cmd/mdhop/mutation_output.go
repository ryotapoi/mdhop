package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func printMutationResult(applied bool, printResult func() error) error {
	if !applied {
		return printResult()
	}

	sigpipe := make(chan os.Signal, 1)
	signal.Notify(sigpipe, syscall.SIGPIPE)
	defer signal.Stop(sigpipe)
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
