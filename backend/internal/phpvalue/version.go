package phpvalue

import (
	"regexp"
	"strconv"
	"strings"
)

var versionParts = regexp.MustCompile(`\d+|[a-zA-Z]+`)

// CompareVersions is version_compare().
func CompareVersions(a, b string) int {
	rank := func(part string) int {
		for i, prefix := range []string{"dev", "a", "b", "RC", "rc", "#", "pl", "p"} {
			if strings.HasPrefix(part, prefix) {
				return []int{0, 1, 2, 3, 3, 4, 5, 5}[i]
			}
		}
		return -1
	}
	order := func(x, y string) int {
		nx, ex := strconv.Atoi(x)
		ny, ey := strconv.Atoi(y)
		switch {
		case ex == nil && ey == nil:
			return nx - ny
		case ex == nil:
			return rank("#") - rank(y)
		case ey == nil:
			return rank(x) - rank("#")
		}
		return rank(x) - rank(y)
	}
	x, y := versionParts.FindAllString(a, -1), versionParts.FindAllString(b, -1)
	for i := range min(len(x), len(y)) {
		if n := order(x[i], y[i]); n != 0 {
			return n
		}
	}
	if len(x) == len(y) {
		return 0
	}
	rest, sign := x, 1
	if len(y) > len(x) {
		rest, sign = y, -1
	}
	next := rest[min(len(x), len(y))]
	if _, err := strconv.Atoi(next); err == nil {
		return sign
	}
	return sign * order(next, "#N#")
}
