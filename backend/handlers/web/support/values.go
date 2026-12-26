package support

import (
	"fmt"
	"net/http"
	"time"

	"app/internal/apiwrite"
	"app/internal/phptime"
	"app/internal/webauth"
)

func TimeOf(rec *apiwrite.Record, field string) (time.Time, bool) {
	switch value := rec.Raw(field).(type) {
	case time.Time:
		return value.UTC(), true
	case string:
		return phptime.Parse(value)
	}
	return time.Time{}, false
}

// ListOf are the values of a list or an object of the input.
func ListOf(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case *apiwrite.Map:
		out := []any{}
		for _, key := range v.Keys() {
			out = append(out, v.Get(key))
		}
		return out
	}
	return nil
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
