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

const mutationRecoveryHelp = `If the selected index has an interrupted vault edit, index mutations are refused.
Review the reported files in Git, then run mdhop build for the same vault and index.
Use the same spelling for --db if you specified one.

`
