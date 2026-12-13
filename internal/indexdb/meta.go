package indexdb

import "database/sql"

const MetaRowsByNode = `SELECT key, value, COALESCE(sort_value,''), COALESCE(value_type,'') FROM meta WHERE node_id = ?`
const MetaRowsOrder = " ORDER BY key, value"

const searchSelectedMetaSQL = MetaRowsByNode + " AND +key IN temp.search_meta_keys"

type SearchMetadata struct {
	stmt *sql.Stmt
}

func (r *Reader) PrepareSearchMetadata(keys []string, all bool) (*SearchMetadata, error) {
	query := MetaRowsByNode + MetaRowsOrder
	if !all {
		encoded, err := hexKeySet(keys)
		if err != nil {
			return nil, err
		}
		if _, err := r.tx.Exec("PRAGMA temp_store = MEMORY"); err != nil {
			return nil, err
		}
		if _, err := r.tx.Exec("CREATE TEMP TABLE search_meta_keys (key TEXT PRIMARY KEY) WITHOUT ROWID"); err != nil {
			return nil, err
		}
		if _, err := r.tx.Exec("INSERT OR IGNORE INTO temp.search_meta_keys "+hexKeysSelect, encoded); err != nil {
			return nil, err
		}
		query = searchSelectedMetaSQL
	}
	stmt, err := r.tx.Prepare(query)
	if err != nil {
		return nil, err
	}
	return &SearchMetadata{stmt: stmt}, nil
}

func (m *SearchMetadata) RowsByNode(id int64) (*Rows, error) { return m.stmt.Query(id) }

func (m *SearchMetadata) Close() error { return m.stmt.Close() }
