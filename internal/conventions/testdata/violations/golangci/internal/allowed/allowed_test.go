package allowed

import (
	_ "flag"
	"os"

	_ "github.com/ryotapoi/mdhop/internal/testutil"
)

var (
	_ = os.Exit
	_ = os.Open
)
