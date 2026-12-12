package read

import (
	"io/ioutil"
	system "os"
	"syscall"

	where "github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/mutation"
)

type PathAlias = where.Path

var legacy = ".mdhop"

func writes(path string, file *system.File) {
	var remove func(string) error
	remove = system.Remove
	_ = remove(path)
	_ = func() error { return system.WriteFile(path, nil, 0600) }()
	_, _ = file.Write(nil)
	write := (*system.File).WriteAt
	_, _ = write(file, nil, 0)
	_, _ = system.OpenRoot(path)
	_, _ = system.UserCacheDir()
	_ = where.Path(path)
	_ = PathAlias(path)
	_ = system.Stdout
	_ = syscall.ENOTDIR
	_ = ioutil.Discard
	mutation.RemoveEntry()
}
