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

func (entry Entry) Remove() error { return os.Remove(string(entry.path)) }

func (entry Entry) RemoveEmptyDir() error { return platform.RemoveEmptyDir(string(entry.path)) }

func (entry Entry) RenameNoReplace(to Entry) error {
	if err := platform.RenameNoReplace(string(entry.path), string(to.path)); err != nil {
		return &os.LinkError{Op: "rename", Old: string(entry.path), New: string(to.path), Err: err}
	}
	return nil
}

func (entry Entry) Rename(to Entry) error { return os.Rename(string(entry.path), string(to.path)) }

func (entry Entry) Mkdir() error { return os.Mkdir(string(entry.path), 0o755) }

func (entry Entry) RemoveLegacyIndex() error { return os.RemoveAll(string(entry.path)) }

func OpenExistingForWrite(path disk.Path) (*Writer, error) {
	return wrapWriter(os.OpenFile(string(path), os.O_WRONLY, 0))
}

func CreateTemporaryReplacement(path disk.Path) (*Writer, error) {
	return wrapWriter(os.CreateTemp(string(disk.Dir(path)), ".mdhop-set-*"))
}

func CreateConfig(path disk.Path, mode os.FileMode) (*Writer, error) {
	return wrapWriter(os.OpenFile(string(path), os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode))
}

func RewriteNote(path disk.Path, data []byte, mode os.FileMode) error {
	if err := os.WriteFile(string(path), data, mode); err != nil {
		return err
	}
	return os.Chmod(string(path), mode)
}

func RestoreNoteTimes(path disk.Path, atime, mtime time.Time) error {
	return os.Chtimes(string(path), atime, mtime)
}
