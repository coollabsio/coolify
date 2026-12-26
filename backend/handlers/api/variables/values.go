package variables

import (
	"encoding/json"
	"regexp"
	"strings"
)

var reference = regexp.MustCompile(`\{\{[\s\v]*(team|project|environment|server)\.([^{}\s\v]+)[\s\v]*\}\}`)

func trimLines(value string) string {
	trimmed := strings.Trim(value, "\r\n")
	if strings.Contains(trimmed, "\n") {
		return value
	}
	return trimmed
}

var escape = strings.NewReplacer("\\", "\\\\", "\r", "\\r", "\t", "\\t", "\x00", "\\0", "\"", "\\\"", "'", "\\'")

// Old Compose variables use escaping unless it would corrupt an env-file
// line or the container got the stored value before (compose.StoredValueKeys).
// Variables saved with exact escaping need no transformation.
func displayValue(stored, resolved string, legacy, literal, database bool) string {
	const whitespace = " \t\r\n\v\x00"
	if !legacy || (!strings.Contains(stored, "\n") && strings.Trim(stored, whitespace) != stored) {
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
	if !database && strings.Contains(strings.TrimRight(resolved, whitespace), "\n") {
		return resolved
	}
	return escape.Replace(resolved)
}
