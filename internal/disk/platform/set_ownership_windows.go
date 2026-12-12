package platform

import (
	"os"

	"golang.org/x/sys/windows"
)

func PreserveSetOwnership(source, temp *os.File, _ os.FileInfo) error {
	owner, group, err := setFileOwnership(source)
	if err != nil {
		return err
	}
	stagedOwner, stagedGroup, err := setFileOwnership(temp)
	if err != nil {
		return err
	}
	var change windows.SECURITY_INFORMATION
	if !owner.Equals(stagedOwner) {
		change |= windows.OWNER_SECURITY_INFORMATION
	}
	if !group.Equals(stagedGroup) {
		change |= windows.GROUP_SECURITY_INFORMATION
	}
	if change == 0 {
		return nil
	}
	return windows.SetNamedSecurityInfo(temp.Name(), windows.SE_FILE_OBJECT, change, owner, group, nil, nil)
}

func setFileOwnership(file *os.File) (*windows.SID, *windows.SID, error) {
	descriptor, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION)
	if err != nil {
		return nil, nil, err
	}
	owner, _, err := descriptor.Owner()
	if err != nil {
		return nil, nil, err
	}
	group, _, err := descriptor.Group()
	return owner, group, err
}
