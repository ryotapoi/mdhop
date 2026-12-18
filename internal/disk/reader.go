package disk

import "os"

type Reader struct {
	file *os.File
}

func Open(path Path) (*Reader, error) {
	file, err := os.Open(path.String())
	if err != nil {
		return nil, err
	}
	return &Reader{file: file}, nil
}

func OpenNote(path Path) (*Reader, error) {
	file, err := os.OpenFile(path.String(), os.O_RDONLY|noteNonblock, 0)
	if err != nil {
		return nil, err
	}
	return &Reader{file: file}, nil
}

func (r *Reader) Stat() (os.FileInfo, error)                    { return r.file.Stat() }
func (r *Reader) Close() error                                  { return r.file.Close() }
func (r *Reader) Name() string                                  { return r.file.Name() }
func (r *Reader) Read(data []byte) (int, error)                 { return r.file.Read(data) }
func (r *Reader) ReadAt(data []byte, offset int64) (int, error) { return r.file.ReadAt(data, offset) }
func (r *Reader) LinkCount(info os.FileInfo) (uint64, error)    { return FileLinkCount(r.file, info) }

func (r *Reader) Seek(offset int64, whence int) (int64, error) { return r.file.Seek(offset, whence) }
