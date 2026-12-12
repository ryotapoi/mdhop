package mutation

import (
	"crypto/rand"
	"fmt"
	"os"
	"time"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/mutation/internal/vaultfs"
)

type writer = vaultfs.Writer

func removeEntry(path disk.Path) error { return vaultfs.At(path).Remove() }

func removeEmptyDirectory(path disk.Path) error { return vaultfs.At(path).RemoveEmptyDir() }

func createMoveDirectory(path disk.Path) error { return vaultfs.At(path).Mkdir() }

func moveEntry(from, to disk.Path) error {
	return vaultfs.At(from).RenameNoReplace(vaultfs.At(to))
}

func removeLegacyIndex(path disk.Path) error { return vaultfs.At(path).RemoveLegacyIndex() }

func openNoteForReplacement(path disk.Path) (*writer, error) {
	return vaultfs.OpenExistingForWrite(path)
}

func stageNoteReplacement(path disk.Path) (*writer, error) {
	return vaultfs.CreateTemporaryReplacement(path)
}

func publishNoteReplacement(from, to disk.Path) error {
	return vaultfs.At(from).Rename(vaultfs.At(to))
}

func createMigrationConfig(path disk.Path, mode os.FileMode) (*writer, error) {
	return vaultfs.CreateConfig(path, mode)
}

func rewriteNote(path disk.Path, data []byte, mode os.FileMode) error {
	return vaultfs.RewriteNote(path, data, mode)
}

func restoreNoteTimes(path disk.Path, atime, mtime time.Time) error {
	return vaultfs.RestoreNoteTimes(path, atime, mtime)
}

func WriteInitMetaConfig(configPath disk.Path, configInfo os.FileInfo, toml string, verify func() error) error {
	mode := os.FileMode(0644)
	if configInfo != nil {
		mode = configInfo.Mode().Perm()
	}
	tmpPath := disk.Append(configPath, ".tmp-"+rand.Text())
	tmp, err := vaultfs.CreateConfig(tmpPath, mode)
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	defer vaultfs.At(tmpPath).Remove()
	if configInfo != nil {
		if err := tmp.Chmod(mode); err != nil {
			tmp.Close()
			return fmt.Errorf("set temp file permissions: %w", err)
		}
	}
	if _, err := tmp.WriteString(toml); err != nil {
		tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if verify != nil {
		if err := verify(); err != nil {
			return err
		}
	}
	if err := vaultfs.At(tmpPath).Rename(vaultfs.At(configPath)); err != nil {
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}
