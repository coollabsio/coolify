package phpvalue

import "golang.org/x/text/width"

// Limit is Str::limit($text, $columns, ”). A wide character takes two columns.
func Limit(text string, columns int) string {
	used := 0
	for i, char := range text {
		switch width.LookupRune(char).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			used++
		}
		if used++; used > columns {
			return TrimRight(text[:i])
		}
	}
	return text
}

// Shorten is Str::limit($text, $columns).
func Shorten(text string, columns int) string {
	if short := Limit(text, columns); short != text {
		return short + "..."
	}
	return text
}
