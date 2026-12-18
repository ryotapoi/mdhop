package vaultfs

import (
	"os"
	"time"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/disk/platform"
)

type Entry struct {
	path disk.Path
}

func At(path disk.Path) Entry { return Entry{path: path} }

func (entry Entry) Remove() error { return os.Remove(entry.path.String()) }

func (entry Entry) RemoveEmptyDir() error { return platform.RemoveEmptyDir(entry.path.String()) }

func (entry Entry) RenameNoReplace(to Entry) error {
	if err := platform.RenameNoReplace(entry.path.String(), to.path.String()); err != nil {
		return &os.LinkError{Op: "rename", Old: entry.path.String(), New: to.path.String(), Err: err}
	}
	return nil
}

func (entry Entry) Rename(to Entry) error { return os.Rename(entry.path.String(), to.path.String()) }

func (entry Entry) Mkdir() error { return os.Mkdir(entry.path.String(), 0o755) }

func (entry Entry) RemoveLegacyIndex() error { return os.RemoveAll(entry.path.String()) }

func OpenExistingForWrite(path disk.Path) (*Writer, error) {
	return wrapWriter(os.OpenFile(path.String(), os.O_WRONLY, 0))
}

func CreateTemporaryReplacement(path disk.Path) (*Writer, error) {
	return wrapWriter(os.CreateTemp(disk.Dir(path).String(), ".mdhop-set-*"))
}

func CreateConfig(path disk.Path, mode os.FileMode) (*Writer, error) {
	return wrapWriter(os.OpenFile(path.String(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode))
}

func RewriteNote(path disk.Path, data []byte, mode os.FileMode) error {
	if err := os.WriteFile(path.String(), data, mode); err != nil {
		return err
	}
	return os.Chmod(path.String(), mode)
}

func RestoreNoteTimes(path disk.Path, atime, mtime time.Time) error {
	return os.Chtimes(path.String(), atime, mtime)
}
