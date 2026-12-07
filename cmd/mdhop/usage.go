package main

import (
	"flag"
	"fmt"
)

func commandUsage(fs *flag.FlagSet, help string) func() {
	return func() {
		fmt.Fprint(fs.Output(), help)
	}
}

const indexReadHelp = `Each reference command reads one committed index snapshot. Commands read note
bodies directly from disk. SQLite uses a 5-second lock timeout and reports
SQLITE_BUSY if that timeout expires.
` + indexCompatibilityHelp

const mutationRecoveryHelp = `If the selected index has an interrupted vault edit, index mutations are refused.
Review the reported files in Git, then run mdhop build for the same vault and index.
` + indexCompatibilityHelp + "\n"

const indexCompatibilityHelp = `Index-dependent commands exit with code 3 if the selected index is missing or
incompatible. Use a newer version of mdhop if the index version is too new.
For a missing or older incompatible index, run mdhop build for the same vault and index.
`
