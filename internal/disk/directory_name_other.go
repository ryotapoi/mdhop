//go:build !darwin && !linux

package disk

func HasExactDirectoryName(Path) bool {
	return false
}
