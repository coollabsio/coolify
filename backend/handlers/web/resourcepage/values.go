package resourcepage

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"app/internal/apiwrite"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

func OrDefault(value any, fallback bool) bool {
	if value == nil {
		return fallback
	}
	return apiwrite.Bool(value)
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

func TimeOf(rec *apiwrite.Record, field string) (time.Time, bool) {
	switch value := rec.Raw(field).(type) {
	case time.Time:
		return value.UTC(), true
	case string:
		return phptime.Parse(value)
	}
	return time.Time{}, false
}

func MissingID(model string, id int64) error {
	return &webauth.Abort{Status: http.StatusNotFound, Message: fmt.Sprintf(`No query results for model [App\Models\%s] %d`, model, id)}
}

func Filled(rec *apiwrite.Record, field string) bool { return !apiwrite.Blank(rec.Get(field)) }

// OrNil is null for an empty text.
func OrNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}
