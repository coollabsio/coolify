package apiwrite

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/internal/phpvalue"
)

// Map is a PHP array with string keys. Its order reaches audit events and
// error lists. JSON lists are []any.
type Map = phpvalue.Map

// M builds an ordered map from key, value pairs.
func M(pairs ...any) *Map { return phpvalue.New(pairs...) }

// Decode is json_decode($raw, true). Integers become int64 and other numbers
// float64, so rules and casts see the PHP type.
func Decode(raw []byte) (any, error) {
	d := jsontext.NewDecoder(bytes.NewReader(raw), jsontext.AllowDuplicateNames(true))
	value, err := decode(d)
	if err != nil {
		return nil, err
	}
	if _, err := d.ReadToken(); err != io.EOF {
		return nil, errors.New("trailing JSON data")
	}
	return value, nil
}

func decode(d *jsontext.Decoder) (any, error) {
	if d.StackDepth() > 512 {
		return nil, errors.New("JSON nesting exceeds the PHP limit")
	}
	if d.PeekKind() == '0' {
		raw, err := d.ReadValue()
		if err != nil {
			return nil, err
		}
		if n, err := strconv.ParseInt(string(raw), 10, 64); err == nil && string(raw) != "-0" {
			return n, nil
		}
		f, err := strconv.ParseFloat(string(raw), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return nil, err
		}
		return f, nil
	}
	token, err := d.ReadToken()
	if err != nil {
		return nil, err
	}
	switch token.Kind() {
	case 'n':
		return nil, nil
	case 't', 'f':
		return token.Bool(), nil
	case '"':
		return token.String(), nil
	case '[':
		list := []any{}
		for d.PeekKind() != ']' {
			item, err := decode(d)
			if err != nil {
				return nil, err
			}
			list = append(list, item)
		}
		_, err = d.ReadToken()
		return list, err
	default:
		m := M()
		for d.PeekKind() != '}' {
			key, err := d.ReadToken()
			if err != nil {
				return nil, err
			}
			name := key.String()
			// json_decode refuses property names that start with NUL.
			if strings.HasPrefix(name, "\x00") {
				return nil, errors.New("invalid property name")
			}
			value, err := decode(d)
			if err != nil {
				return nil, err
			}
			m.Set(name, value)
		}
		_, err = d.ReadToken()
		return m, err
	}
}

// Encode is json_encode() with its default flags: escaped slashes and escaped
// non-ASCII characters. Types other than PHP values use encoding/json.
func Encode(value any) ([]byte, error) { return appendJSON(nil, value) }

func appendJSON(out []byte, value any) ([]byte, error) {
	var err error
	switch v := value.(type) {
	case nil:
		return append(out, "null"...), nil
	case bool:
		return strconv.AppendBool(out, v), nil
	case int:
		return strconv.AppendInt(out, int64(v), 10), nil
	case int64:
		return strconv.AppendInt(out, v, 10), nil
	case float64:
		if math.IsInf(v, 0) || math.IsNaN(v) {
			return nil, errors.New("cannot encode infinity")
		}
		return append(out, strings.Replace(floatString(v, 0), "E", "e", 1)...), nil
	case string:
		return appendString(out, v), nil
	case *string:
		if v == nil {
			return append(out, "null"...), nil
		}
		return appendString(out, *v), nil
	case []string:
		list := make([]any, len(v))
		for i := range v {
			list[i] = v[i]
		}
		return appendJSON(out, list)
	case []any:
		out = append(out, '[')
		for i, item := range v {
			if i > 0 {
				out = append(out, ',')
			}
			if out, err = appendJSON(out, item); err != nil {
				return nil, err
			}
		}
		return append(out, ']'), nil
	case *Map:
		if v == nil {
			return append(out, "null"...), nil
		}
		list := isList(v)
		out = append(out, map[bool]byte{true: '[', false: '{'}[list])
		for i, key := range v.Keys() {
			if i > 0 {
				out = append(out, ',')
			}
			if !list {
				out = append(appendString(out, key), ':')
			}
			if out, err = appendJSON(out, v.Get(key)); err != nil {
				return nil, err
			}
		}
		return append(out, map[bool]byte{true: ']', false: '}'}[list]), nil
	case json.RawMessage:
		return append(out, v...), nil
	case *Errors:
		return appendJSON(out, v.fields)
	}
	raw, err := json.Marshal(value)
	return append(out, raw...), err
}

