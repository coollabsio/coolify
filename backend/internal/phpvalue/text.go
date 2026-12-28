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

// Nullable is the value of a pointer for an apiwrite.Map or JSON: a real nil without one.
func Nullable[T any](value *T) any {
	if value == nil {
		return nil
	}
	return *value
}

func OrEmpty(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
