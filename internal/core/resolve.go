package core

import (
	"database/sql"
	"errors"
	"fmt"
	"iter"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

const (
	FieldResolveType    = "type"
	FieldResolveName    = "name"
	FieldResolvePath    = "path"
	FieldResolveExists  = "exists"
	FieldResolveSubpath = "subpath"
)

type ResolveResult struct {
	Type    linkmodel.NodeType
	Name    string // note=basename, tag="#tag", phantom=link name, asset=filename
	Path    string // vault-relative path (note/asset only, empty otherwise)
	Exists  bool
	Subpath string
}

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

	fromPath = vaultpath.Normalize(fromPath).String()

	sourceID, err := getNodeID(tx, vaultpath.Normalize(fromPath).NoteKey())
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
	if !mode.RecognizesWikilinks() && strings.HasPrefix(wiki, "[[") && strings.HasSuffix(wiki, "]]") {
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

	if occur.linkType.IsWikilink() && occur.linkType.Body() {
		// Without an indexed occurrence, the alias may have come from a table cell.
		tableLink, ok := wikilinkOccurrence(occur.rawLink, occur.wikiSyntax, occur.lineStart, true)
		if ok && isLinkEscaping(fromPath, tableLink) {
			return nil, fmt.Errorf("%w in source %s: %s", ErrLinkNotFound, fromPath, link)
		}
	}

	sourcePath := vaultpath.Normalize(fromPath)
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
	if result.Type == linkmodel.NodeTypePhantom {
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

func selectLinkOccur(links []linkOccur, input string) *linkOccur {
	for i := range links {
		if links[i].rawLink == input {
			return &links[i]
		}
	}
	return nil
}

func resolveLinkFromDB(db dbExecer, sourcePath vaultpath.Path, link linkOccur) (int64, string, error) {
	return resolveLinkWithBackend(sourcePath, link, dbLinkResolver{db: db})
}

type dbLinkResolver struct {
	db dbExecer
}

func (r dbLinkResolver) resolveSelf(sourcePath vaultpath.Path, link linkOccur) (int64, string, error) {
	id, err := getNodeID(r.db, sourcePath.NoteKey())
	if err != nil {
		return 0, "", err
	}
	return id, link.subpath, nil
}

func (r dbLinkResolver) resolveTag(link linkOccur) (int64, string, error) {
	key := vaultpath.TagName(link.target)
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

func (r dbLinkResolver) resolveBasename(sourcePath vaultpath.Path, target string, link linkOccur) (int64, string, error) {
	return resolveBasenameFromDB(r.db, sourcePath, target, link)
}

// resolvePathFromDB uses the build-time path maps over indexed paths only.
// Construct them lazily here: exact raw, self, tag and basename lookups need no maps.
func resolvePathFromDB(db dbExecer, resolved linkPath, link linkOccur) (int64, string, error) {
	rows, err := db.Query(`SELECT id, type, path FROM nodes WHERE type IN (?, ?) ORDER BY path`, linkmodel.NodeTypeNote, linkmodel.NodeTypeAsset)
	if err != nil {
		return 0, "", err
	}
	var notes, assets []vaultpath.Path
	ids := make(map[vaultpath.Path]int64)
	for rows.Next() {
		var id int64
		var nodeType linkmodel.NodeType
		var path vaultpath.Path
		if err := rows.Scan(&id, &nodeType, &path); err != nil {
			rows.Close()
			return 0, "", err
		}
		ids[path] = id
		if nodeType == linkmodel.NodeTypeNote {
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

	pk := vaultpath.PhantomName(unresolvedPathName(resolved))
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
func resolveBasenameFromDB(db dbExecer, sourcePath vaultpath.Path, target string, link linkOccur) (int64, string, error) {
	mode, err := wikilinkModeFromIndex(db)
	if err != nil {
		return 0, "", err
	}
	for candidates, err := range indexedBasenameCandidates(db, target, mode) {
		if err != nil {
			return 0, "", err
		}
		matches := candidates.matches
		var match basenameMatch
		var ok bool
		if mode.UsesNearestBasename() {
			match, ok = pickNearestBasename(sourcePath, matches, func(candidate basenameMatch) string { return candidate.spelling })
		} else {
			match, ok = pickBasenameMatch(matches)
		}
		if ok {
			return match.id, link.subpath, nil
		}
		if len(matches) > 1 {
			return 0, "", fmt.Errorf("%w: %s resolves to %d %ss", ErrAmbiguousLink, target, len(matches), candidates.nodeType)
		}
	}

	pk := vaultpath.PhantomName(target)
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

type basenameMatch struct {
	id       int64
	path     string
	spelling string
}

type basenameCandidates struct {
	nodeType linkmodel.NodeType
	matches  []basenameMatch
}

type basenameLookupKey interface {
	vaultpath.NoteKey | vaultpath.AssetBasenameKey
	String() string
}

func indexedBasenameCandidates(db dbExecer, name string, mode linkmodel.WikilinkMode) iter.Seq2[basenameCandidates, error] {
	return func(yield func(basenameCandidates, error) bool) {
		if yield(queryBasenameMatches(db, vaultpath.MatchNoteBasename(name), mode)) {
			yield(queryBasenameMatches(db, vaultpath.MatchAssetBasename(name), mode))
		}
	}
}

// queryBasenameMatches queries nodes of the given type matching a lowercase
// NFC basename. The comparison is done in Go, not SQL, so pre-v0.12 NFD index
// rows are still found by basename input. SQL discards only printable ASCII
// names that cannot match; non-ASCII (including invalid UTF-8) stays in Go.
// GLOB stops at NUL, so retain those names separately. The pattern is fixed,
// never derived from user input. No normalized column or custom SQL function is needed.
// Path/source lookups are migrated by rebuilding the index.
func queryBasenameMatches[K basenameLookupKey](db dbExecer, key K, mode linkmodel.WikilinkMode) (basenameCandidates, error) {
	var candidates basenameCandidates
	var matchesName func(string) bool
	switch key := any(key).(type) {
	case vaultpath.NoteKey:
		candidates.nodeType = linkmodel.NodeTypeNote
		matchesName = func(name string) bool { return vaultpath.MatchNoteBasename(name) == key }
	case vaultpath.AssetBasenameKey:
		candidates.nodeType = linkmodel.NodeTypeAsset
		matchesName = func(name string) bool { return vaultpath.MatchAssetBasename(name) == key }
	}
	projection := "SELECT n.id, n.name, n.path, n.path FROM nodes n"
	if mode.UsesNearestBasename() {
		projection = `SELECT n.id, n.name, n.path, COALESCE(s.spelling, n.path)
			FROM nodes n LEFT JOIN nearest_path_spellings s ON s.path=n.path`
	}
	rows, err := db.Query(projection+` WHERE n.type=?
		 AND (n.name = ? COLLATE NOCASE OR n.name GLOB '*[^ -~]*' OR instr(n.name, char(0)) > 0)`, candidates.nodeType, key.String())
	if err != nil {
		return basenameCandidates{}, err
	}
	defer rows.Close()

	for rows.Next() {
		var m basenameMatch
		var name string
		if err := rows.Scan(&m.id, &name, &m.path, &m.spelling); err != nil {
			return basenameCandidates{}, err
		}
		if !matchesName(name) {
			continue
		}
		m.path = vaultpath.Normalize(m.path).String()
		candidates.matches = append(candidates.matches, m)
	}
	return candidates, rows.Err()
}

// pickBasenameMatch selects a single match from basename lookup results.
// A unique match or a vault-root match wins.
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

func unresolvedDestination(source vaultpath.Path, link linkOccur) phantomDestination {
	if link.isBasename {
		return phantomDestination{name: vaultpath.MatchKey(link.target), basename: true}
	}
	return phantomDestination{name: vaultpath.MatchKey(resolveLinkPath(source, link).fallback.String())}
}

func phantomEdgeExists(db dbExecer, sourceID, targetID int64, subpath string, source vaultpath.Path, link linkOccur, mode linkmodel.WikilinkMode) (bool, error) {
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
	kind                   linkmodel.LinkType
	inTable                bool
}

func (e indexedLinkText) occurrence(mode linkmodel.WikilinkMode) (linkOccur, bool) {
	var link linkOccur
	var ok bool
	switch {
	case e.kind.IsWikilink():
		link, ok = wikilinkOccurrence(e.raw, e.syntax, 0, e.inTable)
	case e.kind.IsRawPath():
		return frontmatterPathOccur(e.raw, 0)
	case e.kind.HasReferenceDefinition():
		return markdownDestinationOccur(e.reference, e.raw, e.kind, 0)
	case e.kind.IsInlineMarkdown():
		parsed := parseBodyParagraph(bodyParagraphSource{raw: e.raw, table: e.inTable}, nil, mode)
		for _, candidate := range parsed.occurrences {
			if candidate.linkType.IsInlineMarkdown() && candidate.rawLink == e.raw && !candidate.selfLink {
				return candidate.linkOccur, true
			}
		}
	default:
		if e.kind.IsTag() {
			return linkOccur{rawLink: e.raw, target: e.raw, linkType: e.kind}, true
		}
	}
	link.linkType = e.kind
	return link, ok
}

func fetchNodeResult(db dbExecer, nodeID int64, subpath string) (*ResolveResult, error) {
	var typ linkmodel.NodeType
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
