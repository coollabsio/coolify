package variables

import (
	"encoding/json"
	"regexp"
	"strings"

	"app/internal/phpvalue"
)

var reference = regexp.MustCompile(`\{\{[\s\v]*(team|project|environment|server)\.([^{}\s\v]+)[\s\v]*\}\}`)

var escape = strings.NewReplacer("\\", "\\\\", "\r", "\\r", "\t", "\\t", "\x00", "\\0", "\"", "\\\"", "'", "\\'")

// Old Compose variables use escaping unless it would corrupt an env-file
// line or the container got the stored value before (compose.StoredValueKeys).
// Variables saved with exact escaping need no transformation.
func displayValue(stored, resolved string, legacy, literal, database bool) string {
	const whitespace = " \t\r\n\v\x00"
	if !legacy || (!strings.Contains(stored, "\n") && phpvalue.Trim(stored) != stored) {
		return resolved
	}
	if (strings.HasPrefix(resolved, "[") || strings.HasPrefix(resolved, "{")) && json.Valid([]byte(resolved)) {
		return resolved
	}
	if literal {
		if !database && strings.Contains(resolved, "'") {
			return resolved
		}
		return "'" + resolved + "'"
	}
	if !database && strings.Contains(phpvalue.TrimRight(resolved), "\n") {
		return resolved
	}
	return escape.Replace(resolved)
}
