package mutation

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type RewriteBackup struct {
	SetTarget      disk.Path
	Path           string
	FullPath       disk.Path
	Content        []byte
	Perm           os.FileMode
	Mtime          time.Time
	WrittenInfo    os.FileInfo
	WrittenContent []byte
}

type RollbackFailure struct {
	Action string
	Path   string
	Err    error
}

var ErrSetHardlinked = errors.New("set cannot replace a file with multiple hard links")

type Rewrite struct {
	Path, SavedPath         vaultpath.Path
	FullPath, SavedFullPath disk.Path
	Original, Content       []byte
	Info                    os.FileInfo
	SourceID                *int64
	Set                     *SetReplacement
}

func writeFilePreservePerm(path disk.Path, data []byte, perm os.FileMode) error {
	return rewriteNote(path, data, perm)
}

type ForwardRewriteConflict struct {
	Path  string
	cause error
}

func (e *ForwardRewriteConflict) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("could not reread file before rewrite: %s: %v", e.Path, e.cause)
	}
	return fmt.Sprintf("file changed before rewrite: %s", e.Path)
}

func (e *ForwardRewriteConflict) Unwrap() error { return e.cause }

func ReadRewriteFile(path disk.Path) ([]byte, os.FileInfo, error) {
	file, err := disk.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	content, err := io.ReadAll(file)
	return content, info, err
}

func checkRewriteContent(fullPath disk.Path, original []byte, preparedInfo os.FileInfo, written []RewriteBackup) ([]byte, os.FileInfo, error) {
	current, info, err := TestHooks.Read(fullPath)
	conflict := &ForwardRewriteConflict{Path: fullPath.String(), cause: err}
	if err != nil {
		return nil, nil, conflict
	}
	expected := original
	if len(written) > 0 && os.SameFile(preparedInfo, info) {
		first := true
		for _, prior := range written {
			if !os.SameFile(prior.WrittenInfo, info) {
				continue
			}
			if first {
				if !bytes.Equal(original, prior.Content) {
					return nil, nil, conflict
				}
				first = false
			}
			expected = prior.WrittenContent
		}
	}
	if !bytes.Equal(current, expected) {
		return nil, nil, conflict
	}
	return expected, info, nil
}

type rollbackContentConflict struct{ cause error }

func (e *rollbackContentConflict) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("could not verify file before rollback: %v", e.cause)
	}
	return "file changed before rollback"
}

func (e *rollbackContentConflict) Unwrap() error { return e.cause }

func writeRollbackContent(vaultPath disk.Path, fullPath disk.Path, backup RewriteBackup) error {
	if err := ValidateVaultWritePath(vaultPath, fullPath); err != nil {
		return &rollbackContentConflict{cause: err}
	}
	current, err := disk.ReadFile(fullPath)
	if err != nil {
		return &rollbackContentConflict{cause: err}
	}
	if bytes.Equal(current, backup.Content) {
		return nil
	}
	if !bytes.Equal(current, backup.WrittenContent) {
		return &rollbackContentConflict{}
	}
	return TestHooks.Restore(fullPath, backup.Content, backup.Perm)
}

func RestoreBackupFiles(vaultPath disk.Path, backups []RewriteBackup) []RollbackFailure {
	var failures []RollbackFailure
	for i := len(backups) - 1; i >= 0; i-- {
		fb := backups[i]
		if fb.SetTarget != (disk.Path{}) {
			failures = append(failures, RestoreSetBackup(fb)...)
			continue
		}
		err := writeRollbackContent(vaultPath, fb.FullPath, fb)
		if err == nil {
			err = restoreNoteTimes(fb.FullPath, time.Time{}, fb.Mtime)
		}
		if err != nil {
			failures = append(failures, RollbackFailure{
				Action: "restore",
				Path:   fb.Path,
				Err:    err,
			})
			if _, conflict := err.(*rollbackContentConflict); conflict {
				break
			}
		}
	}
	return failures
}

