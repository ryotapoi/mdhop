package core

import (
	"errors"
	"maps"
	"path/filepath"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/resolution"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type resolveMaps struct {
	mode          linkmodel.WikilinkMode
	spellings     map[vaultpath.Path]string
	builder       *resolution.Builder
	sealed        *resolution.Maps
	pathToID      map[vaultpath.Path]int64
	assetPathToID map[vaultpath.Path]int64
}

func (rm *resolveMaps) paths() *resolution.Maps {
	if rm.sealed == nil {
		rm.sealed = rm.builder.Seal()
	}
	return rm.sealed
}

func (rm *resolveMaps) snapshotPathLookups() *resolveMaps {
	return &resolveMaps{sealed: rm.paths(), mode: rm.mode}
}

func (rm *resolveMaps) lookupLinkPath(destination linkPath) (vaultpath.Path, linkmodel.NodeType, bool) {
	return foundPath(rm.paths().LookupDestination(destination))
}

func (rm *resolveMaps) lookupPath(path vaultpath.Path) (vaultpath.Path, linkmodel.NodeType, bool) {
	return foundPath(rm.paths().LookupPath(path))
}

func (rm *resolveMaps) lookupBasename(source vaultpath.Path, target string) (vaultpath.Path, linkmodel.NodeType, bool) {
	result, err := rm.paths().LookupBasename(source, target)
	if err != nil {
		return vaultpath.Path{}, "", false
	}
	return foundPath(result)
}

func foundPath(result resolution.Result) (vaultpath.Path, linkmodel.NodeType, bool) {
	found := result.Path != (vaultpath.Path{})
	if !found {
		return vaultpath.Path{}, "", false
	}
	return result.Path, result.Type, true
}

func (rm *resolveMaps) addNote(path vaultpath.Path) {
	rm.builder.AddNote(path, rm.spellings[path])
	rm.sealed = nil
}

func (rm *resolveMaps) addAsset(path vaultpath.Path) {
	rm.builder.AddAsset(path, rm.spellings[path])
	rm.sealed = nil
}

func (rm *resolveMaps) removeNote(path vaultpath.Path) {
	rm.builder.RemoveNote(path)
	delete(rm.pathToID, path)
	delete(rm.spellings, path)
	rm.sealed = nil
}

func (rm *resolveMaps) removeAsset(path vaultpath.Path) {
	rm.builder.RemoveAsset(path)
	delete(rm.assetPathToID, path)
	delete(rm.spellings, path)
	rm.sealed = nil
}

func (rm *resolveMaps) registerNote(path vaultpath.Path, id int64)  { rm.pathToID[path] = id }
func (rm *resolveMaps) registerAsset(path vaultpath.Path, id int64) { rm.assetPathToID[path] = id }

func newResolveMaps(notes, assets []vaultpath.Path) *resolveMaps {
	return resolveMapsForMode(notes, assets, linkmodel.WikilinkStrict, nil)
}

func resolveMapsForMode(notes, assets []vaultpath.Path, mode linkmodel.WikilinkMode, spellings map[vaultpath.Path]string) *resolveMaps {
	rm := &resolveMaps{
		mode:          mode,
		builder:       resolution.NewBuilder(mode),
		pathToID:      make(map[vaultpath.Path]int64),
		assetPathToID: make(map[vaultpath.Path]int64),
	}
	if mode.UsesNearestBasename() {
		rm.spellings = maps.Clone(spellings)
		if rm.spellings == nil {
			rm.spellings = make(map[vaultpath.Path]string)
		}
	}
	for _, path := range notes {
		rm.addNote(path)
	}
	for _, path := range assets {
		rm.addAsset(path)
	}
	return rm
}

func (rm *resolveMaps) setPathSpelling(path vaultpath.Path, spelling string) {
	if !rm.mode.UsesNearestBasename() {
		return
	}
	spelling = filepath.ToSlash(spelling)
	if spelling == path.String() {
		delete(rm.spellings, path)
	} else {
		rm.spellings[path] = spelling
	}
	rm.builder.SetSpelling(path, spelling)
	rm.sealed = nil
}

func (rm *resolveMaps) originalPath(path vaultpath.Path) string {
	if spelling := rm.spellings[path]; spelling != "" {
		return spelling
	}
	return path.String()
}

func isAmbiguousBasenameLink(target string, rm *resolveMaps) bool {
	_, err := rm.paths().LookupBasename(vaultpath.Path{}, target)
	return errors.Is(err, ErrAmbiguousLink)
}
