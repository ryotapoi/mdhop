package core

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/mutation"
)

func (note movedFileRewrite) reusesDestinationContent() bool {
	return note.rewriteTarget != nil && len(note.outRewrites) == 0
}

func prepareMovedRewriteTargets(db indexdb.Querier, linkKeys []string, dm *dirMoveMaps, moves []moveInfo, diskOnlyFiles []diskOnlyMove, notes []movedFileRewrite, needDiskMove bool) error {
	if !dm.rm.mode.UsesNearestBasename() || !needDiskMove {
		return nil
	}
	var projection *moveEntryProjection
	for i := range notes {
		note := &notes[i]
		if len(note.outRewrites) == 0 {
			continue
		}
		entry, err := disk.Lstat(note.move.fromDisk)
		if err != nil {
			return err
		}
		if entry.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if projection == nil {
			projection, err = projectMovedEntries(moves, diskOnlyFiles)
			if err != nil {
				return err
			}
		}
		path, err := projection.referent(note.move.toDisk)
		if err != nil {
			return fmt.Errorf("cannot plan link rewrites at %s: %w", note.move.to, err)
		}
		info, err := disk.Stat(path)
		if err != nil {
			return err
		}
		note.rewriteTarget = info
		if os.SameFile(note.info, info) {
			continue
		}
		content, info, err := mutation.ReadRewriteFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(content, note.content) {
			qualified, ok := vaultQualifiedMoveContent(plannedMovedContent(note), dm.rm)
			if !ok || !bytes.Equal(content, *qualified.content) {
				return fmt.Errorf("existing content at %s does not preserve the planned link rewrites", note.move.to)
			}
		}
		targets, err := existingRewriteTargets(db, note.move.nodeID)
		if err != nil {
			return err
		}
		destination := sharedIndexedRewrite{
			indexedFile:            indexedFile{id: note.move.nodeID, path: note.move.to},
			indexedRewriteSnapshot: indexedRewriteSnapshot{content: content},
		}
		if err := validateSharedMoveRewrite(linkKeys, dm, note.move.from, destination, note.original, targets); err != nil {
			return err
		}
		note.rewriteTarget = info
		note.content = content
		note.outRewrites = nil
		note.markdownOverlaps = nil
	}
	return nil
}

func validateReusedMovedContent(notes []movedFileRewrite, rewrites []mutation.Rewrite) error {
	for _, note := range notes {
		if !note.reusesDestinationContent() {
			continue
		}
		for _, rewrite := range rewrites {
			if os.SameFile(note.rewriteTarget, rewrite.Info) && !bytes.Equal(note.content, rewrite.Content) {
				return fmt.Errorf("conflicting link rewrites at %s and %s", note.move.to, rewrite.Path)
			}
		}
	}
	return nil
}

type moveEntryProjection struct {
	entries  map[disk.Path]disk.Path
	children map[disk.Path]map[string][]disk.Path
}

func projectMovedEntries(moves []moveInfo, diskOnlyFiles []diskOnlyMove) (*moveEntryProjection, error) {
	projection := &moveEntryProjection{
		entries:  make(map[disk.Path]disk.Path, 2*(len(moves)+len(diskOnlyFiles))),
		children: make(map[disk.Path]map[string][]disk.Path),
	}
	add := func(from, to disk.Path) error {
		fromAbs, err := disk.Abs(from)
		if err != nil {
			return err
		}
		fromParent, err := physicalMoveParent(disk.Dir(fromAbs))
		if err != nil {
			return err
		}
		fromEntry, err := diskChildSpelling(fromParent, disk.Base(fromAbs))
		if err != nil {
			return err
		}
		toAbs, err := disk.Abs(to)
		if err != nil {
			return err
		}
		toParent, err := physicalMoveParent(disk.Dir(toAbs))
		if err != nil {
			return err
		}
		toEntry := disk.Join(toParent, disk.Base(toAbs))
		projection.entries[fromEntry] = ""
		projection.entries[toEntry] = fromEntry
		sourceParent := disk.Dir(fromEntry)
		for path := toEntry; disk.Dir(path) != path; path = disk.Dir(path) {
			parent, name := disk.Dir(path), disk.Base(path)
			children := projection.children[parent]
			if children == nil {
				children = make(map[string][]disk.Path)
				projection.children[parent] = children
			}
			if !slices.Contains(children[name], sourceParent) {
				children[name] = append(children[name], sourceParent)
			}
			sourceParent = disk.Dir(sourceParent)
		}
		return nil
	}
	for _, move := range moves {
		if err := add(move.fromDisk, move.toDisk); err != nil {
			return nil, err
		}
	}
	for _, move := range diskOnlyFiles {
		if err := add(move.fromDisk, move.toDisk); err != nil {
			return nil, err
		}
	}
	return projection, nil
}

