package core

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
)

const maxBuildErrors = 5

// BuildResult contains the result of a Build operation.
type BuildResult struct {
	Warnings []string
}

// Build automatically detects changed inputs and atomically publishes the index.
func Build(vaultPath string, locations ...Locations) (*BuildResult, error) {
	return BuildWithRecovery(vaultPath, false, nil, locations...)
}

func buildPrepared(vaultPath, dbp string, prepared *preparedBuild, locations ...Locations) (*BuildResult, error) {
	// Reserve a private DB path without releasing its file to another build.
	tmpFile, err := os.CreateTemp(filepath.Dir(dbp), filepath.Base(dbp)+".tmp-*")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)
	if err := tmpFile.Close(); err != nil {
		return nil, err
	}

	db, err := openDBAt(tmpPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	if err := initSchema(db); err != nil {
		return nil, err
	}

	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// Pass 1: insert all note nodes.
	for _, pf := range prepared.notes {
		name := basename(pf.path)
		id, err := upsertNote(tx, pf.path, name, pf.mtime, pf.lines)
		if err != nil {
			return nil, err
		}
		prepared.resolveMaps.registerNote(pf.path, id)
	}

	// Pass 1.5: insert all asset nodes.
	for _, ai := range prepared.assets {
		name := filepath.Base(ai.path)
		id, err := upsertAsset(tx, ai.path, name, ai.mtime)
		if err != nil {
			return nil, err
		}
		prepared.resolveMaps.registerAsset(ai.path, id)
	}

	// Pass 2: resolve links and create edges (using cached parsed data).
	for _, pf := range prepared.notes {
		sourceID := prepared.resolveMaps.pathToID[pf.path]
		if err := indexParsedLinks(tx, sourceID, pf.path, pf.links, prepared.resolveMaps); err != nil {
			return nil, err
		}
	}

	// Pass 3: insert frontmatter metadata.
	var metaWarnings []string
	warningsByPath := make(map[string][]string)
	for _, pf := range prepared.notes {
		nodeID := prepared.resolveMaps.pathToID[pf.path]
		ws, err := insertMetaEntries(tx, nodeID, pf.path, pf.meta, MetaConfig{Types: prepared.metaTypes})
		if err != nil {
			return nil, err
		}
		metaWarnings = append(metaWarnings, ws...)
		warningsByPath[pf.path] = ws
	}

	if prepared.inputs != nil && prepared.inputs.omitted == "" {
		if err := saveFullBuildState(tx, prepared, warningsByPath); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	if err := db.Close(); err != nil {
		return nil, err
	}

	if prepared.inputs != nil {
		if err := verifyBuildInputs(prepared.inputs, dbp, locations...); err != nil {
			return nil, err
		}
	}

	// Finish origin I/O before publishing the DB so failures retain the old index.
	if selectedLocations(locations).DBPath == "" {
		if err := writeCacheOrigin(vaultPath, filepath.Dir(dbp)); err != nil {
			return nil, err
		}
	}
	if err := publishBuild(tmpPath, dbp, prepared.inputs); err != nil {
		return nil, err
	}
	return &BuildResult{Warnings: metaWarnings}, nil
}

func publishBuild(tmpPath, dbPath string, inputs *buildInputs) error {
	if inputs != nil && inputs.indexFiles != nil {
		files := inputs.indexFiles
		if !maps.Equal(files.previous, files.seen) {
			// Before rename, identities newly recorded here still match the selected DB.
			if err := saveIndexHardlinks(dbPath, files.seen); err != nil {
				return err
			}
		}
	}
	return os.Rename(tmpPath, dbPath)
}

// indexParsedLinks resolves parsed links and inserts their edges in parser order.
// The caller owns validation, node registration, and the surrounding transaction.
func indexParsedLinks(db dbExecer, sourceID int64, sourcePath string, links []linkOccur, rm *resolveMaps) error {
	for _, link := range links {
		targetID, subpath, err := resolveLink(db, sourcePath, link, rm)
		if err != nil {
			return err
		}
		if targetID == 0 {
			continue
		}
		if err := insertEdge(db, sourceID, targetID, link.linkType, link.rawLink, link.frontmatterKey, link.referenceTarget, subpath, link.lineStart, link.lineEnd, link.inTable); err != nil {
			return err
		}
	}
	return nil
}

// resolveLink resolves a linkOccur to a target node ID and subpath.
// Returns (0, "", nil) if the link should be skipped.
func resolveLink(db dbExecer, sourcePath string, link linkOccur, rm *resolveMaps) (int64, string, error) {
	return resolveLinkWithBackend(sourcePath, link, mapLinkResolver{db: db, rm: rm})
}

type mapLinkResolver struct {
	db dbExecer
	rm *resolveMaps
}

func (r mapLinkResolver) resolveSelf(sourcePath string, link linkOccur) (int64, string, error) {
	return r.rm.pathToID[sourcePath], link.subpath, nil
}

func (r mapLinkResolver) resolveTag(link linkOccur) (int64, string, error) {
	id, err := upsertTag(r.db, link.target)
	if err != nil {
		return 0, "", err
	}
	return id, "", nil
}

func (r mapLinkResolver) resolvePath(resolved string, link linkOccur) (int64, string, error) {
	return resolvePathTarget(r.db, resolved, link, r.rm)
}

func (r mapLinkResolver) resolveBasename(target string, link linkOccur) (int64, string, error) {
	if path, nodeType, ok := r.rm.lookupBasename(target); ok {
		if nodeType == NodeTypeNote {
			return r.rm.pathToID[path], link.subpath, nil
		}
		return r.rm.assetPathToID[path], link.subpath, nil
	}
	// Unresolved basename fallback.
	id, err := upsertPhantom(r.db, target)
	if err != nil {
		return 0, "", err
	}
	return id, link.subpath, nil
}

// resolvePathTarget tries to find a file by path in pathSet, falling back to asset then phantom.
func resolvePathTarget(db dbExecer, resolved string, link linkOccur, rm *resolveMaps) (int64, string, error) {
	normalized := NormalizePath(resolved)
	if actualPath, nodeType, ok := rm.lookupPath(normalized); ok {
		if nodeType == NodeTypeNote {
			return rm.pathToID[actualPath], link.subpath, nil
		}
		return rm.assetPathToID[actualPath], link.subpath, nil
	}
	name := unresolvedPathName(normalized)
	id, err := upsertPhantom(db, name)
	if err != nil {
		return 0, "", err
	}
	return id, link.subpath, nil
}

// D10: only strip .md from unresolved path names.
func unresolvedPathName(path string) string {
	name := filepath.Base(NormalizePath(path))
	if strings.HasSuffix(strings.ToLower(name), ".md") {
		name = name[:len(name)-3]
	}
	return name
}

func formatBuildErrors(errs []error) error {
	hasAmbiguous := false
	for _, e := range errs {
		if errors.Is(e, ErrAmbiguousLink) {
			hasAmbiguous = true
			break
		}
	}

	if len(errs) == 1 {
		s := errs[0].Error()
		if hasAmbiguous {
			s += "\nhint: run 'mdhop disambiguate --scan --name <basename>' to resolve ambiguous links"
		}
		return errors.New(s)
	}
	var b strings.Builder
	for _, e := range errs {
		b.WriteString(e.Error())
		b.WriteByte('\n')
	}
	if len(errs) >= maxBuildErrors {
		fmt.Fprintf(&b, "too many errors (first %d shown)", maxBuildErrors)
	} else {
		fmt.Fprintf(&b, "%d errors total", len(errs))
	}
	if hasAmbiguous {
		b.WriteString("\nhint: run 'mdhop disambiguate --scan --name <basename>' to resolve ambiguous links")
	}
	return errors.New(b.String())
}

func collectMarkdownFiles(vaultPath string, skip func(string) (bool, error)) ([]string, error) {
	var files []string
	err := walkMarkdownFiles(vaultPath, func(path, rel string) error {
		if skip != nil {
			excluded, err := skip(path)
			if err != nil || excluded {
				return err
			}
		}
		files = append(files, NormalizePath(rel))
		return nil
	})
	return files, err
}

func walkMarkdownFiles(vaultPath string, visit func(path, rel string) error) error {
	// WalkDir does not follow symlinks, so resolve the root before walking.
	vaultPath, err := canonicalVault(vaultPath)
	if err != nil {
		return err
	}
	return filepath.WalkDir(vaultPath, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == dataDirName {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			rel, err := filepath.Rel(vaultPath, path)
			if err != nil {
				return err
			}
			return visit(path, rel)
		}
		return nil
	})
}

