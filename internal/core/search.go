package core

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/indexdb"
)

type SearchOptions struct {
	Fields      []string
	Where       *WhereClause
	Exclude     *ExcludeFilter
	Path        []string
	Sort        string
	Limit       int
	Offset      int
	Sample      int
	Count       bool
	IncludeHead int
	NoTags      bool
	NoOutgoing  bool
	NoIncoming  bool
}

type SearchResultItem struct {
	Node          NodeInfo
	Lines         int
	OutgoingCount int
	IncomingCount int
	Meta          []MetaRow
	Head          []string
	id            int64
}

type SearchResult struct {
	Items []SearchResultItem
	Total int
}

const (
	FieldLines         = "lines"
	FieldOutgoingCount = "outgoing_count"
	FieldIncomingCount = "incoming_count"
)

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

func prepareSearchMeta(tx *indexdb.Reader, fields []string) (*indexdb.SearchMetadata, bool, error) {
	keys, all := searchMetaKeys(fields)
	if len(keys) == 0 && !all {
		return nil, false, nil
	}
	meta, err := tx.PrepareSearchMetadata(keys, all)
	return meta, all, err
}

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

func validateSearchOptions(opts SearchOptions) error {
	if opts.Limit < 0 {
		return fmt.Errorf("limit must be >= 0")
	}
	if opts.Offset < 0 {
		return fmt.Errorf("offset must be >= 0")
	}
	if opts.Sample < 0 {
		return fmt.Errorf("sample must be >= 0")
	}
	if opts.IncludeHead < 0 {
		return fmt.Errorf("include-head must be >= 0")
	}
	if opts.Sample > 0 && (opts.Limit > 0 || opts.Offset > 0) {
		return fmt.Errorf("sample cannot be used with limit or offset")
	}
	if opts.Sample > 0 && opts.Sort != "" {
		return fmt.Errorf("sample cannot be used with sort")
	}
	if opts.Count {
		if opts.Sample > 0 {
			return fmt.Errorf("count cannot be used with sample")
		}
		if len(opts.Fields) > 0 {
			return fmt.Errorf("count cannot be used with fields")
		}
		if opts.IncludeHead > 0 {
			return fmt.Errorf("count cannot be used with include-head")
		}
		if opts.Sort != "" {
			return fmt.Errorf("count cannot be used with sort")
		}
		if opts.Limit > 0 || opts.Offset > 0 {
			return fmt.Errorf("count cannot be used with limit or offset")
		}
	}
	if err := validateGlobPatterns(opts.Path); err != nil {
		return err
	}
	return nil
}

func Search(vaultPath string, opts SearchOptions, locations ...Locations) (*SearchResult, error) {
	if err := validateSearchOptions(opts); err != nil {
		return nil, err
	}
	order, err := parseSortKey(opts.Sort)
	if err != nil {
		return nil, err
	}

	tx, err := openReadIndex(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer tx.Close()

	whereSQL := "WHERE n.type = " + indexdb.NoteType + " AND n.exists_flag = 1"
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
	var items []SearchResultItem
	if opts.Sample > 0 {
		sampledIDs, matched, err := sampleSearchIDs(tx, whereSQL, whereArgs, opts.Sample)
		if err != nil {
			return nil, fmt.Errorf("count results: %w", err)
		}
		total = matched
		items, err = readSampledItems(tx, sampledIDs)
		if err != nil {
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
		var err error
		items, err = readSearchItems(tx, selectionSQL, selectionArgs)
		if err != nil {
			return nil, err
		}
	}

	var metaStmt *indexdb.SearchMetadata
	var allMeta bool
	if len(items) > 0 {
		metaStmt, allMeta, err = prepareSearchMeta(tx, opts.Fields)
		if err != nil {
			return nil, err
		}
		if metaStmt != nil {
			defer metaStmt.Close()
		}
	}
	diskPaths := newReadVaultDiskPathResolver(vaultPath)
	for i := range items {
		item := &items[i]
		if metaStmt != nil {
			meta, err := scanMetaRows(metaStmt.RowsByNode(item.id))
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
			item.Meta = meta
		}

		if opts.IncludeHead > 0 {
			source, err := queryHeadSource(tx, item.id)
			if err != nil {
				return nil, err
			}
			head, err := readHead(diskPaths, source, opts.IncludeHead)
			if err != nil {
				return nil, err
			}
			item.Head = head
		}
	}

	return &SearchResult{
		Items: items,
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

func sampleSearchIDs(tx indexdb.Querier, whereSQL string, whereArgs []any, size int) ([]int64, int, error) {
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

func readSampledItems(tx indexdb.Querier, sampledIDs []int64) ([]SearchResultItem, error) {
	items := make([]SearchResultItem, 0, len(sampledIDs))
	const batchSize = 4096
	for batch := range slices.Chunk(sampledIDs, batchSize) {
		encoded, err := json.Marshal(batch)
		if err != nil {
			return nil, err
		}
		from := " FROM json_each(?) sample CROSS JOIN nodes n ON n.id = sample.value"
		batchItems, err := readSearchItems(tx, from, []any{string(encoded)})
		if err != nil {
			return nil, err
		}
		items = append(items, batchItems...)
	}

	rand.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
	return items, nil
}

func readSearchItems(tx indexdb.Querier, selectionSQL string, selectionArgs []any) ([]SearchResultItem, error) {
	linesColumn, _ := computedSortColumn(FieldLines)
	outgoingCountColumn, _ := computedSortColumn(FieldOutgoingCount)
	incomingCountColumn, _ := computedSortColumn(FieldIncomingCount)
	computedSelect := ", " + linesColumn + ", " + outgoingCountColumn + ", " + incomingCountColumn
	query := "SELECT n.id, n.type, n.name, COALESCE(n.path,''), n.exists_flag" + computedSelect + selectionSQL
	rows, err := tx.Query(query, selectionArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []SearchResultItem
	for rows.Next() {
		var item SearchResultItem
		var exists int
		if err := rows.Scan(&item.id, &item.Node.Type, &item.Node.Name, &item.Node.Path, &exists, &item.Lines, &item.OutgoingCount, &item.IncomingCount); err != nil {
			return nil, err
		}
		item.Node.Exists = exists == 1
		items = append(items, item)
	}
	return items, rows.Err()
}
