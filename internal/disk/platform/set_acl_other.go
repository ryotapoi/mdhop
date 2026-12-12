//go:build !darwin && !linux

package platform

import "os"

func PreserveSetFileAttributes(_, _ *os.File) error {
	return nil
}
