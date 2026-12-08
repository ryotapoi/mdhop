package core

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func querySelectedMeta[V any](db dbExecer, query, filterSQL string, filterArgs []any, keys map[string]V) (*sql.Rows, error) {
	const orderSQL = " ORDER BY n.path, m.key, m.value, m.line"
	arg, err := metaKeyFilterArg(keys)
	if err != nil {
		return nil, err
	}
	if arg != nil {
		const keySQL = " AND m.key IN (SELECT CAST(unhex(value) AS TEXT) FROM json_each(?))"
		rows, err := db.Query(query+keySQL+filterSQL+orderSQL, append([]any{string(arg)}, filterArgs...)...)
		if err == nil {
			return rows, nil
		}
		// SQLite counts the key subquery toward the expression-depth limit. Retry
		// without it so the same path filters are accepted as before.
		var sqliteErr *sqlite.Error
		if !errors.As(err, &sqliteErr) || sqliteErr.Code() != sqlite3.SQLITE_ERROR ||
			!strings.Contains(sqliteErr.Error(), "Expression tree is too large (maximum depth ") {
			return nil, err
		}
	}
	return db.Query(query+filterSQL+orderSQL, filterArgs...)
}

func metaKeyFilterArg[V any](keys map[string]V) ([]byte, error) {
	// Oversized key sets use the original Go selection so SQLite's value size
	// limit does not become an input limit.
	remaining := sqlite3.SQLITE_MAX_LENGTH - 1
	for key := range keys {
		remaining -= len(`"",`)
		if remaining < 0 || len(key) > remaining/2 {
			return nil, nil
		}
		remaining -= hex.EncodedLen(len(key))
	}

	// Hex preserves invalid UTF-8 that JSON would replace. A single binding also
	// avoids SQLite's variable limit when selecting many keys.
	encodedKeys := make([]string, 0, len(keys))
	for key := range keys {
		encodedKeys = append(encodedKeys, hex.EncodeToString([]byte(key)))
	}
	return json.Marshal(encodedKeys)
}
