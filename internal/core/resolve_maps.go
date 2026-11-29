package core

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// resolveMaps holds in-memory lookup maps for link resolution.
type resolveMaps struct {
	// note
	pathSet            map[string]string // lower path → actual path
	basenameToPath     map[string]string // lower basename → path (unique only)
	rootBasenameToPath map[string]string // lower basename → root path
	pathToID           map[string]int64
	basenameCounts     map[string]int
	// asset
	assetPathSet            map[string]string // lower path → actual path
	assetBasenameToPath     map[string]string // lower asset basename → path (unique only)
	assetRootBasenameToPath map[string]string // lower asset basename → root path
	assetPathToID           map[string]int64
	assetBasenameCounts     map[string]int
}

func (rm *resolveMaps) lookupPath(resolved string) (string, NodeType, bool) {
	lower := strings.ToLower(NormalizePath(resolved))
	if path, ok := rm.pathSet[lower]; ok {
		return path, NodeTypeNote, true
	}
	if path, ok := rm.pathSet[lower+".md"]; ok {
		return path, NodeTypeNote, true
	}
	if path, ok := rm.assetPathSet[lower]; ok {
		return path, NodeTypeAsset, true
	}
	return "", "", false
}

func (rm *resolveMaps) lookupBasename(target string) (string, NodeType, bool) {
	lower := strings.ToLower(normalizeTextNFC(target))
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
	return "", "", false
}

// addNote adds path to pathSet (2 entries: lowercase, lowercase without ext),
// increments basenameCounts, and updates rootBasenameToPath if root file.
// pathToID is registered separately by registerNote after DB insert.
// path must be NormalizePath'd. Maps must be initialized (non-nil).
func (rm *resolveMaps) addNote(path string) {
	path = NormalizePath(path)
	rel := strings.ToLower(path)
	rm.pathSet[rel] = path
	noExt := strings.TrimSuffix(path, filepath.Ext(path))
	rm.pathSet[strings.ToLower(noExt)] = path
	bk := basenameKey(path)
	rm.basenameCounts[bk]++
	if isRootFile(path) {
		rm.rootBasenameToPath[bk] = path
	}
}

// registerNote records the DB node ID for a note path.
func (rm *resolveMaps) registerNote(path string, id int64) {
	path = NormalizePath(path)
	rm.pathToID[path] = id
}

// removeNote removes path from pathToID, pathSet (2 entries),
// decrements basenameCounts (deletes entry if zero), and removes rootBasenameToPath if root file.
// path must be NormalizePath'd. Maps must be initialized (non-nil).
func (rm *resolveMaps) removeNote(path string) {
	path = NormalizePath(path)
	delete(rm.pathToID, path)
	rel := strings.ToLower(path)
	delete(rm.pathSet, rel)
	noExt := strings.TrimSuffix(path, filepath.Ext(path))
	delete(rm.pathSet, strings.ToLower(noExt))
	bk := basenameKey(path)
	rm.basenameCounts[bk]--
	if rm.basenameCounts[bk] <= 0 {
		delete(rm.basenameCounts, bk)
	}
	if isRootFile(path) {
		delete(rm.rootBasenameToPath, bk)
	}
}

// addAsset adds path to assetPathSet (1 entry: lowercase with ext),
// increments assetBasenameCounts, and updates assetRootBasenameToPath if root file.
// assetPathToID is registered separately by registerAsset after DB insert.
func (rm *resolveMaps) addAsset(path string) {
	path = NormalizePath(path)
	rm.assetPathSet[strings.ToLower(path)] = path
	abk := assetBasenameKey(path)
	rm.assetBasenameCounts[abk]++
	if isRootFile(path) {
		rm.assetRootBasenameToPath[abk] = path
	}
}

// registerAsset records the DB node ID for an asset path.
func (rm *resolveMaps) registerAsset(path string, id int64) {
	path = NormalizePath(path)
	rm.assetPathToID[path] = id
}

// removeAsset removes path from assetPathToID, assetPathSet,
// decrements assetBasenameCounts (deletes entry if zero), and removes assetRootBasenameToPath if root file.
func (rm *resolveMaps) removeAsset(path string) {
	path = NormalizePath(path)
	delete(rm.assetPathToID, path)
	delete(rm.assetPathSet, strings.ToLower(path))
	abk := assetBasenameKey(path)
	rm.assetBasenameCounts[abk]--
	if rm.assetBasenameCounts[abk] <= 0 {
		delete(rm.assetBasenameCounts, abk)
	}
	if isRootFile(path) {
		delete(rm.assetRootBasenameToPath, abk)
	}
}

// rebuildBasenameToPath rebuilds basenameToPath from pathToID + extraPaths (count==1 only).
// extraPaths provides additional paths not yet in pathToID (used by Add).
func (rm *resolveMaps) rebuildBasenameToPath(extraPaths []string) {
	paths := append(slices.Collect(maps.Keys(rm.pathToID)), extraPaths...)
	rm.basenameToPath = uniqueBasenamePaths(paths, rm.basenameCounts, basenameKey)
}

// rebuildAssetBasenameToPath rebuilds assetBasenameToPath from assetPathToID (count==1 only).
func (rm *resolveMaps) rebuildAssetBasenameToPath() {
	rm.assetBasenameToPath = uniqueBasenamePaths(slices.Collect(maps.Keys(rm.assetPathToID)), rm.assetBasenameCounts, assetBasenameKey)
}

func uniqueBasenamePaths(paths []string, counts map[string]int, key func(string) string) map[string]string {
	unique := make(map[string]string)
	for _, path := range paths {
		path = NormalizePath(path)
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
func newResolveMaps(files, assetFiles []string) *resolveMaps {
	rm := &resolveMaps{
		pathSet:                 make(map[string]string),
		rootBasenameToPath:      make(map[string]string),
		pathToID:                make(map[string]int64),
		basenameCounts:          make(map[string]int),
		assetPathSet:            make(map[string]string),
		assetRootBasenameToPath: make(map[string]string),
		assetPathToID:           make(map[string]int64),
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
