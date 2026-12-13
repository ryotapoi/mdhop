package core

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/resolution"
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
	mode, err := indexdb.WikilinkMode(tx)
	if err != nil {
		return nil, err
	}

	sourcePath := vaultpath.Normalize(fromPath)
	fromPath = sourcePath.String()

	sourceID, err := getNodeID(tx, sourcePath.NoteKey())
	if err != nil {
		if errors.Is(err, indexdb.ErrNoRows) {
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
	occur := selectLinkOccur(linkparse.Parse(link, nil, mode).Links, link)
	if occur == nil {
		rawPath, ok := linkparse.FrontmatterPath(link, 0)
		if ok && linkDestinationError(sourcePath, rawPath) != nil ||
			strings.HasPrefix(link, "[") && !strings.HasPrefix(link, "[[") {
			return nil, fmt.Errorf("%w in source %s: %s", ErrLinkNotFound, fromPath, link)
		}
		return nil, fmt.Errorf("could not parse link: %s", link)
	}

	if occur.LinkType().IsWikilink() && occur.LinkType().Body() {
		// Without an indexed occurrence, the alias may have come from a table cell.
		tableLink, ok := linkparse.WikiOccurrence(occur.RawLink(), occur.WikiSyntax(), occur.LineStart(), true)
		if ok && linkDestinationError(sourcePath, tableLink) != nil {
			return nil, fmt.Errorf("%w in source %s: %s", ErrLinkNotFound, fromPath, link)
		}
	}

	target, err := resolveLinkFromDB(tx, sourcePath, *occur)
	if errors.Is(err, ErrLinkEscapesVault) {
		return nil, fmt.Errorf("%w in source %s: %s", ErrLinkNotFound, fromPath, link)
	}
	if err != nil {
		return nil, err
	}

	if !target.IsSelected() {
		return nil, indexdb.ErrNoRows
	}
	linkTarget := target.Value()
	targetID, subpath := linkTarget.node.value, linkTarget.subpath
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
		if links[i].RawLink() == input {
			return &links[i]
		}
	}
	return nil
}

func resolveLinkFromDB(db indexdb.Querier, sourcePath vaultpath.Path, link linkOccur) (Selection[resolvedLinkTarget], error) {
	source := &dbCandidateSource{db: db}
	target, err := resolution.Resolve(source, sourcePath, link)
	if err != nil {
		return Selection[resolvedLinkTarget]{}, err
	}
	return resolvedTarget(source.node(target))
}

type dbCandidateSource struct {
	db      indexdb.Querier
	mode    linkmodel.WikilinkMode
	paths   *resolution.MapPaths
	pathIDs map[vaultpath.Path]int64
}

func (s *dbCandidateSource) BasenameMode() (linkmodel.WikilinkMode, error) {
	if s.mode != "" {
		return s.mode, nil
	}
	mode, err := indexdb.WikilinkMode(s.db)
	s.mode = mode
	return mode, err
}

func (s *dbCandidateSource) NoteBasenames(key vaultpath.NoteKey) ([]resolution.Candidate, error) {
	candidates, err := queryBasenameMatches(s.db, key, s.mode)
	return candidates.matches, err
}

func (s *dbCandidateSource) AssetBasenames(key vaultpath.AssetBasenameKey) ([]resolution.Candidate, error) {
	candidates, err := queryBasenameMatches(s.db, key, s.mode)
	return candidates.matches, err
}

func (s *dbCandidateSource) PathCandidates(kind linkmodel.NodeType, target string) ([]resolution.PathCandidate, error) {
	if s.paths == nil {
		if err := s.loadPaths(); err != nil {
			return nil, err
		}
	}
	return s.paths.PathCandidates(kind, target)
}

