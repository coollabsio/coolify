package mcp

import (
	"bytes"
	"encoding/json"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"

	"app/internal/apiwrite"
)

type fields = *apiwrite.Map

var m = apiwrite.M

// encodeText is json_encode() with JSON_UNESCAPED_SLASHES and JSON_UNESCAPED_UNICODE, as Response::json() does.
func encodeText(value any) (string, error) {
	raw, err := apiwrite.Encode(value)
	return string(unescape(raw, true, true)), err
}

// encodePretty is json_encode() with JSON_PRETTY_PRINT.
func encodePretty(value any) (string, error) {
	raw, err := apiwrite.Encode(value)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	err = json.Indent(&out, raw, "", "    ")
	return out.String(), err
}

// unescape rewrites valid JSON of apiwrite.Encode. The line separators U+2028 and U+2029 stay escaped, as in PHP.
func unescape(raw []byte, slashes, unicode bool) []byte {
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			out = append(out, raw[i])
			continue
		}
		next := raw[i+1]
		if next == '/' && slashes {
			out = append(out, '/')
			i++
			continue
		}
		if next != 'u' || !unicode {
			out = append(out, '\\', next)
			i++
			continue
		}
		unit := func(at int) rune {
			value, _ := strconv.ParseUint(string(raw[at+2:at+6]), 16, 32)
			return rune(value)
		}
		r := unit(i)
		if r < 0x80 || r == 0x2028 || r == 0x2029 {
			out = append(out, raw[i:i+6]...)
			i += 5
			continue
		}
		if utf16.IsSurrogate(r) && i+12 <= len(raw) {
			r = utf16.DecodeRune(r, unit(i+6))
			i += 6
		}
		out = utf8.AppendRune(out, r)
		i += 5
	}
	return out
}
