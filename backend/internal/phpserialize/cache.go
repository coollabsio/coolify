package phpserialize

import (
	"regexp"
	"strconv"
)

// numeric is is_numeric().
var numeric = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?[ \t\n\r\v\f]*$`)

// FromCache reads a value of Laravel's Redis cache. Laravel stores a numeric value without serialization, and PHP reads it
// back as a string.
func FromCache(raw string) (*Value, error) {
	if numeric.MatchString(raw) {
		return Text(raw), nil
	}
	return Parse(raw)
}

// ForCache writes a value for Laravel's Redis cache.
func (v *Value) ForCache() string {
	switch v = v.resolve(); v.Kind() {
	case Int:
		return strconv.FormatInt(v.number, 10)
	case Float, String:
		if numeric.MatchString(v.text) {
			return v.text
		}
	}
	return v.Encode()
}
