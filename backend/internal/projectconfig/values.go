package projectconfig

import (
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// A PHP array is []any or *apiwrite.Map here. An object with the keys 0..n-1 in order is a list in PHP, like [].

type entry struct {
	key   string
	value any
}

// entries are the elements of a PHP array. A scalar has none.
func entries(value any) []entry {
	switch v := value.(type) {
	case []any:
		out := make([]entry, len(v))
		for i, item := range v {
			out[i] = entry{strconv.Itoa(i), item}
		}
		return out
	case *apiwrite.Map:
		out := make([]entry, 0, v.Len())
		for _, key := range v.Keys() {
			out = append(out, entry{key, v.Get(key)})
		}
		return out
	}
	return nil
}

// cast is the (array) cast: a scalar becomes a list with one item.
func cast(value any) []entry {
	if value == nil || isArray(value) {
		return entries(value)
	}
	return []entry{{"0", value}}
}

func isArray(value any) bool {
	switch v := value.(type) {
	case []any:
		return true
	case *apiwrite.Map:
		return v != nil
	}
	return false
}

func isList(value any) bool {
	if _, ok := value.([]any); ok {
		return true
	}
	if !isArray(value) {
		return false
	}
	for i, e := range entries(value) {
		if e.key != strconv.Itoa(i) {
			return false
		}
	}
	return true
}

func isEmpty(value any) bool { return isArray(value) && len(entries(value)) == 0 }

// isMap is a filled array that is not a list.
func isMap(value any) bool { return isArray(value) && !isList(value) }

// isObject also accepts an empty array, which can be an empty object.
func isObject(value any) bool { return isMap(value) || isEmpty(value) }

// isNumber tells whether PHP stores an array key as an integer.
func isNumber(key string) bool {
	n, err := strconv.ParseInt(key, 10, 64)
	return err == nil && strconv.FormatInt(n, 10) == key
}

func has(value any, key string) bool {
	switch v := value.(type) {
	case *apiwrite.Map:
		return v.Has(key)
	case []any:
		i, err := strconv.Atoi(key)
		return err == nil && i >= 0 && i < len(v) && isNumber(key)
	}
	return false
}

// get is $value[$key] ?? null.
func get(value any, keys ...string) any {
	for _, key := range keys {
		if !has(value, key) {
			return nil
		}
		switch v := value.(type) {
		case *apiwrite.Map:
			value = v.Get(key)
		case []any:
			i, _ := strconv.Atoi(key)
			value = v[i]
		}
	}
	return value
}

// find is data_get() that also tells whether the path exists.
func find(value any, path string) (any, bool) {
	for key := range strings.SplitSeq(path, ".") {
		if !has(value, key) {
			return nil, false
		}
		value = get(value, key)
	}
	return value, true
}

// asMap copies a PHP array to a map that the caller can change.
func asMap(value any) *apiwrite.Map {
	m := apiwrite.M()
	for _, e := range entries(value) {
		m.Set(e.key, e.value)
	}
	return m
}

// same is ===. The order of the keys counts.
func same(a, b any) bool {
	if isArray(a) != isArray(b) {
		return false
	}
	if !isArray(a) {
		return a == b
	}
	return slices.EqualFunc(entries(a), entries(b), func(x, y entry) bool { return x.key == y.key && same(x.value, y.value) })
}

func text(value any) string { return apiwrite.String(value) }

func texts(list []entry) []string {
	out := make([]string, len(list))
	for i, e := range list {
		out[i] = text(e.value)
	}
	return out
}

func anyList(list []string) []any {
	out := make([]any, len(list))
	for i, item := range list {
		out[i] = item
	}
	return out
}

func compareText(a, b any) int { return phpvalue.Compare(text(a), text(b)) }

func sortTexts(list []string) []string {
	slices.SortStableFunc(list, phpvalue.Compare)
	return list
}

func unique(list []string) []string {
	seen := map[string]bool{}
	return slices.DeleteFunc(slices.Clone(list), func(item string) bool {
		was := seen[item]
		seen[item] = true
		return was
	})
}

func filled(value any) bool { return !apiwrite.Blank(value) }

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
