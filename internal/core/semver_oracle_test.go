package core

import (
	"math/big"
	"strings"
)

func semverOracle(a, b string) int {
	x, y := strings.Split(strings.TrimLeft(a, "vV"), "."), strings.Split(strings.TrimLeft(b, "vV"), ".")
	for i := 0; i < max(len(x), len(y)); i++ {
		left, right := new(big.Int), new(big.Int)
		if i < len(x) {
			left.SetString(x[i], 10)
		}
		if i < len(y) {
			right.SetString(y[i], 10)
		}
		if cmp := left.Cmp(right); cmp != 0 {
			return cmp
		}
	}
	return 0
}
