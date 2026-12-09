package core

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
)

// Resolve field names accepted by resolve --fields and used in its output.
const (
	FieldResolveType    = "type"
	FieldResolveName    = "name"
	FieldResolvePath    = "path"
	FieldResolveExists  = "exists"
	FieldResolveSubpath = "subpath"
)

// ResolveResult is the result of resolving a link.
type ResolveResult struct {
	Type    NodeType // NodeTypeNote/NodeTypeAsset/NodeTypePhantom/NodeTypeTag
	Name    string   // note=basename, tag="#tag", phantom=link name, asset=filename
	Path    string   // vault-relative path (note/asset only, empty otherwise)
	Exists  bool     // file existence flag
	Subpath string   // "#Heading" / "#^block" (if any)
}

// Resolve resolves a link from a source file and returns the target node info.
func Resolve(vaultPath, fromPath, link string, locations ...Locations) (*ResolveResult, error) {
	return resolve(vaultPath, fromPath, link, 0, locations...)
}

// ResolveAtLine selects an exact indexed raw link at a one-based physical line.
// It does not reparse the link or fall back to another indexed occurrence.
func ResolveAtLine(vaultPath, fromPath, link string, line int, locations ...Locations) (*ResolveResult, error) {
	if line < 1 {
		return nil, fmt.Errorf("line must be >= 1")
	}
	return resolve(vaultPath, fromPath, link, line, locations...)
}

func resolve(vaultPath, fromPath, link string, line int, locations ...Locations) (*ResolveResult, error) {
	tx, closeIndex, err := openReadIndex(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer closeIndex()
	mode, err := wikilinkModeFromIndex(tx)
	if err != nil {
		return nil, err
	}

	fromPath = NormalizePath(fromPath)

	// Look up source node.
	sourceID, err := getNodeID(tx, noteKey(fromPath))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("source not in index: %s: %w", fromPath, ErrFileNotRegistered)
		}
		return nil, err
	}

	// Exact raw occurrences carry their index-time context, including table
	// aliases and reference definitions. Never choose an arbitrary occurrence.
	query := `SELECT DISTINCT target_id, COALESCE(subpath, '') FROM edges
  WHERE source_id = ? AND raw_link = ?`
	args := []any{sourceID, link}
	if line > 0 {
		query += " AND line_start = ?"
		args = append(args, line)
	}
	rows, err := tx.Query(query+" LIMIT 2", args...)
	if err != nil {
		return nil, err
	}
	var exactID int64
	var exactSubpath string
	found := rows.Next()
	if found {
		if err := rows.Scan(&exactID, &exactSubpath); err != nil {
			rows.Close()
			return nil, err
		}
	}
	ambiguous := found && rows.Next()
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if ambiguous {
		return nil, fmt.Errorf("%w: raw link has different indexed meanings in %s: %s", ErrAmbiguousLink, fromPath, link)
	}
	if found {
		return fetchNodeResult(tx, exactID, exactSubpath)
	}

	wiki := strings.TrimPrefix(link, "!")
	if !mode.recognizesWikilinks() && strings.HasPrefix(wiki, "[[") && strings.HasSuffix(wiki, "]]") {
		return nil, diagnostic.Errorf("%w: %q is not a link in wikilink mode off", ErrLinkNotFound, link)
	}
	if line > 0 {
		return nil, fmt.Errorf("%w in source %s at line %d: %s", ErrLinkNotFound, fromPath, line, link)
	}

	// If multiple linkOccurs (e.g. nested tag expansion), filter by rawLink == link.
	occur := selectLinkOccur(parseLinksWithLinkKeys(link, nil, mode).Links, link)
	if occur == nil {
		rawPath, ok := frontmatterPathOccur(link, 0)
		if ok && isLinkEscaping(fromPath, rawPath) ||
			strings.HasPrefix(link, "[") && !strings.HasPrefix(link, "[[") {
			return nil, fmt.Errorf("%w in source %s: %s", ErrLinkNotFound, fromPath, link)
		}
		return nil, fmt.Errorf("could not parse link: %s", link)
	}

	if occur.linkType == LinkTypeWikilink {
		// Without an indexed occurrence, the alias may have come from a table cell.
		tableLink, ok := wikilinkOccurrence(occur.rawLink, occur.wikiSyntax, occur.lineStart, true)
		if ok && isLinkEscaping(fromPath, tableLink) {
			return nil, fmt.Errorf("%w in source %s: %s", ErrLinkNotFound, fromPath, link)
		}
	}

	// Resolve the link via DB.
	sourcePath := logicalPathOf(fromPath)
	targetID, subpath, err := resolveLinkFromDB(tx, sourcePath, *occur)
	if errors.Is(err, ErrLinkEscapesVault) {
		return nil, fmt.Errorf("%w in source %s: %s", ErrLinkNotFound, fromPath, link)
	}
	if err != nil {
		return nil, err
	}

	result, err := fetchNodeResult(tx, targetID, subpath)
	if err != nil {
		return nil, err
	}
	var exists bool
	if result.Type == NodeTypePhantom {
		exists, err = phantomEdgeExists(tx, sourceID, targetID, subpath, sourcePath, *occur, mode)
	} else {
		exists, err = edgeExists(tx, sourceID, targetID, subpath)
	}
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, fmt.Errorf("%w in source %s: %s", ErrLinkNotFound, fromPath, link)
	}

	return result, nil
}

