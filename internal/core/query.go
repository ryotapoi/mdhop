package core

import (
	"fmt"
	"slices"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

type EntrySpec struct {
	File    string // vault-relative path
	Tag     string // tag name (# optional)
	Phantom string
	Name    string // auto-detect: #tag → tag, otherwise note → phantom
}

// QueryOptions selects relations and filters their targets. Nil Relations selects all.
// Page arguments require an explicitly selected single relation.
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
	// IncludeLocation adds the first raw link and, when determinable, its
	// location to backlinks and two-hop relations.
	IncludeLocation bool
}

const (
	FieldQueryBacklinks = "backlinks"
	FieldQueryTwoHop    = "twohop"
	FieldQueryOutgoing  = "outgoing"
)

type NodeInfo struct {
	Type   linkmodel.NodeType
	Name   string
	Path   string // note/asset only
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

// QueryNode carries previews belonging to one returned target or via.
type QueryNode struct {
	NodeInfo
	Title   *string
	Head    *string
	Snippet []SnippetEntry
	// RawLink and Location are set only with IncludeLocation. Location is nil
	// for frontmatter, a missing source, or a source whose nanosecond mtime
	// or size in bytes differs from the indexed signature. The current body
	// must also contain a matching indexed occurrence.
	RawLink  string
	Location *LinkLocation
	id       int64
}

// TwoHopEntry is a target and all visible shared outgoing destinations.
type TwoHopEntry struct {
	QueryNode
	Relation       []QueryNode
	HiddenRelation bool
}

// QueryPage describes the returned target page without a total count.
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

// QueryResult keeps unselected relations nil and selected empty relations non-nil.
type QueryResult struct {
	Entry     NodeInfo
	Backlinks []QueryNode
	Outgoing  []QueryNode
	TwoHop    []TwoHopEntry
	Page      QueryPage
}

type QueryRequest struct {
	entry   EntrySpec
	options *QueryOptions
}

func NewQueryRequest(entry EntrySpec, opts QueryOptions) (QueryRequest, error) {
	if err := validateQueryOptions(opts); err != nil {
		return QueryRequest{}, err
	}
	opts.Relations = slices.Clone(opts.Relations)
	opts.Path = slices.Clone(opts.Path)
	for _, option := range []**int{&opts.Limit, &opts.Offset, &opts.IncludeHeadLines, &opts.IncludeHeadChars, &opts.IncludeSnippet} {
		if *option != nil {
			*option = new(**option)
		}
	}
	return QueryRequest{entry: entry, options: &opts}, nil
}

func Query(vaultPath string, entry EntrySpec, opts QueryOptions, locations ...Locations) (*QueryResult, error) {
	request, err := NewQueryRequest(entry, opts)
	if err != nil {
		return nil, err
	}
	return request.Run(vaultPath, opts.Where, opts.Filter, locations...)
}

func (request QueryRequest) Run(vaultPath string, where *WhereClause, filter *QueryFilter, locations ...Locations) (*QueryResult, error) {
	if request.options == nil {
		return nil, fmt.Errorf("query request is uninitialized")
	}
	opts := *request.options
	opts.Where, opts.Filter = where, filter
	tx, closeIndex, err := openReadIndex(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer closeIndex()
	nodeID, info, err := findEntryNode(tx, request.entry)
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
				result.Backlinks = nodes
			} else {
				result.Outgoing = nodes
			}
		case FieldQueryTwoHop:
			targets := []TwoHopEntry{}
			if info.Type == linkmodel.NodeTypeNote {
				targets, result.Page.NextOffset, err = queryTwoHop(tx, nodeID, opts)
				if err != nil {
					return nil, err
				}
			}
			result.TwoHop = targets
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
