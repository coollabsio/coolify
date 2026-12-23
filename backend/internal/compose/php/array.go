// Package php holds the PHP value rules that the Compose parsers depend on.
// Values are nil, bool, int, float64, string or *Array.
package php

import (
	"slices"
	"strconv"
)

// Array is an ordered PHP array. PHP arrays are values, so callers Clone
// before they change an array that something else still reads.
type Array struct {
	keys   []any
	values map[any]any
	next   int
}

func NewArray() *Array { return &Array{values: map[any]any{}} }

// List returns an array with the keys 0, 1, 2, ...
func List(values ...any) *Array {
	a := NewArray()
	for _, v := range values {
		a.Append(v)
	}
	return a
}

// Strings returns a list of strings.
func Strings(values ...string) *Array {
	a := NewArray()
	for _, v := range values {
		a.Append(v)
	}
	return a
}

// Map returns an array from alternating keys and values.
func Map(pairs ...any) *Array {
	a := NewArray()
	for i := 0; i < len(pairs); i += 2 {
		a.Set(pairs[i], pairs[i+1])
	}
	return a
}

// Key converts a string that is a canonical decimal integer to an int, as PHP does.
func Key(key any) any {
	switch k := key.(type) {
	case string:
		if k == "" || len(k) > 20 || (k[0] != '-' && (k[0] < '0' || k[0] > '9')) {
			return k
		}
		if n, err := strconv.Atoi(k); err == nil && strconv.Itoa(n) == k {
			return n
		}
	case nil:
		return ""
	case bool:
		if k {
			return 1
		}
		return 0
	case float64:
		return int(k)
	}
	return key
}

func (a *Array) Len() int {
	if a == nil {
		return 0
	}
	return len(a.keys)
}

// Keys returns a copy, so that a loop can change the array.
func (a *Array) Keys() []any {
	if a == nil {
		return nil
	}
	return slices.Clone(a.keys)
}

func (a *Array) StringKeys() []string {
	keys := make([]string, 0, a.Len())
	for _, k := range a.Keys() {
		keys = append(keys, String(k))
	}
	return keys
}

func (a *Array) Values() []any {
	values := make([]any, 0, a.Len())
	for _, k := range a.Keys() {
		values = append(values, a.values[k])
	}
	return values
}

func (a *Array) Get(key any) any {
	if a == nil {
		return nil
	}
	return a.values[Key(key)]
}

// Array returns the nested array at key, or nil when the value is not an array.
func (a *Array) Array(key any) *Array {
	nested, _ := a.Get(key).(*Array)
	return nested
}

func (a *Array) Has(key any) bool {
	if a == nil {
		return false
	}
	_, ok := a.values[Key(key)]
	return ok
}

func (a *Array) Set(key, value any) {
	key = Key(key)
	if _, ok := a.values[key]; !ok {
		a.keys = append(a.keys, key)
		if n, isInt := key.(int); isInt && n >= a.next {
			a.next = n + 1
		}
	}
	a.values[key] = value
}

func (a *Array) Append(value any) { a.Set(a.next, value) }

func (a *Array) Prepend(value any) *Array { return List(value).Merge(a) }

func (a *Array) Delete(key any) {
	key = Key(key)
	if !a.Has(key) {
		return
	}
	delete(a.values, key)
	a.keys = slices.DeleteFunc(a.keys, func(k any) bool { return k == key })
}

// Clone copies nested arrays too.
func (a *Array) Clone() *Array {
	if a == nil {
		return nil
	}
	c := &Array{keys: slices.Clone(a.keys), values: make(map[any]any, len(a.values)), next: a.next}
	for k, v := range a.values {
		c.values[k] = CloneValue(v)
	}
	return c
}

func CloneValue(v any) any {
	if a, ok := v.(*Array); ok && a != nil {
		return a.Clone()
	}
	return v
}

// Merge is array_merge: integer keys are renumbered and string keys overwrite.
func (a *Array) Merge(others ...*Array) *Array {
	merged := NewArray()
	for _, other := range append([]*Array{a}, others...) {
		for _, k := range other.Keys() {
			if _, isInt := k.(int); isInt {
				merged.Append(other.values[k])
			} else {
				merged.Set(k, other.values[k])
			}
		}
	}
	return merged
}

// Union is the + operator: the first value of a key wins.
func (a *Array) Union(other *Array) {
	for _, k := range other.Keys() {
		if !a.Has(k) {
			a.Set(k, other.values[k])
		}
	}
}

// IsList is array_is_list.
func (a *Array) IsList() bool {
	for i, k := range a.Keys() {
		if k != i {
			return false
		}
	}
	return true
}

// Filter keeps the keys of the values that keep accepts.
func (a *Array) Filter(keep func(key, value any) bool) *Array {
	filtered := NewArray()
	for _, k := range a.Keys() {
		if keep(k, a.values[k]) {
			filtered.Set(k, a.values[k])
		}
	}
	return filtered
}

// SortValues is Collection::sort without a callback: it is stable and keeps the keys.
func (a *Array) SortValues() *Array {
	keys := a.Keys()
	slices.SortStableFunc(keys, func(x, y any) int { return Compare(a.values[x], a.values[y]) })
	sorted := NewArray()
	for _, k := range keys {
		sorted.Set(k, a.values[k])
	}
	return sorted
}