// selectLinkOccur picks the linkOccur whose rawLink matches the input exactly.
// Returns nil if no match is found.
func selectLinkOccur(links []linkOccur, input string) *linkOccur {
	for i := range links {
		if links[i].rawLink == input {
			return &links[i]
		}
	}
	return nil
}

// resolveLinkFromDB resolves a linkOccur to a target node ID using DB queries.
func resolveLinkFromDB(db dbExecer, sourcePath logicalPath, link linkOccur) (int64, string, error) {
	return resolveLinkWithBackend(sourcePath, link, dbLinkResolver{db: db})
}

type dbLinkResolver struct {
	db dbExecer
}

func (r dbLinkResolver) resolveSelf(sourcePath logicalPath, link linkOccur) (int64, string, error) {
	id, err := getNodeID(r.db, noteKey(sourcePath.normalized))
	if err != nil {
		return 0, "", err
	}
	return id, link.subpath, nil
}

func (r dbLinkResolver) resolveTag(link linkOccur) (int64, string, error) {
	key := tagKey(link.target)
	id, err := getNodeID(r.db, key)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, "", fmt.Errorf("tag not found: %s", link.target)
		}
		return 0, "", err
	}
	return id, "", nil
}

func (r dbLinkResolver) resolvePath(resolved linkPath, link linkOccur) (int64, string, error) {
	return resolvePathFromDB(r.db, resolved, link)
}

func (r dbLinkResolver) resolveBasename(sourcePath logicalPath, target string, link linkOccur) (int64, string, error) {
	return resolveBasenameFromDB(r.db, sourcePath, target, link)
}

