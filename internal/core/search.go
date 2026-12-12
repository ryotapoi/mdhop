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

type SearchOptions struct {
	Fields      []string       // nil/empty = all (but meta is opt-in)
	Where       *WhereClause   // nil = no meta filtering
	Exclude     *ExcludeFilter // nil = no path exclusion
	Path        []string
	Sort        string // computed field or "meta.<key>"; prefix with "-" for descending; "" = path order
	Limit       int    // 0 = unlimited
	Offset      int
	Sample      int // 0 = disabled
	Count       bool
	IncludeHead int // 0 = skip
	NoTags      bool
	NoOutgoing  bool
	NoIncoming  bool
}

type SearchResultItem struct {
	Node          NodeInfo
	Lines         int // note line count (whole file, frontmatter included)
	OutgoingCount int
	IncomingCount int
	Meta          []MetaRow // selected rows in key/value order, nil if not requested
	Head          []string  // nil if not requested
}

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

type SearchRequest struct {
	opts  SearchOptions
	order *sortKey
}

func NewSearchRequest(opts SearchOptions) (SearchRequest, error) {
	if opts.Limit < 0 {
		return SearchRequest{}, fmt.Errorf("limit must be >= 0")
	}
	if opts.Offset < 0 {
		return SearchRequest{}, fmt.Errorf("offset must be >= 0")
	}
	if opts.Sample < 0 {
		return SearchRequest{}, fmt.Errorf("sample must be >= 0")
	}
	if opts.IncludeHead < 0 {
		return SearchRequest{}, fmt.Errorf("include-head must be >= 0")
	}
	if opts.Sample > 0 && (opts.Limit > 0 || opts.Offset > 0) {
		return SearchRequest{}, fmt.Errorf("sample cannot be used with limit or offset")
	}
	if opts.Sample > 0 && opts.Sort != "" {
		return SearchRequest{}, fmt.Errorf("sample cannot be used with sort")
	}
	if opts.Count {
		if opts.Sample > 0 {
			return SearchRequest{}, fmt.Errorf("count cannot be used with sample")
		}
		if len(opts.Fields) > 0 {
			return SearchRequest{}, fmt.Errorf("count cannot be used with fields")
		}
		if opts.IncludeHead > 0 {
			return SearchRequest{}, fmt.Errorf("count cannot be used with include-head")
		}
		if opts.Sort != "" {
			return SearchRequest{}, fmt.Errorf("count cannot be used with sort")
		}
		if opts.Limit > 0 || opts.Offset > 0 {
			return SearchRequest{}, fmt.Errorf("count cannot be used with limit or offset")
		}
	}
	if err := validateGlobPatterns(opts.Path); err != nil {
		return SearchRequest{}, err
	}

	order, err := parseSortKey(opts.Sort)
	if err != nil {
		return SearchRequest{}, err
	}

	opts.Fields = slices.Clone(opts.Fields)
	opts.Path = slices.Clone(opts.Path)
	return SearchRequest{opts: opts, order: &order}, nil
}

func Search(vaultPath string, opts SearchOptions, locations ...Locations) (*SearchResult, error) {
	request, err := NewSearchRequest(opts)
	if err != nil {
		return nil, err
	}
	return request.Run(vaultPath, opts.Where, opts.Exclude, locations...)
}

