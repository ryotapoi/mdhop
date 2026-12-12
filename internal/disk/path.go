package disk

import (
	"io/fs"
	"os"
	"path/filepath"
)

type Path string

func UncleanPath(path string) Path { return Path(path) }

func Clean(path Path) Path { return Path(filepath.Clean(string(path))) }

func Append(path Path, text string) Path { return path + Path(text) }

func Child(parent Path, name string) Path {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name || filepath.VolumeName(name) != "" {
		panic("expected one filesystem entry name")
	}
	if parent == "" || os.IsPathSeparator(parent[len(parent)-1]) {
		return Append(parent, name)
	}
	return Append(parent, string(os.PathSeparator)+name)
}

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
