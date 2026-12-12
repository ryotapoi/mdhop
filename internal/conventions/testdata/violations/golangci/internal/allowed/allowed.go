package allowed

import (
	_ "database/sql"
	"path/filepath"

	_ "modernc.org/sqlite"
)

var _ = filepath.Join

func localOpen() {
	os := struct{ Open func() }{}
	_ = os.Open
}
