package core

import (
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type ReachableOptions struct {
	From    string
	Path    []string
	Exclude []string
	Route   bool
}

type ReachableResult struct {
	From        string
	Reachable   []string
	Unreachable []string
	Routes      map[string][]string
}

var traversalLinkTypes = linkmodel.Where(linkmodel.LinkType.Navigable)

func Reachable(vaultPath string, opts ReachableOptions, locations ...Locations) (*ReachableResult, error) {
	if opts.From == "" {
		return nil, errors.New("no entry specified: provide --from")
	}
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

	from := vaultpath.Normalize(opts.From).String()
	var fromID int64
	err = tx.QueryRow(
		`SELECT id FROM nodes WHERE node_key = ? AND type=? AND exists_flag=1`,
		vaultpath.Normalize(from).NoteKey(), linkmodel.NodeTypeNote).Scan(&fromID)
	if errors.Is(err, indexdb.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s (reachable requires an existing note as --from)", ErrFileNotRegistered, from)
	}
	if err != nil {
		return nil, err
	}

	inclSQL, inclArgs := pathIncludeSQL("path", opts.Path)
	ef := &ExcludeFilter{PathGlobs: opts.Exclude}
	exclSQL, exclArgs := ef.PathExcludeSQL("path")
	targets, err := queryIDPathMap(tx,
		`SELECT id, path FROM nodes WHERE type=? AND exists_flag=1`+inclSQL+exclSQL,
		append([]any{linkmodel.NodeTypeNote}, append(inclArgs, exclArgs...)...)...)
	if err != nil {
		return nil, err
	}

	adj := make(map[int64][]int64)
	traversalLinkTypeSQL, traversalLinkTypeArgs := indexdb.LinkTypeIn("e.link_type", traversalLinkTypes)
	rows, err := tx.Query(fmt.Sprintf(
		`SELECT e.source_id, e.target_id FROM edges e
		 JOIN nodes sn ON sn.id = e.source_id AND sn.type=? AND sn.exists_flag=1
		 WHERE %s`, traversalLinkTypeSQL), append([]any{linkmodel.NodeTypeNote}, traversalLinkTypeArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var src, tgt int64
		if err := rows.Scan(&src, &tgt); err != nil {
			return nil, err
		}
		adj[src] = append(adj[src], tgt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	visited := map[int64]bool{fromID: true}
	parent := make(map[int64]int64)
	queue := []int64{fromID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, next := range adj[cur] {
			if visited[next] {
				continue
			}
			visited[next] = true
			parent[next] = cur
			queue = append(queue, next)
		}
	}

	result := &ReachableResult{From: from}
	for id, p := range targets {
		if visited[id] {
			result.Reachable = append(result.Reachable, p)
		} else {
			result.Unreachable = append(result.Unreachable, p)
		}
	}
	sort.Strings(result.Reachable)
	sort.Strings(result.Unreachable)

	if opts.Route {
		notePaths := targets
		if len(opts.Path) > 0 || len(opts.Exclude) > 0 {
			notePaths, err = queryIDPathMap(tx,
				`SELECT id, path FROM nodes WHERE type=? AND exists_flag=1`, linkmodel.NodeTypeNote)
			if err != nil {
				return nil, err
			}
		}
		result.Routes = make(map[string][]string, len(result.Reachable))
		for id, p := range targets {
			if !visited[id] {
				continue
			}
			var route []string
			for cur := id; ; cur = parent[cur] {
				route = append(route, notePaths[cur])
				if cur == fromID {
					break
				}
			}
			slices.Reverse(route)
			result.Routes[p] = route
		}
	}

	return result, nil
}

func queryIDPathMap(db indexdb.Querier, query string, args ...any) (map[int64]string, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := make(map[int64]string)
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		m[id] = p
	}
	return m, rows.Err()
}
