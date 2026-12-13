package core

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

type GraphOptions struct {
	Path            []string
	Exclude         []string
	IncludePhantoms bool
}

type GraphNode struct {
	ID   int64
	Type linkmodel.NodeType
	Name string
	Path string
}

type GraphEdge struct {
	Source   int64
	Target   int64
	LinkType linkmodel.LinkType
}

type GraphResult struct {
	Nodes []GraphNode
	Edges []GraphEdge
}

func Graph(vaultPath string, opts GraphOptions, locations ...Locations) (*GraphResult, error) {
	if err := validateGlobPatterns(opts.Path); err != nil {
		return nil, err
	}
	if err := validateGlobPatterns(opts.Exclude); err != nil {
		return nil, err
	}

	tx, closeIndex, err := openReadIndex(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer closeIndex()

	inclSQL, inclArgs := pathIncludeSQL("path", opts.Path)
	ef := &ExcludeFilter{PathGlobs: opts.Exclude}
	exclSQL, exclArgs := ef.PathExcludeSQL("path")
	rows, err := tx.Query(
		`SELECT id, type, name, path FROM nodes
		 WHERE `+indexdb.In("type", "?,?")+` AND exists_flag=1`+inclSQL+exclSQL,
		append([]any{linkmodel.NodeTypeNote, linkmodel.NodeTypeAsset}, append(inclArgs, exclArgs...)...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := &GraphResult{}
	inSet := make(map[int64]bool)
	for rows.Next() {
		var n GraphNode
		if err := rows.Scan(&n.ID, &n.Type, &n.Name, &n.Path); err != nil {
			return nil, err
		}
		result.Nodes = append(result.Nodes, n)
		inSet[n.ID] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	erows, err := tx.Query(
		`SELECT e.source_id, e.target_id, e.link_type, tn.type, tn.name, COALESCE(tn.path,'')
		 FROM edges e
		 JOIN nodes tn ON tn.id = e.target_id`)
	if err != nil {
		return nil, err
	}
	defer erows.Close()

	phantoms := make(map[int64]GraphNode)
	for erows.Next() {
		var e GraphEdge
		var tn GraphNode
		if err := erows.Scan(&e.Source, &e.Target, &e.LinkType, &tn.Type, &tn.Name, &tn.Path); err != nil {
			return nil, err
		}
		if !inSet[e.Source] {
			continue
		}
		switch {
		case inSet[e.Target]:
			result.Edges = append(result.Edges, e)
		case opts.IncludePhantoms && tn.Type == linkmodel.NodeTypePhantom:
			tn.ID = e.Target
			phantoms[tn.ID] = tn
			result.Edges = append(result.Edges, e)
		}
	}
	if err := erows.Err(); err != nil {
		return nil, err
	}

	for _, n := range phantoms {
		result.Nodes = append(result.Nodes, n)
	}

	sort.Slice(result.Nodes, func(i, j int) bool {
		a, b := result.Nodes[i], result.Nodes[j]
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Name < b.Name
	})
	sort.Slice(result.Edges, func(i, j int) bool {
		a, b := result.Edges[i], result.Edges[j]
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		return strings.Compare(a.LinkType.String(), b.LinkType.String()) < 0
	})

	return result, nil
}

func (n GraphNode) DotLabel() string {
	if n.Type == linkmodel.NodeTypePhantom {
		return fmt.Sprintf("(phantom) %s", n.Name)
	}
	return n.Path
}
