package indexfs

import (
	"os"
	"path/filepath"

	"github.com/ryotapoi/mdhop/internal/disk"
)

const TempSuffix = ".tmp-"

type Path struct {
	path disk.Path
}

func FromLocation(path disk.Path) Path { return Path{path: path} }

func (p Path) Disk() disk.Path { return p.path }

func (p Path) String() string { return p.path.String() }

func (p Path) Parent() Path {
	if p.path == (disk.Path{}) {
		return p
	}
	return Path{path: disk.Dir(p.path)}
}

func (p Path) Child(name string) Path {
	if p.path == (disk.Path{}) {
		return p
	}
	return Path{path: disk.Child(p.path, name)}
}

func (p Path) WithSuffix(suffix string) Path {
	return p.Parent().Child(disk.Base(p.path) + suffix)
}

func OpenFile(path Path, flags int, mode os.FileMode) (*os.File, error) {
	return os.OpenFile(path.String(), flags, mode)
}

func WriteFile(path Path, data []byte, mode os.FileMode) error {
	return os.WriteFile(path.String(), data, mode)
}

func MkdirAll(path Path, mode os.FileMode) error {
	return os.MkdirAll(path.String(), mode)
}

func MkdirTemp(dir Path, pattern string) (Path, error) {
	if dir.path == (disk.Path{}) {
		return Path{}, os.ErrInvalid
	}
	path, err := os.MkdirTemp(dir.String(), pattern)
	if err != nil {
		return Path{}, err
	}
	return dir.Child(filepath.Base(path)), nil
}

func CreateTemp(dir Path, pattern string) (*os.File, Path, error) {
	if dir.path == (disk.Path{}) {
		return nil, Path{}, os.ErrInvalid
	}
	file, err := os.CreateTemp(dir.String(), pattern)
	if err != nil {
		return nil, Path{}, err
	}
	return file, dir.Child(filepath.Base(file.Name())), nil
}

func Remove(path Path) error { return os.Remove(path.String()) }

func RemoveAll(path Path) error { return os.RemoveAll(path.String()) }

func Rename(from, to Path) error { return os.Rename(from.String(), to.String()) }

func (p Path) CanonicalDirectory() (Path, error) {
	if p.path == (disk.Path{}) {
		return Path{}, os.ErrInvalid
	}
	path, err := disk.Abs(p.path)
	if err != nil {
		return Path{}, err
	}
	path, err = disk.EvalSymlinks(path)
	return Path{path: path}, err
}
