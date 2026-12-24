package apiwrite

import "strings"

// ValidServerIP is App\Rules\ValidServerIp.
func ValidServerIP(v *Validation, attribute string, value any) []string {
	if !Bool(value) {
		return nil
	}
	switch value.(type) {
	case []any, *Map:
		panic("trim() of an array") // PHP replies 500 too.
	}
	host := strings.Trim(String(value), " \t\n\r\x00\v")
	inner, open := strings.CutPrefix(host, "[")
	inner, closed := strings.CutSuffix(inner, "]")
	if validIP(host, anyIP) || open && closed && strings.Contains(inner, ":") && validIP(inner, anyIP) || ValidHostname(v, attribute, host) == nil {
		return nil
	}
	return []string{"The :attribute must be a valid IPv4 address, IPv6 address, or hostname."}
}
