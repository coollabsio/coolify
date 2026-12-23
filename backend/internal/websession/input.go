package websession

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Input is $request->input() after TrimStrings and ConvertEmptyStringsToNull.
type Input map[string]any

const maxBody = 8 << 20

// ErrTooLarge and ErrBody describe a body that Go does not read.
var (
	ErrTooLarge = errors.New("request body is too large")
	ErrBody     = errors.New("request body cannot be read")
)

// The middleware keeps the spaces of passwords.
var untrimmed = map[string]bool{"current_password": true, "password": true, "password_confirmation": true, "value": true}

// ReadInput merges the query with a JSON, URL-encoded or multipart body. The body wins. Files are not supported.
func ReadInput(r *http.Request) (Input, error) {
	input, body := Input{}, Input{}
	collect(input, r.URL.RawQuery)
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
		switch {
		case strings.Contains(kind, "/json") || strings.Contains(kind, "+json"):
			raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
			if err != nil {
				return nil, ErrBody
			}
			if len(raw) > maxBody {
				return nil, ErrTooLarge
			}
			decoder := json.NewDecoder(strings.NewReader(string(raw)))
			decoder.UseNumber()
			var value map[string]any
			// PHP reads an invalid body as no input.
			if decoder.Decode(&value) == nil && !decoder.More() {
				body = value
			}
		case kind == "application/x-www-form-urlencoded":
			raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
			if err != nil {
				return nil, ErrBody
			}
			if len(raw) > maxBody {
				return nil, ErrTooLarge
			}
			collect(body, string(raw))
		case kind == "multipart/form-data":
			r.Body = http.MaxBytesReader(nil, r.Body, maxBody)
			if err := r.ParseMultipartForm(maxBody); err != nil {
				return nil, ErrBody
			}
			defer r.MultipartForm.RemoveAll()
			if len(r.MultipartForm.File) > 0 {
				return nil, ErrBody
			}
			for key, values := range r.MultipartForm.Value {
				for _, value := range values {
					place(body, key, value)
				}
			}
		}
	}
	for key, value := range body {
		input[key] = value
	}
	for key, value := range input {
		input[key] = clean(key, value)
	}
	return input, nil
}

// ParseQuery is parse_str().
func ParseQuery(raw string) map[string]any {
	out := Input{}
	collect(out, raw)
	return out
}

func collect(into Input, encoded string) {
	for pair := range strings.SplitSeq(encoded, "&") {
		key, value, _ := strings.Cut(pair, "=")
		key, keyErr := url.QueryUnescape(key)
		value, valueErr := url.QueryUnescape(value)
		if key != "" && keyErr == nil && valueErr == nil {
			place(into, key, value)
		}
	}
}

// place adds a[b][]=value as PHP does. The nesting depth is limited, as max_input_nesting_level does.
func place(into map[string]any, key, value string) {
	name, rest, nested := strings.Cut(key, "[")
	if !nested || !strings.HasSuffix(rest, "]") || strings.Count(rest, "[") > 16 {
		into[key] = value
		return
	}
	parts := strings.Split(strings.TrimSuffix(rest, "]"), "][")
	target := into
	for i, part := range parts {
		child, ok := target[name].(map[string]any)
		if !ok {
			if list, isList := target[name].([]any); isList && part == "" && i == len(parts)-1 {
				target[name] = append(list, value)
				return
			}
			if part == "" && i == len(parts)-1 {
				target[name] = []any{value}
				return
			}
			child = map[string]any{}
			target[name] = child
		}
		target, name = child, part
	}
	target[name] = value
}

func clean(name string, value any) any {
	switch v := value.(type) {
	case string:
		if parts := strings.Split(name, "."); !untrimmed[name] && (len(parts) != 3 || parts[0] != "data" || parts[2] != "value") {
			v = Trim(v)
		}
		if v == "" {
			return nil
		}
		return v
	case []any:
		for i := range v {
			v[i] = clean(name+"."+strconv.Itoa(i), v[i])
		}
	case map[string]any:
		for key := range v {
			v[key] = clean(name+"."+key, v[key])
		}
	}
	return value
}

// Whitespace and invisible characters that Str::trim removes.
var trimmed = &unicode.RangeTable{
	R16: []unicode.Range16{{0x0, 0x0, 1}, {0x9, 0xd, 1}, {0x20, 0x20, 1}, {0x85, 0x85, 1}, {0xa0, 0xa0, 1}, {0xad, 0xad, 1}, {0x34f, 0x34f, 1}, {0x61c, 0x61c, 1}, {0x115f, 0x1160, 1}, {0x1680, 0x1680, 1}, {0x17b4, 0x17b5, 1}, {0x180e, 0x180e, 1}, {0x2000, 0x200f, 1}, {0x2028, 0x2029, 1}, {0x202f, 0x202f, 1}, {0x205f, 0x2065, 1}, {0x206a, 0x206f, 1}, {0x2800, 0x2800, 1}, {0x3000, 0x3000, 1}, {0x3164, 0x3164, 1}, {0xfeff, 0xfeff, 1}, {0xffa0, 0xffa0, 1}},
	R32: []unicode.Range32{{0x1d159, 0x1d159, 1}, {0x1d173, 0x1d17a, 1}, {0xe0020, 0xe0020, 1}},
}

// Trim is Str::trim. PHP falls back to trim() for text that is not UTF-8.
func Trim(s string) string {
	if !utf8.ValidString(s) {
		return strings.Trim(s, " \n\r\t\v\x00")
	}
	return strings.TrimFunc(s, func(r rune) bool { return unicode.Is(trimmed, r) })
}

// String returns a string input, or "".
func (in Input) String(key string) string {
	text, _ := in[key].(string)
	return text
}

// Bool is $request->boolean(): 1, true, on and yes.
func (in Input) Bool(key string) bool {
	switch v := in[key].(type) {
	case bool:
		return v
	case json.Number:
		return v.String() == "1"
	case string:
		switch strings.ToLower(v) {
		case "1", "true", "on", "yes":
			return true
		}
	}
	return false
}
