package application

import "app/internal/compose/php"

// compareNatural is strnatcasecmp().
func compareNatural(a, b string) int { return CompareNaturalCase(php.Upper(a), php.Upper(b)) }

// CompareNaturalCase is strnatcmp().
func CompareNaturalCase(a, b string) int {
	if a == "" || b == "" {
		return min(1, len(a)) - min(1, len(b))
	}
	at := func(s string, i int) byte {
		if i < len(s) {
			return s[i]
		}
		return 0
	}
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	space := func(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }
	skip := func(s string, i int) int {
		for space(at(s, i)) {
			i++
		}
		return i
	}
	// Only zeros at the start of the text do not count.
	i, j := 0, 0
	for at(a, i) == '0' && digit(at(a, i+1)) {
		i++
	}
	for at(b, j) == '0' && digit(at(b, j+1)) {
		j++
	}
	for {
		i, j = skip(a, i), skip(b, j)
		if digit(at(a, i)) && digit(at(b, j)) {
			// A run that starts with a zero compares as a fraction: the first different digit decides.
			fraction, bias := a[i] == '0' || b[j] == '0', 0
			for ; digit(at(a, i)) && digit(at(b, j)); i, j = i+1, j+1 {
				if bias == 0 {
					bias = sign(a[i], b[j])
				}
				if fraction && bias != 0 {
					return bias
				}
			}
			switch {
			case digit(at(a, i)):
				return 1
			case digit(at(b, j)):
				return -1
			case bias != 0:
				return bias
			case i >= len(a) || j >= len(b):
				return min(1, len(a)-i) - min(1, len(b)-j)
			}
		}
		if c := sign(at(a, i), at(b, j)); c != 0 {
			return c
		}
		if i, j = i+1, j+1; i >= len(a) || j >= len(b) {
			return min(1, max(0, len(a)-i)) - min(1, max(0, len(b)-j))
		}
	}
}

func sign(a, b byte) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
