// Package phpvalue reproduces the PHP array and string semantics that reach
// JSON responses: insertion order, list detection and numeric string ordering.
package phpvalue

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Map is a PHP array with string keys. It keeps the insertion order, which
// carries meaning in an exported coolify.json file.
type Map struct {
	keys   []string
	values map[string]any
}

func New(pairs ...any) *Map {
	m := &Map{values: map[string]any{}}
	for i := 0; i+1 < len(pairs); i += 2 {
		m.Set(pairs[i].(string), pairs[i+1])
	}
	return m
}

func (m *Map) Set(key string, value any) {
	if _, ok := m.values[key]; !ok {
		m.keys = append(m.keys, key)
	}
	m.values[key] = Plain(value)
}

// Plain is the value behind a pointer to a scalar, such as a nullable column of app/models. PHP has no such pointers.
func Plain(value any) any {
	switch v := value.(type) {
	case *string:
		return Nullable(v)
	case *int64:
		return Nullable(v)
	case *bool:
		return Nullable(v)
	case *float64:
		return Nullable(v)
	}
	return value
}

func (m *Map) Get(key string) any {
	if m == nil {
		return nil
	}
	return m.values[key]
}

func (m *Map) Has(key string) bool {
	if m == nil {
		return false
	}
	_, ok := m.values[key]
	return ok
}

func (m *Map) Delete(keys ...string) {
	for _, key := range keys {
		if m.Has(key) {
			delete(m.values, key)
			m.keys = slices.DeleteFunc(m.keys, func(k string) bool { return k == key })
		}
	}
}

func (m *Map) Len() int {
	if m == nil {
		return 0
	}
	return len(m.keys)
}

// Keys returns a copy, so a loop can delete entries.
func (m *Map) Keys() []string {
	if m == nil {
		return nil
	}
	return slices.Clone(m.keys)
}

// Child returns a nested array, or nil when the value has another type.
func (m *Map) Child(key string) *Map {
	child, _ := m.Get(key).(*Map)
	return child
}

// At is data_get() for keys of objects. It is nil when a key is missing or a value on the way is not an object.
func At(value any, path ...string) any {
	for _, key := range path {
		m, _ := value.(*Map)
		value = m.Get(key)
	}
	return value
}

// Dig is At for a dotted path.
func Dig(value any, path string) any { return At(value, strings.Split(path, ".")...) }

// SetPath is data_set() for a dotted path without wildcards.
func (m *Map) SetPath(path string, value any) {
	head, rest, nested := strings.Cut(path, ".")
	if !nested {
		m.Set(head, value)
		return
	}
	child := m.Child(head)
	if child == nil {
		child = New()
		m.Set(head, child)
	}
	child.SetPath(rest, value)
}

// Sort is ksort() with the default flags.
func (m *Map) Sort() *Map {
	slices.SortStableFunc(m.keys, Compare)
	return m
}

// MarshalJSON writes a list when the keys are 0..n-1 in order, as json_encode
// does. An empty array is therefore always [].
func (m *Map) MarshalJSON() ([]byte, error) {
	if m == nil {
		return []byte("null"), nil
	}
	list := true
	for i, key := range m.keys {
		if key != strconv.Itoa(i) {
			list = false
			break
		}
	}
	var out bytes.Buffer
	open, end := byte('{'), byte('}')
	if list {
		open, end = '[', ']'
	}
	out.WriteByte(open)
	for i, key := range m.keys {
		if i > 0 {
			out.WriteByte(',')
		}
		if !list {
			name, err := json.Marshal(key)
			if err != nil {
				return nil, err
			}
			out.Write(name)
			out.WriteByte(':')
		}
		value, err := json.Marshal(m.values[key])
		if err != nil {
			return nil, err
		}
		out.Write(value)
	}
	out.WriteByte(end)
	return out.Bytes(), nil
}

// Decode is json_decode($raw, true). Numbers keep their source text, so 1.0
// stays a float in the response.
func Decode(raw []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	value, err := decode(d)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("trailing JSON data")
	}
	return value, nil
}

func decode(d *json.Decoder) (any, error) {
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('['):
		items := []any{}
		for d.More() {
			item, err := decode(d)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		_, err = d.Token()
		return items, err
	case json.Delim('{'):
		m := New()
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, err
			}
			value, err := decode(d)
			if err != nil {
				return nil, err
			}
			m.Set(key.(string), value)
		}
		_, err = d.Token()
		return m, err
	}
	return token, nil
}

// Compare is the PHP 8 <=> operator for two strings: numeric strings compare
// as numbers and all others by bytes.
func Compare(a, b string) int {
	x, numericA := numeric(a)
	y, numericB := numeric(b)
	if numericA && numericB {
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	}
	return strings.Compare(a, b)
}

const space = " \t\n\r\v\f"

func numeric(s string) (float64, bool) {
	s = strings.Trim(s, space)
	// ParseFloat also accepts hex, underscores, infinities and NaN.
	if s == "" || strings.ContainsFunc(s, func(r rune) bool {
		return !strings.ContainsRune("0123456789+-.eE", r)
	}) {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil || errors.Is(err, strconv.ErrRange)
}
