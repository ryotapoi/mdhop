package app

import "io"

func writeToFile(file io.Writer) {
	_, _ = file.Write([]byte("file"))
}
