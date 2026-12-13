package core

import (
	"database/sql"
	"testing"
)

func sqliteGlobOracle(t *testing.T, db *sql.DB, pattern, value string) bool {
	t.Helper()
	var matches bool
	if err := db.QueryRow("SELECT ? GLOB ?", value, pattern).Scan(&matches); err != nil {
		t.Fatalf("SQLite GLOB %q on %q: %v", pattern, value, err)
	}
	return matches
}
