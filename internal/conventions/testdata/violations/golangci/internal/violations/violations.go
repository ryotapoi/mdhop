package violations

import (
	_ "flag"
	system "os"

	_ "github.com/ryotapoi/mdhop/internal/testutil"
)

var (
	_ = system.Exit
	_ = system.Stdout
	_ = system.Stderr
	_ = system.Stdin
	_ = system.Args
)
