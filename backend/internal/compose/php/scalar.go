package php

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/internal/phpvalue"
)

// plain also takes the fields of app/models: pointers and int64.
func plain(v any) any {
	v = phpvalue.Plain(v)
	if n, ok := v.(int64); ok {
		return int(n)
	}
	return v
}

// String is the (string) cast.
func String(v any) string {
	switch x := plain(v).(type) {
	case nil:
		return ""
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case bool:
		if x {
			return "1"
		}
		return ""
	case float64:
		return floatString(x)
	case *Array:
		return "Array"
	}
	return ""
}

// floatString formats with 14 significant digits, the default of the "precision" setting.
func floatString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NAN"
	case math.IsInf(f, 1):
		return "INF"
	case math.IsInf(f, -1):
		return "-INF"
	case f == 0:
		if math.Signbit(f) {
			return "-0"
		}
		return "0"
	}
	mantissa, exponentText, _ := strings.Cut(strconv.FormatFloat(f, 'E', 13, 64), "E")
	exponent, _ := strconv.Atoi(exponentText)
	if exponent < -4 || exponent >= 14 {
		mantissa = strings.TrimRight(mantissa, "0")
		if strings.HasSuffix(mantissa, ".") {
			mantissa += "0"
		}
		sign := "+"
		if exponent < 0 {
			sign = ""
		}
		return mantissa + "E" + sign + strconv.Itoa(exponent)
	}
	text := strconv.FormatFloat(f, 'f', max(13-exponent, 0), 64)
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	return text
}

// Truthy is the (bool) cast.
func Truthy(v any) bool {
	switch x := plain(v).(type) {
	case nil:
		return false
	case string:
		return x != "" && x != "0"
	case int:
		return x != 0
	case bool:
		return x
	case float64:
		return x != 0
	case *Array:
		return x.Len() > 0
	}
	return true
}

// Blank is Laravel's blank().
func Blank(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return TrimSpace(x) == ""
	case *Array:
		return x.Len() == 0
	}
	return false
}

func IsString(v any) bool { _, ok := v.(string); return ok }
func IsArray(v any) bool  { _, ok := v.(*Array); return ok }
func IsInt(v any) bool    { _, ok := v.(int); return ok }
func IsBool(v any) bool   { _, ok := v.(bool); return ok }

func IsScalar(v any) bool { return v != nil && !IsArray(v) }

const whitespace = " \n\r\t\v\x00"

// TrimSpace is trim() without a character list.
func TrimSpace(s string) string  { return strings.Trim(s, whitespace) }
func TrimLeft(s string) string   { return strings.TrimLeft(s, whitespace) }
func TrimRight(s string) string  { return strings.TrimRight(s, whitespace) }
func isDigit(c byte) bool        { return c >= '0' && c <= '9' }
func isNumberSpace(c rune) bool  { return strings.ContainsRune(" \t\n\r\v\f", c) }
func numberTrim(s string) string { return strings.TrimFunc(s, isNumberSpace) }

// StrTrim is Str::trim(), which also removes Unicode white space.
func StrTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.Is(unicode.Z, r) || r == 0 || r == 0x200B || r == 0x200E || r == 0xFEFF
	})
}

// IsNumeric is is_numeric() for any value.
func IsNumeric(v any) bool {
	switch x := v.(type) {
	case int, float64:
		return true
	case string:
		n := len(numericPrefix(strings.TrimLeftFunc(x, isNumberSpace)))
		return n > 0 && strings.TrimLeftFunc(strings.TrimLeftFunc(x, isNumberSpace)[n:], isNumberSpace) == ""
	}
	return false
}

func numericPrefix(s string) string {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := 0
	for ; i < len(s) && isDigit(s[i]); i++ {
		digits++
	}
	if i < len(s) && s[i] == '.' {
		j := i + 1
		for ; j < len(s) && isDigit(s[j]); j++ {
			digits++
		}
		if j > i+1 || digits > 0 {
			i = j
		}
	}
	if digits == 0 {
		return ""
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && isDigit(s[j]) {
			for ; j < len(s) && isDigit(s[j]); j++ {
			}
			i = j
		}
	}
	return s[:i]
}

