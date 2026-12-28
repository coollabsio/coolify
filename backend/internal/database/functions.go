package database

import (
	"crypto/md5"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
)

// The functions of PostgreSQL that the translated statements use. Each returns NULL when an argument is NULL, unless it says so.
func init() {
	strict := func(name string, count int32, fn func(args []driver.Value) (driver.Value, error)) {
		sqlite.MustRegisterDeterministicScalarFunction(name, count, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			for _, arg := range args {
				if arg == nil {
					return nil, nil
				}
			}
			return fn(args)
		})
	}
	// JSON of PostgreSQL has 5 for the number 5.0.
	strict("pg_number", 1, func(args []driver.Value) (driver.Value, error) {
		if value, ok := args[0].(float64); ok && value == math.Trunc(value) && math.Abs(value) < 1<<53 {
			return int64(value), nil
		}
		return args[0], nil
	})
	strict("pg_boolean", 1, func(args []driver.Value) (driver.Value, error) {
		switch strings.ToLower(str(args[0])) {
		case "1", "t", "true", "y", "yes", "on":
			return true, nil
		case "0", "f", "false", "n", "no", "off":
			return false, nil
		}
		return nil, fmt.Errorf("%q is not a boolean", str(args[0]))
	})
	strict("pg_timestamp", 1, func(args []driver.Value) (driver.Value, error) {
		at, err := parseTime(str(args[0]))
		return at.Format(timeFormat), err
	})
	strict("pg_date", 1, func(args []driver.Value) (driver.Value, error) {
		at, err := parseTime(str(args[0]))
		return at.Format(time.DateOnly), err
	})
	strict("pg_add", 4, add)
	strict("date_trunc", 2, func(args []driver.Value) (driver.Value, error) {
		at, err := parseTime(str(args[1]))
		if err != nil {
			return nil, err
		}
		switch str(args[0]) {
		case "second":
			at = at.Truncate(time.Second)
		case "minute":
			at = at.Truncate(time.Minute)
		case "hour":
			at = at.Truncate(time.Hour)
		case "day":
			at = at.Truncate(24 * time.Hour)
		default:
			return nil, errors.New("date_trunc does not know " + str(args[0]))
		}
		return at.Format(timeFormat), nil
	})
	layouts := map[string]string{
		`YYYY-MM-DD"T"HH24:MI:SS.US"Z"`:   "2006-01-02T15:04:05.000000Z",
		`YYYY-MM-DD"T"HH24:MI:SS"+00:00"`: "2006-01-02T15:04:05+00:00",
		`YYYY-MM-DD HH24:MI:SS`:           time.DateTime,
	}
	strict("to_char", 2, func(args []driver.Value) (driver.Value, error) {
		layout, ok := layouts[str(args[1])]
		if !ok {
			return nil, errors.New("to_char does not know " + str(args[1]))
		}
		at, err := parseTime(str(args[0]))
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(layout, "+00:00") { // A layout cannot have this text.
			return at.Format("2006-01-02T15:04:05") + "+00:00", nil
		}
		return at.Format(layout), nil
	})
	strict("pg_left", 2, func(args []driver.Value) (driver.Value, error) {
		text, n := []rune(str(args[0])), int(args[1].(int64))
		if n < 0 {
			n = max(0, len(text)+n)
		}
		return string(text[:min(n, len(text))]), nil
	})
	strict("pg_right", 2, func(args []driver.Value) (driver.Value, error) {
		text, n := []rune(str(args[0])), int(args[1].(int64))
		if n < 0 {
			return string(text[min(-n, len(text)):]), nil
		}
		return string(text[max(0, len(text)-n):]), nil
	})
	strict("md5", 1, func(args []driver.Value) (driver.Value, error) {
		sum := md5.Sum([]byte(str(args[0])))
		return hex.EncodeToString(sum[:]), nil
	})
	strict("split_part", 3, func(args []driver.Value) (driver.Value, error) {
		parts, n := strings.Split(str(args[0]), str(args[1])), int(args[2].(int64))
		if n < 1 || n > len(parts) {
			return "", nil
		}
		return parts[n-1], nil
	})
	strict("string_to_array", 2, func(args []driver.Value) (driver.Value, error) {
		return encode(strings.Split(str(args[0]), str(args[1])))
	})
	strict("array_position", 2, func(args []driver.Value) (driver.Value, error) {
		var list []any
		if err := json.Unmarshal([]byte(str(args[0])), &list); err != nil {
			return nil, err
		}
		for i, item := range list {
			if plain(item) == str(args[1]) {
				return int64(i + 1), nil
			}
		}
		return nil, nil
	})
	strict("regexp_replace", -1, func(args []driver.Value) (driver.Value, error) {
		pattern, err := compiled(str(args[1]))
		if err != nil {
			return nil, err
		}
		text, with := str(args[0]), strings.ReplaceAll(str(args[2]), `\`, "$")
		if len(args) > 3 && args[3] == "g" {
			return pattern.ReplaceAllString(text, with), nil
		}
		at := pattern.FindStringIndex(text) // Without the flag g, only the first one.
		if at == nil {
			return text, nil
		}
		return text[:at[0]] + pattern.ReplaceAllString(text[at[0]:at[1]], with) + text[at[1]:], nil
	})
	// This is substring(text FROM pattern).
	strict("pg_substring", 2, func(args []driver.Value) (driver.Value, error) {
		pattern, err := compiled(str(args[1]))
		if err != nil {
			return nil, err
		}
		if found := pattern.FindStringSubmatch(str(args[0])); len(found) > 0 {
			return found[min(1, len(found)-1)], nil
		}
		return nil, nil
	})
	// X GLOB Y calls glob(Y, X).
	strict("glob", 2, func(args []driver.Value) (driver.Value, error) { return like(str(args[1]), str(args[0]), false) })
	strict("match", 2, func(args []driver.Value) (driver.Value, error) { return like(str(args[1]), str(args[0]), true) })
	strict("regexp", 2, func(args []driver.Value) (driver.Value, error) {
		pattern, err := compiled(str(args[0]))
		if err != nil {
			return nil, err
		}
		return pattern.MatchString(str(args[1])), nil
	})
	// The transaction is the only one that writes.
	sqlite.MustRegisterScalarFunction("pg_advisory_xact_lock", 1, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) { return nil, nil })
	strict("hashtextextended", 2, func([]driver.Value) (driver.Value, error) { return int64(0), nil })
	for name, way := range map[string]int{"pg_greatest": 1, "pg_least": -1} {
		sqlite.MustRegisterDeterministicScalarFunction(name, -1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			var best driver.Value
			for _, arg := range args {
				if arg != nil && (best == nil || compare(arg, best)*way > 0) {
					best = arg
				}
			}
			return best, nil
		})
	}
	registerJSON(strict)
}

func str(value driver.Value) string {
	switch value := value.(type) {
	case string:
		return value
	case []byte:
		return string(value)
	}
	return fmt.Sprint(value)
}

func compare(a, b driver.Value) int {
	x, okX := float(a)
	y, okY := float(b)
	switch {
	case !okX || !okY:
		return strings.Compare(str(a), str(b))
	case x < y:
		return -1
	case x > y:
		return 1
	}
	return 0
}

func float(value driver.Value) (float64, bool) {
	switch value := value.(type) {
	case int64:
		return float64(value), true
	case float64:
		return value, true
	}
	return 0, false
}

var units = map[string]time.Duration{"sec": time.Second, "second": time.Second, "min": time.Minute, "minute": time.Minute, "hour": time.Hour,
	"day": 24 * time.Hour, "week": 7 * 24 * time.Hour}

// add is pg_add(time, '+' or '-', count, unit). The unit 'text' reads both from the count: '7 days'.
func add(args []driver.Value) (driver.Value, error) {
	at, err := parseTime(str(args[0]))
	if err != nil {
		return nil, err
	}
	count, unit := str(args[2]), str(args[3])
	if unit == "text" {
		count, unit, _ = strings.Cut(count, " ")
	}
	length, ok := units[strings.TrimSuffix(unit, "s")]
	n, err := strconv.ParseFloat(count, 64)
	if err != nil || !ok {
		return nil, fmt.Errorf("unknown interval %s %s", count, unit)
	}
	by := time.Duration(math.Round(n * float64(length)))
	if str(args[1]) == "-" {
		by = -by
	}
	return at.Add(by).Format(timeFormat), nil
}

var patterns sync.Map // text to *regexp.Regexp

func compiled(text string) (*regexp.Regexp, error) {
	if known, ok := patterns.Load(text); ok {
		return known.(*regexp.Regexp), nil
	}
	pattern, err := regexp.Compile(text)
	if err == nil {
		patterns.Store(text, pattern)
	}
	return pattern, err
}

// like is LIKE with the escape character \. It does not keep the patterns, because users write them.
func like(text, pattern string, fold bool) (bool, error) {
	var out strings.Builder
	out.WriteString("(?s)^")
	if fold {
		out.WriteString("(?i)")
	}
	escaped := false
	for _, c := range pattern {
		switch {
		case escaped:
			out.WriteString(regexp.QuoteMeta(string(c)))
			escaped = false
		case c == '\\':
			escaped = true
		case c == '%':
			out.WriteString(".*")
		case c == '_':
			out.WriteString(".")
		default:
			out.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	found, err := regexp.Compile(out.String() + "$")
	if err != nil {
		return false, err
	}
	return found.MatchString(text), nil
}

func registerJSON(strict func(string, int32, func([]driver.Value) (driver.Value, error))) {
	get := func(path func(driver.Value) []string, asText bool) func([]driver.Value) (driver.Value, error) {
		return func(args []driver.Value) (driver.Value, error) {
			value, err := decode(args[0])
			if err != nil {
				return nil, err
			}
			found, ok := walk(value, path(args[1]))
			if !ok {
				return nil, nil
			}
			if asText {
				if found == nil {
					return nil, nil
				}
				return plain(found), nil
			}
			return encode(found)
		}
	}
	one := func(key driver.Value) []string { return []string{str(key)} }
	strict("pg_json_get", 2, get(one, false))
	strict("pg_json_get_text", 2, get(one, true))
	strict("pg_json_path", 2, get(pathOf, false))
	strict("pg_json_path_text", 2, get(pathOf, true))
	strict("pg_json_type", 1, func(args []driver.Value) (driver.Value, error) {
		value, err := decode(args[0])
		if err != nil {
			return nil, err
		}
		switch value.(type) {
		case nil:
			return "null", nil
		case bool:
			return "boolean", nil
		case string:
			return "string", nil
		case json.Number:
			return "number", nil
		case []any:
			return "array", nil
		}
		return "object", nil
	})
	strict("pg_to_json", 1, func(args []driver.Value) (driver.Value, error) { return encode(args[0]) })
	strict("pg_json_set", 3, func(args []driver.Value) (driver.Value, error) {
		value, err := decode(args[0])
		if err != nil {
			return nil, err
		}
		with, err := decode(args[2])
		if err != nil {
			return nil, err
		}
		path := pathOf(args[1])
		if parent, ok := walk(value, path[:len(path)-1]); ok {
			if object, ok := parent.(map[string]any); ok {
				object[path[len(path)-1]] = with
			}
		}
		return encode(value)
	})
	strict("pg_json_join", -1, func(args []driver.Value) (driver.Value, error) {
		var out any
		for i, arg := range args {
			value, err := decode(arg)
			if err != nil {
				return nil, err
			}
			object, isObject := value.(map[string]any)
			into, both := out.(map[string]any)
			switch {
			case i == 0:
				out = value
			case isObject && both:
				for key, item := range object {
					into[key] = item
				}
			default:
				out = append(listOf(out), listOf(value)...)
			}
		}
		return encode(out)
	})
	strict("pg_json_contains", 2, func(args []driver.Value) (driver.Value, error) {
		a, errA := decode(args[0])
		b, errB := decode(args[1])
		return contains(a, b), errors.Join(errA, errB)
	})
}

func listOf(value any) []any {
	if list, ok := value.([]any); ok {
		return list
	}
	return []any{value}
}

func contains(a, b any) bool {
	switch b := b.(type) {
	case map[string]any:
		object, ok := a.(map[string]any)
		for key, item := range b {
			if found, has := object[key]; !has || !contains(found, item) {
				return false
			}
		}
		return ok
	case []any:
		list, ok := a.([]any)
		for _, item := range b {
			found := false
			for _, candidate := range list {
				found = found || contains(candidate, item)
			}
			if !found {
				return false
			}
		}
		return ok
	}
	return reflect.DeepEqual(a, b)
}

func decode(value driver.Value) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(str(value)))
	decoder.UseNumber()
	var out any
	if err := decoder.Decode(&out); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("this is not one JSON value: %.80s", str(value))
	}
	return out, nil
}

func encode(value any) (driver.Value, error) {
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(value)
	return strings.TrimSuffix(out.String(), "\n"), err
}

// plain is the text of a JSON value as ->> gives it.
func plain(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	text, _ := encode(value)
	return text.(string)
}

// pathOf reads {a,b}.
func pathOf(value driver.Value) []string {
	return strings.Split(strings.Trim(str(value), "{}"), ",")
}

func walk(value any, path []string) (any, bool) {
	for _, key := range path {
		switch in := value.(type) {
		case map[string]any:
			next, ok := in[key]
			if !ok {
				return nil, false
			}
			value = next
		case []any:
			at, err := strconv.Atoi(key)
			if at < 0 {
				at += len(in)
			}
			if err != nil || at < 0 || at >= len(in) {
				return nil, false
			}
			value = in[at]
		default:
			return nil, false
		}
	}
	return value, true
}
