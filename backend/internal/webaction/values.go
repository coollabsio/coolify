package webaction

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// Numeric is is_numeric() of an ID in a form, and the ID.
func Numeric(value any) (int64, bool) {
	text, ok := value.(string)
	if !ok {
		if value == nil {
			return 0, false
		}
		if _, isBool := value.(bool); isBool {
			return 0, false
		}
		return apiwrite.Int(value), true
	}
	digits := strings.TrimLeft(strings.TrimSpace(text), "+-")
	whole, part, _ := strings.Cut(digits, ".")
	if whole+part == "" || strings.Trim(whole+part, "0123456789") != "" {
		return 0, false
	}
	return apiwrite.Int(text), true
}

// Truthy is filter_var($value, FILTER_VALIDATE_BOOLEAN).
func Truthy(value any) bool {
	if on, ok := phpvalue.Plain(value).(bool); ok {
		return on
	}
	return slices.Contains([]string{"1", "true", "on", "yes"}, strings.ToLower(strings.TrimSpace(apiwrite.String(value))))
}

// Initial is the first letter of a name in upper case.
func Initial(name, instead string) string {
	if name == "" || name == "0" {
		name = instead
	}
	for _, letter := range name {
		return strings.ToUpper(string(letter))
	}
	return ""
}

// Elements returns the values of a PHP array.
func Elements(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case *apiwrite.Map:
		out := []any{}
		for _, key := range v.Keys() {
			out = append(out, v.Get(key))
		}
		return out
	}
	return nil
}
