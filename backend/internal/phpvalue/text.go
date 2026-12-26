package phpvalue

import "strings"

// ASCIILower is strtolower().
func ASCIILower(text string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, text)
}

func OrEmpty(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
