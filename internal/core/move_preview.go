package core

import (
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
)

// PlanMove prepares a single-file move without changing the vault or its index.
func PlanMove(vaultPath string, opts MoveOptions, locations ...Locations) (*MoveResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).PlanMove(opts)
}

// PlanMove uses the configuration selected for this command.
func (v ConfiguredVault) PlanMove(opts MoveOptions) (*MoveResult, error) {
	plan, err := planMove(v, opts, prepareSingleMove)
	if err != nil {
		return nil, err
	}
	return &MoveResult{Rewritten: plan.Rewritten, Retargeted: plan.Retargeted}, nil
}

// PlanMoveDir prepares a directory move without changing the vault or its index.
func PlanMoveDir(vaultPath string, opts MoveDirOptions, locations ...Locations) (*MoveDirResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).PlanMoveDir(opts)
}

// PlanMoveDir uses the configuration selected for this command.
func (v ConfiguredVault) PlanMoveDir(opts MoveDirOptions) (*MoveDirResult, error) {
	return planMove(v, opts, prepareDirectoryMove)
}

// PlanMoveTemplate expands and validates template moves without changing the vault or its index.
func PlanMoveTemplate(vaultPath string, opts MoveTemplateOptions, locations ...Locations) (*MoveDirResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).PlanMoveTemplate(opts)
}

// PlanMoveTemplate uses the configuration selected for this command.
func (v ConfiguredVault) PlanMoveTemplate(opts MoveTemplateOptions) (*MoveDirResult, error) {
	return planMove(v, opts, prepareMoveTemplate)
}

func planMove[Options any](v ConfiguredVault, opts Options, prepare func(*vaultDiskPathResolver, dbExecer, Options, *indexFileMatcher) (*moveBatch, error)) (*MoveDirResult, error) {
	vaultPath, locations := v.vaultPath, v.locations
	indexFiles, err := resolveIndexFiles(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	tx, closeIndex, err := openReadIndexWithAccess(indexFiles.dbPath, true)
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
	if prepared.maps.rm.mode.recognizesWikilinks() {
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
			reindexed[file.path.normalized] = parseIndexNote(file.path, string(file.content), linkKeys, rm.mode).Links
		}
	}
	for _, file := range prepared.moved {
		path := file.move.to
		links, shared := reindexed[path.normalized]
		if content, projected := symlinkContents[path]; projected {
			links = parseIndexNote(path, string(content), linkKeys, rm.mode).Links
		} else if !shared {
			links = parseIndexNote(path, string(file.content), linkKeys, rm.mode).Links
		}
		if err := validateParsedLinks(path, links, rm); err != nil {
			return nil, err
		}
		reindexed[path.normalized] = links
	}
	for _, file := range prepared.external {
		reindexed[file.path.normalized] = file.parsed.Links
	}

	if !rm.mode.recognizesWikilinks() {
		return nil, nil
	}

	next := make([]basenameLink, 0, len(oldLinks))
	for _, link := range oldLinks {
		link.source = pathAfterMove(link.source, dm.movedFromTo)
		if _, indexedAgain := reindexed[link.source]; indexedAgain {
			continue
		}
		if rm.nearest != nil {
			link.target = resolvedBasenameTarget(rm, logicalPathOf(link.source), link.name)
		} else if link.target != nil {
			target := pathAfterMove(*link.target, dm.movedFromTo)
			link.target = &target
		}
		next = append(next, link)
	}
	for source, links := range reindexed {
		path := logicalPathOf(source)
		for _, link := range links {
			switch link.linkType {
			case LinkTypeWikilink, LinkTypeFrontmatterWikilink, LinkTypeFrontmatterPath:
				if name, ok := indexedBasenameLinkName(link.rawLink, link.wikiSyntax, link.linkType, link.inTable); ok {
					next = append(next, basenameLink{source: source, raw: link.rawLink, line: link.lineStart, name: name,
						target: resolvedBasenameTarget(rm, path, name)})
				}
			}
		}
	}
	return next, nil
}

func (b *moveBatch) projectedSymlinkContents(prepared *preparedMoveRewrites) (map[logicalPath][]byte, error) {
	if !b.needDiskMove || prepared.maps.rm.nearest == nil {
		return nil, nil
	}
	var projection *moveEntryProjection
	result := make(map[logicalPath][]byte)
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
		content, info, err := readRewriteFile(backing)
		if err != nil {
			return nil, err
		}
		for _, rewrite := range prepared.diskRewrites {
			if os.SameFile(info, rewrite.info) {
				content = rewrite.content
			}
		}
		result[file.move.to] = content
	}
	return result, nil
}

func resolvedBasenameTarget(rm *resolveMaps, source logicalPath, name string) *string {
	path, _, found := rm.lookupBasename(source, name)
	if !found {
		return nil
	}
	return &path.normalized
}

func pathAfterMove(path string, movedFromTo map[string]string) string {
	if newPath, moved := movedFromTo[path]; moved {
		return newPath
	}
	return path
}
