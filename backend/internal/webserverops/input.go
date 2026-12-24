package webserverops

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

var integer = regexp.MustCompile(`^[+-]?(0|[1-9][0-9]*)$`)

// validInt is filter_var($value, FILTER_VALIDATE_INT) for a JSON number or a string.
func validInt(value any) (int64, bool) {
	var text string
	switch v := value.(type) {
	case json.Number:
		text = v.String()
	case string:
		text = strings.Trim(v, " \t\n\r\v\x00")
	}
	if !integer.MatchString(text) {
		return 0, false
	}
	n, err := strconv.ParseInt(text, 10, 64)
	return n, err == nil
}
