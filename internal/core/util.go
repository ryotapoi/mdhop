package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

// IsDirectory resolves a vault-relative path to its disk spelling before Stat.
// Missing paths are not directories, allowing already completed file moves.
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
	return &vaultDiskPathResolver{vaultPath: diskPathFromOS(vaultPath), readDir: disk.ReadDir}
}

// The cache is scoped to one read-only operation or one mutation plan.
// Each lookup checks the followed directory identity and metadata.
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
	cached, ok := r.directories[string(directory)]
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
	r.directories[string(directory)] = cached
	return cached, nil
}

// existingPath resolves an existing directory entry. Callers that read its
// target use Stat or ReadFile, so a dangling terminal symlink retains its spelling.
func (r *vaultDiskPathResolver) existingPath(rel vaultpath.Path) (disk.Path, error) {
	path, _, err := r.existingPathInfo(rel)
	return path, err
}

func (r *vaultDiskPathResolver) existingPathInfo(rel vaultpath.Path) (disk.Path, os.FileInfo, error) {
	path, err := r.resolvePath(rel, "", false)
	if err != nil {
		return "", nil, err
	}
	info, err := disk.Lstat(path)
	if err != nil {
		return "", nil, err
	}
	return path, info, nil
}

// movePath preserves directory-entry spelling and appends missing destination
// components. A terminal symlink is an entry to rename, rather than its target.
func (r *vaultDiskPathResolver) movePath(name string) (disk.Path, error) {
	return r.resolvePath(vaultpath.Normalize(name), name, true)
}

// resolvePath follows only the requested components. ReadDir follows ancestor
// symlinks using normal filesystem semantics, including targets outside the vault.
func (r *vaultDiskPathResolver) resolvePath(rel vaultpath.Path, requestedName string, allowMissing bool) (disk.Path, error) {
	normalized := rel.String()
	if pathEscapesVault(normalized) {
		return "", fmt.Errorf("path escapes vault: %s", normalized)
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
			return "", err
		}
		var name string
		switch len(entries) {
		case 0:
			// Preserve casing aliases already supported by the host filesystem.
			if actual, err := diskChildSpellingWith(current, component, r.directoryEntries); err == nil {
				name = disk.Base(actual)
			} else if !os.IsNotExist(err) {
				return "", err
			} else if allowMissing {
				return disk.Join(current, requested[i:]...), nil
			} else {
				return "", err
			}
		case 1:
			name = entries[0].Name()
		default:
			return "", &normalizedDiskPathCollision{parent: current, entries: entries}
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
	return diagnostic.Errorf("ambiguous normalized disk path: %s (disk entries: %+q and %+q)", vaultpath.NFC(string(first)), first, second)
}

// writablePath preserves disk spelling and checks the logical vault boundary.
func (r *vaultDiskPathResolver) writablePath(rel vaultpath.Path) (disk.Path, error) {
	path, err := r.existingPath(rel)
	if err != nil {
		return "", err
	}
	if err := validateVaultWritePath(r.vaultPath, path); err != nil {
		return "", err
	}
	return path, nil
}

// validateVaultWritePath checks the logical vault boundary and lets ordinary
// filesystem operations follow symlinks. Dangling ancestors remain errors.
func validateVaultWritePath(vaultPath, path disk.Path) error {
	root, err := disk.Abs(vaultPath)
	if err != nil {
		return err
	}
	target, err := disk.Abs(path)
	if err != nil {
		return err
	}
	rel, err := disk.Rel(root, target)
	if err != nil {
		return err
	}
	if pathEscapesVault(filepath.ToSlash(rel)) {
		return fmt.Errorf("write path escapes vault: %s", path)
	}
	ancestor := path
	for {
		_, err := disk.Lstat(ancestor)
		if err == nil {
			_, err = disk.EvalSymlinks(ancestor)
			return err
		}
		if !os.IsNotExist(err) {
			return err
		}
		parent := disk.Dir(ancestor)
		if parent == ancestor {
			return err
		}
		ancestor = parent
	}
}

// countLines returns the number of lines in content, counting the whole file
// (frontmatter included). An empty file is 0 lines; a non-empty final line
// without a trailing newline still counts as a line.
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

func isRootFile(path string) bool {
	return !strings.Contains(path, "/")
}

func hasRootInPathSet[K comparable](bk K, pathSet map[K]vaultpath.Path) bool {
	p, ok := pathSet[bk]
	return ok && isRootFile(p.String())
}

// resolveToVaultRelative resolves a relative or absolute path link target
// to a vault-relative path. For basename links, the target is returned as-is.
func resolveToVaultRelative(sourcePath string, lo linkOccur) vaultpath.Path {
	target := lo.target
	if lo.isRelative {
		return vaultpath.Normalize(filepath.Join(filepath.Dir(sourcePath), target))
	}
	if strings.HasPrefix(target, "/") {
		return vaultpath.Normalize(strings.TrimPrefix(target, "/"))
	}
	return vaultpath.Normalize(target)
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
