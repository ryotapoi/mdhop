package violations

import (
	_ "flag"
	system "os"

	_ "github.com/ryotapoi/mdhop/internal/testutil"
)

var (
	_ = system.Exit
	_ = system.Stdout
	_ = system.Stderr
	_ = system.Stdin
	_ = system.Args
	_ = system.Chmod
	_ = system.Chtimes
	_ = system.Create
	_ = system.CreateTemp
	_ = system.DirFS
	_ = system.Link
	_ = system.Lstat
	_ = system.Mkdir
	_ = system.MkdirAll
	_ = system.MkdirTemp
	_ = system.Open
	_ = system.OpenFile
	_ = system.ReadDir
	_ = system.ReadFile
	_ = system.Readlink
	_ = system.Remove
	_ = system.RemoveAll
	_ = system.Rename
	_ = system.Stat
	_ = system.Symlink
	_ = system.Truncate
	_ = system.WriteFile
)
