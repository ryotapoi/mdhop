package core

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type resolveMaps struct {
	mode                    linkmodel.WikilinkMode
	nearest                 *nearestBasenames
	pathSet                 pathsByKey
	basenameToPath          map[vaultpath.NoteKey]vaultpath.Path // lower basename → path (unique only)
	rootBasenameToPath      map[vaultpath.NoteKey]vaultpath.Path
	pathToID                map[vaultpath.Path]int64
	basenameCounts          map[vaultpath.NoteKey]int
	assetPathSet            pathsByKey
	assetBasenameToPath     map[vaultpath.AssetBasenameKey]vaultpath.Path // lower asset basename → path (unique only)
	assetRootBasenameToPath map[vaultpath.AssetBasenameKey]vaultpath.Path
	assetPathToID           map[vaultpath.Path]int64
	assetBasenameCounts     map[vaultpath.AssetBasenameKey]int
}

type pathsByKey map[string]map[vaultpath.Path]string

func (paths pathsByKey) clone() pathsByKey {
	snapshot := make(pathsByKey, len(paths))
	for key, candidates := range paths {
		snapshot[key] = maps.Clone(candidates)
	}
	return snapshot
}

func (rm *resolveMaps) snapshotPathLookups() *resolveMaps {
	return &resolveMaps{pathSet: rm.pathSet.clone(), assetPathSet: rm.assetPathSet.clone()}
}

func (paths pathsByKey) exact(exact string) (vaultpath.Path, bool) {
	var best vaultpath.Path
	for path, spelling := range paths[vaultpath.MatchKey(exact)] {
		if spelling == exact && (best == (vaultpath.Path{}) || path.String() > best.String()) {
			best = path
		}
	}
	return best, best != (vaultpath.Path{})
}

func lastPath(candidates map[vaultpath.Path]string, filesOnly bool) (vaultpath.Path, bool) {
	var best vaultpath.Path
	for path, spelling := range candidates {
		if filesOnly && spelling != path.String() {
			continue
		}
		if best == (vaultpath.Path{}) || path.String() > best.String() {
			best = path
		}
	}
	return best, best != (vaultpath.Path{})
}

func (paths pathsByKey) add(exact string, path vaultpath.Path) {
	key := vaultpath.MatchKey(exact)
	if paths[key] == nil {
		paths[key] = make(map[vaultpath.Path]string)
	}
	paths[key][path] = exact
}

func (paths pathsByKey) remove(exact string, path vaultpath.Path) {
	key := vaultpath.MatchKey(exact)
	delete(paths[key], path)
	if len(paths[key]) == 0 {
		delete(paths, key)
	}
}

func (rm *resolveMaps) lookupLinkPath(destination linkPath) (vaultpath.Path, linkmodel.NodeType, bool) {
	if destination.explicitNote == (vaultpath.Path{}) {
		return rm.lookupPath(destination.fallback)
	}
	candidates := rm.pathSet[vaultpath.MatchKey(destination.explicitNote.String())]
	if _, ok := candidates[destination.explicitNote]; ok {
		return destination.explicitNote, linkmodel.NodeTypeNote, true
	}
	if destination.selfFallback != (vaultpath.Path{}) {
		return destination.selfFallback, linkmodel.NodeTypeNote, true
	}
	if path, kind, found := rm.lookupPath(destination.fallback); found {
		return path, kind, true
	}
	if path, found := lastPath(candidates, true); found {
		return path, linkmodel.NodeTypeNote, true
	}
	return vaultpath.Path{}, "", false
}

func (rm *resolveMaps) lookupPath(resolved vaultpath.Path) (vaultpath.Path, linkmodel.NodeType, bool) {
	exact := resolved.String()
	withSuffix := exact + ".md"
	if path, ok := rm.pathSet.exact(exact); ok {
		return path, linkmodel.NodeTypeNote, true
	}
	if path, ok := rm.pathSet.exact(withSuffix); ok {
		return path, linkmodel.NodeTypeNote, true
	}
	if path, ok := lastPath(rm.pathSet[vaultpath.MatchKey(exact)], false); ok {
		return path, linkmodel.NodeTypeNote, true
	}
	if path, ok := lastPath(rm.pathSet[vaultpath.MatchKey(withSuffix)], false); ok {
		return path, linkmodel.NodeTypeNote, true
	}
	if path, ok := rm.assetPathSet.exact(exact); ok {
		return path, linkmodel.NodeTypeAsset, true
	}
	if path, ok := lastPath(rm.assetPathSet[vaultpath.MatchKey(exact)], false); ok {
		return path, linkmodel.NodeTypeAsset, true
	}
	return vaultpath.Path{}, "", false
}

