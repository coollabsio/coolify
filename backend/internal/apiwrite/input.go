package apiwrite

import (
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"app/internal/access"
	"app/internal/phpvalue"
)

// PHP accepts 256 MB (post_max_size). Keep room for large Compose files, but
// stay far below that: every value is held in memory.
const maxBody = 16 << 20

// Input is $request->all(): the JSON fields and then the query fields, with
// trimmed strings and null in place of empty strings.
type Input struct{ *Map }

// Text is (string) $request->input($key).
func (in Input) Text(key string) string { return String(in.Get(key)) }

// Filled is $request->filled($key).
func (in Input) Filled(key string) bool {
	value := in.Get(key)
	text, isText := value.(string)
	return in.Has(key) && value != nil && (!isText || phpvalue.Filled(text))
}

// Boolean is $request->boolean($key, $default).
func (in Input) Boolean(key string, fallback bool) bool {
	if !in.Has(key) {
		return fallback
	}
	switch phpvalue.ASCIILower(strings.TrimSpace(String(in.Get(key)))) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

// Only keeps the named fields in the order of the request.
func (in Input) Only(fields ...string) Input {
	out := M()
	for _, key := range in.Keys() {
		if slices.Contains(fields, key) {
			out.Set(key, in.Get(key))
		}
	}
	return Input{out}
}

func invalidRequest(reason string) error {
	return Fail(http.StatusBadRequest, M("message", "Invalid request.", "error", reason))
}

func isJSON(r *http.Request) bool {
	contentType := r.Header.Get("Content-Type")
	return strings.Contains(contentType, "/json") || strings.Contains(contentType, "+json")
}

// Body is validateIncomingRequest() and then $request->all(). Use it in each
// action that calls validateIncomingRequest().
func (c *Call) Body() (Input, error) {
	if !isJSON(c.R) {
		return Input{}, invalidRequest("Content-Type must be application/json.")
	}
	body, err := c.json()
	if err != nil {
		if c.memory.err != nil {
			return Input{}, c.memory.err
		}
		return Input{}, invalidRequest("Invalid JSON.")
	}
	_, object := body.(*Map)
	if !object && !Bool(body) {
		return Input{}, invalidRequest("Invalid JSON.")
	}
	fields := fields(body)
	if fields.Len() == 0 {
		return Input{}, invalidRequest("Empty JSON.")
	}
	return c.merge(fields)
}

// All is $request->all() for an action without validateIncomingRequest(). A
// missing or invalid JSON body gives no fields. It does not read form bodies.
func (c *Call) All() (Input, error) {
	fields0 := M()
	if isJSON(c.R) {
		if body, err := c.json(); err == nil {
			fields0 = fields(body)
		} else if c.memory.err != nil {
			return Input{}, c.memory.err
		}
	}
	return c.merge(fields0)
}

func (c *Call) json() (any, error) {
	if c.body == nil {
		if err := c.reserveBody(maxBody, 2*maxBody); err != nil {
			return nil, err
		}
		raw, err := io.ReadAll(http.MaxBytesReader(c.w, c.R.Body, maxBody))
		if err != nil {
			return nil, err
		}
		c.body = raw
	}
	if !utf8.Valid(c.body) {
		return nil, io.ErrUnexpectedEOF
	}
	if err := c.reserveValues(); err != nil {
		return nil, err
	}
	return Decode(c.body)
}

// fields is the (array) cast of decoded JSON.
func fields(body any) *Map {
	switch v := body.(type) {
	case nil:
		return M()
	case *Map:
		return v
	case []any:
		m := M()
		for i, item := range v {
			m.Set(strconv.Itoa(i), item)
		}
		return m
	}
	return M("0", body)
}

func (c *Call) merge(fields *Map) (Input, error) {
	query, ok := parseQuery(c.R.URL.RawQuery)
	if !ok {
		return Input{}, invalidRequest("Invalid request.")
	}
	for _, key := range query.Keys() {
		if !fields.Has(key) {
			fields.Set(key, query.Get(key))
		}
	}
	// The middleware that trims text runs once, for the /mcp request.
	if access.BridgeOf(c.R.Context()) != nil || keepsText.MatchString(strings.Trim(c.R.URL.Path, "/")) {
		return Input{fields}, nil
	}
	for _, key := range fields.Keys() {
		fields.Set(key, clean(key, fields.Get(key)))
	}
	return Input{fields}, nil
}

// keepsText matches the requests whose stored values arrive unchanged: a server
// transfer and coolify.json. See AppServiceProvider::configureServerTransferImport().
var keepsText = regexp.MustCompile(`(?s)^api/v1/(servers/import|environments/.*/config/.*|config/.*)$`)

// clean applies TrimStrings, with its $except list, and ConvertEmptyStringsToNull. The content of a mounted file stays exact.
func clean(path string, value any) any {
	switch v := value.(type) {
	case string:
		switch path {
		case "current_password", "password", "password_confirmation", "value":
		default:
			variable := strings.HasPrefix(path, "data.") && strings.HasSuffix(path, ".value")
			file := strings.HasPrefix(path, "file_mounts.") && strings.HasSuffix(path, ".content")
			if !variable && !file {
				v = phpvalue.StrTrim(v)
			}
		}
		if v == "" {
			return nil
		}
		return v
	case []any:
		for i := range v {
			v[i] = clean(path+"."+strconv.Itoa(i), v[i])
		}
	case *Map:
		for _, key := range v.Keys() {
			v.Set(key, clean(path+"."+key, v.Get(key)))
		}
	}
	return value
}
