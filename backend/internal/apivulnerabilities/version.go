package apivulnerabilities

import (
	"cmp"
	"strconv"
	"strings"
)

func digit(c byte) bool { return c >= '0' && c <= '9' }

// compareVersions is version_compare() of PHP.
func compareVersions(a, b string) int {
	if a == "" || b == "" {
		return cmp.Compare(min(len(a), 1), min(len(b), 1))
	}
	left, right := versionParts(a), versionParts(b)
	for len(left) > 0 && len(right) > 0 {
		x, y := left[0], right[0]
		var order int
		switch {
		case isNumber(x) && isNumber(y):
			m, _ := strconv.ParseInt(leadingDigits(x), 10, 64)
			n, _ := strconv.ParseInt(leadingDigits(y), 10, 64)
			order = cmp.Compare(m, n)
		case isNumber(x):
			order = cmp.Compare(releaseRank("#"), releaseRank(y))
		case isNumber(y):
			order = cmp.Compare(releaseRank(x), releaseRank("#"))
		default:
			order = cmp.Compare(releaseRank(x), releaseRank(y))
		}
		if order != 0 {
			return order
		}
		left, right = left[1:], right[1:]
	}
	// A longer version is newer when the rest is a number, and otherwise by the rank of its word.
	switch {
	case len(left) > 0 && isNumber(left[0]):
		return 1
	case len(left) > 0:
		return cmp.Compare(releaseRank(left[0]), releaseRank("#"))
	case len(right) > 0 && isNumber(right[0]):
		return -1
	case len(right) > 0:
		return cmp.Compare(releaseRank("#"), releaseRank(right[0]))
	}
	return 0
}

func isNumber(part string) bool { return part != "" && digit(part[0]) }

func leadingDigits(part string) string {
	end := 0
	for end < len(part) && digit(part[end]) {
		end++
	}
	return part[:end]
}

func releaseRank(word string) int {
	for _, form := range []struct {
		prefix string
		rank   int
	}{{"dev", 0}, {"alpha", 1}, {"a", 1}, {"beta", 2}, {"b", 2}, {"RC", 3}, {"rc", 3}, {"#", 4}, {"pl", 5}, {"p", 5}} {
		if strings.HasPrefix(word, form.prefix) {
			return form.rank
		}
	}
	return -1
}

func versionParts(version string) []string {
	out := []byte{version[0]}
	separator := func(c byte) bool { return c == '-' || c == '_' || c == '+' }
	for i := 1; i < len(version); i++ {
		last, c := version[i-1], version[i]
		letters := !digit(last) && last != '.' && !separator(last)
		changes := letters && digit(c) || digit(last) && !digit(c) && c != '.'
		alphanumeric := digit(c) || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if (separator(c) || changes || !alphanumeric) && out[len(out)-1] != '.' {
			out = append(out, '.')
		}
		if !separator(c) && (changes || alphanumeric) {
			out = append(out, c)
		}
	}
	return strings.Split(string(out), ".")
}