type FailedMutationRollback struct {
	cause    error
	failures []RollbackFailure
}

func (e *FailedMutationRollback) Unwrap() error { return e.cause }

func WrapRollbackFailures(primary error, failures []RollbackFailure) error {
	if primary == nil || len(failures) == 0 {
		return primary
	}

	return &FailedMutationRollback{cause: primary, failures: failures}
}

func (e *FailedMutationRollback) Error() string {
	parts := make([]string, 0, len(e.failures))
	for _, failure := range e.failures {
		parts = append(parts, fmt.Sprintf("could not %s %s: %v", failure.Action, failure.Path, failure.Err))
	}
	return fmt.Sprintf("%v; rollback failed: %s. Manually resolve vault state, then run `mdhop build` to rebuild the index", e.cause, strings.Join(parts, "; "))
}

func VerifySavedRewrite(path string, fullPath disk.Path, candidate []byte) error {
	saved, err := disk.ReadFile(fullPath)
	if err != nil {
		return fmt.Errorf("could not verify saved link rewrites in %s: %w", path, err)
	}
	if !bytes.Equal(saved, candidate) {
		return fmt.Errorf("could not verify saved link rewrites in %s: file changed before index commit", path)
	}
	return nil
}

type SetReplacement struct {
	target    disk.Path
	published os.FileInfo
	aliases   []disk.Path
}

func NewSetReplacement(target disk.Path) *SetReplacement {
	return &SetReplacement{target: target}
}

func (replacement *SetReplacement) Target() disk.Path      { return replacement.target }
func (replacement *SetReplacement) Published() os.FileInfo { return replacement.published }
func (replacement *SetReplacement) RememberAlias(path disk.Path) {
	replacement.aliases = append(replacement.aliases, path)
}

func ReadSetSource(target disk.Path) ([]byte, os.FileInfo, error) {
	file, err := disk.Open(target)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("set requires a regular file: %s", target)
	}
	count, err := file.LinkCount(info)
	if err := checkSetLinkCount(file.Name(), count, err); err != nil {
		return nil, nil, err
	}
	content, err := io.ReadAll(file)
	return content, info, err
}

func checkSetLinkCount(name string, count uint64, err error) error {
	if err != nil {
		return fmt.Errorf("check hard link count for %s: %w", name, err)
	}
	return rejectSetHardlinks(disk.FromOS(name), count)
}

func rejectSetHardlinks(path disk.Path, count uint64) error {
	if count >= 2 {
		return fmt.Errorf("%w: %s", ErrSetHardlinked, path)
	}
	return nil
}

func CheckSetTargetIdentity(logical, target disk.Path, expected os.FileInfo) error {
	if logical != (disk.Path{}) {
		info, err := disk.Stat(logical)
		if err != nil || !os.SameFile(expected, info) {
			return &ForwardRewriteConflict{Path: logical.String(), cause: err}
		}
	}
	return CheckSetTarget(target, expected, os.SameFile)
}

func CheckSetTarget(target disk.Path, expected os.FileInfo, matches func(os.FileInfo, os.FileInfo) bool) error {
	info, err := disk.Lstat(target)
	if err != nil || !matches(expected, info) {
		return &ForwardRewriteConflict{Path: target.String(), cause: err}
	}
	return nil
}

func ReadSetVersion(target disk.Path, expected os.FileInfo) ([]byte, os.FileInfo, error) {
	content, info, err := TestHooks.Read(target)
	if err != nil || !os.SameFile(expected, info) {
		return nil, nil, &ForwardRewriteConflict{Path: target.String(), cause: err}
	}
	return content, info, nil
}

func checkSetFileVersion(target disk.Path, expected os.FileInfo, original []byte) error {
	content, _, err := ReadSetVersion(target, expected)
	if err != nil {
		return err
	}
	if !bytes.Equal(original, content) {
		return &ForwardRewriteConflict{Path: target.String()}
	}
	return nil
}

