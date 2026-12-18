package core

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

const normalizedCollisionReason = "ambiguous normalized disk path"

var errNonRegularBuildNote = errors.New("not a regular file")

type unreadableBuildNote struct {
	path      string
	reason    string
	signature fileSignature
}

type buildNoteReadDenied struct {
	path disk.Path
	err  error
}

func (e *buildNoteReadDenied) Error() string { return e.err.Error() }

func (inputs *buildInputs) skipsLocalInputs() bool {
	return inputs.mode.UsesNearestBasename() && inputs.modeSelection.legacy == ""
}

func (inputs *buildInputs) collectFileSignatures(paths []vaultpath.Path, kind linkmodel.NodeType) ([]vaultpath.Path, error) {
	kept := paths[:0]
	skips := inputs.skipsLocalInputs()
	for _, path := range paths {
		full, err := inputs.disk.existingPath(path)
		if err != nil {
			var collision *normalizedDiskPathCollision
			if skips && errors.As(err, &collision) {
				if err := inputs.skipCollision(collision); err != nil {
					return nil, err
				}
				continue
			}
			return nil, err
		}
		info, reason, err := inspectIndexInput(full, kind, skips)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			rel, err := inputs.relativePath(full)
			if err != nil {
				return nil, err
			}
			inputs.scanSkips[rel] = reason
			continue
		}
		inputs.files[path] = signatureOf(info)
		if inputs.mode.UsesNearestBasename() {
			spelling, err := inputs.relativePath(full)
			if err != nil {
				return nil, err
			}
			if spelling != path.String() {
				inputs.spellings[path] = spelling
			}
		}
		kept = append(kept, path)
	}
	return kept, nil
}

func inspectIndexInput(path disk.Path, kind linkmodel.NodeType, skipLocalInputs bool) (os.FileInfo, string, error) {
	info, err := disk.Stat(path)
	if skipLocalInputs {
		reason, err := unavailableBuildSymlink(path, kind, info, err)
		if reason != "" || err != nil {
			return nil, reason, err
		}
	}
	if err != nil {
		return nil, "", err
	}
	if kind == linkmodel.NodeTypeNote && !info.Mode().IsRegular() {
		cause := errNonRegularBuildNote
		if info.IsDir() {
			cause = disk.ErrIsDirectory
		}
		if skipLocalInputs {
			return nil, cause.Error(), nil
		}
		return nil, "", &os.PathError{Op: "read", Path: string(path), Err: cause}
	}
	return info, "", nil
}

func unavailableBuildSymlink(path disk.Path, kind linkmodel.NodeType, target os.FileInfo, statErr error) (string, error) {
	if statErr != nil && !isUnavailableBuildSymlinkTarget(kind, statErr) {
		return "", statErr
	}
	if statErr == nil && (kind != linkmodel.NodeTypeNote || !target.IsDir()) {
		return "", nil
	}
	entry, err := disk.Lstat(path)
	if err != nil {
		return "", err
	}
	if entry.Mode()&os.ModeSymlink == 0 {
		if statErr != nil {
			return "", statErr
		}
		return "", buildInputChanged(string(path))
	}
	if statErr != nil {
		return "symbolic link target: " + filesystemErrorCause(statErr).Error(), nil
	}
	return "symbolic link points to a directory", nil
}

func isUnavailableBuildSymlinkTarget(kind linkmodel.NodeType, err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, disk.ErrNotDirectory) ||
		errors.Is(err, disk.ErrSymlinkLoop) || kind == linkmodel.NodeTypeNote && errors.Is(err, os.ErrPermission)
}

func (inputs *buildInputs) skipCollision(collision *normalizedDiskPathCollision) error {
	for _, entry := range collision.entries {
		path := disk.Join(collision.parent, entry.Name())
		excluded, err := inputs.indexFiles.matches(path)
		if err != nil {
			return err
		}
		if excluded {
			continue
		}
		rel, err := inputs.relativePath(path)
		if err != nil {
			return err
		}
		if inputs.scanSkips[rel] == normalizedCollisionReason || inputs.scanSkips[rel+"/"] == normalizedCollisionReason {
			continue
		}
		if entry.IsDir() {
			rel += "/"
			for child := range inputs.scanSkips {
				if child != rel && strings.HasPrefix(child, rel) {
					delete(inputs.scanSkips, child)
				}
			}
		}
		inputs.scanSkips[rel] = normalizedCollisionReason
	}
	return nil
}

func (inputs *buildInputs) relativePath(path disk.Path) (string, error) {
	relative, err := disk.Rel(inputs.root, path)
	return filepath.ToSlash(relative), err
}

func filesystemErrorCause(err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}

func (inputs *buildInputs) result(warnings []MetaWarning) *BuildResult {
	result := &BuildResult{Warnings: warnings}
	if inputs.includeRetargeted {
		result.Comparison = &BuildComparison{}
	}
	for path, reason := range inputs.scanSkips {
		result.Skipped = append(result.Skipped, BuildSkip{path, reason})
	}
	for _, note := range inputs.readSkips {
		result.Skipped = append(result.Skipped, BuildSkip{note.path, note.reason})
	}
	slices.SortFunc(result.Skipped, func(a, b BuildSkip) int {
		return strings.Compare(a.Path, b.Path)
	})
	return result
}
