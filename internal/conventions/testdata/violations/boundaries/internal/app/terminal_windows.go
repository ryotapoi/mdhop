package app

import system "os"

type fileHandle = system.File

func writeToTerminal() {
	var output *fileHandle
	output = (*fileHandle)(system.Stdout)
	_, _ = output.Write([]byte("terminal"))
}

func writeToOwnedFile(system struct{ Stdout *fileHandle }) {
	_, _ = system.Stdout.Write([]byte("file"))
}

func writeToProvidedFile(file *fileHandle) {
	_, _ = file.Write([]byte("file"))
}
