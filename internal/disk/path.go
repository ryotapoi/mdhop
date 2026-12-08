package disk

import (
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

type Path string

func Stat(path Path) (os.FileInfo, error) {
	return os.Stat(string(path))
}

func Lstat(path Path) (os.FileInfo, error) {
	return os.Lstat(string(path))
}

var ReadDir = func(path Path) ([]os.DirEntry, error) {
	return os.ReadDir(string(path))
}

func ReadFile(path Path) ([]byte, error) {
	return os.ReadFile(string(path))
}

func Open(path Path) (*os.File, error) {
	return os.Open(string(path))
}

func OpenFile(path Path, flag int, mode os.FileMode) (*os.File, error) {
	return os.OpenFile(string(path), flag, mode)
}

func WriteFile(path Path, data []byte, mode os.FileMode) error {
	return os.WriteFile(string(path), data, mode)
}

func Chmod(path Path, mode os.FileMode) error {
	return os.Chmod(string(path), mode)
}

func Mkdir(path Path, mode os.FileMode) error {
	return os.Mkdir(string(path), mode)
}

func MkdirAll(path Path, mode os.FileMode) error {
	return os.MkdirAll(string(path), mode)
}

func MkdirTemp(dir Path, pattern string) (Path, error) {
	path, err := os.MkdirTemp(string(dir), pattern)
	return Path(path), err
}

func CreateTemp(dir Path, pattern string) (*os.File, error) {
	return os.CreateTemp(string(dir), pattern)
}

func Remove(path Path) error {
	return os.Remove(string(path))
}

func RemoveAll(path Path) error {
	return os.RemoveAll(string(path))
}

func Rename(from, to Path) error {
	return os.Rename(string(from), string(to))
}

// RenameNoReplace renames an entry only if its destination does not exist.
func RenameNoReplace(from, to Path) error {
	if err := renameNoReplace(string(from), string(to)); err != nil {
		return &os.LinkError{Op: "rename", Old: string(from), New: string(to), Err: err}
	}
	return nil
}

func Readlink(path Path) (string, error) {
	return os.Readlink(string(path))
}

func EvalSymlinks(path Path) (Path, error) {
	resolved, err := filepath.EvalSymlinks(string(path))
	return Path(resolved), err
}

func WalkDir(root Path, visit func(Path, fs.DirEntry, error) error) error {
	return filepath.WalkDir(string(root), func(path string, entry fs.DirEntry, err error) error {
		return visit(Path(path), entry, err)
	})
}

func Walk(root Path, visit func(Path, fs.FileInfo, error) error) error {
	return filepath.Walk(string(root), func(path string, info fs.FileInfo, err error) error {
		return visit(Path(path), info, err)
	})
}

func Dir(path Path) Path {
	return Path(filepath.Dir(string(path)))
}

func Base(path Path) string {
	return filepath.Base(string(path))
}

func Join(parent Path, names ...string) Path {
	return Path(filepath.Join(append([]string{string(parent)}, names...)...))
}

func Rel(base, path Path) (string, error) {
	return filepath.Rel(string(base), string(path))
}

func Abs(path Path) (Path, error) {
	absolute, err := filepath.Abs(string(path))
	return Path(absolute), err
}

func Chtimes(path Path, atime, mtime time.Time) error {
	return os.Chtimes(string(path), atime, mtime)
}
