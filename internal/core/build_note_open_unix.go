//go:build unix

package core

import "syscall"

const buildNoteNonblock = syscall.O_NONBLOCK
