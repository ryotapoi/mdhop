package core

import (
	"errors"
	"github.com/ryotapoi/mdhop/internal/disk"
	"io/fs"
	"strconv"
	"strings"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

// LinkPosition is a 1-based physical line and Unicode code point column.
// Lines include frontmatter; a CRLF counts as one line break.
type LinkPosition struct {
	Line   int
	Column int
}

// LinkLocation is the source range of a raw link. End is exclusive.
type LinkLocation struct {
	Start LinkPosition
	End   LinkPosition
}

type locationEdge struct {
	contentSource
	rawLink         string
	wikiSyntax      string
	linkType        linkmodel.LinkType
	lineStart       int
	referenceTarget string
}

func queryFirstLinkEdges(db dbExecer, sourceID int64, targets []int64, key string) (map[int64][]locationEdge, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	if len(targets) == 1 {
		targetID := targets[0]
		edges, err := querySingleTargetLinkEdges(db, sourceID, targetID, key)
		return map[int64][]locationEdge{targetID: edges}, err
	}
	// These integers come from the index. Inlining them avoids SQLite's variable limit.
	ids := make([]string, 0, len(targets))
	for _, id := range targets {
		ids = append(ids, strconv.FormatInt(id, 10))
	}
	q := `WITH candidates AS (
 SELECT e.target_id, e.raw_link, e.wiki_syntax, e.link_type, COALESCE(e.line_start,0) AS line_start,
        COALESCE(e.reference_target,'') AS reference_target, e.id,
        MIN(COALESCE(e.line_start,0)) OVER (PARTITION BY e.target_id) AS first_line
 FROM edges e WHERE e.source_id=? AND e.target_id IN (` + strings.Join(ids, ",") + `)`
	args := []any{sourceID}
	if key != "" {
		q += " AND e.frontmatter_key=?"
		args = append(args, key)
	}
	q += `) SELECT n.path,n.mtime_ns,n.size,c.target_id,c.raw_link,c.wiki_syntax,c.link_type,c.line_start,c.reference_target
 FROM candidates c JOIN nodes n ON n.id=? WHERE c.line_start=c.first_line ORDER BY c.target_id,c.id`
	rows, err := db.Query(q, append(args, sourceID)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	edges := make(map[int64][]locationEdge, len(targets))
	for rows.Next() {
		var targetID int64
		var edge locationEdge
		if err := rows.Scan(&edge.path, &edge.signature.mtimeNS, &edge.signature.size, &targetID, &edge.rawLink, &edge.wikiSyntax, &edge.linkType, &edge.lineStart, &edge.referenceTarget); err != nil {
			return nil, err
		}
		edges[targetID] = append(edges[targetID], edge)
	}
	return edges, rows.Err()
}

func querySingleTargetLinkEdges(db dbExecer, sourceID, targetID int64, key string) ([]locationEdge, error) {
	q := `SELECT n.path,n.mtime_ns,n.size,e.raw_link,e.wiki_syntax,e.link_type,COALESCE(e.line_start,0),COALESCE(e.reference_target,'') FROM edges e
 JOIN nodes n ON n.id=e.source_id WHERE e.source_id=? AND e.target_id=?`
	args := []any{sourceID, targetID}
	if key != "" {
		q += " AND e.frontmatter_key=?"
		args = append(args, key)
	}
	q += " ORDER BY COALESCE(e.line_start,0),e.id"
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var edges []locationEdge
	for rows.Next() {
		var edge locationEdge
		if err := rows.Scan(&edge.path, &edge.signature.mtimeNS, &edge.signature.size, &edge.rawLink, &edge.wikiSyntax, &edge.linkType, &edge.lineStart, &edge.referenceTarget); err != nil {
			return nil, err
		}
		if len(edges) > 0 && edge.lineStart != edges[0].lineStart {
			break
		}
		edges = append(edges, edge)
	}
	return edges, rows.Err()
}

type locationOccurrence struct {
	paragraph       bodyParagraphSource
	span            bodyLinkSpan
	referenceTarget string
}

func (o *locationOccurrence) startOffset() int {
	return o.paragraph.offset + o.span.start
}

type bodyLocations map[occurrenceKey][]locationOccurrence

func indexBodyLocations(content string, mode linkmodel.WikilinkMode) bodyLocations {
	locations := make(bodyLocations)
	for p := range parseBody(content, mode) {
		for _, occ := range p.occurrences {
			if !occ.selfLink {
				key := occ.key()
				key.inTable = false
				locations[key] = append(locations[key], locationOccurrence{p.bodyParagraphSource, occ.bodyLinkSpan, occ.referenceTarget})
			}
		}
	}
	return locations
}

func locationNeedsBody(edges []locationEdge) bool {
	if len(edges) == 0 || edges[0].lineStart <= 0 {
		return false
	}
	return edges[0].linkType.Body()

}

// locate returns the raw link and location of the leftmost edge on the first
// indexed line, falling back to the first indexed raw link without a location.
func (b *queryBodies) locate(edges []locationEdge, mode linkmodel.WikilinkMode) (string, *LinkLocation, error) {
	if len(edges) == 0 {
		return "", nil, nil
	}
	first := edges[0]
	if !locationNeedsBody(edges) {
		return first.rawLink, nil, nil
	}
	body := b.load(first.contentSource)
	err := body.readErr
	if err == nil && body.location == nil {
		body.raw, err = b.readLocationText(body)
		if err == nil {
			body.location = indexBodyLocations(body.raw, mode)
		}
	}
	if err != nil {
		if errors.Is(err, ErrSourceStale) || errors.Is(err, ErrFileNotFound) ||
			errors.Is(err, fs.ErrNotExist) || errors.Is(err, disk.ErrNotDirectory) {
			return first.rawLink, nil, nil
		}
		return first.rawLink, nil, err
	}
	raw := first.rawLink
	var best *locationOccurrence
	for _, edge := range edges {
		occ := body.location.find(edge)
		if occ != nil && (best == nil || occ.startOffset() < best.startOffset()) {
			raw, best = edge.rawLink, occ
		}
	}
	if best == nil {
		return raw, nil, nil
	}
	loc := best.paragraph.location(best.span)
	return raw, &loc, nil
}

func (f bodyLocations) find(edge locationEdge) *locationOccurrence {
	key := occurrenceKey{line: edge.lineStart, raw: edge.rawLink, kind: edge.linkType.String(), wikiSyntax: edge.wikiSyntax}
	occurrences := f[key]
	for i := range occurrences {
		occ := &occurrences[i]
		if occ.referenceTarget == edge.referenceTarget {
			return occ
		}
	}
	return nil
}
