package violations

import (
	_ "flag" //nolint:depguard // Exercise a documented import exception off-platform.
	linuxOS "os"
)

var _ = linuxOS.Open
var _ = linuxOS.Open //nolint:forbidigo // Exercise a documented inline exception off-platform.

var _ = linuxOS.Open //nolint:forbidigo

//nolint:forbidigo // Exercise a documented declaration exception off-platform.
var (
	_ = linuxOS.Open
)
