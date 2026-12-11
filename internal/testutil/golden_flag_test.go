package testutil

import "flag"

func init() {
	flag.Bool(GoldenUpdateFlag, false, GoldenUpdateHelp)
}
