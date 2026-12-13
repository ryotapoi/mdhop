package indexdb

import (
	"strings"

	"modernc.org/sqlite"
)

func init() {
	sqlite.MustRegisterCollationUtf8("mdhop_sort", CompareSortValues)
}

func CompareSortValues(a, b string) int {
	if strings.HasPrefix(a, "s:") && strings.HasPrefix(b, "s:") {
		return compareSemver(a[2:], b[2:])
	}
	return strings.Compare(a, b)
}

func compareSemver(a, b string) int {
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(left) || i < len(right); i++ {
		var x, y string
		if i < len(left) {
			x = strings.TrimLeft(left[i], "0")
		}
		if i < len(right) {
			y = strings.TrimLeft(right[i], "0")
		}
		if len(x) < len(y) {
			return -1
		}
		if len(x) > len(y) {
			return 1
		}
		if cmp := strings.Compare(x, y); cmp != 0 {
			return cmp
		}
	}
	return 0
}