func countBasenames(files []string) map[string]int {
	seen := make(map[string]int)
	for _, file := range files {
		seen[basenameKey(file)]++
	}
	return seen
}

func countAssetBasenames(files []string) map[string]int {
	seen := make(map[string]int)
	for _, file := range files {
		seen[assetBasenameKey(file)]++
	}
	return seen
}

// collectAssetFiles collects all non-.md files in the vault, skipping hidden
// files/directories and the .mdhop directory.
func collectAssetFiles(vaultPath string, skip func(string) (bool, error)) ([]string, error) {
	// WalkDir does not follow symlinks, so resolve the root before walking.
	vaultPath, err := canonicalVault(vaultPath)
	if err != nil {
		return nil, err
	}
	var files []string
	err = filepath.WalkDir(vaultPath, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			// Never skip the walk root: with vaultPath "." its entry name
			// is "." and would match the hidden-directory check.
			if path == vaultPath {
				return nil
			}
			if name == dataDirName || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		// Skip hidden files.
		if strings.HasPrefix(name, ".") {
			return nil
		}
		// Skip .md files (those are notes).
		if strings.HasSuffix(strings.ToLower(name), ".md") {
			return nil
		}
		if skip != nil {
			excluded, err := skip(path)
			if err != nil || excluded {
				return err
			}
		}
		rel, err := filepath.Rel(vaultPath, path)
		if err != nil {
			return err
		}
		files = append(files, NormalizePath(rel))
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
	n := NormalizePath(stripped)
	return n == ".." || strings.HasPrefix(n, "../")
}