// An empty PHP array and one with the keys 0..n-1 in order are JSON lists.
func isList(m *Map) bool {
	for i, key := range m.Keys() {
		if key != strconv.Itoa(i) {
			return false
		}
	}
	return true
}

func appendString(out []byte, s string) []byte {
	const hex = "0123456789abcdef"
	unit := func(r rune) {
		out = append(out, '\\', 'u', hex[r>>12&15], hex[r>>8&15], hex[r>>4&15], hex[r&15])
	}
	out = append(out, '"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\' || r == '/':
			out = append(out, '\\', byte(r))
		case r == '\n':
			out = append(out, '\\', 'n')
		case r == '\r':
			out = append(out, '\\', 'r')
		case r == '\t':
			out = append(out, '\\', 't')
		case r == '\b':
			out = append(out, '\\', 'b')
		case r == '\f':
			out = append(out, '\\', 'f')
		case r < 0x20 || r > 0x7e && r <= 0xffff && r != 0x7f:
			unit(r)
		case r > 0xffff:
			r -= 0x10000
			unit(0xd800 + r>>10)
			unit(0xdc00 + r&0x3ff)
		default:
			out = append(out, byte(r))
		}
	}
	return append(out, '"')
}

// floatString is php_gcvt. Precision 14 is the (string) cast and 0 is the
// shortest form that json_encode writes.
func floatString(f float64, precision int) string {
	if f == 0 {
		if math.Signbit(f) {
			return "-0"
		}
		return "0"
	}
	limit := 17
	if precision > 0 {
		limit = precision
	}
	mantissa, exponent, _ := strings.Cut(strconv.FormatFloat(f, 'e', precision-1, 64), "e")
	if strings.Contains(mantissa, ".") {
		mantissa = strings.TrimRight(strings.TrimRight(mantissa, "0"), ".")
	}
	e, _ := strconv.Atoi(exponent)
	if e >= -4 && e < limit {
		rounded, _ := strconv.ParseFloat(mantissa+"e"+exponent, 64)
		return strconv.FormatFloat(rounded, 'f', -1, 64)
	}
	if !strings.Contains(mantissa, ".") {
		mantissa += ".0"
	}
	return fmt.Sprintf("%sE%+d", mantissa, e)
}

// String is the (string) cast of a scalar. Arrays give "Array".
func String(value any) string {
	switch v := phpvalue.Plain(value).(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		if v {
			return "1"
		}
		return ""
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return floatString(v, 14)
	}
	return "Array"
}

// Bool is the (bool) cast.
func Bool(value any) bool {
	switch v := phpvalue.Plain(value).(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != "" && v != "0"
	case int:
		return v != 0
	case int64:
		return v != 0
	case float64:
		return v != 0
	case []any:
		return len(v) > 0
	case *Map:
		return v.Len() > 0
	}
	return true
}

