package core

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type scanRewriteOptions struct {
	DryRun               bool
	VerifySharedRewrites bool
	Prepare              func(mode linkmodel.WikilinkMode, diskPaths *vaultDiskPathResolver, files []vaultpath.Path, excludePaths []string, indexSkip func(disk.Path) (bool, error)) (scanRewritePlan, error)
}

type scanRewritePlan struct {
	Files   []vaultpath.Path
	Rewrite func(sourcePath vaultpath.Path, content []byte, reportSkipped bool) ([]rewriteEntry, error)
}

func (v ConfiguredVault) scanAndRewrite(opts scanRewriteOptions) ([]RewrittenLink, error) {
	vaultPath, locations := v.vaultPath, v.locations
	var rewrites []rewriteEntry
	if !opts.DryRun {
		v.snapshot = nil
	}
	err := v.withScanSession(opts.DryRun, func(session *mutation.ScanSession, indexFiles *indexFileMatcher) error {
		cfg, err := v.loadConfig()
		if err != nil {
			return err
		}
		mode, err := scanWikilinkMode(vaultPath, opts.DryRun, cfg.Build.WikilinkMode, locations)
		if err != nil {
			return err
		}
		excludePaths := cfg.Build.ExcludePaths
		if err := validateGlobPatterns(excludePaths); err != nil {
			return err
		}
		var skip func(disk.Path) (bool, error)
		if indexFiles != nil {
			skip = indexFiles.matches
		} else {
			skip, err = indexFreeExclusion(vaultPath, locations)
			if err != nil {
				return err
			}
		}
		files, err := collectMarkdownFiles(vaultPath, skip)
		if err != nil {
			return err
		}
		files = filterBuildExcludes(files, excludePaths)
		vaultpath.Sort(files)

		diskPaths := newReadVaultDiskPathResolver(vaultPath)
		plan, err := opts.Prepare(mode, diskPaths, files, excludePaths, skip)
		if err != nil {
			return err
		}
		if err := session.Prepare(files); err != nil {
			return err
		}
		for _, sourcePath := range plan.Files {
			if _, err := session.Input(sourcePath); err != nil {
				return err
			}
			fullPath, err := diskPaths.existingPath(sourcePath)
			if err != nil {
				return err
			}
			content, err := disk.ReadFile(fullPath)
			if err != nil {
				return err
			}
			entries, err := plan.Rewrite(sourcePath, content, true)
			if err != nil {
				return err
			}
			rewrites = append(rewrites, entries...)
		}

		if len(rewrites) == 0 {
			return nil
		}
		prepared, err := prepareFileRewrites(diskPaths, rewrites, mode, nil)
		if err != nil {
			return err
		}
		if mode.UsesNearestBasename() && opts.VerifySharedRewrites {
			if err := verifySharedScanRewrites(diskPaths, files, plan, prepared, mode); err != nil {
				return err
			}
		}
		if opts.DryRun {
			return nil
		}

		inputs := make([]mutation.ScanRewrite, 0, len(prepared))
		for _, rewrite := range prepared {
			input, err := session.Input(rewrite.path)
			if err != nil {
				return err
			}
			candidate, err := session.Rewrite(input, rewrite.fullPath, rewrite.original, rewrite.candidate, rewrite.info)
			if err != nil {
				return err
			}
			inputs = append(inputs, candidate)
		}
		return session.Execute(inputs)
	})
	if err != nil || len(rewrites) == 0 {
		return nil, err
	}

	rewritten := make([]RewrittenLink, 0, len(rewrites))
	for _, re := range rewrites {
		rewritten = append(rewritten, RewrittenLink{File: re.sourcePath.String(), OldLink: re.rawLink, NewLink: re.newRawLink})
	}
	return rewritten, nil
}

func (v ConfiguredVault) withScanSession(dryRun bool, operation func(*mutation.ScanSession, *indexFileMatcher) error) error {
	vault := disk.FromOS(v.vaultPath)
	location := selectedLocations(v.locations)
	files, err := resolveIndexFiles(v.vaultPath, location)
	scan := func(session *mutation.ScanSession) error {
		return operation(session, files)
	}
	if dryRun || errors.Is(err, disk.ErrNotDirectory) {
		return mutation.WithScan(vault, scan)
	}
	if err != nil {
		return err
	}
	placement := indexLockPlacement(files, location.ConfigFile(v.vaultPath), func() error {
		_, err := canonicalVault(v.vaultPath)
		return err
	})
	return mutation.WithLockedScan(vault, files.lockPath, placement, scan)
}

