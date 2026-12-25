// Package phpserialize reads and writes PHP serialize() payloads. [Parse] accepts only scalars and arrays. Every value
// that Go shares with PHP through the cache uses it. [ParseInert] also keeps objects and references, for the browser
// sessions that PHP owns.
package phpserialize

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Kind is the type of a [Value].
type Kind byte

const (
	Null Kind = iota
	Bool
	Int
	Float
	String
	Array
	// Object and Enum are inert. The parser keeps the class name and the stored
	// properties so that PHP reads them back unchanged. No class code runs in Go.
	Object
	Enum
	// alias is a second occurrence of an earlier value (r: or R: in the payload).
	alias
)

// Key is a PHP array key: an integer, or a string that is not a canonical integer.
type Key struct {
	name  string
	index int64
	isInt bool
}

// Name converts a string key as PHP does, so "5" and 5 are the same key.
func Name(name string) Key {
	if n, err := strconv.ParseInt(name, 10, 64); err == nil && strconv.FormatInt(n, 10) == name {
		return Key{index: n, isInt: true}
	}
	return Key{name: name}
}

func (k Key) String() string {
	if k.isInt {
		return strconv.FormatInt(k.index, 10)
	}
	return k.name
}

// Index returns an integer key.
func (k Key) Index() (int64, bool) { return k.index, k.isInt }

type Item struct {
	Key   Key
	Value *Value
}

// Value is one node of a PHP-serialized payload.
type Value struct {
	kind   Kind
	text   string // string bytes, float text, class name or enum case
	number int64  // integer, or 1 for true
	items  []Item
	target *Value // of an alias
	mark   byte   // r or R of an alias
}

func Nil() *Value           { return &Value{} }
func Text(s string) *Value  { return &Value{kind: String, text: s} }
func Number(n int64) *Value { return &Value{kind: Int, number: n} }
func List(v ...*Value) *Value {
	list := &Value{kind: Array}
	for i, item := range v {
		list.items = append(list.items, Item{Key{index: int64(i), isInt: true}, item})
	}
	return list
}

// Inert returns an object that Go never builds itself except in the session, for example a ViewErrorBag.
func Inert(class string) *Value { return &Value{kind: Object, text: class} }

func Boolean(b bool) *Value {
	v := &Value{kind: Bool}
	if b {
		v.number = 1
	}
	return v
}

// Ordered is an array with an own key order, for example a phpvalue.Map.
type Ordered interface {
	Keys() []string
	Get(key string) any
}

// From converts scalars, slices and maps. The keys of a Go map are sorted. It panics on other types, which are a programming error.
func From(value any) *Value {
	switch v := value.(type) {
	case nil:
		return Nil()
	case *Value:
		return v
	case bool:
		return Boolean(v)
	case int:
		return Number(int64(v))
	case int64:
		return Number(v)
	case string:
		return Text(v)
	case float64:
		return &Value{kind: Float, text: formatFloat(v)}
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return Number(n)
		}
		f, _ := v.Float64()
		return &Value{kind: Float, text: formatFloat(f)}
	case []string:
		list := List()
		for _, item := range v {
			list.Append(Text(item))
		}
		return list
	case []any:
		list := List()
		for _, item := range v {
			list.Append(From(item))
		}
		return list
	case Ordered:
		m := List()
		for _, key := range v.Keys() {
			m.Set(key, From(v.Get(key)))
		}
		return m
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		m := List()
		for _, key := range keys {
			m.Set(key, From(v[key]))
		}
		return m
	}
	panic(fmt.Sprintf("phpserialize: cannot store a %T", value))
}

func formatFloat(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "INF"
	case math.IsInf(f, -1):
		return "-INF"
	case math.IsNaN(f):
		return "NAN"
	}
	return strconv.FormatFloat(f, 'G', -1, 64)
}

func (v *Value) resolve() *Value {
	if v != nil && v.kind == alias {
		return v.target
	}
	return v
}

func (v *Value) Kind() Kind {
	if v = v.resolve(); v == nil {
		return Null
	}
	return v.kind
}

