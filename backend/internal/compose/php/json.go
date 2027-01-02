package php

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
)

// EncodeJSON is json_encode() without flags.
func EncodeJSON(v any) string {
	var b strings.Builder
	encodeJSON(&b, v)
	return b.String()
}

func encodeJSON(b *strings.Builder, v any) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case int:
		b.WriteString(strconv.Itoa(x))
	case float64:
		b.WriteString(jsonFloat(x))
	case string:
		encodeJSONString(b, x)
	case *Array:
		list := x.IsList()
		open, end := "{", "}"
		if list {
			open, end = "[", "]"
		}
		b.WriteString(open)
		for i, key := range x.Keys() {
			if i > 0 {
				b.WriteByte(',')
			}
			if !list {
				encodeJSONString(b, String(key))
				b.WriteByte(':')
			}
			encodeJSON(b, x.Get(key))
		}
		b.WriteString(end)
	}
}

// jsonFloat writes the shortest digits, the default of the "serialize_precision" setting.
func jsonFloat(f float64) string {
	mantissa, exponentText, _ := strings.Cut(strconv.FormatFloat(f, 'e', -1, 64), "e")
	exponent, _ := strconv.Atoi(exponentText)
	if f == 0 || (exponent >= -4 && exponent < 17) {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	if !strings.Contains(mantissa, ".") {
		mantissa += ".0"
	}
	return fmt.Sprintf("%se%+d", mantissa, exponent)
}

func encodeJSONString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\' || r == '/':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r > 0xFFFF:
			high, low := utf16.EncodeRune(r)
			fmt.Fprintf(b, `\u%04x\u%04x`, high, low)
		case r < 0x20 || r > 0x7e+1:
			fmt.Fprintf(b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}

// DecodeJSON is json_decode() to arrays. It returns nil for invalid JSON.
func DecodeJSON(s string) any {
	decoder := json.NewDecoder(strings.NewReader(s))
	decoder.UseNumber()
	value, err := decodeJSON(decoder)
	if err != nil {
		return nil
	}
	if _, err := decoder.Token(); err == nil {
		return nil
	}
	return value
}

func decodeJSON(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch t := token.(type) {
	case json.Delim:
		array := NewArray()
		for decoder.More() {
			var key any
			if t == '{' {
				if key, err = decoder.Token(); err != nil {
					return nil, err
				}
			}
			value, err := decodeJSON(decoder)
			if err != nil {
				return nil, err
			}
			if t == '{' {
				array.Set(key, value)
			} else {
				array.Append(value)
			}
		}
		_, err = decoder.Token()
		return array, err
	case json.Number:
		if n, err := strconv.Atoi(t.String()); err == nil {
			return n, nil
		}
		return t.Float64()
	}
	return token, nil
}

func ValidJSON(s string) bool { return json.Valid(bytes.TrimSpace([]byte(s))) }

func (a *Array) MarshalJSON() ([]byte, error) { return []byte(EncodeJSON(a)), nil }

func (a *Array) UnmarshalJSON(data []byte) error {
	decoded, ok := DecodeJSON(string(data)).(*Array)
	if !ok {
		return fmt.Errorf("not a JSON array or object: %.40s", data)
	}
	*a = *decoded
	return nil
}
