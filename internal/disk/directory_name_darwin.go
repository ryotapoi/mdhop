package disk

func HasExactDirectoryName(path Path) bool {
	return ExistingEntryName(path) == Base(path)
}