func (request SearchRequest) Run(vaultPath string, where *WhereClause, exclude *ExcludeFilter, locations ...Locations) (*SearchResult, error) {
	if request.order == nil {
		return nil, fmt.Errorf("search request is uninitialized")
	}
	opts, order := request.opts, *request.order
	opts.Where, opts.Exclude = where, exclude

	tx, closeIndex, err := openReadIndex(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer closeIndex()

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

	var total int
	var details searchDetails
	if opts.Sample > 0 {
		sampledIDs, matched, err := sampleSearchIDs(tx, whereSQL, whereArgs, opts.Sample)
		if err != nil {
			return nil, fmt.Errorf("count results: %w", err)
		}
		total = matched
		if err := details.readSample(tx, sampledIDs); err != nil {
			return nil, err
		}
	} else {
		countQuery := "SELECT COUNT(*) FROM nodes n " + whereSQL
		if err := tx.QueryRow(countQuery, whereArgs...).Scan(&total); err != nil {
			return nil, fmt.Errorf("count results: %w", err)
		}
		if opts.Count {
			return &SearchResult{Total: total}, nil
		}
		selectionSQL, selectionArgs := orderedSearchSelection(whereSQL, whereArgs, order, opts.Limit, opts.Offset)
		if err := details.read(tx, selectionSQL, selectionArgs); err != nil {
			return nil, err
		}
	}

	var metaStmt *sql.Stmt
	var allMeta bool
	if len(details.ids) > 0 {
		metaStmt, allMeta, err = prepareSearchMeta(tx, opts.Fields)
		if err != nil {
			return nil, err
		}
		if metaStmt != nil {
			defer metaStmt.Close()
		}
	}
	diskPaths := newReadVaultDiskPathResolver(vaultPath)
	for i, id := range details.ids {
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
			details.items[i].Meta = meta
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
			details.items[i].Head = head
		}
	}

	return &SearchResult{
		Items: details.items,
		Total: total,
	}, nil
}

func orderedSearchSelection(whereSQL string, whereArgs []any, order sortKey, limit, offset int) (string, []any) {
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

	var limitSQL string
	var limitArgs []any
	if limit > 0 {
		limitSQL = " LIMIT ? OFFSET ?"
		limitArgs = []any{limit, offset}
	} else if offset > 0 {
		limitSQL = " LIMIT -1 OFFSET ?"
		limitArgs = []any{offset}
	}

	var args []any
	args = append(args, joinArgs...)
	args = append(args, whereArgs...)
	args = append(args, limitArgs...)
	return " FROM nodes n" + joinSQL + " " + whereSQL + orderSQL + limitSQL, args
}

func sampleSearchIDs(tx *sql.Tx, whereSQL string, whereArgs []any, size int) ([]int64, int, error) {
	rows, err := tx.Query("SELECT n.id FROM nodes n "+whereSQL, whereArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var reservoir []int64
	var total int
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, 0, err
		}
		total++
		if len(reservoir) < size {
			reservoir = append(reservoir, id)
		} else if slot := rand.IntN(total); slot < size {
			reservoir[slot] = id
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return reservoir, total, nil
}

type searchDetails struct {
	ids   []int64
	items []SearchResultItem
}

func (d *searchDetails) readSample(tx *sql.Tx, sampledIDs []int64) error {
	if len(sampledIDs) == 0 {
		return nil
	}
	d.ids = make([]int64, 0, len(sampledIDs))
	d.items = make([]SearchResultItem, 0, len(sampledIDs))

	// Bound each JSON parameter independently of the SQLite string length limit.
	const batchSize = 4096
	for batch := range slices.Chunk(sampledIDs, batchSize) {
		encoded, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		from := " FROM json_each(?) sample CROSS JOIN nodes n ON n.id = sample.value"
		if err := d.read(tx, from, []any{string(encoded)}); err != nil {
			return err
		}
	}

	rand.Shuffle(len(d.items), func(i, j int) {
		d.ids[i], d.ids[j] = d.ids[j], d.ids[i]
		d.items[i], d.items[j] = d.items[j], d.items[i]
	})
	return nil
}

func (d *searchDetails) read(tx *sql.Tx, selectionSQL string, selectionArgs []any) error {
	linesColumn, _ := computedSortColumn(FieldLines)
	outgoingCountColumn, _ := computedSortColumn(FieldOutgoingCount)
	incomingCountColumn, _ := computedSortColumn(FieldIncomingCount)
	computedSelect := ", " + linesColumn + ", " + outgoingCountColumn + ", " + incomingCountColumn
	query := "SELECT n.id, n.type, n.name, COALESCE(n.path,''), n.exists_flag" + computedSelect + selectionSQL
	rows, err := tx.Query(query, selectionArgs...)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var item SearchResultItem
		var exists int
		if err := rows.Scan(&id, &item.Node.Type, &item.Node.Name, &item.Node.Path, &exists, &item.Lines, &item.OutgoingCount, &item.IncomingCount); err != nil {
			return err
		}
		item.Node.Exists = exists == 1
		d.ids = append(d.ids, id)
		d.items = append(d.items, item)
	}
	return rows.Err()
}