// Float is the (float) cast.
func Float(v any) float64 {
	switch x := v.(type) {
	case string:
		f, _ := strconv.ParseFloat(numericPrefix(strings.TrimLeftFunc(x, isNumberSpace)), 64)
		return f
	case int:
		return float64(x)
	case float64:
		return x
	}
	if Truthy(v) {
		return 1
	}
	return 0
}

// Int is the (int) cast.
func Int(v any) int {
	switch x := plain(v).(type) {
	case int:
		return x
	case string:
		prefix := numericPrefix(strings.TrimLeftFunc(x, isNumberSpace))
		if n, err := strconv.Atoi(prefix); err == nil {
			return n
		} else if !strings.ContainsAny(prefix, ".eE") && prefix != "" {
			return n
		}
		return floatInt(Float(prefix))
	case float64:
		return int(x)
	}
	if Truthy(v) {
		return 1
	}
	return 0
}

// floatInt converts a numeric string that is written as a float.
func floatInt(f float64) int {
	switch {
	case math.IsInf(f, 0):
		return 0
	case f >= math.MaxInt64:
		return math.MaxInt64
	case f <= math.MinInt64:
		return math.MinInt64
	}
	return int(f)
}

// LooseEqual is the == operator for scalars and null.
func LooseEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if IsArray(a) || IsArray(b) {
		x, okX := a.(*Array)
		y, okY := b.(*Array)
		if okX && okY {
			if x.Len() != y.Len() {
				return false
			}
			for _, k := range x.Keys() {
				if !y.Has(k) || !LooseEqual(x.Get(k), y.Get(k)) {
					return false
				}
			}
			return true
		}
		return (a == nil || b == nil || IsBool(a) || IsBool(b)) && Truthy(a) == Truthy(b)
	}
	if IsBool(a) || IsBool(b) {
		return Truthy(a) == Truthy(b)
	}
	if a == nil {
		a = ""
		if !IsString(b) {
			return !Truthy(b)
		}
	}
	if b == nil {
		return LooseEqual(b, a)
	}
	return Compare(a, b) == 0
}

// Identical is the === operator.
func Identical(a, b any) bool {
	x, okX := a.(*Array)
	y, okY := b.(*Array)
	if !okX || !okY {
		return a == b
	}
	if x.Len() != y.Len() {
		return false
	}
	keysX, keysY := x.Keys(), y.Keys()
	for i := range keysX {
		if keysX[i] != keysY[i] || !Identical(x.Get(keysX[i]), y.Get(keysY[i])) {
			return false
		}
	}
	return true
}

// Compare is the <=> operator for scalars. Two numeric strings compare as numbers.
func Compare(a, b any) int {
	if IsNumeric(a) && IsNumeric(b) {
		x, okX := a.(int)
		y, okY := b.(int)
		if okX && okY {
			return compareOrdered(x, y)
		}
		return compareOrdered(Float(a), Float(b))
	}
	return strings.Compare(String(a), String(b))
}

func compareOrdered[T int | float64](x, y T) int {
	if x < y {
		return -1
	}
	if x > y {
		return 1
	}
	return 0
}

// Substr is substr() with a non-negative offset.
func Substr(s string, offset int) string {
	if offset >= len(s) {
		return ""
	}
	return s[offset:]
}

// Lower and Upper change ASCII letters only, as strtolower and strtoupper do since PHP 8.2.
func Lower(s string) string {
	return mapASCII(s, 'A', 'Z', 'a'-'A')
}

func Upper(s string) string {
	return mapASCII(s, 'a', 'z', -('a' - 'A'))
}

func mapASCII(s string, from, to byte, delta int) string {
	b := []byte(s)
	for i, c := range b {
		if c >= from && c <= to {
			b[i] = byte(int(c) + delta)
		}
	}
	return string(b)
}

func ValidUTF8(s string) bool { return utf8.ValidString(s) }
