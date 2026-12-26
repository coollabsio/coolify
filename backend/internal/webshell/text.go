package webshell

import (
	"strings"

	"golang.org/x/text/width"
)

// Limit is Str::limit(). A wide character counts for two.
func Limit(text string, columns int) string {
	used, end := 0, -1
	for at, r := range text {
		size := 1
		if kind := width.LookupRune(r).Kind(); kind == width.EastAsianWide || kind == width.EastAsianFullwidth {
			size = 2
		}
		if used+size > columns && end < 0 {
			end = at
		}
		used += size
	}
	if used <= columns {
		return text
	}
	return strings.TrimRight(text[:end], " \n\r\t\v\x00") + "..."
}

func digit(s string, at int) bool { return at < len(s) && s[at] >= '0' && s[at] <= '9' }

// CompareNatural is strnatcasecmp().
func CompareNatural(a, b string) int {
	if a == "" || b == "" {
		return len(a) - len(b)
	}
	at := func(s string, i int) byte {
		if i >= len(s) {
			return 0
		}
		if c := s[i]; c < 'a' || c > 'z' {
			return c
		}
		return s[i] - 'a' + 'A'
	}
	space := func(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }
	i, j := 0, 0
	for ; at(a, i) == '0' && digit(a, i+1); i++ {
	}
	for ; at(b, j) == '0' && digit(b, j+1); j++ {
	}
	for {
		for ; space(at(a, i)); i++ {
		}
		for ; space(at(b, j)); j++ {
		}
		if digit(a, i) && digit(b, j) {
			fraction, bias := a[i] == '0' || b[j] == '0', 0
			for ; digit(a, i) && digit(b, j); i, j = i+1, j+1 {
				if bias == 0 {
					bias = int(a[i]) - int(b[j])
				}
				if fraction && bias != 0 {
					return bias
				}
			}
			switch {
			case digit(b, j):
				return -1
			case digit(a, i):
				return 1
			case bias != 0:
				return bias
			case i >= len(a) && j >= len(b):
				return 0
			case i >= len(a):
				return -1
			case j >= len(b):
				return 1
			}
		}
		if x, y := at(a, i), at(b, j); x != y {
			return int(x) - int(y)
		}
		i, j = i+1, j+1
		switch {
		case i >= len(a) && j >= len(b):
			return 0
		case i >= len(a):
			return -1
		case j >= len(b):
			return 1
		}
	}
}
