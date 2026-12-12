//go:build !darwin && !linux

package core

import (
	"github.com/ryotapoi/mdhop/internal/mutation"
	"os"
)

func removeSetTempAfterPermissionError(_ *mutation.Writer, _ os.FileInfo, _ bool, err error) error {
	return err
}
