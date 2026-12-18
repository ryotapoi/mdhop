package core

import (
	"errors"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
)

type vaultEntryKind uint8

const (
	regularEntry vaultEntryKind = iota
	directoryEntry
	symlinkEntry
	specialEntry
)

func classifyVaultEntry(mode os.FileMode) vaultEntryKind {
	switch {
	case mode.IsRegular():
		return regularEntry
	case mode&os.ModeSymlink != 0:
		return symlinkEntry
	case mode.IsDir():
		return directoryEntry
	default:
		return specialEntry
	}
}

type symlinkTargetState uint8

const (
	noTargetFailure symlinkTargetState = iota
	targetMissing
	targetLoop
	targetPermissionDenied
	targetStatFailed
)

func classifySymlinkTargetError(err error) symlinkTargetState {
	switch {
	case err == nil:
		return noTargetFailure
	case errors.Is(err, os.ErrNotExist), errors.Is(err, disk.ErrNotDirectory):
		return targetMissing
	case errors.Is(err, disk.ErrSymlinkLoop):
		return targetLoop
	case errors.Is(err, os.ErrPermission):
		return targetPermissionDenied
	default:
		return targetStatFailed
	}
}

func inspectSymlinkTarget(path disk.Path, mode os.FileMode) symlinkTargetState {
	if classifyVaultEntry(mode) != symlinkEntry {
		return noTargetFailure
	}
	_, err := disk.Stat(path)
	return classifySymlinkTargetError(err)
}