var leadingNumber = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?`)

// Int is the (int) cast.
func Int(value any) int64 {
	switch v := phpvalue.Plain(value).(type) {
	case int:
		return int64(v)
	case int64:
		return v
	case float64:
		return int64(v)
	case string:
		text := strings.TrimSpace(leadingNumber.FindString(v))
		if n, err := strconv.ParseInt(text, 10, 64); err == nil {
			return n
		}
		// PHP stops at the limits of int64.
		switch f, _ := strconv.ParseFloat(text, 64); {
		case f >= math.MaxInt64:
			return math.MaxInt64
		case f <= math.MinInt64:
			return math.MinInt64
		default:
			return int64(f)
		}
	}
	if Bool(value) {
		return 1
	}
	return 0
}

// Float is the (float) cast.
func Float(value any) float64 {
	switch v := phpvalue.Plain(value).(type) {
	case float64:
		return v
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(leadingNumber.FindString(v)), 64)
		return f
	}
	return float64(Int(value))
}

func isNumeric(value any) bool {
	switch v := value.(type) {
	case int, int64, float64:
		return true
	case string:
		match := leadingNumber.FindString(v)
		return match != "" && strings.Trim(v[len(match):], " \t\n\r\v\f") == ""
	}
	return false
}

// Blank is the blank() helper: null, whitespace, or an empty array.
func Blank(value any) bool {
	switch v := phpvalue.Plain(value).(type) {
	case nil:
		return true
	case string:
		return phpvalue.Trim(v) == ""
	case []any:
		return len(v) == 0
	case *Map:
		return v.Len() == 0
	}
	return false
}

// Lower is strtolower(), which changes only ASCII letters.
func Lower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 32
		}
		return r
	}, s)
}

// Trim is Str::trim(), which TrimStrings uses. It also removes invisible characters.
func Trim(value string) string {
	const invisible = "\x00\u00ad\u034f\u061c\u115f\u1160\u17b4\u17b5\u180e\u200b\u200c\u200d\u200e\u200f" +
		"\u2060\u2061\u2062\u2063\u2064\u2065\u206a\u206b\u206c\u206d\u206e\u206f\u2800\u3164\ufeff\uffa0" +
		"\U0001d159\U0001d173\U0001d174\U0001d175\U0001d176\U0001d177\U0001d178\U0001d179\U0001d17a\U000e0020"
	return strings.TrimFunc(value, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(invisible, r) })
}

// StripTags is strip_tags() without allowed tags. It ports the state machine
// of php_strip_tags_ex, so quotes, comments and a lone "<" behave as in PHP.
func StripTags(s string) string {
	const (
		text = iota
		html
		php
		decl
		comment
	)
	var out []byte
	state, depth, paren := text, 0, 0
	var quote, last byte
	at := func(i int) byte {
		if i >= 0 && i < len(s) {
			return s[i]
		}
		return 0
	}
	space := func(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch state {
		case text:
			switch {
			case c == 0:
			case c == '<' && !space(at(i+1)):
				state, last = html, '<'
			case c == '<':
				out = append(out, c)
			case c == '>' && depth > 0:
				depth--
			default:
				out = append(out, c)
			}
		case html:
			switch {
			case c == 0:
			case c == '<' && quote == 0 && !space(at(i+1)):
				depth++
			case c == '>' && depth > 0:
				if quote == 0 {
					depth--
				}
			case c == '>' && quote == 0:
				state, last = text, 0
			case (c == '"' || c == '\'') && i > 0 && (quote == 0 || c == quote):
				if quote != 0 {
					quote = 0
				} else {
					quote = c
				}
			case c == '!' && last == '<' && at(i-1) == '<':
				state, last = decl, c
			case c == '?' && at(i-1) == '<':
				state, paren = php, 0
			}
		case php:
			switch c {
			case '(':
				if last != '"' && last != '\'' {
					last = '('
					paren++
				}
			case ')':
				if last != '"' && last != '\'' {
					last = ')'
					paren--
				}
			case '>':
				if depth > 0 {
					depth--
				} else if quote == 0 && paren == 0 && at(i-1) == '?' {
					state, last = text, 0
				}
			case '"', '\'':
				if at(i-1) != '\\' {
					if last == c {
						last = 0
					} else if last != '\\' {
						last = c
					}
					if quote == 0 {
						quote = c
					} else if quote == c {
						quote = 0
					}
				}
			}
		case decl:
			switch {
			case c == '>' && depth > 0:
				depth--
			case c == '>' && quote == 0:
				state, last = text, 0
			case (c == '"' || c == '\'') && at(i-1) != '\\' && (quote == 0 || c == quote):
				if quote != 0 {
					quote = 0
				} else {
					quote = c
				}
			case c == '-' && i >= 2 && s[i-1] == '-' && s[i-2] == '!':
				state = comment
			}
		case comment:
			if c == '>' && quote == 0 && i >= 2 && s[i-1] == '-' && s[i-2] == '-' {
				state, last, depth = text, 0, 0
			}
		}
	}
	return string(out)
}

// snake is Str::snake().
func snake(s string) string {
	var out []rune
	word := true
	plain := strings.Trim(s, "abcdefghijklmnopqrstuvwxyz") == ""
	for _, r := range s {
		if unicode.IsSpace(r) {
			word = true
			continue
		}
		if word && !plain && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		word = false
		if r >= 'A' && r <= 'Z' && len(out) > 0 {
			out = append(out, '_')
		}
		out = append(out, unicode.ToLower(r))
	}
	return string(out)
}

var spaces = regexp.MustCompile(`\s+`)

// Headline is Str::headline().
func Headline(s string) string {
	words := spaces.Split(s, -1)
	if len(words) == 1 {
		words = nil
		start := 0
		for i, r := range s {
			if i > start && unicode.Is(unicode.Lu, r) {
				words = append(words, s[start:i])
				start = i
			}
		}
		words = append(words, s[start:])
	}
	for i, word := range words {
		words[i] = titleCase(word)
	}
	words = strings.FieldsFunc(strings.Join(words, "_"), func(r rune) bool { return strings.ContainsRune("-_ ", r) })
	// array_filter() also drops "0".
	return strings.Join(slices.DeleteFunc(words, func(word string) bool { return word == "0" }), " ")
}

// titleCase is mb_convert_case(MB_CASE_TITLE): a letter after a digit starts a new word.
func titleCase(s string) string {
	inWord := false
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.In(r, unicode.Upper, unicode.Lower, unicode.Title):
			if inWord {
				return unicode.ToLower(r)
			}
			inWord = true
			return unicode.ToTitle(r)
		case strings.ContainsRune("'.:·’^`", r) || unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk):
		default:
			inWord = false
		}
		return r
	}, s)
}