func (s *dbCandidateSource) loadPaths() error {
	rows, err := s.db.Query(`SELECT id, type, path FROM nodes WHERE `+indexdb.In("type", "?, ?")+` ORDER BY path`, linkmodel.NodeTypeNote, linkmodel.NodeTypeAsset)
	if err != nil {
		return err
	}
	defer rows.Close()
	var notes, assets []vaultpath.Path
	ids := make(map[vaultpath.Path]int64)
	for rows.Next() {
		var id int64
		var nodeType linkmodel.NodeType
		var path vaultpath.Path
		if err := rows.Scan(&id, &nodeType, &path); err != nil {
			return err
		}
		ids[path] = id
		if nodeType == linkmodel.NodeTypeNote {
			notes = append(notes, path)
		} else {
			assets = append(assets, path)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.pathIDs = ids
	s.paths = resolution.CandidatePaths(notes, assets)
	return nil
}

func (s *dbCandidateSource) node(target resolution.Result) (int64, string, error) {
	if target.ID != 0 {
		return target.ID, target.Subpath, nil
	}
	switch target.Type {
	case linkmodel.NodeTypeTag:
		id, err := getNodeID(s.db, vaultpath.TagName(target.Name))
		if errors.Is(err, indexdb.ErrNoRows) {
			return 0, "", fmt.Errorf("tag not found: %s", target.Name)
		}
		return id, target.Subpath, err
	case linkmodel.NodeTypePhantom:
		id, err := getNodeID(s.db, vaultpath.PhantomName(target.Name))
		if errors.Is(err, indexdb.ErrNoRows) {
			name := target.Name
			if target.Destination.Fallback != (vaultpath.Path{}) {
				name = target.Destination.Fallback.String()
			}
			return 0, "", fmt.Errorf("%w: %s", ErrLinkNotFound, name)
		}
		return id, target.Subpath, err
	case linkmodel.NodeTypeNote, linkmodel.NodeTypeAsset:
		if s.pathIDs != nil {
			return s.pathIDs[target.Path], target.Subpath, nil
		}
		id, err := getNodeID(s.db, target.Path.NoteKey())
		return id, target.Subpath, err
	default:
		return 0, "", nil
	}
}

type basenameCandidates struct {
	nodeType linkmodel.NodeType
	matches  []resolution.Candidate
}

type basenameLookupKey interface {
	vaultpath.NoteKey | vaultpath.AssetBasenameKey
	String() string
}

func queryBasenameMatches[K basenameLookupKey](db indexdb.Querier, key K, mode linkmodel.WikilinkMode) (basenameCandidates, error) {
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
	rows, err := db.Query(projection+basenameCandidateSQL, candidates.nodeType, key.String())
	if err != nil {
		return basenameCandidates{}, err
	}
	defer rows.Close()

	for rows.Next() {
		var m resolution.Candidate
		var name, path string
		if err := rows.Scan(&m.ID, &name, &path, &m.Spelling); err != nil {
			return basenameCandidates{}, err
		}
		if !matchesName(name) {
			continue
		}
		m.Path = vaultpath.Normalize(path)
		candidates.matches = append(candidates.matches, m)
	}
	return candidates, rows.Err()
}

const basenameCandidateSQL = ` WHERE n.type=?
		 AND (n.name = ? COLLATE NOCASE OR n.name GLOB '*[^ -~]*' OR instr(n.name, char(0)) > 0)`

func edgeExists(db indexdb.Querier, sourceID, targetID int64, subpath string) (bool, error) {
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
	if link.IsBasename() {
		return phantomDestination{name: vaultpath.MatchKey(link.Target()), basename: true}
	}
	return phantomDestination{name: vaultpath.MatchKey(resolveLinkPath(source, link).Fallback.String())}
}

func phantomEdgeExists(db indexdb.Querier, sourceID, targetID int64, subpath string, source vaultpath.Path, link linkOccur, mode linkmodel.WikilinkMode) (bool, error) {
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
	return linkparse.IndexedOccurrence(e.raw, e.syntax, e.reference, e.kind, e.inTable, mode)
}

func fetchNodeResult(db indexdb.Querier, nodeID int64, subpath string) (*ResolveResult, error) {
	var typ linkmodel.NodeType
	var name string
	var path indexdb.NullString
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
