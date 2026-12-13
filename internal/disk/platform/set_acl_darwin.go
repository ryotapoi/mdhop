package platform

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

func PreserveSetFileAttributes(source, temp *os.File) error {
	if err := copyDarwinSetXattrs(source, temp); err != nil {
		return fmt.Errorf("preserve extended attributes: %w", err)
	}
	if err := preserveSetACL(source, temp); err != nil {
		return fmt.Errorf("preserve access control list: %w", err)
	}
	return nil
}

func copyDarwinSetXattrs(source, temp *os.File) error {
	defer runtime.KeepAlive(source)
	defer runtime.KeepAlive(temp)
	sourceFD, tempFD := int(source.Fd()), int(temp.Fd())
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
		if name == "" {
			continue
		}
		if err := copyDarwinSetXattr(sourceFD, tempFD, name); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func copyDarwinSetXattr(sourceFD, tempFD int, name string) error {
	size, err := unix.Fgetxattr(sourceFD, name, nil)
	if err != nil {
		return err
	}
	var data []byte
	if size > 0 {
		data = make([]byte, size)
		size, err = unix.Fgetxattr(sourceFD, name, data)
		if err != nil {
			return err
		}
	}
	return unix.Fsetxattr(tempFD, name, data[:size], 0)
}

func preserveSetACL(source, temp *os.File) error {
	sourceACL, err := readDarwinSetACL(source)
	if err != nil {
		return err
	}
	stagedACL, err := readDarwinSetACL(temp)
	if err != nil {
		return err
	}
	if bytes.Equal(sourceACL, stagedACL) {
		return nil
	}
	return writeDarwinSetACL(temp, sourceACL)
}

func writeDarwinSetACL(file *os.File, acl []byte) error {
	if len(acl) == 0 {
		const (
			fileSecHeaderSize = 44
			fileSecMagic      = 0x012cc16d
			aclEntryCount     = 36
		)
		acl = make([]byte, fileSecHeaderSize)
		binary.NativeEndian.PutUint32(acl, fileSecMagic)
		binary.NativeEndian.PutUint32(acl[aclEntryCount:], ^uint32(0))
	}
	const referenceSize = 8
	buffer := make([]byte, referenceSize+len(acl))
	binary.NativeEndian.PutUint32(buffer, referenceSize)
	binary.NativeEndian.PutUint32(buffer[4:], uint32(len(acl)))
	copy(buffer[referenceSize:], acl)
	attributes := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	_, _, errno := unix.Syscall6(unix.SYS_FSETATTRLIST, file.Fd(), uintptr(unsafe.Pointer(&attributes)),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), 0, 0)
	runtime.KeepAlive(file)
	if errno != 0 {
		return errno
	}
	return nil
}

func readDarwinSetACL(file *os.File) ([]byte, error) {
	const attrMaxBuffer = 8192
	attributes := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	buffer := make([]byte, attrMaxBuffer)
	_, _, errno := unix.Syscall6(unix.SYS_FGETATTRLIST, file.Fd(), uintptr(unsafe.Pointer(&attributes)),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), unix.FSOPT_REPORT_FULLSIZE, 0)
	runtime.KeepAlive(file)
	if errno == unix.ENOTSUP {
		return nil, nil
	}
	if errno != 0 {
		return nil, errno
	}
	return decodeDarwinSetACL(buffer, file.Name())
}

func decodeDarwinSetACL(buffer []byte, name string) ([]byte, error) {
	const (
		referenceOffset = 4
		headerSize      = referenceOffset + 8
	)
	size := int(binary.NativeEndian.Uint32(buffer))
	if size < headerSize || size > len(buffer) {
		return nil, fmt.Errorf("invalid extended security attributes for %s", name)
	}
	length := int(binary.NativeEndian.Uint32(buffer[referenceOffset+4:]))
	if length == 0 {
		return nil, nil
	}
	offset := referenceOffset + int(int32(binary.NativeEndian.Uint32(buffer[referenceOffset:])))
	if offset < headerSize || offset > size || length > size-offset {
		return nil, fmt.Errorf("invalid extended security reference for %s", name)
	}
	return buffer[offset : offset+length], nil
}
func ReopenNoteReplacement(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}

func ClearDarwinSetACL(file *os.File) error { return writeDarwinSetACL(file, nil) }
