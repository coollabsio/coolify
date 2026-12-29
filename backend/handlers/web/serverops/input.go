package serverops

import (
	"encoding/json"

	"app/internal/apiwrite"
)

// validInt is filter_var($value, FILTER_VALIDATE_INT) for a JSON number or a string.
func validInt(value any) (int64, bool) {
	switch v := value.(type) {
	case json.Number:
		return apiwrite.FilterInt(v.String())
	case string:
		return apiwrite.FilterInt(v)
	}
	return 0, false
}
