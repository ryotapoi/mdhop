package core

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
)

type buildInputs struct {
	root                 disk.Path
	omitted, fingerprint string
	cfg                  *Config
	mode                 WikilinkMode
	modeSelection        buildWikilinkMode
	notes, assets        []logicalPath
	files                map[logicalPath]fileSignature
	spellings            map[logicalPath]string
	disk                 *vaultDiskPathResolver
	indexFiles           *indexFileMatcher
	scanSkips            map[string]string
	readSkips            map[logicalPath]unreadableBuildNote
	includeRetargeted    bool
}

func collectBuildInputs(root disk.Path, indexFiles *indexFileMatcher, omitted string, modeSelection buildWikilinkMode, locations ...Locations) (*buildInputs, error) {
	cfg, err := LoadConfig(string(root), locations...)
	if err != nil {
		return nil, err
	}
	mode, err := modeSelection.selectMode(cfg.Build.WikilinkMode, indexFiles.dbPath)
	if err != nil {
		return nil, err
	}
	if err := validateGlobPatterns(cfg.Build.ExcludePaths); err != nil {
		return nil, err
	}
	inputs := &buildInputs{root: root, omitted: omitted, cfg: &cfg, mode: mode, modeSelection: modeSelection, files: make(map[logicalPath]fileSignature), indexFiles: indexFiles}
	var unreadableDirectory func(string, error)
	if inputs.skipsLocalInputs() {
		inputs.scanSkips = make(map[string]string)
		unreadableDirectory = func(path string, err error) {
			inputs.scanSkips[path+"/"] = err.Error()
		}
	}
	skip := vaultPathFilter(indexFiles.matches)
	notes, err := walkVaultFiles(root, NodeTypeNote, skip, unreadableDirectory)
	if err != nil {
		return nil, err
	}
	assets, err := walkVaultFiles(root, NodeTypeAsset, skip, unreadableDirectory)
	if err != nil {
		return nil, err
	}
	notes = filterBuildExcludes(notes, cfg.Build.ExcludePaths)
	assets = filterBuildExcludes(assets, cfg.Build.ExcludePaths)
	if omitted != "" {
		kept := assets[:0]
		for _, path := range assets {
			if path.normalized != omitted {
				kept = append(kept, path)
			}
		}
		assets = kept
	}
	inputs.fingerprint, err = buildFingerprint(string(root), &cfg, mode)
	if err != nil {
		return nil, err
	}
	// Publication verification collects independently with a fresh resolver.
	inputs.disk = newReadVaultDiskPathResolver(string(root))
	if mode.usesNearestBasename() {
		inputs.spellings = make(map[logicalPath]string)
	}
	inputs.notes, err = inputs.collectFileSignatures(notes, NodeTypeNote)
	if err != nil {
		return nil, err
	}
	inputs.assets, err = inputs.collectFileSignatures(assets, NodeTypeAsset)
	if err != nil {
		return nil, err
	}
	return inputs, nil
}

// Only index-effective settings participate; JSON stabilizes map key order.
func buildFingerprint(root string, cfg *Config, mode WikilinkMode) (string, error) {
	excludes := append([]string(nil), cfg.Build.ExcludePaths...)
	links := append([]string(nil), cfg.Meta.LinkKeys...)
	sort.Strings(excludes)
	sort.Strings(links)
	encoded, err := json.Marshal(struct {
		Root               string
		Version            int
		WikilinkMode       WikilinkMode
		Excludes, LinkKeys []string
		Types              map[string]MetaTypeInfo
	}{root, indexInterpretationVersion, mode, excludes, links, cfg.Meta.Types})
	return string(encoded), err
}

