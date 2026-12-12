package mutation

import (
	"os"
	"time"

	"github.com/ryotapoi/mdhop/internal/disk"
)

var TestHooks = struct {
	CleanupDeletedDirectory func(disk.Path, disk.Path, []disk.Path, []disk.Path, []disk.Path, error) error
	CleanupEmptyDirs        func(disk.Path, disk.Path, []disk.Path, []disk.Path) error
	Read                    func(disk.Path) ([]byte, os.FileInfo, error)
	Write                   func(disk.Path, []byte, os.FileMode) error
	Restore                 func(disk.Path, []byte, os.FileMode) error
	SetTimes                func(disk.Path, time.Time, time.Time) error
	Rename                  func(disk.Path, disk.Path) error
	RemoveAsset             func(disk.Path) error
	RemoveEntry             func(disk.Path) error
	RemoveEmptyDirectories  func(disk.Path, disk.Path, []disk.Path, []disk.Path) error
}{
	Read:                   ReadRewriteFile,
	Write:                  writeFilePreservePerm,
	Restore:                writeFilePreservePerm,
	SetTimes:               restoreNoteTimes,
	Rename:                 moveEntry,
	RemoveAsset:            removeEntry,
	RemoveEntry:            removeEntry,
	RemoveEmptyDirectories: cleanupEmptyDirs,
	CleanupEmptyDirs:       cleanupEmptyDirs,
}

func init() { TestHooks.CleanupDeletedDirectory = cleanupDeletedDirectory }
