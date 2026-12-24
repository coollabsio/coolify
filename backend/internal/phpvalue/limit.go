package phpvalue

import (
	"strings"

	"golang.org/x/text/width"
)

// Limit is Str::limit($text, $columns, ”). A wide character takes two columns.
func Limit(text string, columns int) string {
	used := 0
	for i, char := range text {
		switch width.LookupRune(char).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			used++
		}
		if used++; used > columns {
			return strings.TrimRight(text[:i], " \n\r\t\v\x00")
		}
	}
	return text
}
