package disk

import (
	"os"

	"golang.org/x/sys/windows"
)

func FileLinkCount(file *os.File, _ os.FileInfo) (uint64, error) {
	return setWindowsLinkCount(windows.Handle(file.Fd()))
}

func PathLinkCount(path Path, _ os.FileInfo) (uint64, error) {
	name, err := windows.UTF16PtrFromString(path.String())
	if err != nil {
		return 0, err
	}
	handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(handle)
	return setWindowsLinkCount(handle)
}

func setWindowsLinkCount(handle windows.Handle) (uint64, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return 0, err
	}
	return uint64(info.NumberOfLinks), nil
}
