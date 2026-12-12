package main

import native "github.com/ryotapoi/mdhop/internal/disk/platform"

func mutationOutput() {
	restore := native.CatchBrokenPipe()
	defer restore()

	_ = native.RenameNoReplace("old", "new")
	var remove func(string) error
	remove = native.RemoveEmptyDir
	_ = remove("directory")
	_ = native.IndexLockSupported
}
