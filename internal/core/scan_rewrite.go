package core

import (
	"os"
	"path/filepath"
	"sort"
)

// scanRewriteOptions describes one disk-only markdown rewrite operation.
// Commands provide a preparation callback for command-specific file validation
// and link rewriting.
type scanRewriteOptions struct {
	DryRun  bool
	Prepare func(files, excludePaths []string) (scanRewritePlan, error)
}

// scanRewritePlan selects already-collected source files and decides their
// rewrites. Its files must be drawn from the list supplied to Prepare.
type scanRewritePlan struct {
	Files   []string
	Rewrite func(sourcePath string, content []byte) ([]rewriteEntry, error)
}

// scanAndRewrite collects eligible markdown files, applies build exclusions,
// gathers command-specific rewrites, and applies them unless dry-run is set.
func scanAndRewrite(vaultPath string, opts scanRewriteOptions, locations ...Locations) ([]RewrittenLink, error) {
	cfg, err := LoadConfig(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	excludePaths := cfg.Build.ExcludePaths
	if err := validateGlobPatterns(excludePaths); err != nil {
		return nil, err
	}
	files, err := collectIndexFreeMarkdown(vaultPath, locations)
	if err != nil {
		return nil, err
	}
	files = filterBuildExcludes(files, excludePaths)
	sort.Strings(files)

	plan, err := opts.Prepare(files, excludePaths)
	if err != nil {
		return nil, err
	}

	diskPaths := newVaultDiskPathResolver(vaultPath)
	var rewrites []rewriteEntry
	for _, sourcePath := range plan.Files {
		fullPath, err := diskPaths.existingPath(sourcePath)
		if err != nil {
			return nil, err
		}
		content, err := os.ReadFile(fullPath)
		if err != nil {
			return nil, err
		}
		entries, err := plan.Rewrite(sourcePath, content)
		if err != nil {
			return nil, err
		}
		rewrites = append(rewrites, entries...)
	}

	if len(rewrites) == 0 {
		return nil, nil
	}
	prepared, err := prepareFileRewrites(vaultPath, rewrites)
	if err != nil {
		return nil, err
	}
	if !opts.DryRun {
		if _, _, rollbackFailures, err := applyPreparedFileRewrites(prepared); err != nil {
			return nil, wrapRollbackFailures(err, rollbackFailures)
		}
	}

	rewritten := make([]RewrittenLink, 0, len(rewrites))
	for _, re := range rewrites {
		rewritten = append(rewritten, RewrittenLink{File: re.sourcePath, OldLink: re.rawLink, NewLink: re.newRawLink})
	}
	return rewritten, nil
}

func collectIndexFreeMarkdown(vaultPath string, locations []Locations) ([]string, error) {
	if selectedLocations(locations).DBPath == "" {
		return collectMarkdownFiles(vaultPath, nil)
	}
	dbPath, err := resolveDBPath(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	indexFiles, err := newIndexFileMatcher(dbPath, false)
	if err != nil {
		// Why not return err: a DB parent that cannot be inspected is also
		// unreachable from the vault walk, and failing would break scans that
		// never open the DB.
		return collectOutsideReservedIndexNames(vaultPath, dbPath)
	}
	return collectMarkdownFiles(vaultPath, indexFiles.matches)
}

func collectOutsideReservedIndexNames(vaultPath, dbPath string) ([]string, error) {
	absoluteVault, err := filepath.Abs(vaultPath)
	if err != nil {
		return nil, err
	}
	parent, names := filepath.Dir(dbPath), reservedIndexNames(dbPath, false)
	var files []string
	err = walkMarkdownFiles(vaultPath, func(path, rel string) error {
		if (filepath.Dir(path) == parent || filepath.Dir(filepath.Join(absoluteVault, rel)) == parent) &&
			names.contains(filepath.Base(path)) {
			return nil
		}
		files = append(files, NormalizePath(rel))
		return nil
	})
	return files, err
}

func applyPreparedFileRewrites(prepared []preparedFileRewrite) (map[int64]fileSignature, []rewriteBackup, []rollbackFailure, error) {
	if len(prepared) == 0 {
		return nil, nil, nil, nil
	}
	vaultPath := prepared[0].vaultPath
	rewrites := plannedFileRewrites(prepared)
	if err := validateMutationRewrites(vaultPath, rewrites); err != nil {
		return nil, nil, nil, err
	}
	signatures, backups, err := writeMutationRewrites(rewrites)
	if err != nil {
		return nil, nil, restoreBackupFiles(vaultPath, backups), err
	}
	return signatures, backups, nil, nil
}
