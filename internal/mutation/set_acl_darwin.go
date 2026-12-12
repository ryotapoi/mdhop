package mutation

import (
	"errors"
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
)

func removeSetTempAfterPermissionError(temp *writer, expected os.FileInfo, closed bool, removeErr error) error {
	if closed {
		reopened, err := reopenNoteReplacement(temp.Name())
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return errors.Join(removeErr, err)
		}
		defer reopened.Close()
		temp = reopened
	}
	path := temp.Name()
	info, err := temp.Stat()
	if err != nil || !os.SameFile(expected, info) {
		return errors.Join(removeErr, &ForwardRewriteConflict{Path: path, cause: err})
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		if err := temp.Chmod(perm & 0o700); err != nil {
			return errors.Join(removeErr, err)
		}
	}
	if err := temp.ClearACL(); err != nil {
		return errors.Join(removeErr, fmt.Errorf("clear access control list on unpublished temporary file: %w", err))
	}
	return unlinkSetTemp(disk.UncleanPath(path), expected)
}