func (set *SetReplacement) verifySaved(logical disk.Path, content []byte) error {
	if err := checkSetFileVersion(set.target, set.published, content); err != nil {
		return err
	}
	for _, aliasPath := range set.aliases {
		if err := CheckSetTargetIdentity(aliasPath, set.target, set.published); err != nil {
			return err
		}
	}
	return CheckSetTargetIdentity(logical, set.target, set.published)
}

func configureSetReplacement(temp *writer, target disk.Path, expected os.FileInfo, perm os.FileMode) (err error) {
	file, err := openNoteForReplacement(target)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil || !os.SameFile(expected, info) {
		return &ForwardRewriteConflict{Path: target.String(), cause: err}
	}
	count, err := file.LinkCount(info)
	if err := checkSetLinkCount(file.Name(), count, err); err != nil {
		return err
	}
	if err := temp.PreserveOwnership(file, info); err != nil {
		return fmt.Errorf("preserve ownership for %s: %w", target, err)
	}
	if err := temp.Chmod(perm); err != nil {
		return err
	}
	if err := temp.PreserveAttributes(file); err != nil {
		return fmt.Errorf("prepare replacement for %s: %w", target, err)
	}
	return nil
}

func ColocatedSetPermissionError(dbPath disk.Path, target disk.Path, err error) error {
	if target == (disk.Path{}) || !errors.Is(err, os.ErrPermission) {
		return err
	}
	indexParent, statErr := disk.Stat(disk.Dir(dbPath))
	if statErr != nil {
		return err
	}
	targetParent, statErr := disk.Stat(disk.Dir(target))
	if statErr != nil || !os.SameFile(indexParent, targetParent) {
		return err
	}
	return setParentPermissionError(err)
}

func setParentPermissionError(err error) error {
	if errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("atomic replacement requires write permission on the target's parent directory: %w", err)
	}
	return err
}

func replaceSetFile(target, logical disk.Path, expected os.FileInfo, original, content []byte, perm os.FileMode, restoring bool) (_ os.FileInfo, err error) {
	temp, err := stageNoteReplacement(target)
	if err != nil {
		return nil, setParentPermissionError(err)
	}
	var info os.FileInfo
	closed := false
	defer func() {
		if err == nil {
			return
		}
		cleanupErr := unlinkSetTemp(disk.FromOS(temp.Name()), info)
		if errors.Is(cleanupErr, os.ErrPermission) {
			cleanupErr = removeSetTempAfterPermissionError(temp, info, closed, cleanupErr)
		}
		if !closed {
			err = errors.Join(err, temp.Close())
		}
		if cleanupErr != nil {
			err = WrapRollbackFailures(err, []RollbackFailure{{
				Action: "remove unpublished temporary file", Path: temp.Name(), Err: cleanupErr,
			}})
		}
	}()
	n, writeErr := temp.Write(content)
	if writeErr == nil && n != len(content) {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		writeErr = checkSetFileVersion(target, expected, original)
	}
	if writeErr == nil {
		writeErr = configureSetReplacement(temp, target, expected, perm)
	}
	info, statErr := temp.Stat()
	if err := errors.Join(writeErr, statErr); err != nil {
		return nil, err
	}
	closed = true
	if err := temp.Close(); err != nil {
		return nil, err
	}
	if restoring {
		err = CheckSetTarget(target, expected, sameFileVersion)
	} else {
		err = CheckSetTargetIdentity(logical, target, expected)
	}
	if err != nil {
		return nil, err
	}
	if err := publishNoteReplacement(disk.FromOS(temp.Name()), target); err != nil {
		return nil, setParentPermissionError(err)
	}
	return info, nil
}

