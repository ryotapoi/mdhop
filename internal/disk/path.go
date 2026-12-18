package disk

import (
	"io/fs"
	"os"
	"path/filepath"
)

type Path struct {
	path string
}

func FromOS(path string) Path { return Path{path: path} }

func (p Path) String() string { return p.path }

func Clean(path Path) Path { return FromOS(filepath.Clean(path.path)) }

func Append(path Path, text string) Path { return FromOS(path.path + text) }

func Child(parent Path, name string) Path {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name || filepath.VolumeName(name) != "" {
		panic("expected one filesystem entry name")
	}
	if parent == (Path{}) || os.IsPathSeparator(parent.path[len(parent.path)-1]) {
		return Append(parent, name)
	}
	return Append(parent, string(os.PathSeparator)+name)
}

func Stat(path Path) (os.FileInfo, error) {
	return os.Stat(path.path)
}

func Lstat(path Path) (os.FileInfo, error) {
	return os.Lstat(path.path)
}

var ReadDir = func(path Path) ([]os.DirEntry, error) {
	return os.ReadDir(path.path)
}

func ReadFile(path Path) ([]byte, error) {
	return os.ReadFile(path.path)
}

func Readlink(path Path) (string, error) {
	return os.Readlink(path.path)
}

func EvalSymlinks(path Path) (Path, error) {
	resolved, err := filepath.EvalSymlinks(path.path)
	return FromOS(resolved), err
}

func WalkDir(root Path, visit func(Path, fs.DirEntry, error) error) error {
	return filepath.WalkDir(root.path, func(path string, entry fs.DirEntry, err error) error {
		return visit(FromOS(path), entry, err)
	})
}

func Walk(root Path, visit func(Path, fs.FileInfo, error) error) error {
	return filepath.Walk(root.path, func(path string, info fs.FileInfo, err error) error {
		return visit(FromOS(path), info, err)
	})
}

func Dir(path Path) Path {
	return FromOS(filepath.Dir(path.path))
}

func Base(path Path) string {
	return filepath.Base(path.path)
}

func Join(parent Path, names ...string) Path {
	return FromOS(filepath.Join(append([]string{parent.path}, names...)...))
}

func Rel(base, path Path) (string, error) {
	return filepath.Rel(base.path, path.path)
}

func Abs(path Path) (Path, error) {
	absolute, err := filepath.Abs(path.path)
	return FromOS(absolute), err
}
