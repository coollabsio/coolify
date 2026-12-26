package resourcepage

import (
	"database/sql"
	"errors"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

func OrDefault(value any, fallback bool) bool {
	if value == nil {
		return fallback
	}
	return apiwrite.Bool(value)
}

// Items are the values of a list or an object of the request.
func Items(value any) []any {
	if fields, ok := value.(*apiwrite.Map); ok {
		var list []any
		for _, key := range fields.Keys() {
			list = append(list, fields.Get(key))
		}
		return list
	}
	list, _ := value.([]any)
	return list
}

// Shortened is Str::limit($name, 10).
func Shortened(name string) string {
	if short := phpvalue.Limit(name, 10); short != name {
		return short + "..."
	}
	return name
}

// FormatBytes is formatBytes().
func FormatBytes(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	units, value, unit := []string{"B", "KB", "MB", "GB", "TB", "PB"}, float64(bytes), 0
	for value >= 1024 && unit < len(units)-1 {
		value, unit = value/1024, unit+1
	}
	return strconv.FormatFloat(phpvalue.Round(value, 2), 'f', -1, 64) + " " + units[unit]
}

func NoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