// parseQuery is parse_str(). It keeps nested brackets and the last scalar.
func parseQuery(raw string) (*Map, bool) {
	params := M()
	for pair := range strings.SplitSeq(raw, "&") {
		key, value, _ := strings.Cut(pair, "=")
		key, keyErr := url.QueryUnescape(key)
		value, valueErr := url.QueryUnescape(value)
		if keyErr != nil || valueErr != nil || !utf8.ValidString(key) || !utf8.ValidString(value) {
			return nil, false
		}
		field, rest, nested := strings.Cut(strings.TrimLeft(key, " "), "[")
		if field == "" {
			continue
		}
		path := []string{strings.NewReplacer(".", "_", " ", "_").Replace(field)}
		for nested {
			name, after, closed := strings.Cut(rest, "]")
			if !closed {
				if len(path) == 1 {
					path[0] += "_" + rest
				}
				break
			}
			path = append(path, name)
			rest, nested = strings.CutPrefix(after, "[")
		}
		target := params
		for i, name := range path {
			if name == "" && i > 0 {
				name = nextIndex(target)
			}
			if i == len(path)-1 {
				target.Set(name, value)
				break
			}
			child := target.Child(name)
			if child == nil {
				child = M()
				target.Set(name, child)
			}
			target = child
		}
	}
	for _, key := range params.Keys() {
		params.Set(key, lists(params.Get(key)))
	}
	return params, true
}

func nextIndex(m *Map) string {
	next := 0
	for _, key := range m.Keys() {
		if n, err := strconv.Atoi(key); err == nil {
			next = max(next, n+1)
		}
	}
	return strconv.Itoa(next)
}

// lists turns list-shaped maps into []any, the form that Decode gives.
func lists(value any) any {
	m, ok := value.(*Map)
	if !ok {
		return value
	}
	items := make([]any, 0, m.Len())
	for _, key := range m.Keys() {
		item := lists(m.Get(key))
		m.Set(key, item)
		items = append(items, item)
	}
	if isList(m) {
		return items
	}
	return m
}

// identical is === for decoded values. The key order counts.
func identical(a, b any) bool {
	switch x := a.(type) {
	case *Map:
		y, ok := b.(*Map)
		return ok && slices.Equal(x.Keys(), y.Keys()) && !slices.ContainsFunc(x.Keys(), func(k string) bool { return !identical(x.Get(k), y.Get(k)) })
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, identical)
	}
	switch b.(type) {
	case *Map, []any:
		return false
	}
	return a == b
}
