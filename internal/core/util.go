package core

import (
	"database/sql/driver"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"golang.org/x/text/unicode/norm"
)

func normalizeTextNFC(s string) string {
	return norm.NFC.String(s)
}

func matchKey(s string) string {
	return normalizeTextNFC(strings.ToLower(normalizeTextNFC(s)))
}

type logicalPath struct {
	normalized string
}

func (p logicalPath) String() string {
	return p.normalized
}

func (p logicalPath) Value() (driver.Value, error) {
	return p.normalized, nil
}

func (p *logicalPath) Scan(src any) error {
	path, ok := src.(string)
	if !ok {
		return fmt.Errorf("invalid stored vault path: %T", src)
	}
	*p = logicalPathOf(path)
	return nil
}

func sortLogicalPaths(paths []logicalPath) {
	slices.SortFunc(paths, func(a, b logicalPath) int {
		return strings.Compare(a.normalized, b.normalized)
	})
}

func logicalPathOf(path string) logicalPath {
	return logicalPath{normalized: NormalizePath(path)}
}

// NormalizePath cleans a vault-relative path: forward slashes, no leading "./".
func NormalizePath(path string) string {
	clean := filepath.ToSlash(filepath.Clean(path))
	return normalizeTextNFC(strings.TrimPrefix(clean, "./"))
}

// IsDirectory resolves a vault-relative path to its disk spelling before Stat.
// Missing paths are not directories, allowing already completed file moves.
func IsDirectory(vaultPath, rel string) (bool, error) {
	path, err := newVaultDiskPathResolver(vaultPath).existingPath(logicalPathOf(rel))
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
	return &vaultDiskPathResolver{vaultPath: disk.Path(vaultPath), readDir: disk.ReadDir}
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
		if normalizeTextNFC(entry.Name()) == component {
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
		key := normalizeTextNFC(entry.Name())
		names[key] = append(names[key], entry)
	}
	cached = diskDirectoryNames{info: info, entries: entries, names: names}
	r.directories[string(directory)] = cached
	return cached, nil
}

// existingPath resolves an existing directory entry. Callers that read its
// target use Stat or ReadFile, so a dangling terminal symlink retains its spelling.
func (r *vaultDiskPathResolver) existingPath(rel logicalPath) (disk.Path, error) {
	path, _, err := r.existingPathInfo(rel)
	return path, err
}

func (r *vaultDiskPathResolver) existingPathInfo(rel logicalPath) (disk.Path, os.FileInfo, error) {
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
	return r.resolvePath(logicalPathOf(name), name, true)
}

// resolvePath follows only the requested components. ReadDir follows ancestor
// symlinks using normal filesystem semantics, including targets outside the vault.
func (r *vaultDiskPathResolver) resolvePath(rel logicalPath, requestedName string, allowMissing bool) (disk.Path, error) {
	normalized := rel.normalized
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
	return diagnostic.Errorf("ambiguous normalized disk path: %s (disk entries: %+q and %+q)", normalizeTextNFC(string(first)), first, second)
}

// writablePath preserves disk spelling and checks the logical vault boundary.
func (r *vaultDiskPathResolver) writablePath(rel logicalPath) (disk.Path, error) {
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

func basename(path string) string {
	base := filepath.Base(path)
	return normalizeTextNFC(strings.TrimSuffix(base, filepath.Ext(base)))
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

func basenameKey(path string) string {
	return matchKey(basename(path))
}

// assetBasenameKey returns the lowercase filename with extension for asset path matching.
// Example: "sub/image.png" → "image.png"
func assetBasenameKey(path string) string {
	return matchKey(filepath.Base(path))
}

// isRootFile returns true if the path has no directory component (root-level file).
func isRootFile(path string) bool {
	return !strings.Contains(path, "/")
}

// hasRootInPathSet checks if pathSet contains a root-level file for the given basename key.
func hasRootInPathSet(bk string, pathSet map[string]logicalPath) bool {
	p, ok := pathSet[bk]
	return ok && isRootFile(p.normalized)
}

// resolveToVaultRelative resolves a relative or absolute path link target
// to a vault-relative path. For basename links, the target is returned as-is.
func resolveToVaultRelative(sourcePath string, lo linkOccur) logicalPath {
	target := lo.target
	if lo.isRelative {
		return logicalPathOf(filepath.Join(filepath.Dir(sourcePath), target))
	}
	if strings.HasPrefix(target, "/") {
		return logicalPathOf(strings.TrimPrefix(target, "/"))
	}
	return logicalPathOf(target)
}

// isFieldActive returns true if the field is requested (or if fields is empty, meaning all).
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
