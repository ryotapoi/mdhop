package core

import (
	"cmp"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
)

// SearchOptions controls search behavior.
type SearchOptions struct {
	Fields      []string       // nil/empty = all (but meta is opt-in)
	Where       *WhereClause   // nil = no meta filtering
	Exclude     *ExcludeFilter // nil = no path exclusion
	Path        []string       // glob patterns for path inclusion filter
	Sort        string         // computed field or "meta.<key>"; prefix with "-" for descending; "" = path order
	Limit       int            // 0 = unlimited
	Offset      int
	Sample      int // 0 = disabled
	Count       bool
	IncludeHead int // 0 = skip
	NoTags      bool
	NoOutgoing  bool
	NoIncoming  bool
}

// SearchResultItem represents a single matched node.
type SearchResultItem struct {
	Node          NodeInfo
	Lines         int       // note line count (whole file, frontmatter included)
	OutgoingCount int       // number of outgoing edges
	IncomingCount int       // number of incoming edges
	Meta          []MetaRow // selected rows in key/value order, nil if not requested
	Head          []string  // nil if not requested
}

// SearchResult contains the search results.
type SearchResult struct {
	Items []SearchResultItem
	Total int // total count before limit/offset
}

// Computed search field names. These are derived at query time and are valid
// in both --fields and --sort.
const (
	FieldLines         = "lines"
	FieldOutgoingCount = "outgoing_count"
	FieldIncomingCount = "incoming_count"
)

// SortMtime is a computed key valid only in --sort (not --fields). It orders by
// the file modification time in seconds recorded at the last index update.
const SortMtime = "mtime"

func searchMetaKeys(fields []string) (keys []string, all bool) {
	for _, field := range fields {
		if field == "meta" {
			return nil, true
		}
		if key, ok := strings.CutPrefix(field, "meta."); ok {
			keys = append(keys, key)
		}
	}
	return keys, false
}

func prepareSearchMeta(tx *sql.Tx, fields []string) (*sql.Stmt, bool, error) {
	keys, all := searchMetaKeys(fields)
	if all {
		stmt, err := tx.Prepare(metaRowsByNode + metaRowsOrder)
		return stmt, true, err
	}
	if len(keys) == 0 {
		return nil, false, nil
	}

	// Hex preserves key bytes in one binding, even beyond SQLite's variable limit.
	for i, key := range keys {
		keys[i] = hex.EncodeToString([]byte(key))
	}
	encoded, err := json.Marshal(keys)
	if err != nil {
		return nil, false, err
	}
	// Keep the key set in memory so reading an index needs no writable directory.
	if _, err := tx.Exec("PRAGMA temp_store = MEMORY"); err != nil {
		return nil, false, err
	}
	if _, err := tx.Exec("CREATE TEMP TABLE search_meta_keys (key TEXT PRIMARY KEY) WITHOUT ROWID"); err != nil {
		return nil, false, err
	}
	if _, err := tx.Exec("INSERT OR IGNORE INTO temp.search_meta_keys SELECT CAST(unhex(value) AS TEXT) FROM json_each(?)", string(encoded)); err != nil {
		return nil, false, err
	}
	// Using +key lets SQLite keep the node_id index instead of scanning a key across all notes.
	stmt, err := tx.Prepare(metaRowsByNode + " AND +key IN temp.search_meta_keys")
	return stmt, false, err
}

// computedSortColumn maps a computed sort key to its SQL expression in the main
// search query. Returns ("", false) for non-computed keys.
func computedSortColumn(key string) (string, bool) {
	switch key {
	case FieldLines:
		return "COALESCE(n.lines,0)", true
	case SortMtime:
		return "COALESCE(n.mtime,0)", true
	case FieldOutgoingCount:
		return "(SELECT COUNT(*) FROM edges e_sort WHERE e_sort.source_id = n.id)", true
	case FieldIncomingCount:
		return "(SELECT COUNT(*) FROM edges e_sort WHERE e_sort.target_id = n.id)", true
	default:
		return "", false
	}
}

// sortKey selects either a computed SQL expression or a frontmatter key.
// The zero value keeps the default order.
type sortKey struct {
	column  string
	metaKey string
	desc    bool
}

