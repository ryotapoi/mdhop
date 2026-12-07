package core

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// resolveMaps holds in-memory lookup maps for link resolution.
type resolveMaps struct {
	mode    WikilinkMode
	nearest *nearestBasenames
	// note
	pathSet            pathsByKey
	basenameToPath     map[string]logicalPath // lower basename → path (unique only)
	rootBasenameToPath map[string]logicalPath // lower basename → root path
	pathToID           map[logicalPath]int64
	basenameCounts     map[string]int
	// asset
	assetPathSet            pathsByKey
	assetBasenameToPath     map[string]logicalPath // lower asset basename → path (unique only)
	assetRootBasenameToPath map[string]logicalPath // lower asset basename → root path
	assetPathToID           map[logicalPath]int64
	assetBasenameCounts     map[string]int
}

type pathsByKey map[string]map[logicalPath]string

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

func (paths pathsByKey) exact(exact string) (logicalPath, bool) {
	var best logicalPath
	for path, spelling := range paths[matchKey(exact)] {
		if spelling == exact && (best == (logicalPath{}) || path.normalized > best.normalized) {
			best = path
		}
	}
	return best, best != (logicalPath{})
}

func lastPath(candidates map[logicalPath]string, filesOnly bool) (logicalPath, bool) {
	var best logicalPath
	for path, spelling := range candidates {
		if filesOnly && spelling != path.normalized {
			continue
		}
		if best == (logicalPath{}) || path.normalized > best.normalized {
			best = path
		}
	}
	return best, best != (logicalPath{})
}

func (paths pathsByKey) add(exact string, path logicalPath) {
	key := matchKey(exact)
	if paths[key] == nil {
		paths[key] = make(map[logicalPath]string)
	}
	paths[key][path] = exact
}

func (paths pathsByKey) remove(exact string, path logicalPath) {
	key := matchKey(exact)
	delete(paths[key], path)
	if len(paths[key]) == 0 {
		delete(paths, key)
	}
}

func (rm *resolveMaps) lookupLinkPath(destination linkPath) (logicalPath, NodeType, bool) {
	if destination.explicitNote == (logicalPath{}) {
		return rm.lookupPath(destination.fallback)
	}
	candidates := rm.pathSet[matchKey(destination.explicitNote.normalized)]
	if _, ok := candidates[destination.explicitNote]; ok {
		return destination.explicitNote, NodeTypeNote, true
	}
	if destination.selfFallback != (logicalPath{}) {
		return destination.selfFallback, NodeTypeNote, true
	}
	if path, kind, found := rm.lookupPath(destination.fallback); found {
		return path, kind, true
	}
	if path, found := lastPath(candidates, true); found {
		return path, NodeTypeNote, true
	}
	return logicalPath{}, "", false
}

func (rm *resolveMaps) lookupPath(resolved logicalPath) (logicalPath, NodeType, bool) {
	exact := resolved.normalized
	withSuffix := exact + ".md"
	if path, ok := rm.pathSet.exact(exact); ok {
		return path, NodeTypeNote, true
	}
	if path, ok := rm.pathSet.exact(withSuffix); ok {
		return path, NodeTypeNote, true
	}
	if path, ok := lastPath(rm.pathSet[matchKey(exact)], false); ok {
		return path, NodeTypeNote, true
	}
	if path, ok := lastPath(rm.pathSet[matchKey(withSuffix)], false); ok {
		return path, NodeTypeNote, true
	}
	if path, ok := rm.assetPathSet.exact(exact); ok {
		return path, NodeTypeAsset, true
	}
	if path, ok := lastPath(rm.assetPathSet[matchKey(exact)], false); ok {
		return path, NodeTypeAsset, true
	}
	return logicalPath{}, "", false
}

func (rm *resolveMaps) lookupBasename(source logicalPath, target string) (logicalPath, NodeType, bool) {
	lower := matchKey(target)
	if rm.nearest != nil {
		if path, ok := pickNearestBasename(source, rm.nearest.notes[lower], rm.nearest.originalPath); ok {
			return path, NodeTypeNote, true
		}
		if path, ok := pickNearestBasename(source, rm.nearest.assets[lower], rm.nearest.originalPath); ok {
			return path, NodeTypeAsset, true
		}
		return logicalPath{}, "", false
	}
	if path, ok := rm.basenameToPath[lower]; ok {
		return path, NodeTypeNote, true
	}
	if path, ok := rm.rootBasenameToPath[lower]; ok {
		return path, NodeTypeNote, true
	}
	if path, ok := rm.assetBasenameToPath[lower]; ok {
		return path, NodeTypeAsset, true
	}
	if path, ok := rm.assetRootBasenameToPath[lower]; ok {
		return path, NodeTypeAsset, true
	}
	return logicalPath{}, "", false
}

func notePathWithoutExtension(path logicalPath) string {
	return strings.TrimSuffix(path.normalized, filepath.Ext(path.normalized))
}

func (rm *resolveMaps) addNote(path logicalPath) {
	rm.pathSet.add(path.normalized, path)
	rm.pathSet.add(notePathWithoutExtension(path), path)
	bk := basenameKey(path.normalized)
	rm.basenameCounts[bk]++
	if rm.nearest != nil {
		rm.nearest.notes[bk] = append(rm.nearest.notes[bk], path)
	}
	if isRootFile(path.normalized) {
		updateRootPath(rm.rootBasenameToPath, bk, rm.pathSet, basenameKey)
	}
}

func (rm *resolveMaps) registerNote(path logicalPath, id int64) {
	rm.pathToID[path] = id
}

