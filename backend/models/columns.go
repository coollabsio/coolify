package models

import (
	"database/sql/driver"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/cryptreader"

	"go.laravel.com/crypt"
)

// JSON is the text of a JSON column, as PHP wrote it.
type JSON string

func (j JSON) Value() (driver.Value, error) { return string(j), nil }

// Decode returns *apiwrite.Map, []any or a scalar, and nil for text that is not JSON.
func (j *JSON) Decode() any {
	if j == nil {
		return nil
	}
	value, _ := apiwrite.Decode([]byte(*j))
	return value
}

// Secret is the encrypted text of a column with the cast "encrypted".
type Secret string

func (s Secret) Value() (driver.Value, error) { return string(s), nil }

// Open decrypts the value. A missing one is empty.
func (s *Secret) Open(key *crypt.Encrypter) (string, error) {
	if s == nil {
		return "", nil
	}
	return cryptreader.String(key, string(*s))
}

// Text is Open for a caller that shows an unreadable value as empty.
func (s *Secret) Text(key *crypt.Encrypter) string {
	text, _ := s.Open(key)
	return text
}

// JSONTime is a time as Eloquent writes it in JSON.
func JSONTime(at *time.Time) any {
	if at == nil {
		return nil
	}
	return apiwrite.JSONTime(*at)
}

// raw is the value of a field as apiwrite.Record.Raw gives it.
func raw(field any) (any, error) {
	v := reflect.ValueOf(field)
	if !v.IsValid() || v.Kind() == reflect.Pointer && v.IsNil() {
		return nil, nil
	}
	if v.Kind() == reflect.Pointer {
		return raw(v.Elem().Interface())
	}
	switch value := field.(type) {
	case time.Time:
		return value.UTC().Format("2006-01-02 15:04:05.999999"), nil
	case driver.Valuer:
		return value.Value()
	}
	switch v.Kind() {
	case reflect.Int64:
		return v.Int(), nil
	case reflect.Float64:
		return v.Float(), nil
	case reflect.String:
		return v.String(), nil
	case reflect.Bool:
		return v.Bool(), nil
	}
	return nil, fmt.Errorf("no column value for %T", field)
}

var timeType = reflect.TypeFor[time.Time]()

// typed converts a raw value of a record to the type of a field, as PostgreSQL converts the text that PDO sends.
func typed(t reflect.Type, value any) (any, error) {
	if t.Kind() == reflect.Pointer {
		out := reflect.New(t).Elem()
		if value == nil {
			return out.Interface(), nil
		}
		inner, err := typed(t.Elem(), value)
		if err != nil {
			return nil, err
		}
		out.Set(reflect.New(t.Elem()))
		out.Elem().Set(reflect.ValueOf(inner))
		return out.Interface(), nil
	}
	if value == nil {
		return nil, fmt.Errorf("NULL for a column of the type %s", t)
	}
	text := apiwrite.String(value)
	if set, ok := value.(bool); ok {
		text = strconv.FormatBool(set)
	}
	switch {
	case t == timeType:
		if at, ok := value.(time.Time); ok {
			return at.UTC().Truncate(time.Second), nil
		}
		return parseTime(text)
	}
	out := reflect.New(t).Elem()
	switch t.Kind() {
	case reflect.String:
		out.SetString(text)
	case reflect.Int64:
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return nil, err
		}
		out.SetInt(n)
	case reflect.Float64:
		n, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return nil, err
		}
		out.SetFloat(n)
	case reflect.Bool:
		switch strings.ToLower(text) {
		case "true", "t", "1", "yes", "on":
			out.SetBool(true)
		case "false", "f", "0", "no", "off":
		default:
			return nil, fmt.Errorf("%q is not a boolean", text)
		}
	default:
		return nil, fmt.Errorf("no conversion to %s", t)
	}
	return out.Interface(), nil
}

func parseTime(text string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02 15:04:05.999999", "2006-01-02 15:04:05-07", time.RFC3339, time.DateOnly} {
		if at, err := time.Parse(layout, text); err == nil {
			return at.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a time", text)
}

// fill sets the fields of the columns. It skips values that are not columns, see apiwrite.Record.WithCount.
func fill[T any](m *T, get func(column string) any, columns []string) error {
	v := reflect.ValueOf(m).Elem()
	fields := fieldsOf(v.Type())
	for _, name := range fields.names {
		if !slices.Contains(columns, name) {
			continue
		}
		target := v.FieldByIndex(fields.index[name])
		value, err := typed(target.Type(), get(name))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		target.Set(reflect.ValueOf(value))
	}
	return nil
}
