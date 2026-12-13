package core

type comparison func(string, string) int
type unrelatedComparator struct{}

func (unrelatedComparator) compareSemver(string, string) int { return 1 }

func semverOracle(a, b string) int {
	var compare comparison
	compare = comparison(compareSemver)
	_ = func() int { return (compareSemver)(a, b) }
	_ = unrelatedComparator{}.compareSemver(a, b)
	compareSemver := func(string, string) int { return -1 }
	return compare(a, b) + compareSemver(a, b)
}
