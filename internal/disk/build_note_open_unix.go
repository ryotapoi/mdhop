//go:build unix

package disk

import "syscall"

const noteNonblock = syscall.O_NONBLOCK
