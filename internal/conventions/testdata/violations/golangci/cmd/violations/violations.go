package violations

import (
	_ "database/sql"
	_ "database/sql/driver"
	"os"
	_ "path/filepath"

	_ "github.com/ryotapoi/mdhop/internal/testutil"
	_ "modernc.org/sqlite"
	_ "modernc.org/sqlite/sub"
)

var _ = os.Open
