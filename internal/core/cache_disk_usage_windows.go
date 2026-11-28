package core

import "errors"

func cacheDiskUsage(string) (int64, error) {
	return 0, errors.New("cache disk usage measurement is unsupported on Windows")
}