func verifyBuildInputs(inputs *buildInputs, locations ...Locations) error {
	current, err := collectBuildInputs(inputs.root, inputs.indexFiles, inputs.omitted, inputs.modeSelection, locations...)
	if err != nil {
		return err
	}
	for path := range inputs.readSkips {
		if _, exists := current.files[path]; !exists {
			return buildInputChanged(path.normalized)
		}
		if _, err := current.readNote(path); err != nil {
			return err
		}
	}
	if current.fingerprint != inputs.fingerprint || !reflect.DeepEqual(current.files, inputs.files) || !maps.Equal(current.spellings, inputs.spellings) ||
		!maps.Equal(current.scanSkips, inputs.scanSkips) || !maps.Equal(current.readSkips, inputs.readSkips) {
		return buildInputChanged(string(inputs.root))
	}
	return nil
}

// BuildFull regenerates without reusing the previous index's contents.
func BuildFull(vaultPath string, locations ...Locations) (*BuildResult, error) {
	return BuildWithRecovery(vaultPath, true, nil, locations...)
}

// BuildWithRecovery reports a previous mutation before regenerating its index.
func BuildWithRecovery(vaultPath string, full bool, notify func(*InterruptedMutation), locations ...Locations) (*BuildResult, error) {
	return BuildWithMode(vaultPath, full, nil, notify, locations...)
}

func BuildWithMode(vaultPath string, full bool, mode *WikilinkMode, notify func(*InterruptedMutation), locations ...Locations) (*BuildResult, error) {
	return BuildWithOptions(vaultPath, BuildOptions{Full: full, WikilinkMode: mode}, notify, locations...)
}

// BuildOptions selects how to build the index and whether to compare link targets.
type BuildOptions struct {
	Full              bool
	WikilinkMode      *WikilinkMode
	IncludeRetargeted bool
}

func BuildWithOptions(vaultPath string, opts BuildOptions, notify func(*InterruptedMutation), locations ...Locations) (*BuildResult, error) {
	full, mode := opts.Full, opts.WikilinkMode
	if mode != nil {
		if _, err := ParseWikilinkMode(string(*mode)); err != nil {
			return nil, err
		}
	}
	root, err := canonicalVault(vaultPath)
	if err != nil {
		return nil, err
	}
	location := selectedLocations(locations)
	indexPath, err := indexPathForRoot(root, location)
	if err != nil {
		return nil, err
	}
	writer, err := beginIndexWrite(string(root), indexPath, IndexWritePolicy{
		recovery: &indexWriteRecovery{notify: notify},
		checkPlacement: func(files *indexFileMatcher) error {
			return checkBuildConfigPlacement(files.dbPath, vaultPath, root, location, full)
		},
	}, location)
	if err != nil {
		return nil, err
	}
	defer writer.Close()
	dbp, indexFiles, record := writer.dbPath, writer.indexFiles, writer.interrupted
	inputs, err := collectBuildInputs(root, indexFiles, "", buildWikilinkMode{explicit: mode, full: full}, locations...)
	if err != nil {
		return nil, err
	}
	inputs.includeRetargeted = opts.IncludeRetargeted
	if !full && record == nil {
		state, err := loadBuildState(dbp, inputs.fingerprint, inputs.mode)
		if err != nil {
			return nil, err
		}
		if state != nil {
			return buildIncremental(dbp, inputs, state, locations...)
		}
	}
	prepared, err := prepareBuild(inputs)
	if err != nil {
		return nil, err
	}
	result, err := buildPrepared(dbp, prepared, locations...)
	if err != nil || record == nil {
		return result, err
	}
	return result, clearPublishedMutationRecord(dbp, record)
}

// The stored representation includes skipped/phantom links and reference
// destinations, rather than attempting to reconstruct parsing from edges.
type savedBuildLink struct {
	Target                                        string
	Basename, Relative                            bool
	Type                                          LinkType
	Raw, FrontmatterKey, ReferenceTarget, Subpath string
	WikiSyntax                                    string `json:",omitempty"`
	Start, End                                    int
	InTable                                       bool
}

