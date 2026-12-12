package mutation

import "github.com/ryotapoi/mdhop/internal/mutation/internal/vaultfs"

func reopenNoteReplacement(path string) (*writer, error) {
	return vaultfs.ReopenNoteReplacement(path)
}
