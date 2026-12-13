package core

import (
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func PlanMove(vaultPath string, opts MoveOptions, locations ...Locations) (*MoveResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).PlanMove(opts)
}

func (v ConfiguredVault) PlanMove(opts MoveOptions) (*MoveResult, error) {
	plan, err := planMove(v, opts, prepareSingleMove)
	if err != nil {
		return nil, err
	}
	return &MoveResult{Rewritten: plan.Rewritten, Retargeted: plan.Retargeted}, nil
}

func PlanMoveDir(vaultPath string, opts MoveDirOptions, locations ...Locations) (*MoveDirResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).PlanMoveDir(opts)
}

func (v ConfiguredVault) PlanMoveDir(opts MoveDirOptions) (*MoveDirResult, error) {
	return planMove(v, opts, prepareDirectoryMove)
}

func PlanMoveTemplate(vaultPath string, opts MoveTemplateOptions, locations ...Locations) (*MoveDirResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).PlanMoveTemplate(opts)
}

func (v ConfiguredVault) PlanMoveTemplate(opts MoveTemplateOptions) (*MoveDirResult, error) {
	return planMove(v, opts, prepareMoveTemplate)
}

func planMove[Options any](v ConfiguredVault, opts Options, prepare func(*vaultDiskPathResolver, indexdb.Querier, Options, *indexFileMatcher) (*moveBatch, error)) (*MoveDirResult, error) {
	vaultPath, locations := v.vaultPath, v.locations
	indexFiles, err := resolveIndexFiles(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	tx, closeIndex, err := openReadIndexAt(indexFiles.dbPath.Disk())
	if err != nil {
		return nil, err
	}
	defer closeIndex()

	diskPaths := newReadVaultDiskPathResolver(vaultPath)
	batch, err := prepare(diskPaths, tx, opts, indexFiles)
	if err != nil {
		return nil, err
	}
	cfg, err := v.loadConfig()
	if err != nil {
		return nil, err
	}
	prepared, err := batch.prepareRewrites(diskPaths, tx, cfg, indexFiles)
	if err != nil {
		return nil, err
	}
	var oldLinks []basenameLink
	if prepared.maps.rm.mode.RecognizesWikilinks() {
		oldLinks, err = readBasenameLinks(tx)
		if err != nil {
			return nil, err
		}
	}
	nextLinks, err := plannedMoveBasenameLinks(oldLinks, batch, prepared, cfg.Meta.LinkKeys)
	if err != nil {
		return nil, err
	}
	result := batch.result(prepared)
	result.Retargeted = retargetedLinks(oldLinks, nextLinks, prepared.maps.movedFromTo)
	if result.Retargeted == nil {
		result.Retargeted = []RetargetedLink{}
	}
	return result, nil
}

func plannedMoveBasenameLinks(oldLinks []basenameLink, batch *moveBatch, prepared *preparedMoveRewrites, linkKeys []string) ([]basenameLink, error) {
	dm := prepared.maps
	rm := dm.rm
	symlinkContents, err := batch.projectedSymlinkContents(prepared)
	if err != nil {
		return nil, err
	}
	reindexed := make(map[string][]linkOccur, len(prepared.moved)+len(prepared.external)+len(prepared.aliases))
	for _, file := range prepared.aliases {
		if !file.isAsset {
			reindexed[file.path.String()] = parseIndexNote(file.path, string(file.content), linkKeys, rm.mode).Links
		}
	}
	for _, file := range prepared.moved {
		path := file.move.to
		links, shared := reindexed[path.String()]
		if content, projected := symlinkContents[path]; projected {
			links = parseIndexNote(path, string(content), linkKeys, rm.mode).Links
		} else if !shared {
			links = parseIndexNote(path, string(file.content), linkKeys, rm.mode).Links
		}
		if err := validateParsedLinks(path, links, rm); err != nil {
			return nil, err
		}
		reindexed[path.String()] = links
	}
	for _, file := range prepared.external {
		reindexed[file.path.String()] = file.parsed.Links
	}

	if !rm.mode.RecognizesWikilinks() {
		return nil, nil
	}

	next := make([]basenameLink, 0, len(oldLinks))
	for _, link := range oldLinks {
		link.source = pathAfterMove(link.source, dm.movedFromTo)
		if _, indexedAgain := reindexed[link.source]; indexedAgain {
			continue
		}
		if rm.mode.UsesNearestBasename() {
			link.target = resolvedBasenameTarget(rm, vaultpath.Normalize(link.source), link.name)
		} else if link.target != nil {
			target := pathAfterMove(*link.target, dm.movedFromTo)
			link.target = &target
		}
		next = append(next, link)
	}
	for source, links := range reindexed {
		path := vaultpath.Normalize(source)
		for _, link := range links {
			switch {
			case link.LinkType().UsesWikiBasename():
				if name, ok := indexedBasenameLinkName(link.RawLink(), link.WikiSyntax(), link.LinkType(), link.InTable()); ok {
					next = append(next, basenameLink{source: source, raw: link.RawLink(), line: link.LineStart(), name: name,
						target: resolvedBasenameTarget(rm, path, name)})
				}
			}
		}
	}
	return next, nil
}

func (b *moveBatch) projectedSymlinkContents(prepared *preparedMoveRewrites) (map[vaultpath.Path][]byte, error) {
	if !b.needDiskMove || !prepared.maps.rm.mode.UsesNearestBasename() {
		return nil, nil
	}
	var projection *moveEntryProjection
	result := make(map[vaultpath.Path][]byte)
	for _, file := range prepared.moved {
		if len(file.outRewrites) != 0 || file.reusesDestinationContent() {
			continue
		}
		entry, err := disk.Lstat(file.move.fromDisk)
		if err != nil {
			return nil, err
		}
		if entry.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if projection == nil {
			projection, err = projectMovedEntries(b.moves, b.diskOnlyFiles)
			if err != nil {
				return nil, err
			}
		}
		backing, err := projection.referent(file.move.toDisk)
		if err != nil {
			return nil, fmt.Errorf("cannot read planned note at %s: %w", file.move.to, err)
		}
		content, info, err := mutation.ReadRewriteFile(backing)
		if err != nil {
			return nil, err
		}
		for _, rewrite := range prepared.diskRewrites {
			if os.SameFile(info, rewrite.Info) {
				content = rewrite.Content
			}
		}
		result[file.move.to] = content
	}
	return result, nil
}

func resolvedBasenameTarget(rm *resolveMaps, source vaultpath.Path, name string) *string {
	path, _, found := rm.lookupBasename(source, name)
	if !found {
		return nil
	}
	return new(path.String())
}

func pathAfterMove(path string, movedFromTo map[string]string) string {
	if newPath, moved := movedFromTo[path]; moved {
		return newPath
	}
	return path
}
