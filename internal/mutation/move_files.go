package mutation

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

var ErrAlreadyExistsOnDisk = errors.New("destination already exists on disk")

type Rename struct {
	From, To         vaultpath.Path
	FromDisk, ToDisk disk.Path
}

type MoveDestinations struct {
	vault       disk.Path
	created     map[moveEntryKey][]moveCreatedEntry
	directories []disk.Path
}

type MoveParentRoute struct {
	identity MoveParentIdentity
	symlinks []moveEntryKey
}

type moveEntryKey struct {
	parent MoveParentIdentity
	name   string
}

type moveCreatedEntry struct {
	path     disk.Path
	symlinks []moveEntryKey
}

func (destinations *MoveDestinations) ParentRoute(parent disk.Path) (MoveParentRoute, error) {
	var route, ancestor MoveParentRoute
	var err error
	if parent != destinations.vault {
		ancestor, err = destinations.ParentRoute(disk.Dir(parent))
		if err != nil {
			return MoveParentRoute{}, err
		}
		route.symlinks = ancestor.symlinks
	}
	info, err := disk.Lstat(parent)
	if err != nil {
		return MoveParentRoute{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if parent != destinations.vault {
			route.symlinks = append(route.symlinks, moveEntryKey{parent: ancestor.identity, name: disk.Base(parent)})
		}
		info, err = disk.Stat(parent)
		if err != nil {
			return MoveParentRoute{}, err
		}
	}
	route.identity, err = IdentifyMoveParent(parent, info)
	if err != nil {
		return MoveParentRoute{}, err
	}
	return route, nil
}

func (destinations *MoveDestinations) PreviousEntry(path disk.Path, route MoveParentRoute) disk.Path {
	key := moveEntryKey{parent: route.identity, name: vaultpath.NFC(disk.Base(path))}
	for _, entry := range destinations.created[key] {
		if moveRoutesShareNormalizedEntry(route.symlinks, entry.symlinks) {
			return entry.path
		}
	}
	return disk.Path{}
}

func moveRoutesShareNormalizedEntry(first, second []moveEntryKey) bool {
	return !hasDistinctMoveSymlink(first, second) || !hasDistinctMoveSymlink(second, first)
}

func hasDistinctMoveSymlink(route, other []moveEntryKey) bool {
	for _, symlink := range route {
		if !slices.Contains(other, symlink) {
			return true
		}
	}
	return false
}

func (destinations *MoveDestinations) RecordEntry(path disk.Path, route MoveParentRoute) {
	key := moveEntryKey{parent: route.identity, name: vaultpath.NFC(disk.Base(path))}
	destinations.created[key] = append(destinations.created[key], moveCreatedEntry{path: path, symlinks: route.symlinks})
}

func (destinations *MoveDestinations) rename(rename Rename) error {
	if err := destinations.createParents(disk.Dir(rename.ToDisk)); err != nil {
		return err
	}
	route, err := destinations.ParentRoute(disk.Dir(rename.ToDisk))
	if err != nil {
		return err
	}
	if destinations.PreviousEntry(rename.ToDisk, route) != (disk.Path{}) {
		return fmt.Errorf("%w: %s", ErrAlreadyExistsOnDisk, rename.To)
	}
	if err := CheckMoveDestinationFree(rename.ToDisk, rename.To.String()); err != nil {
		return err
	}
	if err := renameMoveEntry(rename.FromDisk, rename.ToDisk, rename.To); err != nil {
		return err
	}
	destinations.RecordEntry(rename.ToDisk, route)
	return nil
}

func renameMoveEntry(from, to disk.Path, destination vaultpath.Path) error {
	err := TestHooks.Rename(from, to)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%w: %s", ErrAlreadyExistsOnDisk, destination)
	}
	return err
}

func (destinations *MoveDestinations) createParents(path disk.Path) error {
	info, err := disk.Stat(path)
	if err == nil && info.IsDir() {
		return nil
	}
	if os.IsNotExist(err) {
		if err := destinations.createParents(disk.Dir(path)); err != nil {
			return err
		}
	}
	route, err := destinations.ParentRoute(disk.Dir(path))
	if err != nil {
		return err
	}
	if previous := destinations.PreviousEntry(path, route); previous != (disk.Path{}) && previous != path {
		return diagnostic.Errorf("ambiguous normalized disk path: %s (disk entries: %+q and %+q)", vaultpath.NFC(previous.String()), previous.String(), path.String())
	}
	if err := createMoveDirectory(path); err != nil {
		if os.IsExist(err) {
			if info, statErr := disk.Stat(path); statErr == nil && info.IsDir() {
				return nil
			}
		}
		return err
	}
	destinations.RecordEntry(path, route)
	destinations.directories = append(destinations.directories, path)
	return nil
}

func rollbackDisk(vaultPath disk.Path, renames []Rename, backups []RewriteBackup, createdDirs []disk.Path) []RollbackFailure {
	var failures []RollbackFailure
	var protectedFiles map[disk.Path]os.FileInfo
	for i := len(renames) - 1; i >= 0; i-- {
		r := renames[i]
		checkErr := CheckMoveDestinationFree(r.FromDisk, r.From.String())
		err := checkErr
		if err == nil {
			err = renameMoveEntry(r.ToDisk, r.FromDisk, r.From)
		}
		if checkErr != nil || errors.Is(err, ErrAlreadyExistsOnDisk) {
			if protectedFiles == nil {
				protectedFiles = make(map[disk.Path]os.FileInfo)
			}
			for _, path := range []disk.Path{r.FromDisk, r.ToDisk} {
				protectedFiles[path], _ = disk.Stat(path)
			}
		}
		if err != nil {
			failures = append(failures, RollbackFailure{Action: "move back", Path: r.To.String() + " -> " + r.From.String(), Err: err})
		}
	}
	if len(protectedFiles) > 0 {
		backups = slices.DeleteFunc(backups, func(backup RewriteBackup) bool {
			if _, protected := protectedFiles[backup.FullPath]; protected {
				return true
			}
			info, err := disk.Stat(backup.FullPath)
			if err != nil {
				return false
			}
			for _, protected := range protectedFiles {
				if protected != nil && os.SameFile(info, protected) {
					return true
				}
			}
			return false
		})
	}
	failures = append(failures, RestoreBackupFiles(vaultPath, backups)...)
	for i := len(createdDirs) - 1; i >= 0; i-- {
		if err := removeEntry(createdDirs[i]); err != nil && !os.IsNotExist(err) {
			failures = append(failures, RollbackFailure{Action: "remove created directory", Path: createdDirs[i].String(), Err: err})
		}
	}
	return failures
}
func CheckMoveDestinationFree(fullPath disk.Path, to string) error {
	_, err := disk.Lstat(fullPath)
	if err == nil {
		return fmt.Errorf("%w: %s", ErrAlreadyExistsOnDisk, to)
	}
	if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func NewMoveDestinations(vault disk.Path) *MoveDestinations {
	return &MoveDestinations{vault: disk.Join(vault, "."), created: make(map[moveEntryKey][]moveCreatedEntry)}
}
func (route MoveParentRoute) SharesNormalizedEntry(other MoveParentRoute) bool {
	return moveRoutesShareNormalizedEntry(route.symlinks, other.symlinks)
}

func (route MoveParentRoute) SameParent(other MoveParentRoute) bool {
	return route.identity == other.identity
}
