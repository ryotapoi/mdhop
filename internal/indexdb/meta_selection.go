package indexdb

import (
	"errors"
	"strings"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func QuerySelectedMeta[V any](db Querier, query, filterSQL string, filterArgs []any, keys map[string]V) (*Rows, error) {
	const orderSQL = " ORDER BY n.path, m.key, m.value, m.line"
	names := make([]string, 0, len(keys))
	for key := range keys {
		names = append(names, key)
	}
	if keySetFits(names) {
		arg, err := hexKeySet(names)
		if err != nil {
			return nil, err
		}
		rows, err := db.Query(query+selectedMetaKeys+filterSQL+orderSQL, append([]any{arg}, filterArgs...)...)
		if err == nil {
			return rows, nil
		}
		var sqliteErr *sqlite.Error
		if !errors.As(err, &sqliteErr) || sqliteErr.Code() != sqlite3.SQLITE_ERROR ||
			!strings.Contains(sqliteErr.Error(), "Expression tree is too large (maximum depth ") {
			return nil, err
		}
	}
	return db.Query(query+filterSQL+orderSQL, filterArgs...)
}
