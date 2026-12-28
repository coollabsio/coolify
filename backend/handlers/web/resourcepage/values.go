package resourcepage

import (
	"fmt"
	"net/http"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

func OrDefault(value any, fallback bool) bool {
	if value == nil {
		return fallback
	}
	return apiwrite.Bool(value)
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

func MissingID(model string, id int64) error {
	return &webauth.Abort{Status: http.StatusNotFound, Message: fmt.Sprintf(`No query results for model [App\Models\%s] %d`, model, id)}
}

func Filled(rec *apiwrite.Record, field string) bool { return !apiwrite.Blank(rec.Get(field)) }