func verifySharedScanRewrites(diskPaths *vaultDiskPathResolver, files []vaultpath.Path, plan scanRewritePlan, prepared []preparedFileRewrite, mode linkmodel.WikilinkMode) error {
	byPath := make(map[vaultpath.Path]*preparedFileRewrite, len(prepared))
	bySignature := make(map[fileSignature][]*preparedFileRewrite)
	for i := range prepared {
		rewrite := &prepared[i]
		byPath[rewrite.path] = rewrite
		signature := signatureOf(rewrite.info)
		bySignature[signature] = append(bySignature[signature], rewrite)
	}

	for _, path := range files {
		rewrite := byPath[path]
		var info os.FileInfo
		if rewrite != nil {
			info = rewrite.info
		} else {
			fullPath, err := diskPaths.existingPath(path)
			if err != nil {
				return err
			}
			info, err = disk.Stat(fullPath)
			if err != nil {
				return err
			}
		}
		for _, target := range bySignature[signatureOf(info)] {
			if target.path == path || !os.SameFile(target.info, info) {
				continue
			}
			var candidate []byte
			if rewrite != nil {
				candidate = rewrite.candidate
			} else {
				entries, err := plan.Rewrite(path, target.original, false)
				if err != nil {
					return err
				}
				planned, err := rewriteContentCandidate(target.original, entries, mode)
				if err != nil {
					return err
				}
				candidate = planned.content
			}
			if !bytes.Equal(candidate, target.candidate) {
				return fmt.Errorf("conflicting link rewrites for shared file at %s and %s", target.path, path)
			}
			break
		}
	}
	return nil
}

func wikilinkTargetSpelling(target string) string {
	if target == "" || vaultpath.TrimMarkdownExtension(target) != target {
		return target + ".md"
	}
	return target
}

func scanWikilinkMode(vaultPath string, dryRun bool, config *linkmodel.WikilinkMode, locations []Locations) (linkmodel.WikilinkMode, error) {
	var mode linkmodel.WikilinkMode
	path, err := resolveDBPath(vaultPath, locations...)
	if err == nil {
		mode, err = indexdb.ProbeReadMode(path)
		var versionErr indexdb.VersionCheckError
		if errors.As(err, &versionErr) {
			return "", err
		}
		if errors.Is(err, disk.ErrNotDirectory) {
			err = nil
		}
	}
	if err != nil {
		var pathErr *os.PathError
		if !dryRun || (path != (disk.Path{}) && !errors.As(err, &pathErr)) {
			return "", err
		}
	}
	if mode == "" {
		if config != nil {
			return *config, nil
		}
		return defaultWikilinkMode, nil
	}
	return mode, nil
}

func collectIndexFreeMarkdown(vaultPath string, locations []Locations) ([]vaultpath.Path, error) {
	skip, err := indexFreeExclusion(vaultPath, locations)
	if err != nil {
		return nil, err
	}
	return collectMarkdownFiles(vaultPath, skip)
}

func indexFreeExclusion(vaultPath string, locations []Locations) (func(disk.Path) (bool, error), error) {
	if selectedLocations(locations).DBPath == "" {
		return nil, nil
	}
	dbPath, err := resolveIndexPath(vaultPath, selectedLocations(locations))
	if err != nil {
		return nil, err
	}
	indexFiles, err := newIndexFileMatcher(dbPath, false)
	if err == nil {
		return indexFiles.matches, nil
	}
	absoluteVault, err := filepath.Abs(vaultPath)
	if err != nil {
		return nil, err
	}
	canonical, err := canonicalVault(vaultPath)
	if err != nil {
		return nil, err
	}
	parent, names := disk.Dir(dbPath.Disk()).String(), reservedIndexNames(dbPath.Disk(), false)
	return func(path disk.Path) (bool, error) {
		rel, err := disk.Rel(canonical, path)
		if err != nil {
			return false, err
		}
		return (disk.Dir(path) == disk.FromOS(parent) || filepath.Dir(filepath.Join(absoluteVault, rel)) == parent) &&
			names.contains(disk.Base(path)), nil
	}, nil
}
