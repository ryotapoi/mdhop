package core

import (
	"os"

	"golang.org/x/sys/windows"
)

func hasIndexHardlinks(os.FileInfo) bool {
	return true
}

func identifyIndexFile(path string, info os.FileInfo) (indexFileIdentity, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return indexFileIdentity{}, err
	}
	handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return indexFileIdentity{}, &os.PathError{Op: "open file attributes", Path: path, Err: err}
	}
	defer windows.CloseHandle(handle)
	var stat windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &stat); err != nil {
		return indexFileIdentity{}, &os.PathError{Op: "read file attributes", Path: path, Err: err}
	}
	return indexFileIdentity{
		Device: uint64(stat.VolumeSerialNumber),
		File:   uint64(stat.FileIndexHigh)<<32 | uint64(stat.FileIndexLow),
		Mtime:  info.ModTime().UnixNano(), Size: info.Size(),
	}, nil
}
