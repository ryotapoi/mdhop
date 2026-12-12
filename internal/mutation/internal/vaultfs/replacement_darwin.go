package vaultfs

import "github.com/ryotapoi/mdhop/internal/disk/platform"

func ReopenNoteReplacement(path string) (*Writer, error) {
	return wrapWriter(platform.ReopenNoteReplacement(path))
}

func (w *Writer) ClearACL() error { return platform.ClearDarwinSetACL(w.file) }