// Str returns the bytes of a string value.
func (v *Value) Str() (string, bool) {
	if v.Kind() != String {
		return "", false
	}
	return v.resolve().text, true
}

// Integer returns an integer value.
func (v *Value) Integer() (int64, bool) {
	if v.Kind() != Int {
		return 0, false
	}
	return v.resolve().number, true
}

// Truthy is PHP's conversion to bool.
func (v *Value) Truthy() bool {
	v = v.resolve()
	switch v.Kind() {
	case Null:
		return false
	case Bool, Int:
		return v.number != 0
	case Float:
		f, err := strconv.ParseFloat(v.text, 64)
		return err != nil || f != 0
	case String:
		return v.text != "" && v.text != "0"
	case Array:
		return len(v.items) != 0
	}
	return true
}

// Items returns the entries of an array.
func (v *Value) Items() []Item {
	if v.Kind() != Array {
		return nil
	}
	return v.resolve().items
}

func (v *Value) at(key Key) *Value {
	for _, item := range v.resolve().items {
		if item.Key == key {
			return item.Value
		}
	}
	return nil
}

// Get returns an array entry, or nil.
func (v *Value) Get(key string) *Value {
	if v.Kind() != Array {
		return nil
	}
	return v.at(Name(key))
}

// Set replaces or appends an array entry.
func (v *Value) Set(key string, value *Value) {
	array, name := v.resolve(), Name(key)
	for i := range array.items {
		if array.items[i].Key == name {
			array.items[i].Value = value
			return
		}
	}
	array.items = append(array.items, Item{name, value})
}

// Append adds a value under the next integer key.
func (v *Value) Append(value *Value) {
	array, next := v.resolve(), int64(0)
	for _, item := range array.items {
		if item.Key.isInt && item.Key.index >= next {
			next = item.Key.index + 1
		}
	}
	array.items = append(array.items, Item{Key{index: next, isInt: true}, value})
}

// Delete removes an array entry.
func (v *Value) Delete(key string) {
	if v.Kind() != Array {
		return
	}
	array, name := v.resolve(), Name(key)
	array.items = slices.DeleteFunc(array.items, func(item Item) bool { return item.Key == name })
}

// Protected reads a protected property of an object of the class. PHP stores its name with a NUL-wrapped star prefix.
func (v *Value) Protected(class, name string) *Value {
	object := v.resolve()
	if object.Kind() != Object || object.text != class {
		return nil
	}
	return object.at(protected(name))
}

// WithProtected appends a protected property to an [Inert] object.
func (v *Value) WithProtected(name string, value *Value) *Value {
	v.items = append(v.items, Item{protected(name), value})
	return v
}

// Class returns the class of an inert object, or "Class:Case" of an enum case.
func (v *Value) Class() string {
	if kind := v.Kind(); kind != Object && kind != Enum {
		return ""
	}
	return v.resolve().text
}

// Property reads a property of an inert object. PHP puts the scope of a protected or private one in front of its name.
func (v *Value) Property(name string) *Value {
	if v.Kind() != Object {
		return nil
	}
	for _, item := range v.resolve().items {
		if key := item.Key.String(); key[strings.LastIndexByte(key, 0)+1:] == name {
			return item.Value
		}
	}
	return nil
}

// Properties lists the properties of an inert object with their plain names.
func (v *Value) Properties() []Item {
	if v.Kind() != Object {
		return nil
	}
	var items []Item
	for _, item := range v.resolve().items {
		key := item.Key.String()
		items = append(items, Item{Name(key[strings.LastIndexByte(key, 0)+1:]), item.Value})
	}
	return items
}

func protected(name string) Key { return Key{name: "\x00*\x00" + name} }