func saveLink(link linkOccur) savedBuildLink {
	return savedBuildLink{link.target, link.isBasename, link.isRelative, link.linkType, link.rawLink, link.frontmatterKey, link.referenceTarget, link.subpath, link.wikiSyntax, link.lineStart, link.lineEnd, link.inTable}
}
func (link savedBuildLink) occurrence() linkOccur {
	return linkOccur{target: link.Target, isBasename: link.Basename, isRelative: link.Relative, linkType: link.Type, rawLink: link.Raw, wikiSyntax: link.WikiSyntax, frontmatterKey: link.FrontmatterKey, referenceTarget: link.ReferenceTarget, subpath: link.Subpath, lineStart: link.Start, lineEnd: link.End, inTable: link.InTable}
}

// Classification follows the actual dispatch, including self/tag precedence.
type buildDependencyResolver struct{}

func (buildDependencyResolver) resolveSelf(_ logicalPath, _ linkOccur) (string, string, error) {
	return "", "", nil
}
func (buildDependencyResolver) resolveTag(_ linkOccur) (string, string, error) { return "", "", nil }
func (buildDependencyResolver) resolvePath(path linkPath, link linkOccur) (string, string, error) {
	if path.selfFallback != (logicalPath{}) {
		return "markdown-self:" + path.explicitNote.normalized, "", nil
	}
	if isMarkdownPathLink(link.linkType) {
		return "markdown:" + link.target, "", nil
	}
	return "path:" + path.fallback.normalized, "", nil
}
func (buildDependencyResolver) resolveBasename(_ logicalPath, target string, _ linkOccur) (string, string, error) {
	return "basename:" + matchKey(target), "", nil
}
func buildDependency(source logicalPath, link linkOccur) (string, error) {
	dependency, _, err := resolveLinkWithBackend(source, link, buildDependencyResolver{})
	return dependency, err
}

func dependencyResolution(sourcePath logicalPath, dependency string, rm *resolveMaps) string {
	var path logicalPath
	var typ NodeType
	var found bool
	if target, ok := strings.CutPrefix(dependency, "basename:"); ok {
		if isAmbiguousBasenameLink(target, rm) {
			return "ambiguous"
		}
		path, typ, found = rm.lookupBasename(sourcePath, target)
	} else if target, ok := strings.CutPrefix(dependency, "markdown:"); ok {
		path, typ, found = rm.lookupLinkPath(markdownLinkPath(sourcePath, target))
	} else if target, ok := strings.CutPrefix(dependency, "markdown-self:"); ok {
		path, typ, found = rm.lookupLinkPath(linkPath{explicitNote: logicalPathOf(target), selfFallback: sourcePath})
	} else if target, ok := strings.CutPrefix(dependency, "path:"); ok {
		path, typ, found = rm.lookupPath(logicalPathOf(target))
	}
	if !found {
		return ""
	}
	return string(typ) + ":" + path.normalized
}

type savedBuildFile struct {
	signature fileSignature
	kind      NodeType
	warnings  []string
}
type savedBuildState struct {
	files     map[logicalPath]savedBuildFile
	spellings map[logicalPath]string
}

