package mcp

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/internal/access"
	"app/internal/apiwrite"
)

const (
	parseError         = -32700
	invalidRequest     = -32600
	methodNotFound     = -32601
	invalidParams      = -32602
	internalError      = -32603
	headerMismatch     = -32020
	unsupportedVersion = -32022

	protocolKey     = "io.modelcontextprotocol/protocolVersion"
	capabilitiesKey = "io.modelcontextprotocol/clientCapabilities"
	serverInfoKey   = "io.modelcontextprotocol/serverInfo"
	subscriptionKey = "io.modelcontextprotocol/subscriptionId"
)

var (
	emptyObject = json.RawMessage("{}")
	// Versions with an initialize handshake, and versions that send _meta with each request.
	handshakeVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26"}
	metaVersions      = []string{"2026-07-28"}
)

// rpcError is a JsonRpcException.
type rpcError struct {
	code    int
	message string
	data    any
	noID    bool // The request has no usable id.
}

func (e *rpcError) Error() string { return e.message }

// message is one JSON-RPC request.
type message struct {
	id     any // int64 or string
	method string
	params fields
}

func (q message) meta() fields {
	meta := q.params.Child("_meta")
	if meta == nil || meta.Len() > 0 && isList(meta) {
		return m()
	}
	return meta
}

func (q message) legacy() bool {
	meta := q.meta()
	return !meta.Has(protocolKey) && !meta.Has(capabilitiesKey)
}

// name is the value that the Mcp-Name header repeats.
func (q message) name() (value any, required bool) {
	switch q.method {
	case "tools/call", "prompts/get":
		return q.params.Get("name"), true
	case "resources/read":
		return q.params.Get("uri"), true
	}
	return nil, false
}

func isList(value fields) bool {
	for i, key := range value.Keys() {
		if key != apiwrite.String(int64(i)) {
			return false
		}
	}
	return true
}

// object is the value of a JSON object. PHP does not tell an empty list from an empty object.
func object(value any) (fields, bool) {
	switch v := value.(type) {
	case fields:
		return v, v != nil && (v.Len() == 0 || !isList(v))
	case []any:
		return m(), len(v) == 0
	}
	return nil, false
}

// Parse is json_decode() of a request body.
func Parse(raw []byte) (any, error) {
	if !utf8.Valid(raw) {
		return nil, errors.New("invalid UTF-8")
	}
	return apiwrite.Decode(raw)
}