// MarshalJSON encodes arrays as json_encode does: a list only for the keys 0 to n-1 in order.
func (v *Value) MarshalJSON() ([]byte, error) {
	if v.kind == alias && v.target.kind == Array {
		return nil, errors.New("phpserialize: an array reference can be recursive")
	}
	v = v.resolve()
	switch v.Kind() {
	case Null:
		return []byte("null"), nil
	case Bool:
		return strconv.AppendBool(nil, v.number != 0), nil
	case Int:
		return strconv.AppendInt(nil, v.number, 10), nil
	case Float:
		f, err := strconv.ParseFloat(v.text, 64)
		if err != nil {
			return nil, err
		}
		return json.Marshal(f)
	case String:
		return json.Marshal(v.text)
	case Array:
	default:
		return nil, errors.New("phpserialize: an object has no JSON form in Go")
	}
	list := true
	for i, item := range v.items {
		if !item.Key.isInt || item.Key.index != int64(i) {
			list = false
			break
		}
	}
	open, end := byte('['), byte(']')
	if !list {
		open, end = '{', '}'
	}
	out := []byte{open}
	for i, item := range v.items {
		if i > 0 {
			out = append(out, ',')
		}
		if !list {
			key, err := json.Marshal(item.Key.String())
			if err != nil {
				return nil, err
			}
			out = append(append(out, key...), ':')
		}
		value, err := json.Marshal(item.Value)
		if err != nil {
			return nil, err
		}
		out = append(out, value...)
	}
	return append(out, end), nil
}

var errPayload = errors.New("phpserialize: unsupported PHP payload")

// Limits of one payload. The largest shared value is the list of service templates.
const (
	maxPayload = 8 << 20
	maxDepth   = 128
)

type parser struct {
	in    string
	inert bool     // keep objects, enum cases and references
	slots []*Value // values in the order that PHP numbers them for r: and R:
}

// Parse reads the output of PHP serialize(). It accepts scalars and arrays. It refuses objects, enum cases, references,
// bytes after the value and every malformed length or key.
func Parse(in string) (*Value, error) { return parse(&parser{in: in}) }

// ParseInert also keeps plain objects, enum cases and references. It refuses custom-serialized objects (C:).
func ParseInert(in string) (*Value, error) { return parse(&parser{in: in, inert: true}) }

func parse(p *parser) (*Value, error) {
	if len(p.in) > maxPayload {
		return nil, errPayload
	}
	v, err := p.value(0)
	if err != nil || p.in != "" {
		return nil, errPayload
	}
	return v, nil
}

func (p *parser) take(prefix string) bool {
	rest, ok := strings.CutPrefix(p.in, prefix)
	if ok {
		p.in = rest
	}
	return ok
}

func (p *parser) until(end byte) (string, bool) {
	// Every number and float ends within a few bytes. Do not scan a large payload for the delimiter.
	i := strings.IndexByte(p.in[:min(len(p.in), 64)], end)
	if i < 0 {
		return "", false
	}
	text := p.in[:i]
	p.in = p.in[i+1:]
	return text, true
}

func (p *parser) integer(end byte) (int64, bool) {
	text, ok := p.until(end)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(text, 10, 64)
	return n, err == nil && strconv.FormatInt(n, 10) == text
}

// quoted reads <length>:"<bytes>".
func (p *parser) quoted() (string, bool) {
	n, ok := p.integer(':')
	if !ok || n < 0 || !p.take(`"`) || n >= int64(len(p.in)) {
		return "", false
	}
	text := p.in[:n]
	p.in = p.in[n:]
	return text, p.take(`"`)
}

func (p *parser) value(depth int) (*Value, error) {
	if depth > maxDepth || len(p.in) < 2 {
		return nil, errPayload
	}
	tag := p.in[0]
	if p.take("N;") {
		v := Nil()
		p.slots = append(p.slots, v)
		return v, nil
	}
	if p.in[1] != ':' || !p.inert && !strings.ContainsRune("bidsa", rune(tag)) {
		return nil, errPayload
	}
	p.in = p.in[2:]
	v := &Value{}
	if tag != 'R' {
		p.slots = append(p.slots, v)
	}
	ok := false
	switch tag {
	case 'b':
		v.kind = Bool
		v.number, ok = p.integer(';')
		ok = ok && (v.number == 0 || v.number == 1)
	case 'i':
		v.kind = Int
		v.number, ok = p.integer(';')
	case 'd':
		v.kind = Float
		if v.text, ok = p.until(';'); ok {
			_, err := strconv.ParseFloat(v.text, 64)
			ok = err == nil && !strings.ContainsAny(v.text, "xX_pP")
		}
	case 's':
		v.kind = String
		v.text, ok = p.quoted()
		ok = ok && p.take(";")
	case 'E':
		v.kind = Enum
		v.text, ok = p.quoted()
		ok = ok && p.take(";")
	case 'r', 'R':
		n, valid := p.integer(';')
		if !valid || n < 1 || n > int64(len(p.slots)) || p.slots[n-1] == v {
			return nil, errPayload
		}
		v.kind, v.mark, v.target = alias, tag, p.slots[n-1].resolve()
		ok = v.target.kind != alias && (tag == 'R' || v.target.kind == Object || v.target.kind == Enum)
	case 'O':
		v.kind = Object
		v.text, ok = p.quoted()
		if ok = ok && p.take(":"); ok {
			return v, p.entries(v, depth)
		}
	case 'a':
		v.kind = Array
		return v, p.entries(v, depth)
	}
	if !ok {
		return nil, errPayload
	}
	return v, nil
}