func (rm *resolveMaps) lookupBasename(source vaultpath.Path, target string) (vaultpath.Path, linkmodel.NodeType, bool) {
	noteKey := vaultpath.MatchNoteBasename(target)
	assetKey := vaultpath.MatchAssetBasename(target)
	if rm.nearest != nil {
		if path, ok := pickNearestBasename(source, rm.nearest.notes[noteKey], rm.nearest.originalPath); ok {
			return path, linkmodel.NodeTypeNote, true
		}
		if path, ok := pickNearestBasename(source, rm.nearest.assets[assetKey], rm.nearest.originalPath); ok {
			return path, linkmodel.NodeTypeAsset, true
		}
		return vaultpath.Path{}, "", false
	}
	if path, ok := rm.basenameToPath[noteKey]; ok {
		return path, linkmodel.NodeTypeNote, true
	}
	if path, ok := rm.rootBasenameToPath[noteKey]; ok {
		return path, linkmodel.NodeTypeNote, true
	}
	if path, ok := rm.assetBasenameToPath[assetKey]; ok {
		return path, linkmodel.NodeTypeAsset, true
	}
	if path, ok := rm.assetRootBasenameToPath[assetKey]; ok {
		return path, linkmodel.NodeTypeAsset, true
	}
	return vaultpath.Path{}, "", false
}

func notePathWithoutExtension(path vaultpath.Path) string {
	return strings.TrimSuffix(path.String(), filepath.Ext(path.String()))
}

func (rm *resolveMaps) addNote(path vaultpath.Path) {
	rm.pathSet.add(path.String(), path)
	rm.pathSet.add(notePathWithoutExtension(path), path)
	bk := vaultpath.NoteBasename(path)
	rm.basenameCounts[bk]++
	if rm.nearest != nil {
		rm.nearest.notes[bk] = append(rm.nearest.notes[bk], path)
	}
	if isRootFile(path.String()) {
		updateRootPath(rm.rootBasenameToPath, bk, rm.pathSet, vaultpath.NoteBasename)
	}
}

func (rm *resolveMaps) registerNote(path vaultpath.Path, id int64) {
	rm.pathToID[path] = id
}

func (rm *resolveMaps) removeNote(path vaultpath.Path) {
	delete(rm.pathToID, path)
	rm.pathSet.remove(path.String(), path)
	rm.pathSet.remove(notePathWithoutExtension(path), path)
	bk := vaultpath.NoteBasename(path)
	rm.basenameCounts[bk]--
	if rm.nearest != nil {
		rm.nearest.notes[bk] = slices.DeleteFunc(rm.nearest.notes[bk], func(candidate vaultpath.Path) bool { return candidate == path })
		delete(rm.nearest.spellings, path)
	}
	if rm.basenameCounts[bk] <= 0 {
		delete(rm.basenameCounts, bk)
	}
	if isRootFile(path.String()) {
		updateRootPath(rm.rootBasenameToPath, bk, rm.pathSet, vaultpath.NoteBasename)
	}
}

func (rm *resolveMaps) addAsset(path vaultpath.Path) {
	rm.assetPathSet.add(path.String(), path)
	bk := vaultpath.AssetBasename(path)
	rm.assetBasenameCounts[bk]++
	if rm.nearest != nil {
		rm.nearest.assets[bk] = append(rm.nearest.assets[bk], path)
	}
	if isRootFile(path.String()) {
		updateRootPath(rm.assetRootBasenameToPath, bk, rm.assetPathSet, vaultpath.AssetBasename)
	}
}

func (rm *resolveMaps) registerAsset(path vaultpath.Path, id int64) {
	rm.assetPathToID[path] = id
}

