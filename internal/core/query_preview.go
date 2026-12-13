package core

import (
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type queryNotePreview struct {
	title *string
	head  *string
}

// addQueryPreviews runs after filtering, hiding, sorting, and paging.
func addQueryPreviews(db indexdb.Querier, vault string, entryID int64, opts QueryOptions, result *QueryResult) error {
	includeHead := opts.IncludeHeadLines != nil || opts.IncludeHeadChars != nil
	includeNotePreview := opts.IncludeTitle || includeHead
	if !includeNotePreview && opts.IncludeSnippet == nil && !opts.IncludeLocation {
		return nil
	}
	bodies := newQueryBodies(vault)
	var mode linkmodel.WikilinkMode
	if opts.IncludeLocation {
		var err error
		mode, err = indexdb.WikilinkMode(db)
		if err != nil {
			return err
		}
	}
	backlinks, outgoing, twoHop := result.Backlinks.Value(), result.Outgoing.Value(), result.TwoHop.Value()
	twoHopSources := make(map[string]*TwoHopEntry)
	if opts.IncludeSnippet != nil || opts.IncludeLocation {
		for i := range twoHop {
			target := &twoHop[i]
			if len(target.Relation) > 0 {
				twoHopSources[target.Path] = target
			}
		}
	}

	locatedTwoHop := make(map[int64]error)
	twoHopEdges := func(target *TwoHopEntry) (map[int64][]locationEdge, error) {
		viaIDs := make([]int64, 0, len(target.Relation))
		for _, via := range target.Relation {
			viaIDs = append(viaIDs, via.id)
		}
		return queryFirstLinkEdges(db, target.id, viaIDs, "")
	}
	previews := make(map[int64]queryNotePreview)
	addNotePreview := func(node *QueryNode) error {
		if !includeNotePreview || node.Type != linkmodel.NodeTypeNote {
			return nil
		}
		preview, ok := previews[node.id]
		if !ok {
			content, err := readCurrentQueryNote(bodies.diskPaths, node.Path)
			if err != nil {
				return err
			}
			if opts.IncludeTitle {
				preview.title = new(queryTitle(content, node.Path))
			}
			if includeHead {
				preview.head = new(queryHead(content, opts.IncludeHeadLines, opts.IncludeHeadChars))
			}
			previews[node.id] = preview
		}
		node.Title = preview.title
		node.Head = preview.head
		return nil
	}
	addSnippet := func(node *QueryNode, sourceID, targetID int64, key string) error {
		if opts.IncludeSnippet == nil {
			return nil
		}
		sources, err := queryRelationSnippetSources(db, sourceID, targetID, key)
		if err != nil {
			return err
		}
		snippets, err := bodies.readSnippets(sources, *opts.IncludeSnippet)
		if err == nil {
			node.Snippet = Select(snippets)
		}
		return err
	}
	addTwoHopPreviews := func(target *TwoHopEntry) error {
		var locationEdges map[int64][]locationEdge
		if opts.IncludeLocation {
			var err error
			locationEdges, err = twoHopEdges(target)
			if err != nil {
				return err
			}
		}
		for j := range target.Relation {
			via := &target.Relation[j]
			if err := addSnippet(via, target.id, via.id, ""); err != nil {
				return err
			}
			if opts.IncludeLocation {
				var err error
				via.RawLink, via.Location, err = bodies.locate(locationEdges[via.id], mode)
				if err != nil {
					return err
				}
			}
		}
		return nil
	}
	finishSource := func(path string) {
		if _, loaded := bodies.sources[path]; !loaded {
			return
		}
		if target := twoHopSources[path]; target != nil {
			if opts.IncludeSnippet != nil {
				return
			}
			// Report failures at the same point as locations computed during two-hop processing.
			locatedTwoHop[target.id] = addTwoHopPreviews(target)
			delete(twoHopSources, path)
		}
		delete(bodies.sources, path)
	}
	for i := range backlinks {
		node := &backlinks[i]
		if err := addNotePreview(node); err != nil {
			return err
		}
		if err := addSnippet(node, node.id, entryID, opts.LinkKey); err != nil {
			return err
		}
		if opts.IncludeLocation {
			edges, err := querySingleTargetLinkEdges(db, node.id, entryID, opts.LinkKey)
			if err != nil {
				return err
			}
			node.RawLink, node.Location, err = bodies.locate(edges, mode)
			if err != nil {
				return err
			}
		}
		finishSource(node.Path)
	}
	for i := range outgoing {
		node := &outgoing[i]
		if err := addNotePreview(node); err != nil {
			return err
		}
		if err := addSnippet(node, entryID, node.id, opts.LinkKey); err != nil {
			return err
		}
		finishSource(node.Path)
	}
	delete(bodies.sources, result.Entry.Path)
	for i := range twoHop {
		target := &twoHop[i]
		if err := addNotePreview(&target.QueryNode); err != nil {
			return err
		}
		err, located := locatedTwoHop[target.id]
		if !located {
			err = addTwoHopPreviews(target)
		}
		if err != nil {
			return err
		}
		delete(bodies.sources, target.Path)
	}
	return nil
}

func readCurrentQueryNote(diskPaths *vaultDiskPathResolver, name string) ([]byte, error) {
	path, info, err := diskPaths.existingPathInfo(vaultpath.Normalize(name))
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		info, err = disk.Stat(path)
	}
	var content []byte
	if err == nil {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", name)
		}
		content, err = disk.ReadFile(path)
	}
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("%w: %s", ErrFileNotFound, name)
	}
	return content, err
}

// Selecting by both indexed endpoints avoids seed multiplication and unrelated edges.
func queryRelationSnippetSources(db indexdb.Querier, sourceID, targetID int64, key string) ([]snippetSource, error) {
	q := `SELECT n.path,n.mtime_ns,n.size,e.line_start,e.line_end FROM edges e
 JOIN nodes n ON n.id=e.source_id WHERE e.source_id=? AND e.target_id=?`
	args := []any{sourceID, targetID}
	if key != "" {
		q += " AND e.frontmatter_key=?"
		args = append(args, key)
	}
	q += " ORDER BY n.path,e.line_start,e.id"
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sources := []snippetSource{}
	for rows.Next() {
		var source snippetSource
		if err := rows.Scan(&source.path, &source.signature.mtimeNS, &source.signature.size, &source.lineStart, &source.lineEnd); err != nil {
			return nil, err
		}
		sources = append(sources, source)
	}
	return sources, rows.Err()
}
