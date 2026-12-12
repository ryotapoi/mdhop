//go:build !darwin && !linux

package platform

import "errors"

func RenameNoReplace(_, _ string) error {
	return errors.ErrUnsupported
}
