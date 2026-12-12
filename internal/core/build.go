package core

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

const maxBuildErrors = 5

type BuildResult struct {
	Warnings   []MetaWarning
	Skipped    []BuildSkip
	Comparison *BuildComparison
}

type BuildSkip struct {
	Path, Reason string
}

func Build(vaultPath string, locations ...Locations) (*BuildResult, error) {
	return BuildWithRecovery(vaultPath, false, nil, locations...)
}

func buildPrepared(dbp indexfs.Path, prepared *preparedBuild, locations ...Locations) (*BuildResult, error) {
	tmpPath, err := reserveBuildDB(dbp)
	if err != nil {
		return nil, err
	}
	defer indexfs.Remove(tmpPath)

	db, err := openDBAt(tmpPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	metaWarnings, err := populateFullBuild(db, prepared)
	if err != nil {
		return nil, err
	}

	if err := db.Close(); err != nil {
		return nil, err
	}
	result := prepared.inputs.result(metaWarnings)
	if err := publishBuildDB(dbp, tmpPath, prepared.inputs, result.Comparison, locations...); err != nil {
		return nil, err
	}
	return result, nil
}

func populateFullBuild(db *sql.DB, prepared *preparedBuild) ([]MetaWarning, error) {
	if err := initSchema(db, prepared.inputs.mode); err != nil {
		return nil, err
	}

	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// Pass 1: insert all note nodes.
	for _, pf := range prepared.notes {
		name := vaultpath.Basename(pf.path.String())
		id, err := upsertNote(tx, pf.path.String(), name, prepared.inputs.files[pf.path], pf.lines)
		if err != nil {
			return nil, err
		}
		prepared.resolveMaps.registerNote(pf.path, id)
	}

	// Pass 1.5: insert all asset nodes.
	for _, path := range prepared.inputs.assets {
		name := filepath.Base(path.String())
		id, err := upsertAsset(tx, path.String(), name, prepared.inputs.files[path])
		if err != nil {
			return nil, err
		}
		prepared.resolveMaps.registerAsset(path, id)
	}

	// Pass 2: resolve links and create edges (using cached parsed data).
	for _, pf := range prepared.notes {
		sourceID := prepared.resolveMaps.pathToID[pf.path]
		if err := indexParsedLinks(tx, sourceID, pf.path, pf.links, prepared.resolveMaps); err != nil {
			return nil, err
		}
	}

	var metaWarnings []MetaWarning
	warningsByPath := make(map[vaultpath.Path][]string)
	for _, pf := range prepared.notes {
		nodeID := prepared.resolveMaps.pathToID[pf.path]
		ws, err := insertMetaEntries(tx, nodeID, pf.path.String(), pf.meta, prepared.inputs.cfg.Meta)
		if err != nil {
			return nil, err
		}
		metaWarnings = appendMetaWarnings(metaWarnings, pf.path.String(), ws)
		warningsByPath[pf.path] = ws
	}

	if err := updateNearestPathSpellings(tx, nil, prepared.inputs.spellings); err != nil {
		return nil, err
	}
	if prepared.inputs.omitted == "" {
		if err := saveFullBuildState(tx, prepared, warningsByPath); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return metaWarnings, nil
}

// reserveBuildDB reserves a private DB path without releasing its file to another build.
func reserveBuildDB(dbp indexfs.Path) (indexfs.Path, error) {
	file, path, err := indexfs.CreateTemp(dbp.Parent(), disk.Base(dbp.Disk())+indexTempSuffix+"*")
	if err != nil {
		return indexfs.Path{}, err
	}
	if err := file.Close(); err != nil {
		return indexfs.Path{}, errors.Join(err, indexfs.Remove(path))
	}
	return path, nil
}

type confirmedBuildInputs struct {
	destination indexfs.Path
}

func confirmBuildInputs(dbp indexfs.Path, inputs *buildInputs, locations ...Locations) (confirmedBuildInputs, error) {
	if err := verifyBuildInputs(inputs, locations...); err != nil {
		return confirmedBuildInputs{}, err
	}
	if selectedLocations(locations).DBPath == "" {
		if err := writeCacheOrigin(inputs.root, dbp.Parent()); err != nil {
			return confirmedBuildInputs{}, err
		}
	}
	return confirmedBuildInputs{destination: dbp}, nil
}

func finishUnchangedBuild(dbp indexfs.Path, inputs *buildInputs, result *BuildResult, locations ...Locations) (*BuildResult, error) {
	if _, err := confirmBuildInputs(dbp, inputs, locations...); err != nil {
		return nil, err
	}
	return result, nil
}

func publishBuildDB(dbp, tmpPath indexfs.Path, inputs *buildInputs, comparison *BuildComparison, locations ...Locations) error {
	if err := recoverBuildDestination(dbp.Disk()); err != nil {
		return fmt.Errorf("recover previous index before publication: %w", err)
	}
	if err := populateBuildComparison(comparison, dbp.Disk(), tmpPath.Disk()); err != nil {
		return err
	}
	confirmed, err := confirmBuildInputs(dbp, inputs, locations...)
	if err != nil {
		return err
	}
	return confirmed.publish(tmpPath)
}

func (confirmed confirmedBuildInputs) publish(tmpPath indexfs.Path) error {
	replayPoint("before-rename")
	return indexfs.Rename(tmpPath, confirmed.destination)
}

func recoverBuildDestination(dbPath disk.Path) error {
	journalPath := dbPath + rollbackJournalSuffix
	needsRecovery, err := rollbackJournalHasHeader(journalPath)
	if err != nil || !needsRecovery {
		return err
	}
	destination, err := disk.Lstat(dbPath)
	if err != nil {
		return err
	}
	if destination.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("cannot recover rollback journal %s for a symbolic link", journalPath)
	}
	db, err := openExistingIndex(dbPath)
	if err != nil {
		return err
	}
	// SQLite rolls back a hot journal on the first database read. Complete
	// that rollback while the original file is still at the journal's path.
	_, err = indexVersion(db)
	err = classifyIndexOpenError(dbPath, err)
	if err := errors.Join(err, db.Close()); err != nil {
		return err
	}
	needsRecovery, err = rollbackJournalHasHeader(journalPath)
	if err != nil {
		return err
	}
	if needsRecovery {
		return fmt.Errorf("rollback journal %s remains after recovery", journalPath)
	}
	return nil
}

func rollbackJournalHasHeader(path disk.Path) (bool, error) {
	info, err := disk.Stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("rollback journal %s is not a regular file", path)
	}
	if info.Size() == 0 {
		return false, nil
	}
	journal, err := disk.Open(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// SQLite's pager ignores rollback journals with a zero first byte.
	var first [1]byte
	_, err = journal.Read(first[:])
	if err == io.EOF {
		err = nil
	}
	return first[0] != 0, errors.Join(err, journal.Close())
}

// indexParsedLinks resolves parsed links and inserts their edges in parser order.
// The caller owns validation, node registration, and the surrounding transaction.
func indexParsedLinks(db dbExecer, sourceID int64, sourcePath vaultpath.Path, links []linkOccur, rm *resolveMaps) error {
	for _, link := range links {
		targetID, subpath, err := resolveLink(db, sourcePath, link, rm)
		if err != nil {
			return err
		}
		if targetID == 0 {
			continue
		}
		if err := insertEdge(db, sourceID, targetID, link, subpath); err != nil {
			return err
		}
	}
	return nil
}

// resolveLink resolves a linkOccur to a target node ID and subpath.
// Returns (0, "", nil) if the link should be skipped.
func resolveLink(db dbExecer, sourcePath vaultpath.Path, link linkOccur, rm *resolveMaps) (int64, string, error) {
	return resolveLinkWithBackend(sourcePath, link, mapLinkResolver{db: db, rm: rm})
}

type mapLinkResolver struct {
	db dbExecer
	rm *resolveMaps
}

func (r mapLinkResolver) resolveSelf(sourcePath vaultpath.Path, link linkOccur) (int64, string, error) {
	return r.rm.pathToID[sourcePath], link.subpath, nil
}

func (r mapLinkResolver) resolveTag(link linkOccur) (int64, string, error) {
	id, err := upsertTag(r.db, link.target)
	if err != nil {
		return 0, "", err
	}
	return id, "", nil
}

func (r mapLinkResolver) resolvePath(destination linkPath, link linkOccur) (int64, string, error) {
	path, nodeType, ok := r.rm.lookupLinkPath(destination)
	return r.target(path, nodeType, ok, unresolvedPathName(destination), link)
}

func (r mapLinkResolver) resolveBasename(sourcePath vaultpath.Path, target string, link linkOccur) (int64, string, error) {
	path, nodeType, ok := r.rm.lookupBasename(sourcePath, target)
	return r.target(path, nodeType, ok, target, link)
}

// target returns the registered node for a found file, or the phantom name.
func (r mapLinkResolver) target(path vaultpath.Path, nodeType linkmodel.NodeType, found bool, phantom string, link linkOccur) (int64, string, error) {
	if found && nodeType == linkmodel.NodeTypeNote {
		return r.rm.pathToID[path], link.subpath, nil
	}
	if found {
		return r.rm.assetPathToID[path], link.subpath, nil
	}
	id, err := upsertPhantom(r.db, phantom)
	if err != nil {
		return 0, "", err
	}
	return id, link.subpath, nil
}

func unresolvedPathName(destination linkPath) string {
	return vaultpath.TrimMarkdownExtension(filepath.Base(destination.fallback.String()))
}

func formatBuildErrors(errs []error) error {
	hasAmbiguous := false
	for _, e := range errs {
		if errors.Is(e, ErrAmbiguousLink) {
			hasAmbiguous = true
			break
		}
	}

	diagnostics := make([]error, 0, len(errs)+2)
	diagnostics = append(diagnostics, errs...)
	if len(errs) >= maxBuildErrors {
		diagnostics = append(diagnostics, fmt.Errorf("too many errors (first %d shown)", maxBuildErrors))
	} else if len(errs) != 1 {
		diagnostics = append(diagnostics, fmt.Errorf("%d errors total", len(errs)))
	}
	if hasAmbiguous {
		diagnostics = append(diagnostics, errors.New("hint: run 'mdhop disambiguate --scan --name <basename>' to fix ambiguous links, or pass --wikilink-mode nearest to choose the closest match"))
	}
	return &buildDiagnostics{lines: diagnostics}
}

type buildDiagnostics struct {
	lines []error
}

func (d *buildDiagnostics) Error() string { return errors.Join(d.lines...).Error() }

func (d *buildDiagnostics) DiagnosticErrors() []error { return d.lines }

func collectMarkdownFiles(vaultPath string, skip func(disk.Path) (bool, error)) ([]vaultpath.Path, error) {
	return collectVaultFiles(vaultPath, linkmodel.NodeTypeNote, vaultPathFilter(skip), nil)
}

func collectAssetFiles(vaultPath string, skip func(disk.Path) (bool, error)) ([]vaultpath.Path, error) {
	return collectVaultFiles(vaultPath, linkmodel.NodeTypeAsset, vaultPathFilter(skip), nil)
}

type vaultFileFilter func(disk.Path, os.DirEntry) (bool, error)

func vaultPathFilter(skip func(disk.Path) (bool, error)) vaultFileFilter {
	if skip == nil {
		return nil
	}
	return func(path disk.Path, _ os.DirEntry) (bool, error) {
		return skip(path)
	}
}

func collectVaultFiles(vaultPath string, kind linkmodel.NodeType, skip vaultFileFilter, unreadableDirectory func(string, error)) ([]vaultpath.Path, error) {
	// WalkDir does not follow symlinks, so resolve the root before walking.
	root, err := canonicalVault(vaultPath)
	if err != nil {
		return nil, err
	}
	return walkVaultFiles(root, kind, skip, unreadableDirectory)
}

func walkVaultFiles(root disk.Path, kind linkmodel.NodeType, skip vaultFileFilter, unreadableDirectory func(string, error)) ([]vaultpath.Path, error) {
	var files []vaultpath.Path
	err := disk.WalkDir(root, func(path disk.Path, entry os.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			name := entry.Name()
			if (kind == linkmodel.NodeTypeNote && name == dataDirName) || (kind == linkmodel.NodeTypeAsset && path != root && strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			if unreadableDirectory == nil {
				return nil
			}
			// A directory can be listable without permitting lookups of its children.
			_, err = disk.Stat(disk.Append(path, string(os.PathSeparator)+"."))
			if err == nil {
				return nil
			}
		}
		if err != nil {
			if unreadableDirectory == nil || path == root || entry == nil || !entry.IsDir() || !errors.Is(err, os.ErrPermission) {
				return err
			}
			rel, relErr := disk.Rel(root, path)
			if relErr != nil {
				return relErr
			}
			unreadableDirectory(filepath.ToSlash(rel), filesystemErrorCause(err))
			return filepath.SkipDir
		}
		name := entry.Name()
		note := strings.HasSuffix(strings.ToLower(name), ".md")
		if (kind == linkmodel.NodeTypeNote) != note || (!note && strings.HasPrefix(name, ".")) {
			return nil
		}
		if skip != nil {
			excluded, err := skip(path, entry)
			if err != nil || excluded {
				return err
			}
		}
		rel, err := disk.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, vaultpath.Normalize(rel))
		return nil
	})
	return files, err
}

func escapesVault(fromPath, target string) bool {
	base := filepath.Dir(fromPath)
	joined := filepath.Clean(filepath.Join(base, target))
	return joined == ".." || strings.HasPrefix(joined, "../")
}

// pathEscapesVault checks whether a vault-absolute path escapes the vault root.
// It strips a leading "/" before normalizing, so both "sub/../../X.md" and
// "/sub/../../X.md" are handled correctly.
func pathEscapesVault(target string) bool {
	stripped := strings.TrimPrefix(target, "/")
	n := vaultpath.Normalize(stripped).String()
	return n == ".." || strings.HasPrefix(n, "../")
}