func (rm *resolveMaps) removeNote(path logicalPath) {
	delete(rm.pathToID, path)
	rm.pathSet.remove(path.normalized, path)
	rm.pathSet.remove(notePathWithoutExtension(path), path)
	bk := basenameKey(path.normalized)
	rm.basenameCounts[bk]--
	if rm.nearest != nil {
		rm.nearest.notes[bk] = slices.DeleteFunc(rm.nearest.notes[bk], func(candidate logicalPath) bool { return candidate == path })
		delete(rm.nearest.spellings, path)
	}
	if rm.basenameCounts[bk] <= 0 {
		delete(rm.basenameCounts, bk)
	}
	if isRootFile(path.normalized) {
		updateRootPath(rm.rootBasenameToPath, bk, rm.pathSet, basenameKey)
	}
}

func (rm *resolveMaps) addAsset(path logicalPath) {
	rm.assetPathSet.add(path.normalized, path)
	bk := assetBasenameKey(path.normalized)
	rm.assetBasenameCounts[bk]++
	if rm.nearest != nil {
		rm.nearest.assets[bk] = append(rm.nearest.assets[bk], path)
	}
	if isRootFile(path.normalized) {
		updateRootPath(rm.assetRootBasenameToPath, bk, rm.assetPathSet, assetBasenameKey)
	}
}

func (rm *resolveMaps) registerAsset(path logicalPath, id int64) {
	rm.assetPathToID[path] = id
}

func (rm *resolveMaps) removeAsset(path logicalPath) {
	delete(rm.assetPathToID, path)
	rm.assetPathSet.remove(path.normalized, path)
	bk := assetBasenameKey(path.normalized)
	rm.assetBasenameCounts[bk]--
	if rm.nearest != nil {
		rm.nearest.assets[bk] = slices.DeleteFunc(rm.nearest.assets[bk], func(candidate logicalPath) bool { return candidate == path })
		delete(rm.nearest.spellings, path)
	}
	if rm.assetBasenameCounts[bk] <= 0 {
		delete(rm.assetBasenameCounts, bk)
	}
	if isRootFile(path.normalized) {
		updateRootPath(rm.assetRootBasenameToPath, bk, rm.assetPathSet, assetBasenameKey)
	}
}

func updateRootPath(roots map[string]logicalPath, key string, paths pathsByKey, basename func(string) string) {
	var best logicalPath
	for path := range paths[key] {
		if basename(path.normalized) == key && (best == (logicalPath{}) || path.normalized > best.normalized) {
			best = path
		}
	}
	if best != (logicalPath{}) {
		roots[key] = best
	} else {
		delete(roots, key)
	}
}

// rebuildBasenameToPath rebuilds basenameToPath from pathToID + extraPaths (count==1 only).
// extraPaths provides additional paths not yet in pathToID (used by Add).
func (rm *resolveMaps) rebuildBasenameToPath(extraPaths []logicalPath) {
	paths := append(slices.Collect(maps.Keys(rm.pathToID)), extraPaths...)
	rm.basenameToPath = uniqueBasenamePaths(paths, rm.basenameCounts, basenameKey)
}

// rebuildAssetBasenameToPath rebuilds assetBasenameToPath from assetPathToID (count==1 only).
func (rm *resolveMaps) rebuildAssetBasenameToPath() {
	rm.assetBasenameToPath = uniqueBasenamePaths(slices.Collect(maps.Keys(rm.assetPathToID)), rm.assetBasenameCounts, assetBasenameKey)
}

func uniqueBasenamePaths(paths []logicalPath, counts map[string]int, key func(string) string) map[string]logicalPath {
	unique := make(map[string]logicalPath)
	for _, path := range paths {
		if k := key(path.normalized); counts[k] == 1 {
			unique[k] = path
		}
	}
	return unique
}

// newResolveMaps assembles a resolveMaps from note and asset file lists. The
// pathToID / assetPathToID maps are initialized empty; callers that need node
// IDs (build/add) register them as they insert nodes. Read-only resolvers
// (meta-check, simplify) leave them empty.
func newResolveMaps(files, assetFiles []logicalPath) *resolveMaps {
	rm := &resolveMaps{
		mode:                    WikilinkStrict,
		pathSet:                 make(pathsByKey),
		rootBasenameToPath:      make(map[string]logicalPath),
		pathToID:                make(map[logicalPath]int64),
		basenameCounts:          make(map[string]int),
		assetPathSet:            make(pathsByKey),
		assetRootBasenameToPath: make(map[string]logicalPath),
		assetPathToID:           make(map[logicalPath]int64),
		assetBasenameCounts:     make(map[string]int),
	}
	for _, path := range files {
		rm.addNote(path)
	}
	for _, path := range assetFiles {
		rm.addAsset(path)
	}
	rm.basenameToPath = uniqueBasenamePaths(files, rm.basenameCounts, basenameKey)
	rm.assetBasenameToPath = uniqueBasenamePaths(assetFiles, rm.assetBasenameCounts, assetBasenameKey)
	return rm
}

func resolveMapsForMode(notes, assets []logicalPath, mode WikilinkMode, spellings map[logicalPath]string) *resolveMaps {
	rm := newResolveMaps(notes, assets)
	rm.mode = mode
	if mode.usesNearestBasename() {
		rm.nearest = collectNearestBasenames(notes, assets, spellings)
	}
	return rm
}

func (rm *resolveMaps) setPathSpelling(path logicalPath, spelling string) {
	if rm.nearest == nil {
		return
	}
	spelling = filepath.ToSlash(spelling)
	if spelling == path.normalized {
		delete(rm.nearest.spellings, path)
	} else {
		rm.nearest.spellings[path] = spelling
	}
}
