package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/indexdb"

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
	db, err := indexdb.StageBuild(dbp, false, nil, beforeIndexOpen)
	if err != nil {
		return nil, err
	}
	defer db.Discard()

	metaWarnings, err := populateFullBuild(db, prepared)
	if err != nil {
		return nil, err
	}

	if err := db.CloseDatabase(); err != nil {
		return nil, err
	}
	result := prepared.inputs.result(metaWarnings)
	if err := publishBuildDB(dbp, db, prepared.inputs, result.Comparison, locations...); err != nil {
		return nil, err
	}
	return result, nil
}

func populateFullBuild(db *indexdb.BuildWriter, prepared *preparedBuild) ([]MetaWarning, error) {
	if err := db.InitSchema(prepared.inputs.mode); err != nil {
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

func publishBuildDB(dbp indexfs.Path, writer *indexdb.BuildWriter, inputs *buildInputs, comparison *BuildComparison, locations ...Locations) error {
	if err := writer.RecoverDestination(); err != nil {
		return fmt.Errorf("recover previous index before publication: %w", err)
	}
	if err := populateBuildComparison(comparison, dbp.Disk(), writer.Path()); err != nil {
		return err
	}
	confirmed, err := confirmBuildInputs(dbp, inputs, locations...)
	if err != nil {
		return err
	}
	return confirmed.publish(writer)
}

func (confirmed confirmedBuildInputs) publish(writer *indexdb.BuildWriter) error {
	replayPoint("before-rename")
	return writer.Publish(confirmed.destination)
}

// indexParsedLinks resolves parsed links and inserts their edges in parser order.
// The caller owns validation, node registration, and the surrounding transaction.
func indexParsedLinks(db indexdb.Writer, sourceID int64, sourcePath vaultpath.Path, links []linkOccur, rm *resolveMaps) error {
	source := resolvedNodeID{sourceID}
	for _, link := range links {
		result, err := resolveLink(db, sourcePath, link, rm)
		if err != nil {
			return err
		}
		if !result.IsSelected() {
			continue
		}
		target := result.Value()
		if err := insertEdge(db, source, target.node, link, target.subpath); err != nil {
			return err
		}
	}
	return nil
}

type resolvedNodeID struct {
	value int64
}

type resolvedLinkTarget struct {
	node    resolvedNodeID
	subpath string
}

func resolvedTarget(id int64, subpath string, err error) (Selection[resolvedLinkTarget], error) {
	if err != nil || id == 0 {
		return Selection[resolvedLinkTarget]{}, err
	}
	return Select(resolvedLinkTarget{node: resolvedNodeID{id}, subpath: subpath}), nil
}

func resolveLink(db indexdb.Writer, sourcePath vaultpath.Path, link linkOccur, rm *resolveMaps) (Selection[resolvedLinkTarget], error) {
	validated, err := rm.paths().Validate(sourcePath, link)
	if err != nil {
		return Selection[resolvedLinkTarget]{}, err
	}
	target := validated.Result()
	switch target.Type {
	case linkmodel.NodeTypeNote:
		return resolvedTarget(rm.pathToID[target.Path], target.Subpath, nil)
	case linkmodel.NodeTypeAsset:
		return resolvedTarget(rm.assetPathToID[target.Path], target.Subpath, nil)
	case linkmodel.NodeTypeTag:
		id, err := upsertTag(db, target.Name)
		return resolvedTarget(id, target.Subpath, err)
	case linkmodel.NodeTypePhantom:
		id, err := upsertPhantom(db, target.Name)
		return resolvedTarget(id, target.Subpath, err)
	default:
		return Selection[resolvedLinkTarget]{}, nil
	}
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
