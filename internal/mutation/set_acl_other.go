//go:build !darwin

package mutation

import (
	"os"
)

func removeSetTempAfterPermissionError(_ *writer, _ os.FileInfo, _ bool, err error) error {
	return err
}
