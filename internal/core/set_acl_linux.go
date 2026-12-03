package core

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

const posixACL = "system.posix_acl_access"

func preserveSetFileAttributes(source, temp *os.File) error {
	defer runtime.KeepAlive(source)
	defer runtime.KeepAlive(temp)
	sourceFD, fd := int(source.Fd()), int(temp.Fd())
	if err := copyLinuxSetUserXattrs(sourceFD, fd); err != nil {
		return fmt.Errorf("preserve user extended attributes: %w", err)
	}
	sourceACL, err := readLinuxSetACL(sourceFD)
	if err != nil {
		return err
	}
	stagedACL, err := readLinuxSetACL(fd)
	if err != nil {
		return err
	}
	if bytes.Equal(sourceACL, stagedACL) {
		return nil
	}
	if len(sourceACL) == 0 {
		return unix.Fremovexattr(fd, posixACL)
	}
	return unix.Fsetxattr(fd, posixACL, sourceACL, 0)
}

func copyLinuxSetUserXattrs(sourceFD, tempFD int) error {
	size, err := unix.Flistxattr(sourceFD, nil)
	if errors.Is(err, unix.ENOTSUP) {
		return nil
	}
	if err != nil || size == 0 {
		return err
	}
	names := make([]byte, size)
	size, err = unix.Flistxattr(sourceFD, names)
	if err != nil {
		return err
	}
	for name := range strings.SplitSeq(string(names[:size]), "\x00") {
		if !strings.HasPrefix(name, "user.") {
			continue
		}
		value, err := readLinuxSetXattr(sourceFD, name)
		if err == nil {
			err = unix.Fsetxattr(tempFD, name, value, 0)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func readLinuxSetACL(fd int) ([]byte, error) {
	value, err := readLinuxSetXattr(fd, posixACL)
	if errors.Is(err, unix.ENODATA) || errors.Is(err, unix.ENOTSUP) {
		return nil, nil
	}
	return value, err
}

func readLinuxSetXattr(fd int, name string) ([]byte, error) {
	size, err := unix.Fgetxattr(fd, name, nil)
	if err != nil || size == 0 {
		return nil, err
	}
	value := make([]byte, size)
	length, err := unix.Fgetxattr(fd, name, value)
	if err != nil {
		return nil, err
	}
	return value[:length], nil
}

func removeSetTempAfterPermissionError(_ *os.File, _ os.FileInfo, _ bool, err error) error {
	return err
}
