package vaultfs

import (
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/disk/platform"
)

type Writer struct {
	file *os.File
}

func wrapWriter(file *os.File, err error) (*Writer, error) {
	if err != nil {
		return nil, err
	}
	return &Writer{file: file}, nil
}

func (w *Writer) Name() string { return w.file.Name() }

func (w *Writer) Stat() (os.FileInfo, error) { return w.file.Stat() }

func (w *Writer) Close() error { return w.file.Close() }

func (w *Writer) Chmod(mode os.FileMode) error { return w.file.Chmod(mode) }

func (w *Writer) Write(content []byte) (int, error) { return w.file.Write(content) }

func (w *Writer) WriteString(content string) (int, error) { return w.file.WriteString(content) }

func (w *Writer) LinkCount(info os.FileInfo) (uint64, error) {
	return disk.FileLinkCount(w.file, info)
}

func (w *Writer) PreserveOwnership(source *Writer, info os.FileInfo) error {
	return platform.PreserveSetOwnership(source.file, w.file, info)
}

func (w *Writer) PreserveAttributes(source *Writer) error {
	return platform.PreserveSetFileAttributes(source.file, w.file)
}
