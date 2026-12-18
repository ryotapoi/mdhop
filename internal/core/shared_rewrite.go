package core

import (
	"os"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type indexedRewriteSnapshot struct {
	info    os.FileInfo
	content []byte
}

type sharedIndexedRewrite struct {
	indexedFile
	indexedRewriteSnapshot
	fullPath disk.Path
	spelling string
}

func sameFileVersion(expected, current os.FileInfo) bool {
	return os.SameFile(expected, current) && signatureOf(expected) == signatureOf(current)
}

func indexedRewriteAliases(diskPaths *vaultDiskPathResolver, rm *resolveMaps, written map[vaultpath.Path]indexedRewriteSnapshot) ([]sharedIndexedRewrite, error) {
	if len(written) == 0 {
		return nil, nil
	}
	targets := make(map[fileSignature][]indexedRewriteSnapshot)
	for _, target := range written {
		key := signatureOf(target.info)
		targets[key] = append(targets[key], target)
	}
	var aliases []sharedIndexedRewrite
	for _, group := range []struct {
		ids     map[vaultpath.Path]int64
		isAsset bool
	}{{rm.pathToID, false}, {rm.assetPathToID, true}} {
		for path, id := range group.ids {
			if _, alreadyIndexed := written[path]; alreadyIndexed {
				continue
			}
			fullPath, err := diskPaths.existingPath(path)
			if err != nil {
				continue
			}
			info, err := disk.Stat(fullPath)
			if err != nil {
				continue
			}
			for _, target := range targets[signatureOf(info)] {
				if !os.SameFile(info, target.info) {
					continue
				}
				spelling, err := registeredPathSpelling(diskPaths.vaultPath.String(), path, fullPath)
				if err != nil {
					return nil, err
				}
				aliases = append(aliases, sharedIndexedRewrite{
					indexedFile:            indexedFile{id: id, path: path, isAsset: group.isAsset},
					indexedRewriteSnapshot: target,
					fullPath:               fullPath,
					spelling:               spelling,
				})
				break
			}
		}
	}
	slices.SortFunc(aliases, func(a, b sharedIndexedRewrite) int {
		return strings.Compare(a.path.String(), b.path.String())
	})
	return aliases, nil
}

func indexSharedRewrites(db indexdb.Writer, cfg MetaConfig, rm *resolveMaps, aliases []sharedIndexedRewrite, requireSnapshotVersion bool) ([]MetaWarning, error) {
	var warnings []MetaWarning
	for _, alias := range aliases {
		info, err := disk.Stat(alias.fullPath)
		if err != nil || !os.SameFile(info, alias.info) {
			return nil, mutation.NewForwardRewriteConflict(alias.fullPath, err)
		}
		signature := signatureOf(info)
		if requireSnapshotVersion && signature != signatureOf(alias.info) {
			return nil, mutation.NewForwardRewriteConflict(alias.fullPath, nil)
		}
		rm.setPathSpelling(alias.path, alias.spelling)
		if alias.isAsset {
			if _, err := db.Exec("UPDATE nodes SET mtime_ns=?, size=? WHERE id=?", signature.mtimeNS, signature.size, alias.id); err != nil {
				return nil, err
			}
			continue
		}
		parsed, err := parseValidatedIndexNote(alias.path, string(alias.content), cfg, rm)
		if err != nil {
			return nil, err
		}
		if _, err := db.Exec("DELETE FROM edges WHERE source_id=?", alias.id); err != nil {
			return nil, err
		}
		if err := indexParsedLinks(db, alias.id, alias.path, parsed.Links, rm); err != nil {
			return nil, err
		}
		if err := deleteMetaByNode(db, alias.id); err != nil {
			return nil, err
		}
		ws, err := insertMetaEntries(db, alias.id, alias.path.String(), parsed.Meta, cfg)
		if err != nil {
			return nil, err
		}
		warnings = appendMetaWarnings(warnings, alias.path.String(), ws)
		if _, err := db.Exec("UPDATE nodes SET mtime_ns=?, size=?, lines=? WHERE id=?", signature.mtimeNS, signature.size, countLines(string(alias.content)), alias.id); err != nil {
			return nil, err
		}
	}
	return warnings, nil
}