func loadBuildState(path disk.Path, fingerprint string, mode WikilinkMode) (*savedBuildState, error) {
	if _, err := disk.Stat(path); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	db, err := openDBWithAccess(path, sqliteReadWrite)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	version, err := indexVersion(db)
	if err != nil {
		err = classifyIndexOpenError(path, err)
		if errors.Is(err, ErrIndexNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if version != indexInterpretationVersion {
		return nil, nil
	}
	savedMode, err := indexWikilinkMode(db, version)
	if err != nil {
		return nil, err
	}
	if savedMode != mode {
		return nil, nil
	}
	if err := checkIndexSchema(db); err != nil {
		if errors.Is(err, ErrIndexRequiresRebuild) {
			return nil, nil
		}
		return nil, err
	}
	var tables int
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('build_state','build_files','build_links')").Scan(&tables); err != nil {
		return nil, err
	}
	if tables != 3 {
		return nil, nil
	}
	var saved string
	if err := db.QueryRow("SELECT fingerprint FROM build_state WHERE id=1").Scan(&saved); errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	if saved != fingerprint {
		return nil, nil
	}
	// Missing per-file or link information cannot be safely reused.
	state := &savedBuildState{files: make(map[logicalPath]savedBuildFile)}
	if mode.usesNearestBasename() {
		state.spellings, err = loadNearestPathSpellings(db)
		if err != nil {
			return nil, err
		}
	}
	var missing int
	if err := db.QueryRow(`SELECT COUNT(*) FROM nodes n LEFT JOIN build_files f ON f.path=n.path
  WHERE n.type IN ('note','asset') AND (f.path IS NULL OR f.kind!=n.type)`).Scan(&missing); err != nil {
		return nil, err
	}
	if missing != 0 {
		return nil, nil
	}
	rows, err := db.Query(`SELECT f.path,f.kind,n.mtime_ns,n.size,f.warnings,f.link_count,
  (SELECT COUNT(*) FROM build_links l WHERE l.source_path=f.path)
  FROM build_files f LEFT JOIN nodes n ON n.path=f.path AND n.type=f.kind ORDER BY f.path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var path logicalPath
		var warnings string
		var file savedBuildFile
		var want, count int
		var mtimeNS, size sql.NullInt64
		if err := rows.Scan(&path, &file.kind, &mtimeNS, &size, &warnings, &want, &count); err != nil {
			return nil, err
		}
		_, duplicate := state.files[path]
		if duplicate || !mtimeNS.Valid || !size.Valid || want != count || (file.kind != NodeTypeNote && file.kind != NodeTypeAsset) {
			return nil, nil
		}
		if err := json.Unmarshal([]byte(warnings), &file.warnings); err != nil {
			return nil, nil
		}
		file.signature = fileSignature{mtimeNS: mtimeNS.Int64, size: size.Int64}
		state.files[path] = file
	}
	return state, rows.Err()
}

func invalidateBuildState(tx dbExecer) error {
	_, err := tx.Exec("DELETE FROM build_state")
	return err
}

func saveBuildFile(tx dbExecer, path logicalPath, kind NodeType, links []linkOccur, warnings []string) error {
	encodedWarnings, err := json.Marshal(warnings)
	if err != nil {
		return err
	}
	if _, err := tx.Exec("INSERT OR REPLACE INTO build_files(path,kind,link_count,warnings) VALUES(?,?,?,?)", path, kind, len(links), string(encodedWarnings)); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM build_links WHERE source_path=?", path); err != nil {
		return err
	}
	for ordinal, link := range links {
		dependency, err := buildDependency(path, link)
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(saveLink(link))
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO build_links(source_path,ordinal,dependency,link) VALUES(?,?,?,?)", path, ordinal, dependency, string(encoded)); err != nil {
			return err
		}
	}
	return nil
}

func saveFullBuildState(tx dbExecer, prepared *preparedBuild, warnings map[logicalPath][]string) error {
	for _, note := range prepared.notes {
		if err := saveBuildFile(tx, note.path, NodeTypeNote, note.links, warnings[note.path]); err != nil {
			return err
		}
	}
	for _, path := range prepared.inputs.assets {
		if err := saveBuildFile(tx, path, NodeTypeAsset, nil, nil); err != nil {
			return err
		}
	}
	_, err := tx.Exec("INSERT INTO build_state(id,fingerprint) VALUES(1,?)", prepared.inputs.fingerprint)
	return err
}

func statePaths(state *savedBuildState) (notes, assets []logicalPath) {
	for path, file := range state.files {
		if file.kind == NodeTypeNote {
			notes = append(notes, path)
		} else {
			assets = append(assets, path)
		}
	}
	sortLogicalPaths(notes)
	sortLogicalPaths(assets)
	return
}

func copyBuildDB(source, destination disk.Path) error {
	in, err := disk.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := disk.OpenFile(destination, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func buildIncremental(dbp disk.Path, inputs *buildInputs, state *savedBuildState, locations ...Locations) (*BuildResult, error) {
	readNotes, err := inputs.readChangedNotes(state.files)
	if err != nil {
		return nil, err
	}
	rm := resolveMapsForMode(inputs.notes, inputs.assets, inputs.mode, inputs.spellings)
	changed := make(map[logicalPath]bool)
	deleted := make(map[logicalPath]bool)
	for path, signature := range inputs.files {
		previous, ok := state.files[path]
		if !ok || previous.signature != signature {
			changed[path] = true
		}
	}
	for path := range state.files {
		if _, ok := inputs.files[path]; !ok {
			deleted[path] = true
		}
	}
	spellingsChanged := !maps.Equal(state.spellings, inputs.spellings)
	if len(changed) == 0 && len(deleted) == 0 && !spellingsChanged {
		result := inputs.result(buildWarnings(inputs.notes, state.files))
		if err := populateBuildComparison(result.Comparison, dbp, dbp); err != nil {
			return nil, err
		}
		if err := confirmBuildInputs(dbp, inputs, locations...); err != nil {
			return nil, err
		}
		return result, nil
	}
	prepared := make(map[logicalPath]preparedNote, len(readNotes))
	for _, note := range readNotes {
		prepared[note.path] = note
	}
	tmpPath, err := reserveBuildDB(dbp)
	if err != nil {
		return nil, err
	}
	defer disk.Remove(tmpPath)
	if err := copyBuildDB(dbp, tmpPath); err != nil {
		return nil, err
	}
	replayPoint("after-copy")
	db, err := openDBWithAccess(tmpPath, sqliteReadWrite)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	links := make(map[logicalPath][]linkOccur)
	for path, note := range prepared {
		links[path] = note.links
	}
	pathsChanged := len(deleted) != 0 || len(inputs.files) != len(state.files)
	if spellingsChanged || pathsChanged {
		oldNotes, oldAssets := statePaths(state)
		oldMaps := resolveMapsForMode(oldNotes, oldAssets, inputs.mode, state.spellings)
		affected, err := affectedBuildSources(db, oldMaps, rm)
		if err != nil {
			return nil, err
		}
		for path := range affected {
			if changed[path] || deleted[path] {
				continue
			}
			stored, err := loadBuildLinks(db, path)
			if err != nil {
				return nil, err
			}
			links[path] = stored
		}
	}
	var userErrors []error
	for _, path := range inputs.notes {
		userErrors = appendBuildLinkErrors(userErrors, path, links[path], rm)
		if len(userErrors) >= maxBuildErrors {
			break
		}
	}
	if len(userErrors) != 0 {
		return nil, formatBuildErrors(userErrors)
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	changedSources := make(map[logicalPath]bool)
	for path := range deleted {
		changedSources[path] = true
	}
	for path := range links {
		changedSources[path] = true
	}
	virtualKeys, err := buildSourceVirtualKeys(tx, changedSources)
	if err != nil {
		return nil, err
	}
	for path := range deleted {
		if _, err := tx.Exec("DELETE FROM edges WHERE source_id IN (SELECT id FROM nodes WHERE path=?)", path); err != nil {
			return nil, err
		}
		if _, err := tx.Exec("DELETE FROM meta WHERE node_id IN (SELECT id FROM nodes WHERE path=?)", path); err != nil {
			return nil, err
		}
		if _, err := tx.Exec("DELETE FROM nodes WHERE path=?", path); err != nil {
			return nil, err
		}
		if _, err := tx.Exec("DELETE FROM build_links WHERE source_path=?", path); err != nil {
			return nil, err
		}
		if _, err := tx.Exec("DELETE FROM build_files WHERE path=?", path); err != nil {
			return nil, err
		}
		delete(state.files, path)
	}
	// Register the final node set before resolving any links.
	for _, path := range inputs.notes {
		if note, ok := prepared[path]; ok {
			if _, err := upsertNote(tx, path.normalized, basename(path.normalized), inputs.files[path], note.lines); err != nil {
				return nil, err
			}
		}
		id, err := getNodeID(tx, noteKey(path.normalized))
		if err != nil {
			return nil, err
		}
		rm.registerNote(path, id)
	}
	for _, path := range inputs.assets {
		if changed[path] {
			if _, err := upsertAsset(tx, path.normalized, filepath.Base(path.normalized), inputs.files[path]); err != nil {
				return nil, err
			}
			if err := saveBuildFile(tx, path, NodeTypeAsset, nil, nil); err != nil {
				return nil, err
			}
			state.files[path] = savedBuildFile{signature: inputs.files[path], kind: NodeTypeAsset}
		}
		id, err := getNodeID(tx, assetKey(path.normalized))
		if err != nil {
			return nil, err
		}
		rm.registerAsset(path, id)
	}
	for _, path := range inputs.notes {
		sourceID := rm.pathToID[path]
		sourceLinks, reevaluate := links[path]
		if reevaluate {
			if _, err := tx.Exec("DELETE FROM edges WHERE source_id=?", sourceID); err != nil {
				return nil, err
			}
			if err := indexParsedLinks(tx, sourceID, logicalPathOf(path.normalized), sourceLinks, rm); err != nil {
				return nil, err
			}
		}
		if note, ok := prepared[path]; ok {
			if err := deleteMetaByNode(tx, sourceID); err != nil {
				return nil, err
			}
			warnings, err := insertMetaEntries(tx, sourceID, path.normalized, note.meta, inputs.cfg.Meta)
			if err != nil {
				return nil, err
			}
			if err := saveBuildFile(tx, path, NodeTypeNote, note.links, warnings); err != nil {
				return nil, err
			}
			state.files[path] = savedBuildFile{signature: inputs.files[path], kind: NodeTypeNote, warnings: warnings}
		}
	}
	newVirtualKeys, err := buildSourceVirtualKeys(tx, changedSources)
	if err != nil {
		return nil, err
	}
	for key := range newVirtualKeys {
		virtualKeys[key] = true
	}
	if err := refreshBuildVirtualNames(tx, inputs.notes, rm, links, virtualKeys); err != nil {
		return nil, err
	}
	if err := cleanupOrphanedNodes(tx); err != nil {
		return nil, err
	}
	if err := updateNearestPathSpellings(tx, state.spellings, inputs.spellings); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := db.Close(); err != nil {
		return nil, err
	}
	result := inputs.result(buildWarnings(inputs.notes, state.files))
	if err := publishBuildDB(dbp, tmpPath, inputs, result.Comparison, locations...); err != nil {
		return nil, err
	}
	return result, nil
}

func buildWarnings(notes []logicalPath, files map[logicalPath]savedBuildFile) []MetaWarning {
	var warnings []MetaWarning
	for _, path := range notes {
		warnings = appendMetaWarnings(warnings, path.normalized, files[path].warnings)
	}
	return warnings
}

func affectedBuildSources(db dbExecer, oldMaps, newMaps *resolveMaps) (map[logicalPath]bool, error) {
	rows, err := db.Query("SELECT DISTINCT source_path, dependency FROM build_links WHERE dependency!=''")
	if err != nil {
		return nil, err
	}
	affected := make(map[logicalPath]bool)
	for rows.Next() {
		var sourcePath logicalPath
		var dependency string
		if err := rows.Scan(&sourcePath, &dependency); err != nil {
			rows.Close()
			return nil, err
		}
		if dependencyResolution(sourcePath, dependency, oldMaps) != dependencyResolution(sourcePath, dependency, newMaps) {
			affected[sourcePath] = true
		}
	}
	err = errors.Join(rows.Err(), rows.Close())
	if err != nil {
		return nil, err
	}
	return affected, nil
}

func loadBuildLinks(db dbExecer, path logicalPath) ([]linkOccur, error) {
	rows, err := db.Query("SELECT link FROM build_links WHERE source_path=? ORDER BY ordinal", path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var links []linkOccur
	for rows.Next() {
		var encoded string
		var saved savedBuildLink
		if err := rows.Scan(&encoded); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(encoded), &saved); err != nil {
			return nil, err
		}
		links = append(links, saved.occurrence())
	}
	return links, rows.Err()
}

// Changing an earlier reference can change the spelling of a still-referenced
// virtual node. Track only virtual targets of the old/new changed edge sets.
func buildSourceVirtualKeys(db dbExecer, sources map[logicalPath]bool) (map[string]bool, error) {
	keys := make(map[string]bool)
	for path := range sources {
		rows, err := db.Query(`SELECT DISTINCT t.node_key FROM edges e
   JOIN nodes s ON s.id=e.source_id JOIN nodes t ON t.id=e.target_id
   WHERE s.path=? AND t.type IN ('tag','phantom')`, path)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var key string
			if err := rows.Scan(&key); err != nil {
				rows.Close()
				return nil, err
			}
			keys[key] = true
		}
		err = errors.Join(rows.Err(), rows.Close())
		if err != nil {
			return nil, err
		}
	}
	return keys, nil
}

type buildVirtualName struct{ key, name string }
type buildVirtualNameResolver struct{ rm *resolveMaps }

func (buildVirtualNameResolver) resolveSelf(_ logicalPath, _ linkOccur) (buildVirtualName, string, error) {
	return buildVirtualName{}, "", nil
}
func (buildVirtualNameResolver) resolveTag(link linkOccur) (buildVirtualName, string, error) {
	return buildVirtualName{tagKey(link.target), link.target}, "", nil
}
func (r buildVirtualNameResolver) resolvePath(path linkPath, _ linkOccur) (buildVirtualName, string, error) {
	if _, _, ok := r.rm.lookupLinkPath(path); ok {
		return buildVirtualName{}, "", nil
	}
	name := unresolvedPathName(path)
	return buildVirtualName{phantomKey(name), name}, "", nil
}
func (r buildVirtualNameResolver) resolveBasename(sourcePath logicalPath, target string, _ linkOccur) (buildVirtualName, string, error) {
	if _, _, ok := r.rm.lookupBasename(sourcePath, target); ok {
		return buildVirtualName{}, "", nil
	}
	return buildVirtualName{phantomKey(target), target}, "", nil
}

func refreshBuildVirtualNames(db dbExecer, notes []logicalPath, rm *resolveMaps, links map[logicalPath][]linkOccur, keys map[string]bool) error {
	order := make(map[logicalPath]int, len(notes))
	for ordinal, path := range notes {
		order[path] = ordinal
	}
	for key := range keys {
		// Full build visits notes in inventory order and links in parser order.
		// Select the first surviving source without reparsing or rewriting edges.
		rows, err := db.Query(`SELECT DISTINCT s.path FROM edges e
   JOIN nodes t ON t.id=e.target_id JOIN nodes s ON s.id=e.source_id
   WHERE t.node_key=?`, key)
		if err != nil {
			return err
		}
		var first logicalPath
		for rows.Next() {
			var path logicalPath
			if err := rows.Scan(&path); err != nil {
				rows.Close()
				return err
			}
			if first == (logicalPath{}) || order[path] < order[first] {
				first = path
			}
		}
		err = errors.Join(rows.Err(), rows.Close())
		if err != nil {
			return err
		}
		if first == (logicalPath{}) {
			continue
		}
		occurrences, ok := links[first]
		if !ok {
			occurrences, err = loadBuildLinks(db, first)
			if err != nil {
				return err
			}
			links[first] = occurrences
		}
		for _, link := range occurrences {
			named, _, err := resolveLinkWithBackend(first, link, buildVirtualNameResolver{rm})
			if err != nil {
				return err
			}
			if named.key != key {
				continue
			}
			if _, err := db.Exec("UPDATE nodes SET name=? WHERE node_key=? AND name!=?", named.name, key, named.name); err != nil {
				return err
			}
			break
		}
	}
	return nil
}
