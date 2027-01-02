package phpvalue

import (
	"database/sql"
	"strings"
	"unicode"
	"unicode/utf8"
)

const trimmed = " \t\n\r\x00\v"

// invisible holds the white space and invisible characters that Str::trim() removes.
var invisible = &unicode.RangeTable{
	R16: []unicode.Range16{{0x0, 0x0, 1}, {0x9, 0xd, 1}, {0x20, 0x20, 1}, {0x85, 0x85, 1}, {0xa0, 0xa0, 1}, {0xad, 0xad, 1}, {0x34f, 0x34f, 1}, {0x61c, 0x61c, 1}, {0x115f, 0x1160, 1}, {0x1680, 0x1680, 1}, {0x17b4, 0x17b5, 1}, {0x180e, 0x180e, 1}, {0x2000, 0x200f, 1}, {0x2028, 0x2029, 1}, {0x202f, 0x202f, 1}, {0x205f, 0x2065, 1}, {0x206a, 0x206f, 1}, {0x2800, 0x2800, 1}, {0x3000, 0x3000, 1}, {0x3164, 0x3164, 1}, {0xfeff, 0xfeff, 1}, {0xffa0, 0xffa0, 1}},
	R32: []unicode.Range32{{0x1d159, 0x1d159, 1}, {0x1d173, 0x1d17a, 1}, {0xe0020, 0xe0020, 1}},
}

// Trim is trim() with its default characters.
func Trim(s string) string { return strings.Trim(s, trimmed) }

// TrimLeft is ltrim().
func TrimLeft(s string) string { return strings.TrimLeft(s, trimmed) }

// TrimRight is rtrim().
func TrimRight(s string) string { return strings.TrimRight(s, trimmed) }

// StrTrim is Str::trim(). PHP falls back to trim() for text that is not UTF-8.
func StrTrim(s string) string {
	if !utf8.ValidString(s) {
		return Trim(s)
	}
	return strings.TrimFunc(s, func(r rune) bool { return unicode.Is(invisible, r) })
}

// Filled is the filled() helper for strings.
func Filled(s string) bool { return Trim(s) != "" }

// Truthy is the (bool) cast of a text.
func Truthy(s string) bool { return s != "" && s != "0" }

// ASCIILower is strtolower().
func ASCIILower(s string) string { return shift(s, 'A', 'Z', 'a'-'A') }

// ASCIIUpper is strtoupper().
func ASCIIUpper(s string) string { return shift(s, 'a', 'z', -('a' - 'A')) }

func shift(s string, from, to byte, delta int) string {
	b := []byte(s)
	for i, c := range b {
		if c >= from && c <= to {
			b[i] = byte(int(c) + delta)
		}
	}
	return string(b)
}

// UCFirst is ucfirst().
func UCFirst(s string) string { return ASCIIUpper(s[:min(1, len(s))]) + s[min(1, len(s)):] }

// Basename is basename().
func Basename(path string) string {
	path = strings.TrimRight(path, "/")
	return path[strings.LastIndexByte(path, '/')+1:]
}

// IsDigits is ctype_digit().
func IsDigits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

// Nullable is the value of a pointer for an apiwrite.Map or JSON: a real nil without one.
func Nullable[T any](value *T) any {
	if value == nil {
		return nil
	}
	return *value
}

// NullText is Nullable for a column.
func NullText(text sql.NullString) any {
	if !text.Valid {
		return nil
	}
	return text.String
}

// OrNil is nil for an empty text.
func OrNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func OrEmpty(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
