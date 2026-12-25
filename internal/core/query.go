package core

import (
	"fmt"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

type EntrySpec struct {
	File    string
	Tag     string
	Phantom string
	Name    string
}

type QueryOptions struct {
	Relations        []string
	Filter           *QueryFilter
	Limit            *int
	Offset           *int
	Where            *WhereClause
	LinkKey          string
	Path             []string
	IncludeTitle     bool
	IncludeHeadLines *int
	IncludeHeadChars *int
	IncludeSnippet   *int
	IncludeLocation  bool
}

const (
	FieldQueryBacklinks = "backlinks"
	FieldQueryTwoHop    = "twohop"
	FieldQueryOutgoing  = "outgoing"
)

type NodeInfo struct {
	Type   linkmodel.NodeType
	Name   string
	Path   string
	Exists bool
}

func scanNodeInfoWithID(rows *indexdb.Rows) (int64, NodeInfo, error) {
	var id int64
	var typ linkmodel.NodeType
	var name, path string
	var exists int
	if err := rows.Scan(&id, &typ, &name, &path, &exists); err != nil {
		return 0, NodeInfo{}, err
	}
	return id, NodeInfo{Type: typ, Name: name, Path: path, Exists: exists == 1}, nil
}

type QueryNode struct {
	NodeInfo
	Title    *string
	Head     *string
	Snippet  Selection[[]SnippetEntry]
	RawLink  string
	Location *LinkLocation
	id       int64
}

type TwoHopEntry struct {
	QueryNode
	Relation       []QueryNode
	HiddenRelation bool
}

type QueryPage struct {
	Offset     int
	Limit      *int
	NextOffset *int
}

type SnippetEntry struct {
	SourcePath string
	LineStart  int
	LineEnd    int
	Lines      []string
}

type QueryResult struct {
	Entry     NodeInfo
	Backlinks Selection[[]QueryNode]
	Outgoing  Selection[[]QueryNode]
	TwoHop    Selection[[]TwoHopEntry]
	Page      QueryPage
}

func Query(vaultPath string, entry EntrySpec, opts QueryOptions, locations ...Locations) (*QueryResult, error) {
	if err := validateQueryOptions(opts); err != nil {
		return nil, err
	}
	tx, err := openReadIndex(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	nodeID, info, err := findEntryNode(tx, entry)
	if err != nil {
		return nil, err
	}
	result := &QueryResult{Entry: info, Page: QueryPage{Offset: queryOffset(opts), Limit: opts.Limit}}
	relations := opts.Relations
	if relations == nil {
		relations = []string{FieldQueryBacklinks, FieldQueryOutgoing, FieldQueryTwoHop}
	}
	for _, relation := range relations {
		switch relation {
		case FieldQueryBacklinks, FieldQueryOutgoing:
			nodes := []QueryNode{}
			if relation == FieldQueryBacklinks || info.Type == linkmodel.NodeTypeNote {
				nodes, result.Page.NextOffset, err = queryDirect(tx, nodeID, relation, opts)
				if err != nil {
					return nil, err
				}
			}
			if relation == FieldQueryBacklinks {
				result.Backlinks = Select(nodes)
			} else {
				result.Outgoing = Select(nodes)
			}
		case FieldQueryTwoHop:
			targets := []TwoHopEntry{}
			if info.Type == linkmodel.NodeTypeNote {
				targets, result.Page.NextOffset, err = queryTwoHop(tx, nodeID, opts)
				if err != nil {
					return nil, err
				}
			}
			result.TwoHop = Select(targets)
		}
	}
	if err := addQueryPreviews(tx, vaultPath, nodeID, opts, result); err != nil {
		return nil, err
	}
	return result, nil
}

func validateQueryOptions(opts QueryOptions) error {
	if opts.IncludeHeadLines != nil && opts.IncludeHeadChars != nil {
		return fmt.Errorf("include-head-lines and include-head-chars are mutually exclusive")
	}
	if opts.IncludeHeadLines != nil && *opts.IncludeHeadLines <= 0 {
		return fmt.Errorf("include-head-lines must be positive")
	}
	if opts.IncludeHeadChars != nil && *opts.IncludeHeadChars <= 0 {
		return fmt.Errorf("include-head-chars must be positive")
	}
	if opts.IncludeSnippet != nil && *opts.IncludeSnippet < 0 {
		return fmt.Errorf("include-snippet must be non-negative")
	}
	if err := validateGlobPatterns(opts.Path); err != nil {
		return err
	}
	if opts.Relations != nil {
		if len(opts.Relations) == 0 {
			return fmt.Errorf("relations: select at least one relation")
		}
		seen := make(map[string]bool)
		for _, r := range opts.Relations {
			if r != FieldQueryBacklinks && r != FieldQueryOutgoing && r != FieldQueryTwoHop {
				return diagnostic.Errorf("relations: unknown relation %q", r)
			}
			if seen[r] {
				return diagnostic.Errorf("relations: duplicate relation %q", r)
			}
			seen[r] = true
		}
	}
	if opts.Limit != nil && *opts.Limit <= 0 {
		return fmt.Errorf("limit must be positive")
	}
	if opts.Offset != nil && *opts.Offset < 0 {
		return fmt.Errorf("offset must be non-negative")
	}
	if (opts.Limit != nil || opts.Offset != nil) && len(opts.Relations) != 1 {
		return fmt.Errorf("limit and offset require one explicit relation")
	}
	return nil
}

func queryPageBounds(length, offset int, limit *int) (int, int, *int) {
	start := min(offset, length)
	end := length
	if limit != nil && *limit < length-start {
		end = start + *limit
	}
	if end < length {
		next := end
		return start, end, &next
	}
	return start, end, nil
}
