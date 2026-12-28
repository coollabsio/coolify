package apiwrite

import (
	"regexp"
	"strings"

	"app/internal/phpvalue"
)

var (
	hostnameControl = regexp.MustCompile(`[\x00-\x1f\x7f]`)
	hostnameLabel   = regexp.MustCompile(`^[a-z0-9-]+$`)
)

// ValidHostname is App\Rules\ValidHostname.
func ValidHostname(_ *Validation, _ string, value any) []string {
	if !Bool(value) {
		return nil
	}
	switch value.(type) {
	case []any, *Map:
		panic("trim() of an array") // PHP replies 500 too.
	}
	const characters = "The :attribute contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed."
	host := phpvalue.Trim(String(value))
	switch {
	case len(host) > 253:
		return []string{"The :attribute must not exceed 253 characters."}
	case hostnameControl.MatchString(host), strings.ContainsAny(host, ";|&$`(){}<>\"'\\!*?[]~^:#@%=+, "):
		return []string{characters}
	}
	host = phpvalue.ASCIILower(host)
	if strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return []string{"The :attribute cannot start or end with a dot."}
	}
	if strings.Contains(host, "..") {
		return []string{"The :attribute cannot contain consecutive dots."}
	}
	for label := range strings.SplitSeq(host, ".") {
		switch {
		case label == "" || len(label) > 63:
			return []string{"The :attribute contains an invalid label. Each segment must be 1-63 characters."}
		case strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-"):
			return []string{"The :attribute contains an invalid label. Labels cannot start or end with a hyphen."}
		case !hostnameLabel.MatchString(label):
			return []string{characters}
		}
	}
	return nil
}
