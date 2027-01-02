package phpvalue

// CompareNatural is strnatcasecmp().
func CompareNatural(a, b string) int {
	return CompareNaturalCase(ASCIIUpper(a), ASCIIUpper(b))
}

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
	space := func(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }
	skip := func(s string, i int) int {
		for space(at(s, i)) {
			i++
		}
		return i
	}
	// Only zeros at the start of the text do not count.
	i, j := 0, 0
	for at(a, i) == '0' && isDigit(at(a, i+1)) {
		i++
	}
	for at(b, j) == '0' && isDigit(at(b, j+1)) {
		j++
	}
	for {
		i, j = skip(a, i), skip(b, j)
		if isDigit(at(a, i)) && isDigit(at(b, j)) {
			// A run that starts with a zero compares as a fraction: the first different digit decides.
			fraction, bias := a[i] == '0' || b[j] == '0', 0
			for ; isDigit(at(a, i)) && isDigit(at(b, j)); i, j = i+1, j+1 {
				if bias == 0 {
					bias = byteOrder(a[i], b[j])
				}
				if fraction && bias != 0 {
					return bias
				}
			}
			switch {
			case isDigit(at(a, i)):
				return 1
			case isDigit(at(b, j)):
				return -1
			case bias != 0:
				return bias
			case i >= len(a) || j >= len(b):
				return min(1, len(a)-i) - min(1, len(b)-j)
			}
		}
		if c := byteOrder(at(a, i), at(b, j)); c != 0 {
			return c
		}
		if i, j = i+1, j+1; i >= len(a) || j >= len(b) {
			return min(1, max(0, len(a)-i)) - min(1, max(0, len(b)-j))
		}
	}
}

func byteOrder(a, b byte) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
