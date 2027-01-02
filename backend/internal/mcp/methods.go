package mcp

import (
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

var methods map[string]func(c *call, q message) (*methodResult, error)

func init() {
	methods = map[string]func(c *call, q message) (*methodResult, error){
		"tools/list":               list("tools", func(c *call) []any { return c.toolList() }),
		"tools/call":               callTool,
		"resources/list":           list("resources", func(*call) []any { return meta().resources }),
		"resources/templates/list": list("resourceTemplates", func(*call) []any { return meta().templates }),
		"resources/read":           readResource,
		"prompts/list":             list("prompts", func(*call) []any { return meta().prompts }),
		"prompts/get":              getPrompt,
		"completion/complete": func(*call, message) (*methodResult, error) {
			return nil, &rpcError{code: methodNotFound, message: "Server does not support completions capability."}
		},
		"server/discover": func(*call, message) (*methodResult, error) {
			return &methodResult{body: m("supportedVersions", metaVersions, "capabilities", meta().capabilities, "instructions", meta().instructions)}, nil
		},
		"initialize": func(_ *call, q message) (*methodResult, error) {
			version := handshakeVersions[0]
			for _, known := range handshakeVersions {
				if q.params.Get("protocolVersion") == known {
					version = known
				}
			}
			return &methodResult{body: m("protocolVersion", version, "capabilities", meta().capabilities, "serverInfo", meta().server, "instructions", meta().instructions)}, nil
		},
		"ping": func(*call, message) (*methodResult, error) { return &methodResult{body: m()}, nil },
		"subscriptions/listen": func(_ *call, q message) (*methodResult, error) {
			return &methodResult{
				stream: m("jsonrpc", "2.0", "method", "notifications/subscriptions/acknowledged", "params",
					m("_meta", m(subscriptionKey, q.id), "notifications", emptyObject)),
				body: m("_meta", m(subscriptionKey, q.id)),
			}, nil
		},
	}
}

// textParam is a parameter with the rules nullable and string.
func (q message) textParam(name string) (string, error) {
	switch value := q.params.Get(name).(type) {
	case nil:
		return "", nil
	case string:
		return value, nil
	}
	return "", &rpcError{code: invalidParams, message: "The " + name + " field must be a string."}
}

func list(key string, items func(c *call) []any) func(*call, message) (*methodResult, error) {
	return func(c *call, q message) (*methodResult, error) {
		var problems []string
		cursor, err := q.textParam("cursor")
		if err != nil {
			problems = append(problems, err.Error())
		}
		perPage := meta().defaultPage
		switch value := q.params.Get("per_page").(type) {
		case nil:
		case int64:
			if perPage = value; value < 1 {
				problems = append(problems, "The per page field must be at least 1.")
			}
		default:
			if text, ok := value.(string); ok && phpvalue.StrTrim(text) == "" {
				return nil, &rpcError{code: internalError, message: "Something went wrong while processing the request."}
			}
			problems = append(problems, "The per page field must be an integer.")
			if tooSmall(value) {
				problems = append(problems, "The per page field must be at least 1.")
			}
		}
		if problems != nil {
			return nil, &rpcError{code: invalidParams, message: strings.Join(problems, " ")}
		}
		all := items(c)
		start := min(offset(cursor), int64(len(all)))
		end := min(start+min(perPage, meta().maxPage), int64(len(all)))
		out := m(key, all[start:end])
		if int64(len(all)) > end {
			next, _ := apiwrite.Encode(m("offset", end))
			out.Set("nextCursor", base64.StdEncoding.EncodeToString(next))
		}
		return &methodResult{body: out}, nil
	}
}

// tooSmall is the rule min:1 for a value that is no integer.
func tooSmall(value any) bool {
	switch v := value.(type) {
	case fields:
		return v.Len() < 1
	case []any:
		return len(v) < 1
	case bool:
		return !v
	case string:
		if !isNumeric(v) {
			return utf8.RuneCountInString(v) < 1
		}
	}
	return apiwrite.Float(value) < 1
}

var number = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?[ \t\n\r\v\f]*$`)

func isNumeric(text string) bool { return number.MatchString(text) }

func offset(cursor string) int64 {
	raw, err := base64.StdEncoding.DecodeString(cursor)
	if err != nil {
		if raw, err = base64.RawStdEncoding.DecodeString(cursor); err != nil {
			return 0
		}
	}
	value, err := apiwrite.Decode(raw)
	if data, ok := value.(fields); ok && err == nil {
		return max(0, apiwrite.Int(data.Get("offset")))
	}
	return 0
}

func (c *call) toolList() []any {
	out := []any{}
	for _, tool := range c.actorTools() {
		if c.visible(tool) {
			out = append(out, tool.entry(c))
		}
	}
	return out
}

// entry is the tool as tools/list shows it.
func (t *definition) entry(c *call) fields {
	if t.rest == nil {
		return t.fields
	}
	out := m()
	for _, key := range t.fields.Keys() {
		out.Set(key, t.fields.Get(key))
	}
	out.Set("inputSchema", t.rest.schema(c))
	return out
}

func callTool(c *call, q message) (*methodResult, error) {
	name, err := q.textParam("name")
	if err != nil {
		return nil, err
	}
	if q.params.Get("name") == nil {
		return nil, &rpcError{code: invalidParams, message: "Missing [name] parameter."}
	}
	for _, tool := range c.actorTools() {
		if tool.name != name || !c.visible(tool) {
			continue
		}
		c.name = name
		reply, err := c.run(tool)
		if err != nil {
			c.s.report(err)
			reply = &response{text: "An internal server error occurred.", failed: true}
		}
		return &methodResult{body: m("content", []any{m("type", "text", "text", reply.text)}, "isError", reply.failed)}, nil
	}
	return nil, &rpcError{code: invalidParams, message: "Tool [" + name + "] not found."}
}

// attempt is callHandler() for prompts and resources, which reply with a JSON-RPC error.
func (c *call) attempt(fn func(*call) (*response, error)) (*response, error) {
	reply, err := c.guard(fn)
	if refused, ok := errors.AsType[*rpcError](err); ok {
		return nil, refused
	}
	if err != nil {
		c.s.report(err)
		return nil, &rpcError{code: internalError, message: "An internal server error occurred."}
	}
	if reply.failed {
		return nil, &rpcError{code: internalError, message: reply.text}
	}
	return reply, nil
}

func getPrompt(c *call, q message) (*methodResult, error) {
	name, err := q.textParam("name")
	if err != nil {
		return nil, err
	}
	if !apiwrite.Bool(name) {
		return nil, &rpcError{code: invalidParams, message: "Missing [name] parameter."}
	}
	for _, item := range meta().prompts {
		prompt := item.(fields)
		if prompt.Get("name") == name {
			return &methodResult{body: m("description", prompt.Get("description"), "messages",
				[]any{m("role", "user", "content", m("type", "text", "text", prompts[name](c.args)))})}, nil
		}
	}
	return nil, &rpcError{code: invalidParams, message: "Prompt [" + name + "] not found."}
}

var applicationURI = regexp.MustCompile(`^coolify://application/([^/]+)\n?$`)

func readResource(c *call, q message) (*methodResult, error) {
	uri, err := q.textParam("uri")
	if err != nil {
		return nil, err
	}
	missing := func(text string) (*methodResult, error) {
		var data any
		if uri != "" {
			data = m("uri", uri)
		}
		return nil, &rpcError{code: invalidParams, message: text, data: data}
	}
	if !apiwrite.Bool(uri) {
		return missing("Missing [uri] parameter.")
	}
	kind, read := "", (func(*call) (*response, error))(nil)
	if uri == "coolify://overview" {
		kind, read = "coolify-overview", overviewResource
	} else if match := applicationURI.FindStringSubmatch(uri); match != nil {
		c.args.Set("uuid", match[1])
		kind, read = "coolify-application", applicationResource
	} else {
		return missing("Resource [" + uri + "] not found.")
	}
	c.name = kind
	reply, err := c.attempt(read)
	if err != nil {
		return nil, err
	}
	return &methodResult{body: m("contents", []any{m("text", reply.text, "uri", uri, "mimeType", "application/json")})}, nil
}
