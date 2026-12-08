//go:build !darwin && !linux

package disk

import "errors"

func renameNoReplace(_, _ string) error {
	return errors.ErrUnsupported
}
