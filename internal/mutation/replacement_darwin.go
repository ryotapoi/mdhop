package mutation

import "github.com/ryotapoi/mdhop/internal/mutation/internal/vaultfs"

func ReopenNoteReplacement(path string) (*Writer, error) {
	return vaultfs.ReopenNoteReplacement(path)
}
