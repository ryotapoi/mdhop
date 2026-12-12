package mutation

import (
	"crypto/rand"
	"fmt"
	"os"
	"time"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/mutation/internal/vaultfs"
)

type Writer = vaultfs.Writer

func RemoveEntry(path disk.Path) error { return vaultfs.At(path).Remove() }

func RemoveEmptyDirectory(path disk.Path) error { return vaultfs.At(path).RemoveEmptyDir() }

func CreateMoveDirectory(path disk.Path) error { return vaultfs.At(path).Mkdir() }

func MoveEntry(from, to disk.Path) error {
	return vaultfs.At(from).RenameNoReplace(vaultfs.At(to))
}

func RemoveLegacyIndex(path disk.Path) error { return vaultfs.At(path).RemoveLegacyIndex() }

func OpenNoteForReplacement(path disk.Path) (*Writer, error) {
	return vaultfs.OpenExistingForWrite(path)
}

func StageNoteReplacement(path disk.Path) (*Writer, error) {
	return vaultfs.CreateTemporaryReplacement(path)
}

func PublishNoteReplacement(from, to disk.Path) error {
	return vaultfs.At(from).Rename(vaultfs.At(to))
}

func CreateMigrationConfig(path disk.Path, mode os.FileMode) (*Writer, error) {
	return vaultfs.CreateConfig(path, mode)
}

func RewriteNote(path disk.Path, data []byte, mode os.FileMode) error {
	return vaultfs.RewriteNote(path, data, mode)
}

func RestoreNoteTimes(path disk.Path, atime, mtime time.Time) error {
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
