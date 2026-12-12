package disk

import "os"

const noteNonblock = 0

func openForRead() {
	_, _ = os.OpenFile("note", os.O_RDONLY|noteNonblock, 0)
}

func openForWrite() {
	_, _ = os.OpenFile("note", os.O_WRONLY|noteNonblock, 0)
}
