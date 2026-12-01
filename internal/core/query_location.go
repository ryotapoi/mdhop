package core

import (
	"errors"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"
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
	linkType        LinkType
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
 SELECT e.target_id, e.raw_link, e.link_type, COALESCE(e.line_start,0) AS line_start,
        COALESCE(e.reference_target,'') AS reference_target, e.id,
        MIN(COALESCE(e.line_start,0)) OVER (PARTITION BY e.target_id) AS first_line
 FROM edges e WHERE e.source_id=? AND e.target_id IN (` + strings.Join(ids, ",") + `)`
	args := []any{sourceID}
	if key != "" {
		q += " AND e.frontmatter_key=?"
		args = append(args, key)
	}
	q += `) SELECT n.path,n.mtime,c.target_id,c.raw_link,c.link_type,c.line_start,c.reference_target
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
		if err := rows.Scan(&edge.path, &edge.mtime, &targetID, &edge.rawLink, &edge.linkType, &edge.lineStart, &edge.referenceTarget); err != nil {
			return nil, err
		}
		edges[targetID] = append(edges[targetID], edge)
	}
	return edges, rows.Err()
}

func querySingleTargetLinkEdges(db dbExecer, sourceID, targetID int64, key string) ([]locationEdge, error) {
	q := `SELECT n.path,n.mtime,e.raw_link,e.link_type,COALESCE(e.line_start,0),COALESCE(e.reference_target,'') FROM edges e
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
		if err := rows.Scan(&edge.path, &edge.mtime, &edge.rawLink, &edge.linkType, &edge.lineStart, &edge.referenceTarget); err != nil {
			return nil, err
		}
		if len(edges) > 0 && edge.lineStart != edges[0].lineStart {
			break
		}
		edges = append(edges, edge)
	}
	return edges, rows.Err()
}

type locationParagraph struct {
	start, end int
	raw        string
	wikilinks  map[locationMatch]bodyLinkSpan
	markdown   map[locationMatch]bodyLinkSpan
	tags       map[locationMatch]bodyLinkSpan
}

type locationMatch struct {
	line            int
	linkType        LinkType
	rawLink         string
	referenceTarget string
}

func rememberFirstSpan(matches map[locationMatch]bodyLinkSpan, match locationMatch, span bodyLinkSpan) {
	if _, exists := matches[match]; !exists {
		matches[match] = span
	}
}

type locationFile struct {
	paragraphs  []locationParagraph
	definitions map[string]markdownReferenceDefinition
}

func locationNeedsBody(edges []locationEdge) bool {
	if len(edges) == 0 || edges[0].lineStart <= 0 {
		return false
	}
	switch edges[0].linkType {
	case LinkTypeFrontmatter, LinkTypeFrontmatterWikilink, LinkTypeFrontmatterPath:
		return false
	}
	return true
}

// locate returns the raw link and location of the leftmost edge on the first
// indexed line, falling back to the first indexed raw link without a location.
func (b *queryBodies) locate(edges []locationEdge) (string, *LinkLocation, error) {
	if len(edges) == 0 {
		return "", nil, nil
	}
	first := edges[0]
	if !locationNeedsBody(edges) {
		return first.rawLink, nil, nil
	}
	body := b.load(first.contentSource, readLocationBody)
	if err := body.readErr; err != nil {
		if errors.Is(err, ErrSourceStale) || errors.Is(err, ErrFileNotFound) ||
			errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return first.rawLink, nil, nil
		}
		return first.rawLink, nil, err
	}
	if body.location == nil {
		lines := body.rawLines
		if lines == nil {
			lines = strings.Split(body.raw, "\n")
		}
		body.location = parseLocationFile(lines)
	}
	raw := first.rawLink
	var best *LinkLocation
	bestOffset := -1
	for _, edge := range edges {
		link, loc, offset := body.location.find(edge)
		if loc != nil && (best == nil || offset < bestOffset) {
			raw, best, bestOffset = link, loc, offset
		}
	}
	return raw, best, nil
}

func parseLocationFile(lines []string) *locationFile {
	fmEnd := frontmatterEnd(lines)
	file := &locationFile{definitions: bodyReferenceDefinitions(lines, fmEnd)}
	walkBodyParagraphs(lines, fmEnd, bodyTableLines(lines, fmEnd), func(lineNum int, raw string) {
		file.paragraphs = append(file.paragraphs, locationParagraph{start: lineNum, end: lineNum + strings.Count(raw, "\n"), raw: raw})
	})
	return file
}

// find returns the raw link, location, and paragraph byte offset of the
// leftmost parsed occurrence matching the edge on its indexed line.
func (f *locationFile) find(edge locationEdge) (string, *LinkLocation, int) {
	i := sort.Search(len(f.paragraphs), func(i int) bool {
		return f.paragraphs[i].end >= edge.lineStart
	})
	if i == len(f.paragraphs) || f.paragraphs[i].start > edge.lineStart {
		return "", nil, 0
	}

	p := &f.paragraphs[i]
	match := locationMatch{line: edge.lineStart, linkType: edge.linkType, rawLink: edge.rawLink}
	if edge.linkType == LinkTypeMarkdown || edge.linkType == LinkTypeMarkdownReference {
		match.referenceTarget = edge.referenceTarget
	}
	span, ok := p.findSpan(match, f.definitions)
	if !ok {
		return "", nil, 0
	}
	raw := edge.rawLink
	if edge.linkType == LinkTypeWikilink {
		if original := p.raw[span.start:span.end]; original != raw {
			raw = strings.Clone(original)
		}
	}
	return raw, &LinkLocation{
		Start: paragraphPosition(p, span.start),
		End:   paragraphPosition(p, span.end),
	}, span.start
}

func (p *locationParagraph) findSpan(match locationMatch, definitions map[string]markdownReferenceDefinition) (bodyLinkSpan, bool) {
	var matches map[locationMatch]bodyLinkSpan
	switch match.linkType {
	case LinkTypeWikilink:
		if p.wikilinks == nil {
			boundaries := scanMarkdownBoundaries(p.raw, p.start)
			p.wikilinks = paragraphWikilinks(boundaries.code, p.start)
		}
		matches = p.wikilinks
	case LinkTypeMarkdown, LinkTypeMarkdownReference:
		if p.markdown == nil {
			boundaries := scanMarkdownBoundaries(p.raw, p.start)
			p.markdown = make(map[locationMatch]bodyLinkSpan)
			for _, span := range markdownSpans(p.raw, definitions, boundaries) {
				raw := p.raw[span.start:span.end]
				line := boundaries.line[span.start]
				if occ, ok := markdownDestinationOccur(span.destination, raw, span.typ, line); ok {
					match := locationMatch{line, span.typ, raw, occ.referenceTarget}
					rememberFirstSpan(p.markdown, match, bodyLinkSpan{span.start, span.end})
				}
			}
		}
		matches = p.markdown
	case LinkTypeTag:
		if p.tags == nil {
			boundaries := scanMarkdownBoundaries(p.raw, p.start)
			_, tagText := parseBodyMarkdown(p.raw, boundaries, definitions)
			p.tags = paragraphTags(tagText, p.start)
		}
		matches = p.tags
	}
	span, ok := matches[match]
	return span, ok
}

func paragraphWikilinks(text string, lineNum int) map[locationMatch]bodyLinkSpan {
	matches := make(map[locationMatch]bodyLinkSpan)
	offset := 0
	for line := range strings.SplitSeq(text, "\n") {
		for _, span := range wikiLinkSpans(line) {
			match := locationMatch{line: lineNum, linkType: LinkTypeWikilink, rawLink: span.raw}
			rememberFirstSpan(matches, match, bodyLinkSpan{offset + span.start, offset + span.end})
		}
		offset += len(line) + 1
		lineNum++
	}
	return matches
}

func paragraphTags(text string, lineNum int) map[locationMatch]bodyLinkSpan {
	matches := make(map[locationMatch]bodyLinkSpan)
	offset := 0
	for line := range strings.SplitSeq(text, "\n") {
		for span := range bodyTagSpans(line) {
			match := locationMatch{line: lineNum, linkType: LinkTypeTag, rawLink: tagRawLink(line[span.start:span.end])}
			rememberFirstSpan(matches, match, bodyLinkSpan{offset + span.start, offset + span.end})
		}
		offset += len(line) + 1
		lineNum++
	}
	return matches
}

func paragraphPosition(p *locationParagraph, offset int) LinkPosition {
	lineOffset := strings.LastIndexByte(p.raw[:offset], '\n') + 1
	return LinkPosition{
		Line:   p.start + strings.Count(p.raw[:offset], "\n"),
		Column: utf8.RuneCountInString(p.raw[lineOffset:offset]) + 1,
	}
}