func (p *parser) entries(v *Value, depth int) error {
	n, ok := p.integer(':')
	// The shortest entry is i:0;N; with 6 bytes.
	if !ok || n < 0 || n > int64(len(p.in)/6) || !p.take("{") {
		return errPayload
	}
	seen := make(map[Key]bool, n)
	for range n {
		var key Key
		switch {
		case p.take("i:"):
			key.isInt = true
			key.index, ok = p.integer(';')
		case p.take("s:"):
			key.name, ok = p.quoted()
			// PHP writes an integer-like array key as an integer.
			ok = ok && p.take(";") && (v.kind == Object || !Name(key.name).isInt)
		default:
			ok = false
		}
		if !ok || seen[key] {
			return errPayload
		}
		seen[key] = true
		item, err := p.value(depth + 1)
		if err != nil {
			return err
		}
		v.items = append(v.items, Item{key, item})
	}
	if !p.take("}") {
		return errPayload
	}
	return nil
}

type encoder struct {
	out   strings.Builder
	slots map[*Value]int
	next  int
}

// Encode writes the value for PHP unserialize(). It renumbers the references, because an edit before a
// reference moves the values that it counts.
func (v *Value) Encode() string {
	e := &encoder{slots: map[*Value]int{}}
	e.value(v)
	return e.out.String()
}

func (e *encoder) text(s string) {
	e.out.WriteString("s:" + strconv.Itoa(len(s)) + `:"` + s + `";`)
}

func (e *encoder) value(v *Value) {
	if v.kind == alias {
		if slot, seen := e.slots[v.target]; seen {
			// PHP numbers an r: like a value of its own. It does not number an R:.
			if v.mark == 'r' {
				e.next++
			}
			e.out.WriteString(string(v.mark) + ":" + strconv.Itoa(slot) + ";")
			return
		}
		// The first occurrence was removed. This one takes its place.
		v = v.target
	}
	e.next++
	e.slots[v] = e.next
	switch v.kind {
	case Null:
		e.out.WriteString("N;")
	case Bool:
		e.out.WriteString("b:" + strconv.FormatInt(v.number, 10) + ";")
	case Int:
		e.out.WriteString("i:" + strconv.FormatInt(v.number, 10) + ";")
	case Float:
		e.out.WriteString("d:" + v.text + ";")
	case String:
		e.text(v.text)
	case Enum:
		e.out.WriteString("E:" + strconv.Itoa(len(v.text)) + `:"` + v.text + `";`)
	case Object:
		e.out.WriteString("O:" + strconv.Itoa(len(v.text)) + `:"` + v.text + `":`)
		e.entries(v)
	case Array:
		e.out.WriteString("a:")
		e.entries(v)
	}
}

func (e *encoder) entries(v *Value) {
	e.out.WriteString(strconv.Itoa(len(v.items)) + ":{")
	for _, item := range v.items {
		if item.Key.isInt {
			e.out.WriteString("i:" + strconv.FormatInt(item.Key.index, 10) + ";")
		} else {
			e.text(item.Key.name)
		}
		e.value(item.Value)
	}
	e.out.WriteString("}")
}
