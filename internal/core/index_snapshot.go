package core

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
)

func copyIndexSnapshotFiles(dir disk.Path, paths []disk.Path) error {
	original := make([]os.FileInfo, len(paths))
	for i, path := range paths {
		info, err := disk.Stat(path)
		if i != 0 && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		original[i] = info
	}

	for i, path := range paths {
		if original[i] == nil {
			continue
		}
		if err := copyIndexSnapshotFile(path, disk.Join(dir, disk.Base(path))); err != nil {
			return err
		}
	}
	for i, path := range paths {
		info, err := disk.Stat(path)
		if original[i] == nil && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if original[i] == nil || !os.SameFile(original[i], info) || signatureOf(original[i]) != signatureOf(info) {
			return fmt.Errorf("index changed while copying %s", path)
		}
	}
	return nil
}

func copyIndexSnapshotFile(source, destination disk.Path) error {
	in, err := disk.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := disk.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}
