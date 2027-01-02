package gitevents

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
)

type Entry struct {
	Key   string
	Value any
}

// Entries are the members of a PHP array.
func Entries(value any) []Entry {
	var out []Entry
	switch v := value.(type) {
	case []any:
		for i := range v {
			out = append(out, Entry{strconv.Itoa(i), v[i]})
		}
	case *apiwrite.Map:
		for _, key := range v.Keys() {
			out = append(out, Entry{key, v.Get(key)})
		}
	}
	return out
}

// Get is data_get() for a path without wildcards.
func Get(value any, path string) any {
	for key := range strings.SplitSeq(path, ".") {
		switch v := value.(type) {
		case *apiwrite.Map:
			value = v.Get(key)
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(v) || strconv.Itoa(i) != key {
				return nil
			}
			value = v[i]
		default:
			return nil
		}
	}
	return value
}

// Text is webhookString(): a non-empty string, or "".
func Text(value any) string {
	s, _ := value.(string)
	return s
}

// Unique is Collection::unique(), which compares numeric strings by value.
func Unique(list []string) []string {
	out := []string{}
	for _, item := range list {
		if !slices.ContainsFunc(out, func(other string) bool { return LooseEqual(item, other) }) {
			out = append(out, item)
		}
	}
	return out
}

var numericText = regexp.MustCompile(`\A[ \t\n\r\v\f]*[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?[ \t\n\r\v\f]*\z`)

func IsNumeric(value any) bool {
	switch v := value.(type) {
	case int64, float64:
		return true
	case string:
		return numericText.MatchString(v)
	}
	return false
}

func LooseEqual(a, b string) bool {
	return a == b || IsNumeric(a) && IsNumeric(b) && apiwrite.Float(a) == apiwrite.Float(b)
}