func physicalMoveParent(path disk.Path) (disk.Path, error) {
	resolved, err := disk.EvalSymlinks(path)
	if err == nil {
		return diskSpelling(resolved)
	}
	if !os.IsNotExist(err) || disk.Dir(path) == path {
		return "", err
	}
	parent, err := physicalMoveParent(disk.Dir(path))
	if err != nil {
		return "", err
	}
	return disk.Join(parent, disk.Base(path)), nil
}

func (p *moveEntryProjection) referent(path disk.Path) (disk.Path, error) {
	absolute, err := disk.Abs(path)
	if err != nil {
		return "", err
	}
	follows := 0
	_, backing, err := p.resolve(absolute, &follows)
	if err == nil && backing == "" {
		return "", fmt.Errorf("%s resolves to a directory created by the move", path)
	}
	return backing, err
}

// resolve returns the future entry and the current path from which to read it.
// A directory created by the move has no current backing path.
func (p *moveEntryProjection) resolve(path disk.Path, follows *int) (entry, backing disk.Path, err error) {
	raw := strings.TrimRight(filepath.ToSlash(string(path)), "/")
	if raw == filepath.ToSlash(filepath.VolumeName(string(path))) {
		return path, path, nil
	}
	boundary := strings.LastIndexByte(raw, '/') + 1
	parent, parentBacking, err := p.resolve(diskPathFromOS(raw[:boundary]), follows)
	if err != nil {
		return "", "", err
	}
	if parentBacking != "" {
		info, err := disk.Stat(parentBacking)
		if err != nil {
			return "", "", err
		}
		if !info.IsDir() {
			return "", "", &os.PathError{Op: "resolve", Path: string(path), Err: disk.ErrNotDirectory}
		}
	}
	name := raw[boundary:]
	switch name {
	case ".":
		return parent, parentBacking, nil
	case "..":
		ancestor := disk.Dir(parent)
		// The parent was reached through the future tree. Its physical parent
		// exists on disk or is another directory created by the same move.
		if _, err := disk.Lstat(ancestor); os.IsNotExist(err) && p.children[ancestor] != nil {
			return ancestor, "", nil
		} else if err != nil {
			return "", "", err
		}
		return ancestor, ancestor, nil
	}
	entry, err = p.childPath(parent, name)
	if err != nil {
		return "", "", err
	}
	backing = entry
	if from, moving := p.entries[entry]; moving {
		if from == "" {
			return "", "", fmt.Errorf("%s is being moved away", entry)
		}
		backing = from
	}
	info, err := disk.Lstat(backing)
	if os.IsNotExist(err) && p.children[entry] != nil {
		return entry, "", nil
	}
	if err != nil {
		return "", "", err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return entry, backing, nil
	}
	*follows = *follows + 1
	if *follows > 255 {
		return "", "", fmt.Errorf("too many symlinks resolving %s", path)
	}
	target, err := disk.Readlink(backing)
	if err != nil {
		return "", "", err
	}
	if !filepath.IsAbs(target) {
		target = string(parent) + string(os.PathSeparator) + target
	}
	return p.resolve(diskPathFromOS(target), follows)
}

func (p *moveEntryProjection) childPath(parent disk.Path, name string) (disk.Path, error) {
	actual, err := diskChildSpelling(parent, name)
	if err == nil || !os.IsNotExist(err) {
		return actual, err
	}
	path := disk.Join(parent, name)
	children := p.children[parent]
	if _, known := children[name]; known {
		return path, nil
	}
	for candidate, sourceParents := range children {
		for _, source := range sourceParents {
			expected, err := diskChildSpelling(source, candidate)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return "", err
			}
			actual, err := diskChildSpelling(source, name)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return "", err
			}
			if actual == expected {
				return disk.Join(parent, candidate), nil
			}
		}
		same, err := disk.MissingNamesMatch(parent, name, candidate)
		if err != nil {
			return "", err
		}
		if same {
			return disk.Join(parent, candidate), nil
		}
	}
	return path, nil
}
