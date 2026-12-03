//go:build !darwin && !linux

package core

import "os"

func preserveSetFileAttributes(_, _ *os.File) error {
	return nil
}

func removeSetTempAfterPermissionError(_ *os.File, _ os.FileInfo, _ bool, err error) error {
	return err
}
