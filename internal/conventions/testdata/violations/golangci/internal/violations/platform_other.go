//go:build !darwin && !linux

package violations

import (
	_ "flag"
	otherOS "os"
)

var _ = otherOS.Open