func parseSortKey(sort string) (sortKey, error) {
	if sort == "" {
		return sortKey{}, nil
	}
	key, desc := strings.CutPrefix(sort, "-")
	if key == "" {
		return sortKey{}, fmt.Errorf("empty sort key")
	}
	if col, ok := computedSortColumn(key); ok {
		return sortKey{column: col, desc: desc}, nil
	}
	if metaKey, ok := strings.CutPrefix(key, "meta."); ok && metaKey != "" {
		return sortKey{metaKey: metaKey, desc: desc}, nil
	}
	return sortKey{}, diagnostic.Errorf("invalid sort key %q: use meta.<key> for frontmatter", key)
}

// Search returns notes matching the given conditions.
func Search(vaultPath string, opts SearchOptions, locations ...Locations) (*SearchResult, error) {
	if opts.Limit < 0 {
		return nil, fmt.Errorf("limit must be >= 0")
	}
	if opts.Offset < 0 {
		return nil, fmt.Errorf("offset must be >= 0")
	}
	if opts.Sample < 0 {
		return nil, fmt.Errorf("sample must be >= 0")
	}
	if opts.Sample > 0 && (opts.Limit > 0 || opts.Offset > 0) {
		return nil, fmt.Errorf("sample cannot be used with limit or offset")
	}
	if opts.Sample > 0 && opts.Sort != "" {
		return nil, fmt.Errorf("sample cannot be used with sort")
	}
	if opts.Count {
		if opts.Sample > 0 {
			return nil, fmt.Errorf("count cannot be used with sample")
		}
		if len(opts.Fields) > 0 {
			return nil, fmt.Errorf("count cannot be used with fields")
		}
		if opts.IncludeHead > 0 {
			return nil, fmt.Errorf("count cannot be used with include-head")
		}
		if opts.Sort != "" {
			return nil, fmt.Errorf("count cannot be used with sort")
		}
		if opts.Limit > 0 || opts.Offset > 0 {
			return nil, fmt.Errorf("count cannot be used with limit or offset")
		}
	}
	if err := validateGlobPatterns(opts.Path); err != nil {
		return nil, err
	}

	order, err := parseSortKey(opts.Sort)
	if err != nil {
		return nil, err
	}

	tx, closeIndex, err := openReadIndex(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer closeIndex()

	// Build WHERE clause.
	whereSQL := "WHERE n.type = 'note' AND n.exists_flag = 1"
	var whereArgs []any

	if opts.Exclude != nil {
		pathSQL, pathArgs := opts.Exclude.PathExcludeSQL("n.path")
		whereSQL += pathSQL
		whereArgs = append(whereArgs, pathArgs...)
	}

	inclSQL, inclArgs := pathIncludeSQL("n.path", opts.Path)
	whereSQL += inclSQL
	whereArgs = append(whereArgs, inclArgs...)

	if opts.Where != nil {
		metaSQL, metaArgs := opts.Where.MetaFilterSQL("n.id")
		whereSQL += metaSQL
		whereArgs = append(whereArgs, metaArgs...)
	}
	if opts.NoTags {
		tagTypeSQL, tagTypeArgs := tagLinkTypeSQLIn("e_no_tags.link_type")
		whereSQL += " AND NOT EXISTS (SELECT 1 FROM edges e_no_tags WHERE e_no_tags.source_id = n.id AND " + tagTypeSQL + ")"
		whereArgs = append(whereArgs, tagTypeArgs...)
	}
	if opts.NoOutgoing {
		whereSQL += " AND NOT EXISTS (SELECT 1 FROM edges e_no_outgoing WHERE e_no_outgoing.source_id = n.id)"
	}
	if opts.NoIncoming {
		whereSQL += " AND NOT EXISTS (SELECT 1 FROM edges e_no_incoming WHERE e_no_incoming.target_id = n.id)"
	}

	// Count total.
	countQuery := "SELECT COUNT(*) FROM nodes n " + whereSQL
	var total int
	if err := tx.QueryRow(countQuery, whereArgs...).Scan(&total); err != nil {
		return nil, fmt.Errorf("count results: %w", err)
	}
	if opts.Count {
		return &SearchResult{Total: total}, nil
	}

	orderSQL := " ORDER BY n.path ASC"
	var joinSQL string
	var joinArgs []any
	if order != (sortKey{}) {
		dir := "ASC"
		if order.desc {
			dir = "DESC"
		}
		if order.column != "" {
			orderSQL = fmt.Sprintf(" ORDER BY %s %s, n.path ASC", order.column, dir)
		} else {
			aggFunc := "MIN"
			if order.desc {
				aggFunc = "MAX"
			}
			joinSQL = fmt.Sprintf(
				" LEFT JOIN (SELECT node_id, %s(sort_value) AS sort_value FROM meta WHERE key = ? GROUP BY node_id) m_sort ON m_sort.node_id = n.id",
				aggFunc,
			)
			joinArgs = []any{order.metaKey}
			orderSQL = fmt.Sprintf(
				" ORDER BY CASE WHEN m_sort.sort_value IS NULL THEN 1 ELSE 0 END ASC, m_sort.sort_value COLLATE mdhop_sort %s, n.path ASC",
				dir,
			)
		}
	}

	// LIMIT / OFFSET
	var limitSQL string
	var limitArgs []any
	if opts.Limit > 0 {
		limitSQL = " LIMIT ? OFFSET ?"
		limitArgs = []any{opts.Limit, opts.Offset}
	} else if opts.Offset > 0 {
		limitSQL = " LIMIT -1 OFFSET ?"
		limitArgs = []any{opts.Offset}
	}

	linesColumn, _ := computedSortColumn(FieldLines)
	outgoingCountColumn, _ := computedSortColumn(FieldOutgoingCount)
	incomingCountColumn, _ := computedSortColumn(FieldIncomingCount)
	computedSelect := ", " + linesColumn + ", " + outgoingCountColumn + ", " + incomingCountColumn
	mainQuery := "SELECT n.id, n.type, n.name, COALESCE(n.path,''), n.exists_flag" + computedSelect + " FROM nodes n" + joinSQL + " " + whereSQL + orderSQL + limitSQL

	// Combine args: joinArgs + whereArgs + limitArgs
	var mainArgs []any
	mainArgs = append(mainArgs, joinArgs...)
	mainArgs = append(mainArgs, whereArgs...)
	mainArgs = append(mainArgs, limitArgs...)

	rows, err := tx.Query(mainQuery, mainArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []int64
	var items []SearchResultItem
	for rows.Next() {
		var id int64
		var item SearchResultItem
		var exists int
		if err := rows.Scan(&id, &item.Node.Type, &item.Node.Name, &item.Node.Path, &exists, &item.Lines, &item.OutgoingCount, &item.IncomingCount); err != nil {
			return nil, err
		}
		item.Node.Exists = exists == 1
		ids = append(ids, id)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if opts.Sample > 0 {
		rand.Shuffle(len(items), func(i, j int) {
			ids[i], ids[j] = ids[j], ids[i]
			items[i], items[j] = items[j], items[i]
		})
		if opts.Sample < len(items) {
			ids, items = ids[:opts.Sample], items[:opts.Sample]
		}
	}

	var metaStmt *sql.Stmt
	var allMeta bool
	if len(ids) > 0 {
		metaStmt, allMeta, err = prepareSearchMeta(tx, opts.Fields)
		if err != nil {
			return nil, err
		}
		if metaStmt != nil {
			defer metaStmt.Close()
		}
	}
	diskPaths := newReadVaultDiskPathResolver(vaultPath)
	for i, id := range ids {
		if metaStmt != nil {
			meta, err := scanMetaRows(metaStmt.Query(id))
			if err != nil {
				return nil, err
			}
			if meta == nil {
				meta = []MetaRow{}
			}
			if !allMeta {
				slices.SortStableFunc(meta, func(a, b MetaRow) int {
					return cmp.Or(cmp.Compare(a.Key, b.Key), cmp.Compare(a.Value, b.Value))
				})
			}
			items[i].Meta = meta
		}

		// The WHERE clause selects only existing notes, so every item has a head source.
		if opts.IncludeHead > 0 {
			source, err := queryHeadSource(tx, id)
			if err != nil {
				return nil, err
			}
			head, err := readHead(diskPaths, source, opts.IncludeHead)
			if err != nil {
				return nil, err
			}
			items[i].Head = head
		}
	}

	return &SearchResult{
		Items: items,
		Total: total,
	}, nil
}
