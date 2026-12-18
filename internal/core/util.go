package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/resolution"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func IsDirectory(vaultPath, rel string) (bool, error) {
	path, err := newVaultDiskPathResolver(vaultPath).existingPath(vaultpath.Normalize(rel))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	info, err := disk.Stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}

type vaultDiskPathResolver struct {
	vaultPath   disk.Path
	readDir     func(disk.Path) ([]os.DirEntry, error)
	directories map[string]diskDirectoryNames
}

type diskDirectoryNames struct {
	info    os.FileInfo
	entries *directoryEntries
	names   map[string][]os.DirEntry
}

func newVaultDiskPathResolver(vaultPath string) *vaultDiskPathResolver {
	return &vaultDiskPathResolver{vaultPath: disk.FromOS(vaultPath), readDir: disk.ReadDir}
}

func newReadVaultDiskPathResolver(vaultPath string) *vaultDiskPathResolver {
	resolver := newVaultDiskPathResolver(vaultPath)
	resolver.directories = make(map[string]diskDirectoryNames)
	return resolver
}

func (r *vaultDiskPathResolver) componentEntries(directory disk.Path, component string) ([]os.DirEntry, error) {
	if r.directories != nil {
		cached, err := r.cachedDirectory(directory)
		return cached.names[component], err
	}
	entries, err := r.readDir(directory)
	if err != nil {
		return nil, err
	}
	var matches []os.DirEntry
	for _, entry := range entries {
		if vaultpath.NFC(entry.Name()) == component {
			matches = append(matches, entry)
		}
	}
	return matches, nil
}

func (r *vaultDiskPathResolver) directoryEntries(directory disk.Path) (*directoryEntries, error) {
	if r.directories == nil {
		return readSpellingDirectory(directory, r.readDir)
	}
	cached, err := r.cachedDirectory(directory)
	return cached.entries, err
}

func (r *vaultDiskPathResolver) cachedDirectory(directory disk.Path) (diskDirectoryNames, error) {
	info, err := disk.Stat(directory)
	if err != nil {
		return diskDirectoryNames{}, err
	}
	cached, ok := r.directories[directory.String()]
	if ok && os.SameFile(info, cached.info) && info.ModTime().Equal(cached.info.ModTime()) && info.Size() == cached.info.Size() && info.Mode() == cached.info.Mode() {
		return cached, nil
	}
	entries, err := readSpellingDirectory(directory, r.readDir)
	if err != nil {
		return diskDirectoryNames{}, err
	}
	names := make(map[string][]os.DirEntry, len(entries.entries))
	for _, entry := range entries.entries {
		key := vaultpath.NFC(entry.Name())
		names[key] = append(names[key], entry)
	}
	cached = diskDirectoryNames{info: info, entries: entries, names: names}
	r.directories[directory.String()] = cached
	return cached, nil
}

func (r *vaultDiskPathResolver) existingPath(rel vaultpath.Path) (disk.Path, error) {
	path, _, err := r.existingPathInfo(rel)
	return path, err
}

func (r *vaultDiskPathResolver) existingPathInfo(rel vaultpath.Path) (disk.Path, os.FileInfo, error) {
	path, err := r.resolvePath(rel, "", false)
	if err != nil {
		return disk.Path{}, nil, err
	}
	info, err := disk.Lstat(path)
	if err != nil {
		return disk.Path{}, nil, err
	}
	return path, info, nil
}

func (r *vaultDiskPathResolver) movePath(name string) (disk.Path, error) {
	return r.resolvePath(vaultpath.Normalize(name), name, true)
}

func (r *vaultDiskPathResolver) resolvePath(rel vaultpath.Path, requestedName string, allowMissing bool) (disk.Path, error) {
	normalized := rel.String()
	if _, err := resolution.VaultDestination(normalized); err != nil {
		return disk.Path{}, fmt.Errorf("path escapes vault: %s", normalized)
	}
	current := r.vaultPath
	if normalized == "." {
		return current, nil
	}
	components := strings.Split(normalized, "/")
	requested := strings.Split(filepath.ToSlash(filepath.Clean(requestedName)), "/")
	for i, component := range components {
		entries, err := r.componentEntries(current, component)
		if err != nil {
			return disk.Path{}, err
		}
		var name string
		switch len(entries) {
		case 0:
			if actual, err := diskChildSpellingWith(current, component, r.directoryEntries); err == nil {
				name = disk.Base(actual)
			} else if !os.IsNotExist(err) {
				return disk.Path{}, err
			} else if allowMissing {
				return disk.Join(current, requested[i:]...), nil
			} else {
				return disk.Path{}, err
			}
		case 1:
			name = entries[0].Name()
		default:
			return disk.Path{}, &normalizedDiskPathCollision{parent: current, entries: entries}
		}
		current = disk.Join(current, name)
	}
	return current, nil
}

type normalizedDiskPathCollision struct {
	parent  disk.Path
	entries []os.DirEntry
}

func (e *normalizedDiskPathCollision) Error() string { return e.DiagnosticError().Error() }

func (e *normalizedDiskPathCollision) DiagnosticError() error {
	return ambiguousNormalizedDiskPath(disk.Join(e.parent, e.entries[0].Name()), disk.Join(e.parent, e.entries[1].Name()))
}

func ambiguousNormalizedDiskPath(first, second disk.Path) error {
	return diagnostic.Errorf("ambiguous normalized disk path: %s (disk entries: %+q and %+q)", vaultpath.NFC(first.String()), first.String(), second.String())
}

func (r *vaultDiskPathResolver) writablePath(rel vaultpath.Path) (disk.Path, error) {
	path, err := r.existingPath(rel)
	if err != nil {
		return disk.Path{}, err
	}
	if err := mutation.ValidateVaultWritePath(r.vaultPath, path); err != nil {
		return disk.Path{}, err
	}
	return path, nil
}

func countLines(content string) int {
	if content == "" {
		return 0
	}
	n := strings.Count(content, "\n")
	if !strings.HasSuffix(content, "\n") {
		n++
	}
	return n
}

func isFieldActive(field string, fields []string) bool {
	if len(fields) == 0 {
		return true
	}
	for _, f := range fields {
		if f == field {
			return true
		}
	}
	return false
}
