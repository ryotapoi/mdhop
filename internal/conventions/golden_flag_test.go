package conventions

import (
	"flag"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

func init() {
	flag.Bool(testutil.GoldenUpdateFlag, false, testutil.GoldenUpdateHelp)
}