// resolvePathFromDB uses the build-time path maps over indexed paths only.
// Construct them lazily here: exact raw, self, tag and basename lookups need no maps.
func resolvePathFromDB(db dbExecer, resolved linkPath, link linkOccur) (int64, string, error) {
	rows, err := db.Query(`SELECT id, type, path FROM nodes WHERE type IN (?, ?) ORDER BY path`, NodeTypeNote, NodeTypeAsset)
	if err != nil {
		return 0, "", err
	}
	var notes, assets []logicalPath
	ids := make(map[logicalPath]int64)
	for rows.Next() {
		var id int64
		var nodeType NodeType
		var path logicalPath
		if err := rows.Scan(&id, &nodeType, &path); err != nil {
			rows.Close()
			return 0, "", err
		}
		ids[path] = id
		if nodeType == NodeTypeNote {
			notes = append(notes, path)
		} else {
			assets = append(assets, path)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, "", err
	}
	// Path order matches build's lexical traversal for paths whose aliases collide,
	// independently of node insertion order.
	rm := newResolveMaps(notes, assets)
	if path, _, found := rm.lookupLinkPath(resolved); found {
		return ids[path], link.subpath, nil
	}

	var id int64

	pk := phantomKey(unresolvedPathName(resolved))
	err = db.QueryRow(`SELECT id FROM nodes WHERE node_key = ?`, pk).Scan(&id)
	if err == nil {
		return id, link.subpath, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, "", err
	}

	return 0, "", fmt.Errorf("%w: %s", ErrLinkNotFound, resolved.fallback)
}

// resolveBasenameFromDB finds a note/asset node by basename (case-insensitive).
// Resolution order: note → asset → phantom.
// Candidate selection follows the mode stored in the same index snapshot.
func resolveBasenameFromDB(db dbExecer, sourcePath logicalPath, target string, link linkOccur) (int64, string, error) {
	mode, err := wikilinkModeFromIndex(db)
	if err != nil {
		return 0, "", err
	}
	lower := matchKey(target)
	for _, nodeType := range []NodeType{NodeTypeNote, NodeTypeAsset} {
		matches, err := queryBasenameMatchesForMode(db, nodeType, lower, mode)
		if err != nil {
			return 0, "", err
		}
		var match basenameMatch
		var ok bool
		if mode.usesNearestBasename() {
			match, ok = pickNearestBasename(sourcePath, matches, func(candidate basenameMatch) string { return candidate.spelling })
		} else {
			match, ok = pickBasenameMatch(matches)
		}
		if ok {
			return match.id, link.subpath, nil
		}
		if len(matches) > 1 {
			return 0, "", fmt.Errorf("%w: %s resolves to %d %ss", ErrAmbiguousLink, target, len(matches), nodeType)
		}
	}

	// 0 matches → look for phantom.
	pk := phantomKey(target)
	var id int64
	err = db.QueryRow(`SELECT id FROM nodes WHERE node_key = ?`, pk).Scan(&id)
	if err == nil {
		return id, link.subpath, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, "", err
	}

	return 0, "", fmt.Errorf("%w: %s", ErrLinkNotFound, target)
}

// basenameMatch is a node matched by case-insensitive basename lookup.
type basenameMatch struct {
	id       int64
	path     string
	spelling string
}

// queryBasenameMatches queries nodes of the given type matching a lowercase
// NFC basename. The comparison is done in Go, not SQL, so pre-v0.12 NFD index
// rows are still found by basename input. SQL discards only printable ASCII
// names that cannot match; non-ASCII (including invalid UTF-8) stays in Go.
// GLOB stops at NUL, so retain those names separately. The pattern is fixed,
// never derived from user input. No normalized column or custom SQL function is needed.
// Path/source lookups are migrated by rebuilding the index.
func queryBasenameMatches(db dbExecer, nodeType NodeType, lowerName string) ([]basenameMatch, error) {
	return queryBasenameMatchesForMode(db, nodeType, lowerName, WikilinkStrict)
}

func queryBasenameMatchesForMode(db dbExecer, nodeType NodeType, lowerName string, mode WikilinkMode) ([]basenameMatch, error) {
	projection := "SELECT n.id, n.name, n.path, n.path FROM nodes n"
	if mode.usesNearestBasename() {
		projection = `SELECT n.id, n.name, n.path, COALESCE(s.spelling, n.path)
			FROM nodes n LEFT JOIN nearest_path_spellings s ON s.path=n.path`
	}
	rows, err := db.Query(projection+` WHERE n.type=?
		 AND (n.name = ? COLLATE NOCASE OR n.name GLOB '*[^ -~]*' OR instr(n.name, char(0)) > 0)`, nodeType, lowerName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var matches []basenameMatch
	for rows.Next() {
		var m basenameMatch
		var name string
		if err := rows.Scan(&m.id, &name, &m.path, &m.spelling); err != nil {
			return nil, err
		}
		if matchKey(name) != lowerName {
			continue
		}
		m.path = NormalizePath(m.path)
		matches = append(matches, m)
	}
	return matches, rows.Err()
}

// pickBasenameMatch selects a single match from basename lookup results.
// A unique match wins; among multiple matches the vault-root file wins
// (root-priority rule, ADR 0004). Returns false when no unambiguous choice
// exists (zero matches, or multiple matches none of which is at the root).
func pickBasenameMatch(matches []basenameMatch) (basenameMatch, bool) {
	if len(matches) == 1 {
		return matches[0], true
	}
	var root basenameMatch
	for _, m := range matches {
		if isRootFile(m.path) && m.path > root.path {
			root = m
		}
	}
	return root, root.path != ""
}

// edgeExists checks if an edge from source to target with matching subpath exists.
func edgeExists(db dbExecer, sourceID, targetID int64, subpath string) (bool, error) {
	var count int
	err := db.QueryRow(
		`SELECT COUNT(*) FROM edges WHERE source_id = ? AND target_id = ? AND COALESCE(subpath, '') = ?`,
		sourceID, targetID, subpath,
	).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

type phantomDestination struct {
	name     string
	basename bool
}

func unresolvedDestination(source logicalPath, link linkOccur) phantomDestination {
	if link.isBasename {
		return phantomDestination{name: matchKey(link.target), basename: true}
	}
	return phantomDestination{name: matchKey(resolveLinkPath(source, link).fallback.normalized)}
}

func phantomEdgeExists(db dbExecer, sourceID, targetID int64, subpath string, source logicalPath, link linkOccur, mode WikilinkMode) (bool, error) {
	want := unresolvedDestination(source, link)
	rows, err := db.Query(`SELECT raw_link, wiki_syntax, COALESCE(reference_target, ''), link_type, in_table
		FROM edges WHERE source_id = ? AND target_id = ? AND COALESCE(subpath, '') = ?`, sourceID, targetID, subpath)
	if err != nil {
		return false, err
	}
	defer rows.Close()

	for rows.Next() {
		var text indexedLinkText
		if err := rows.Scan(&text.raw, &text.syntax, &text.reference, &text.kind, &text.inTable); err != nil {
			return false, err
		}
		if occurrence, ok := text.occurrence(mode); ok && unresolvedDestination(source, occurrence) == want {
			return true, nil
		}
	}
	return false, rows.Err()
}

type indexedLinkText struct {
	raw, syntax, reference string
	kind                   LinkType
	inTable                bool
}

func (e indexedLinkText) occurrence(mode WikilinkMode) (linkOccur, bool) {
	var link linkOccur
	var ok bool
	switch e.kind {
	case LinkTypeWikilink, LinkTypeFrontmatterWikilink:
		link, ok = wikilinkOccurrence(e.raw, e.syntax, 0, e.inTable)
	case LinkTypeFrontmatterPath:
		return frontmatterPathOccur(e.raw, 0)
	case LinkTypeMarkdownReference:
		return markdownDestinationOccur(e.reference, e.raw, e.kind, 0)
	case LinkTypeMarkdown:
		parsed := parseBodyParagraph(bodyParagraphSource{raw: e.raw, table: e.inTable}, nil, mode)
		for _, candidate := range parsed.occurrences {
			if candidate.linkType == e.kind && candidate.rawLink == e.raw && !candidate.selfLink {
				return candidate.linkOccur, true
			}
		}
	default:
		if isTagLinkType(e.kind) {
			return linkOccur{rawLink: e.raw, target: e.raw, linkType: e.kind}, true
		}
	}
	link.linkType = e.kind
	return link, ok
}

// fetchNodeResult retrieves the target node info and builds a ResolveResult.
func fetchNodeResult(db dbExecer, nodeID int64, subpath string) (*ResolveResult, error) {
	var typ NodeType
	var name string
	var path sql.NullString
	var existsFlag int

	err := db.QueryRow(
		`SELECT type, name, path, exists_flag FROM nodes WHERE id = ?`,
		nodeID,
	).Scan(&typ, &name, &path, &existsFlag)
	if err != nil {
		return nil, err
	}

	return &ResolveResult{
		Type:    typ,
		Name:    name,
		Path:    path.String,
		Exists:  existsFlag == 1,
		Subpath: subpath,
	}, nil
}