func unlinkSetTemp(path disk.Path, expected os.FileInfo) error {
	if err := CheckSetTargetIdentity(disk.Path{}, path, expected); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	err := removeEntry(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func RestoreSetBackup(backup RewriteBackup) []RollbackFailure {
	info := backup.WrittenInfo
	current, currentInfo, err := ReadSetVersion(backup.SetTarget, info)
	if err == nil && !sameFileVersion(info, currentInfo) {
		return []RollbackFailure{{Action: "restore", Path: backup.Path, Err: &rollbackContentConflict{}}}
	}
	if err == nil && !bytes.Equal(current, backup.Content) {
		info, err = replaceSetFile(backup.SetTarget, disk.Path{}, info, backup.WrittenContent, backup.Content, backup.Perm, true)
	}
	if err != nil {
		var conflict *ForwardRewriteConflict
		if errors.As(err, &conflict) {
			err = &rollbackContentConflict{cause: conflict.cause}
		}
		return []RollbackFailure{{Action: "restore", Path: backup.Path, Err: err}}
	}
	if err := restoreSetMtime(backup.SetTarget, info, backup.Mtime); err != nil {
		return []RollbackFailure{{Action: "restore modification time for", Path: backup.Path, Err: err}}
	}
	return nil
}

func restoreSetMtime(target disk.Path, expected os.FileInfo, mtime time.Time) error {
	if err := CheckSetTarget(target, expected, sameFileVersion); err != nil {
		return &rollbackContentConflict{cause: err}
	}
	return TestHooks.SetTimes(target, mtime, mtime)
}

func ProbeSetLinkCount(target disk.Path) error {
	info, err := disk.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return err
	}
	count, err := disk.PathLinkCount(target, info)
	if err != nil {
		return err
	}
	return rejectSetHardlinks(target, count)
}

func ValidateRewrites(vaultPath disk.Path, rewrites []Rewrite) error {
	for _, rewrite := range rewrites {
		if err := ValidateVaultWritePath(vaultPath, rewrite.FullPath); err != nil {
			return err
		}
	}
	return nil
}

func WriteRewrites(rewrites []Rewrite) (map[int64]os.FileInfo, []RewriteBackup, error) {
	signatures := make(map[int64]os.FileInfo)
	var backups []RewriteBackup
	for _, rewrite := range rewrites {
		if rewrite.Set != nil {
			info, err := replaceSetFile(rewrite.Set.target, rewrite.FullPath, rewrite.Info, rewrite.Original, rewrite.Content, rewrite.Info.Mode().Perm(), false)
			if err != nil {
				return nil, backups, err
			}
			rewrite.Set.published = info
			backups = append(backups, RewriteBackup{
				Path: rewrite.Path.String(), SetTarget: rewrite.Set.target, Content: rewrite.Original,
				Perm: rewrite.Info.Mode().Perm(), Mtime: rewrite.Info.ModTime(),
				WrittenInfo: info, WrittenContent: rewrite.Content,
			})
			continue
		}
		current, info, err := checkRewriteContent(rewrite.FullPath, rewrite.Original, rewrite.Info, backups)
		if err != nil {
			return nil, backups, err
		}
		backups = append(backups, RewriteBackup{
			Path: rewrite.Path.String(), FullPath: rewrite.FullPath, Content: current,
			Perm: rewrite.Info.Mode().Perm(), Mtime: rewrite.Info.ModTime(),
			WrittenInfo: info, WrittenContent: rewrite.Content,
		})
		if err := TestHooks.Write(rewrite.FullPath, rewrite.Content, rewrite.Info.Mode().Perm()); err != nil {
			return nil, backups, err
		}
		if rewrite.SourceID != nil {
			info, err := disk.Stat(rewrite.FullPath)
			if err != nil {
				return nil, backups, err
			}
			signatures[*rewrite.SourceID] = info
		}
	}
	return signatures, backups, nil
}

func NewForwardRewriteConflict(path disk.Path, cause error) error {
	return &ForwardRewriteConflict{Path: path.String(), cause: cause}
}

func sameFileVersion(expected, current os.FileInfo) bool {
	return os.SameFile(expected, current) && expected.Size() == current.Size() && expected.ModTime().UnixNano() == current.ModTime().UnixNano()
}