func (rm *resolveMaps) removeAsset(path vaultpath.Path) {
	delete(rm.assetPathToID, path)
	rm.assetPathSet.remove(path.String(), path)
	bk := vaultpath.AssetBasename(path)
	rm.assetBasenameCounts[bk]--
	if rm.nearest != nil {
		rm.nearest.assets[bk] = slices.DeleteFunc(rm.nearest.assets[bk], func(candidate vaultpath.Path) bool { return candidate == path })
		delete(rm.nearest.spellings, path)
	}
	if rm.assetBasenameCounts[bk] <= 0 {
		delete(rm.assetBasenameCounts, bk)
	}
	if isRootFile(path.String()) {
		updateRootPath(rm.assetRootBasenameToPath, bk, rm.assetPathSet, vaultpath.AssetBasename)
	}
}

func updateRootPath[K interface {
	comparable
	String() string
}](roots map[K]vaultpath.Path, key K, paths pathsByKey, basename func(vaultpath.Path) K) {
	var best vaultpath.Path
	for path := range paths[key.String()] {
		if basename(path) == key && (best == (vaultpath.Path{}) || path.String() > best.String()) {
			best = path
		}
	}
	if best != (vaultpath.Path{}) {
		roots[key] = best
	} else {
		delete(roots, key)
	}
}

// rebuildBasenameToPath rebuilds basenameToPath from pathToID + extraPaths (count==1 only).
// extraPaths provides additional paths not yet in pathToID (used by Add).
func (rm *resolveMaps) rebuildBasenameToPath(extraPaths []vaultpath.Path) {
	paths := append(slices.Collect(maps.Keys(rm.pathToID)), extraPaths...)
	rm.basenameToPath = uniqueBasenamePaths(paths, rm.basenameCounts, vaultpath.NoteBasename)
}

// rebuildAssetBasenameToPath rebuilds assetBasenameToPath from assetPathToID (count==1 only).
func (rm *resolveMaps) rebuildAssetBasenameToPath() {
	rm.assetBasenameToPath = uniqueBasenamePaths(slices.Collect(maps.Keys(rm.assetPathToID)), rm.assetBasenameCounts, vaultpath.AssetBasename)
}

func uniqueBasenamePaths[K comparable](paths []vaultpath.Path, counts map[K]int, key func(vaultpath.Path) K) map[K]vaultpath.Path {
	unique := make(map[K]vaultpath.Path)
	for _, path := range paths {
		if k := key(path); counts[k] == 1 {
			unique[k] = path
		}
	}
	return unique
}

// newResolveMaps assembles a resolveMaps from note and asset file lists. The
// pathToID / assetPathToID maps are initialized empty; callers that need node
// IDs (build/add) register them as they insert nodes. Read-only resolvers
// (meta-check, simplify) leave them empty.
func newResolveMaps(files, assetFiles []vaultpath.Path) *resolveMaps {
	rm := &resolveMaps{
		mode:                    linkmodel.WikilinkStrict,
		pathSet:                 make(pathsByKey),
		rootBasenameToPath:      make(map[vaultpath.NoteKey]vaultpath.Path),
		pathToID:                make(map[vaultpath.Path]int64),
		basenameCounts:          make(map[vaultpath.NoteKey]int),
		assetPathSet:            make(pathsByKey),
		assetRootBasenameToPath: make(map[vaultpath.AssetBasenameKey]vaultpath.Path),
		assetPathToID:           make(map[vaultpath.Path]int64),
		assetBasenameCounts:     make(map[vaultpath.AssetBasenameKey]int),
	}
	for _, path := range files {
		rm.addNote(path)
	}
	for _, path := range assetFiles {
		rm.addAsset(path)
	}
	rm.basenameToPath = uniqueBasenamePaths(files, rm.basenameCounts, vaultpath.NoteBasename)
	rm.assetBasenameToPath = uniqueBasenamePaths(assetFiles, rm.assetBasenameCounts, vaultpath.AssetBasename)
	return rm
}

func resolveMapsForMode(notes, assets []vaultpath.Path, mode linkmodel.WikilinkMode, spellings map[vaultpath.Path]string) *resolveMaps {
	rm := newResolveMaps(notes, assets)
	rm.mode = mode
	if mode.UsesNearestBasename() {
		rm.nearest = collectNearestBasenames(notes, assets, spellings)
	}
	return rm
}

func (rm *resolveMaps) setPathSpelling(path vaultpath.Path, spelling string) {
	if rm.nearest == nil {
		return
	}
	spelling = filepath.ToSlash(spelling)
	if spelling == path.String() {
		delete(rm.nearest.spellings, path)
	} else {
		rm.nearest.spellings[path] = spelling
	}
}
