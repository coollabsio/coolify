package phpvalue

// IsArray is is_array() of a decoded value.
func IsArray(value any) bool {
	switch value.(type) {
	case []any, *Map:
		return true
	}
	return false
}

// Items is array_values() of an array, and nil for another value.
func Items(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case *Map:
		list := []any{}
		for _, key := range v.Keys() {
			list = append(list, v.Get(key))
		}
		return list
	}
	return nil
}

// ArrayItems is array_values((array) $value).
func ArrayItems(value any) []any {
	if value == nil || IsArray(value) {
		return Items(value)
	}
	return []any{value}
}

// SameScalar is === for scalar values. An array is never the same.
func SameScalar(a, b any) bool { return !IsArray(a) && !IsArray(b) && a == b }

// AnyList is a list of texts as a decoded value.
func AnyList(texts []string) []any {
	list := make([]any, len(texts))
	for i, text := range texts {
		list[i] = text
	}
	return list
}
