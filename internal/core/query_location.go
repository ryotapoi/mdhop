package core

import (
	"errors"
	"io/fs"
	"os"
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

// queryFirstLinkEdges returns the indexed edges on the first source line that
// links to target. Frontmatter edges are already in column order. The caller
// locates body edges in the source to determine the leftmost link.
func queryFirstLinkEdges(db dbExecer, sourceID, targetID int64, key string) ([]locationEdge, error) {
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
	start int
	raw   string
}

type locationFile struct {
	paragraphs  []locationParagraph
	definitions map[string]string
}

// linkLocator caches sources reused across relations. A nil cached file
// means its positions cannot be determined.
type linkLocator struct {
	diskPaths *vaultDiskPathResolver
	files     map[string]*locationFile
}

func newLinkLocator(diskPaths *vaultDiskPathResolver) *linkLocator {
	return &linkLocator{diskPaths: diskPaths, files: make(map[string]*locationFile)}
}

// locate returns the raw link and location of the leftmost edge on the first
// indexed line, falling back to the first indexed raw link without a location.
func (l *linkLocator) locate(edges []locationEdge, cacheSource bool) (string, *LinkLocation, error) {
	if len(edges) == 0 {
		return "", nil, nil
	}
	first := edges[0]
	switch first.linkType {
	case LinkTypeFrontmatter, LinkTypeFrontmatterWikilink, LinkTypeFrontmatterPath:
		return first.rawLink, nil, nil
	}
	if first.lineStart <= 0 {
		return first.rawLink, nil, nil
	}
	file, err := l.load(first.contentSource, cacheSource)
	if err != nil || file == nil {
		return first.rawLink, nil, err
	}
	raw := first.rawLink
	var best *LinkLocation
	bestOffset := -1
	for _, edge := range edges {
		link, loc, offset := file.find(edge)
		if loc != nil && (best == nil || offset < bestOffset) {
			raw, best, bestOffset = link, loc, offset
		}
	}
	return raw, best, nil
}

func (l *linkLocator) load(source contentSource, cacheSource bool) (*locationFile, error) {
	if !cacheSource {
		return readLocationFile(l.diskPaths, source)
	}
	if file, ok := l.files[source.path]; ok {
		return file, nil
	}
	file, err := readLocationFile(l.diskPaths, source)
	if err != nil {
		return nil, err
	}
	l.files[source.path] = file
	return file, nil
}

// readLocationFile returns nil without error when the file is missing or its
// mtime differs from the index, using the same criterion as checkStale.
func readLocationFile(diskPaths *vaultDiskPathResolver, source contentSource) (*locationFile, error) {
	fullPath, err := diskPaths.existingPath(source.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return nil, nil
		}
		return nil, err
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return nil, nil
		}
		return nil, err
	}
	if info.ModTime().Unix() != source.mtime {
		return nil, nil
	}
	content, err := os.ReadFile(fullPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return nil, nil
		}
		return nil, err
	}
	// Split like parseLinks so line numbers match the index.
	lines := strings.Split(string(content), "\n")
	fmEnd := frontmatterEnd(lines)
	file := &locationFile{definitions: bodyReferenceDefinitions(lines, fmEnd)}
	walkBodyParagraphs(lines, fmEnd, func(lineNum int, raw string) {
		file.paragraphs = append(file.paragraphs, locationParagraph{start: lineNum, raw: raw})
	})
	return file, nil
}

// find returns the raw link, location, and paragraph byte offset of the
// leftmost parsed occurrence matching the edge on its indexed line.
func (f *locationFile) find(edge locationEdge) (string, *LinkLocation, int) {
	for _, p := range f.paragraphs {
		last := p.start + strings.Count(p.raw, "\n")
		if edge.lineStart < p.start || edge.lineStart > last {
			continue
		}
		if span, ok := f.findSpan(p, edge); ok {
			raw := edge.rawLink
			if edge.linkType == LinkTypeWikilink {
				if original := p.raw[span.start:span.end]; original != raw {
					// Keep the returned link independent of the source paragraph.
					raw = strings.Clone(original)
				}
			}
			return raw, &LinkLocation{
				Start: paragraphPosition(p, span.start),
				End:   paragraphPosition(p, span.end),
			}, span.start
		}
		break
	}
	return "", nil, 0
}

func (f *locationFile) findSpan(p locationParagraph, edge locationEdge) (bodyLinkSpan, bool) {
	boundaries := scanMarkdownBoundaries(p.raw, p.start)
	switch edge.linkType {
	case LinkTypeWikilink:
		// Wikilinks are indexed from code-masked physical lines.
		offset, lineNum := 0, p.start
		for line := range strings.SplitSeq(boundaries.code, "\n") {
			if lineNum == edge.lineStart {
				for _, span := range wikiLinkSpans(line) {
					if span.raw == edge.rawLink {
						return bodyLinkSpan{offset + span.start, offset + span.end}, true
					}
				}
				break
			}
			offset += len(line) + 1
			lineNum++
		}
	case LinkTypeMarkdown, LinkTypeMarkdownReference:
		for _, span := range markdownSpans(p.raw, f.definitions, boundaries) {
			if boundaries.line[span.start] != edge.lineStart || span.typ != edge.linkType || p.raw[span.start:span.end] != edge.rawLink {
				continue
			}
			if occ, ok := markdownDestinationOccur(span.destination, edge.rawLink, span.typ, edge.lineStart); ok && occ.referenceTarget == edge.referenceTarget {
				return bodyLinkSpan{span.start, span.end}, true
			}
		}
	case LinkTypeTag:
		_, tagText := parseBodyMarkdown(p.raw, boundaries, f.definitions)
		offset, lineNum := 0, p.start
		for line := range strings.SplitSeq(tagText, "\n") {
			if lineNum == edge.lineStart {
				for span := range bodyTagSpans(line) {
					if line[span.start:span.end] == edge.rawLink {
						return bodyLinkSpan{offset + span.start, offset + span.end}, true
					}
				}
				break
			}
			offset += len(line) + 1
			lineNum++
		}
	}
	return bodyLinkSpan{}, false
}

func paragraphPosition(p locationParagraph, offset int) LinkPosition {
	lineOffset := strings.LastIndexByte(p.raw[:offset], '\n') + 1
	return LinkPosition{
		Line:   p.start + strings.Count(p.raw[:offset], "\n"),
		Column: utf8.RuneCountInString(p.raw[lineOffset:offset]) + 1,
	}
}