func reply(w http.ResponseWriter, status int, body fields) {
	raw, err := apiwrite.Encode(body)
	if err != nil {
		status, raw = http.StatusInternalServerError, []byte(`{"jsonrpc":"2.0","error":{"code":-32603,"message":"Something went wrong while processing the request."}}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(status)
	w.Write(unescape(raw, false, true))
}

func errorBody(id any, e *rpcError) fields {
	body := m("jsonrpc", "2.0")
	if id != nil {
		body.Set("id", id)
	}
	detail := m("code", e.code, "message", e.message)
	if e.data != nil {
		detail.Set("data", e.data)
	}
	body.Set("error", detail)
	return body
}

// CheckOrigin ports the ValidateOrigin middleware: it stops a page of another site in the browser of the user.
func CheckOrigin(w http.ResponseWriter, r *http.Request, appURL string) bool {
	values, present := r.Header["Origin"]
	if !present || allowedOrigin(values[0], appURL) {
		return true
	}
	reply(w, http.StatusForbidden, errorBody(nil, &rpcError{code: invalidRequest, message: "Forbidden: The request origin is not allowed."}))
	return false
}

// CheckHeaders ports the ValidateMcpHeaders middleware.
func CheckHeaders(w http.ResponseWriter, r *http.Request, body any) bool {
	request, ok := body.(fields)
	if !ok || request == nil || request.Get("id") == nil {
		return true
	}
	method, ok := request.Get("method").(string)
	if !ok {
		return true
	}
	q := message{method: method, params: request.Child("params")}
	if q.params == nil {
		q.params = m()
	}
	var failed *rpcError
	version := r.Header.Get("MCP-Protocol-Version")
	if q.legacy() {
		switch {
		case version == "" || slices.Contains(handshakeVersions, version):
		case slices.Contains(metaVersions, version):
			failed = missingMeta(protocolKey)
		default:
			failed = unsupported(handshakeVersions, printable(version))
		}
	} else {
		name, required := q.name()
		if text := mismatch(r, "MCP-Protocol-Version", q.meta().Get(protocolKey), true); text != "" {
			failed = &rpcError{code: headerMismatch, message: text}
		} else if text := mismatch(r, "Mcp-Method", method, true); text != "" {
			failed = &rpcError{code: headerMismatch, message: text}
		} else if text := mismatch(r, "Mcp-Name", name, required); text != "" {
			failed = &rpcError{code: headerMismatch, message: text}
		}
	}
	if failed != nil {
		reply(w, http.StatusBadRequest, errorBody(request.Get("id"), failed))
	}
	return failed == nil
}

func missingMeta(key string) *rpcError {
	return &rpcError{code: invalidParams, message: "Invalid params: The request [_meta] is missing the required [" + key + "] member."}
}

func unsupported(supported []string, requested any) *rpcError {
	return &rpcError{code: unsupportedVersion, message: "Unsupported protocol version", data: m("supported", supported, "requested", requested)}
}

var (
	safeHeader   = regexp.MustCompile(`\A[\x20-\x7E\x09]*\z`)
	plainHeader  = regexp.MustCompile(`\A[\x21-\x7E]([\x20-\x7E\x09]*[\x21-\x7E])?\z`)
	base64Header = regexp.MustCompile(`\A(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?\z`)
)

func isBase64Header(value string) bool {
	return strings.HasPrefix(value, "=?base64?") && strings.HasSuffix(value, "?=")
}

func mismatch(r *http.Request, header string, expected any, required bool) string {
	value := strings.Trim(r.Header.Get(header), " \t")
	if value == "" {
		if required {
			return "Header mismatch: The [" + header + "] header is required."
		}
		return ""
	}
	if !safeHeader.MatchString(value) {
		return "Header mismatch: The [" + header + "] header value contains invalid characters."
	}
	if header == "Mcp-Name" && isBase64Header(value) && len(value) >= len("=?base64??=") {
		if encoded := value[len("=?base64?") : len(value)-len("?=")]; base64Header.MatchString(encoded) {
			if decoded, err := base64.StdEncoding.DecodeString(encoded); err == nil {
				value = string(decoded)
			}
		}
	}
	if text, ok := expected.(string); ok && text != value {
		return "Header mismatch: The [" + header + "] header value [" + printable(value) + "] does not match the request body value [" + text + "]."
	}
	return ""
}

func printable(value string) string {
	if utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl) || !isBase64Header(value) && plainHeader.MatchString(value) {
		return value
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(value)) + "?="
}

// Serve answers one message of an authenticated client.
func (s *Server) Serve(w http.ResponseWriter, r *http.Request, p access.Principal, body any, invalid error) {
	id, result, err := s.handle(r, p, body, invalid)
	var failed *rpcError
	switch {
	case errors.As(err, &failed):
		if failed.noID {
			id = nil
		}
		status := http.StatusBadRequest
		switch failed.code {
		case methodNotFound:
			status = http.StatusNotFound
		case internalError:
			status = http.StatusInternalServerError
		}
		reply(w, status, errorBody(id, failed))
	case err != nil:
		s.report(err)
		reply(w, http.StatusInternalServerError, errorBody(id, &rpcError{code: internalError, message: "Something went wrong while processing the request."}))
	case result == nil:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache, private")
		w.WriteHeader(http.StatusAccepted)
	default:
		if result.stream != nil {
			stream(w, result.stream, m("jsonrpc", "2.0", "id", id, "result", result.json()))
			return
		}
		reply(w, http.StatusOK, m("jsonrpc", "2.0", "id", id, "result", result.json()))
	}
}

func stream(w http.ResponseWriter, messages ...fields) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Cache-Control", "no-cache, private")
	for _, message := range messages {
		raw, err := apiwrite.Encode(message)
		if err != nil {
			return
		}
		io.WriteString(w, "data: "+string(unescape(raw, false, true))+"\n\n")
	}
}

func (s *Server) report(err error) {
	if s.Write.Debug {
		log.Printf("mcp: %v", err)
	} else {
		log.Print("mcp: a request failed")
	}
}

type methodResult struct {
	body   fields
	stream fields // A notification before the result.
}

// json keeps an empty result an object.
func (r *methodResult) json() any {
	if r.body.Len() == 0 {
		return emptyObject
	}
	return r.body
}

func (s *Server) handle(r *http.Request, p access.Principal, body any, invalid error) (id any, result *methodResult, err error) {
	defer func() {
		if value := recover(); value != nil {
			err = &panicked{value, debug.Stack()}
		}
	}()
	if invalid != nil {
		return nil, nil, &rpcError{code: parseError, message: "Parse error: Invalid JSON was received by the server."}
	}
	request, ok := object(body)
	if !ok {
		return nil, nil, &rpcError{code: invalidRequest, message: "Invalid Request: The request must be a JSON object."}
	}
	q, notification, err := parse(request)
	if notification || err != nil {
		return request.Get("id"), nil, err
	}
	legacy := q.legacy()
	if !legacy {
		if err := checkMeta(q); err != nil {
			return q.id, nil, err
		}
	}
	method := methods[q.method]
	if method == nil || !legacy && (q.method == "initialize" || q.method == "ping") {
		return q.id, nil, &rpcError{code: methodNotFound, message: "The method [" + q.method + "] was not found."}
	}
	arguments := m()
	if q.params.Has("arguments") {
		if arguments, ok = object(q.params.Get("arguments")); !ok {
			return q.id, nil, &rpcError{code: invalidParams, message: "Invalid params: The [arguments] member must be an object."}
		}
	}
	result, err = method(&call{s: s, r: r, ctx: r.Context(), p: p, args: arguments}, q)
	if err != nil || legacy {
		return q.id, result, err
	}
	// Newer clients get the server and cache hints with each result.
	out := m("resultType", "complete")
	if meta().cacheable[q.method] && q.params.Get("inputResponses") == nil && q.params.Get("requestState") == nil {
		out.Set("ttlMs", 0)
		out.Set("cacheScope", "private")
	}
	info := result.body.Child("_meta")
	if info == nil {
		info = m()
	}
	info.Set(serverInfoKey, meta().server)
	result.body.Set("_meta", info)
	for _, key := range result.body.Keys() {
		out.Set(key, result.body.Get(key))
	}
	result.body = out
	return q.id, result, nil
}

type panicked struct {
	value any
	stack []byte
}

func (e *panicked) Error() string {
	return "panic: " + fmt.Sprint(e.value) + "\n" + string(e.stack)
}

func parse(request fields) (q message, notification bool, err error) {
	fail := func(code int, text string, noID bool) (message, bool, error) {
		return message{}, false, &rpcError{code: code, message: text, noID: noID}
	}
	params := any(m())
	if request.Has("params") {
		params = request.Get("params")
	}
	method, methodOK := request.Get("method").(string)
	if !request.Has("id") {
		if request.Get("jsonrpc") != "2.0" {
			return fail(invalidRequest, `Invalid Request: Invalid JSON-RPC version. Must be "2.0".`, true)
		}
		if !methodOK {
			return fail(invalidRequest, `Invalid Request: Invalid or missing "method". Must be a string.`, true)
		}
		if _, ok := object(params); !ok {
			return fail(invalidParams, "Invalid params: The [params] member must be an object.", true)
		}
		return message{}, true, nil
	}
	id := request.Get("id")
	switch id.(type) {
	case int64, string:
	default:
		return fail(invalidRequest, "Invalid Request: The [id] member must be a string, number.", false)
	}
	if request.Get("jsonrpc") != "2.0" {
		return fail(invalidRequest, "Invalid Request: The [jsonrpc] member must be exactly [2.0].", false)
	}
	if !methodOK {
		return fail(invalidRequest, "Invalid Request: The [method] member is required and must be a string.", false)
	}
	values, ok := object(params)
	if !ok {
		return fail(invalidParams, "Invalid params: The [params] member must be an object.", false)
	}
	return message{id: id, method: method, params: values}, false, nil
}

func checkMeta(q message) error {
	meta := q.meta()
	version, ok := meta.Get(protocolKey).(string)
	if !ok {
		return missingMeta(protocolKey)
	}
	if _, ok := object(meta.Get(capabilitiesKey)); !ok {
		return missingMeta(capabilitiesKey)
	}
	if !slices.Contains(metaVersions, version) {
		return unsupported(metaVersions, version)
	}
	return nil
}
