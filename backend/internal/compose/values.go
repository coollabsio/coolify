package compose

import (
	"slices"
	"strings"

	"app/internal/compose/php"
)

func ptr[T any](v T) *T { return &v }

// text is the (string) cast. PHP throws for an array.
func text(v any) string {
	if php.IsArray(v) {
		failAs("ErrorException", "Array to string conversion")
	}
	return php.String(v)
}

func textOf(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func blank(p *string) bool {
	return p == nil || php.StrTrim(*p) == ""
}

// anyOf returns nil for a nil pointer, as a nullable column gives in PHP.
func anyOf(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// lookup is data_get() with the path split into keys. ok is false for a missing key.
func lookup(data any, path ...string) (value any, ok bool) {
	for _, key := range path {
		array, isArray := data.(*php.Array)
		if !isArray || !array.Has(key) {
			return nil, false
		}
		data = array.Get(key)
	}
	return data, true
}

func get(data any, path ...string) any {
	value, _ := lookup(data, path...)
	return value
}

// getText is data_get_str().
func getText(data any, path ...string) string { return text(get(data, path...)) }

// collect is collect(): null is an empty collection and a scalar is a list of one value.
func collect(v any) *php.Array {
	switch x := v.(type) {
	case nil:
		return php.NewArray()
	case *php.Array:
		return x.Clone()
	}
	return php.List(v)
}

// isNull tells whether a value is missing or null.
func isNull(data any, path ...string) bool { return get(data, path...) == nil }

func before(s, separator string) string {
	head, _, _ := strings.Cut(s, separator)
	return head
}

func after(s, separator string) string {
	if _, tail, ok := strings.Cut(s, separator); ok {
		return tail
	}
	return s
}

func beforeLast(s, separator string) string {
	if i := strings.LastIndex(s, separator); i >= 0 {
		return s[:i]
	}
	return s
}

func afterLast(s, separator string) string {
	if i := strings.LastIndex(s, separator); i >= 0 {
		return s[i+len(separator):]
	}
	return s
}

func hasAnyPrefix(s string, prefixes ...string) bool {
	return slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(s, prefix) })
}

func containsAny(s string, parts ...string) bool {
	return slices.ContainsFunc(parts, func(part string) bool { return strings.Contains(s, part) })
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// isAssociative is isAssociativeArray(): the keys are not 0, 1, 2, ...
func isAssociative(array *php.Array) bool { return !array.IsList() }

// keyValues is convertToKeyValueCollection(): "KEY=value" items become keys.
func keyValues(environment *php.Array) *php.Array {
	result := php.NewArray()
	if isAssociative(environment) {
		for _, key := range environment.Keys() {
			value := environment.Get(key)
			if !php.IsNumeric(key) {
				result.Set(key, value)
				continue
			}
			if php.IsArray(value) {
				failAs("TypeError", "explode(): Argument #2 ($string) must be of type string, array given")
			}
			item := php.String(value)
			if name, assigned, ok := strings.Cut(item, "="); ok {
				result.Set(name, assigned)
			} else if s, isString := value.(string); isString && s != "" {
				result.Set(s, result.Get(s))
			}
		}
		return result
	}
	for _, value := range environment.Values() {
		if item, ok := value.(string); ok {
			name, assigned, _ := strings.Cut(item, "=")
			if php.Truthy(name) {
				result.Set(name, assigned)
			}
		}
	}
	return result
}

// environmentOf merges the environment and the build arguments of a Compose service.
func environmentOf(service any) *php.Array {
	return keyValues(collect(get(service, "environment")).Merge(collect(get(service, "build", "args"))))
}

func escapeDollar(v any) any {
	switch x := v.(type) {
	case nil:
		return ""
	case *php.Array:
		escaped := php.NewArray()
		for _, key := range x.Keys() {
			value := x.Get(key)
			if !php.IsArray(value) {
				value = escapeDollar(value)
			}
			escaped.Set(key, value)
		}
		return escaped
	}
	return strings.ReplaceAll(php.String(v), "$", "$$")
}

// looseEqual is the == operator.
func looseEqual(a, b any) bool {
	left, isLeft := a.(*php.Array)
	right, isRight := b.(*php.Array)
	if !isLeft && !isRight {
		return php.LooseEqual(a, b)
	}
	if !isLeft || !isRight || left.Len() != right.Len() {
		return false
	}
	return !slices.ContainsFunc(left.Keys(), func(key any) bool {
		return !right.Has(key) || !looseEqual(left.Get(key), right.Get(key))
	})
}
