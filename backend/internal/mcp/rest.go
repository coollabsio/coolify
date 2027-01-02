package mcp

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// action is one REST route behind a tool. A tool never lets the client choose a route.
type action struct {
	name, method, ability, description string
	path                               string
	paths                              fields // By the resource argument, instead of path.
	confirm                            bool
}

// restTool ports RestActionTool.
type restTool struct {
	name    string
	actions []action
	params  [][2]string // Name and description of the path parameters.
	data    string      // Description of the body, or empty.
}

func newRestTool(name string, entry fields) *restTool {
	t := &restTool{name: name, data: apiwrite.String(entry.Get("data"))}
	for _, item := range entry.Get("actions").([]any) {
		pair := item.([]any)
		spec := pair[1].(fields)
		t.actions = append(t.actions, action{
			name: pair[0].(string), method: spec.Get("method").(string), ability: spec.Get("ability").(string), description: spec.Get("description").(string),
			path: apiwrite.String(spec.Get("path")), paths: spec.Child("paths"), confirm: spec.Get("confirm") == true,
		})
	}
	for _, item := range entry.Get("params").([]any) {
		pair := item.([]any)
		t.params = append(t.params, [2]string{pair[0].(string), pair[1].(string)})
	}
	return t
}

func (t *restTool) available(c *call) (out []action, names []string) {
	for _, a := range t.actions {
		if c.can(a.ability) {
			out, names = append(out, a), append(names, a.name)
		}
	}
	return out, names
}

func (t *restTool) schema(c *call) fields {
	actions, names := t.available(c)
	var lines, resources []string
	confirm := false
	for _, a := range actions {
		line := a.name + ": " + a.description
		if a.confirm {
			line, confirm = line+" (needs confirm=true)", true
		}
		lines = append(lines, line)
		if a.paths != nil {
			for _, resource := range a.paths.Keys() {
				if !slices.Contains(resources, resource) {
					resources = append(resources, resource)
				}
			}
		}
	}
	properties := m("action", m("description", strings.Join(lines, "; "), "enum", names, "type", "string"))
	if resources != nil {
		properties.Set("resource", m("description", "Resource type for actions that support several ("+strings.Join(resources, " | ")+").", "enum", resources, "type", "string"))
	}
	for _, param := range t.params {
		properties.Set(param[0], m("description", param[1], "type", "string"))
	}
	if t.data != "" {
		properties.Set("data", m("description", t.data, "type", "object"))
	}
	if confirm {
		properties.Set("confirm", m("description", "Must be true for destructive actions.", "type", "boolean"))
	}
	return m("properties", properties, "type", "object", "required", []string{"action"})
}

func (t *restTool) run(c *call) (*response, error) {
	name, _ := c.args.Get("action").(string)
	i := slices.IndexFunc(t.actions, func(a action) bool { return a.name == name })
	if i < 0 {
		_, names := t.available(c)
		return c.fail("action must be one of: " + strings.Join(names, ", ") + ".")
	}
	a := t.actions[i]
	if denied, err := c.ensureAbility(a.ability); denied != nil || err != nil {
		return denied, err
	}
	if a.confirm {
		if refused, err := c.ensureConfirmed(t.name + " " + name); refused != nil || err != nil {
			return refused, err
		}
	}
	path := a.path
	if a.paths != nil {
		resource, _ := c.args.Get("resource").(string)
		if path = apiwrite.String(a.paths.Get(resource)); path == "" {
			return c.fail("resource must be one of: " + strings.Join(a.paths.Keys(), ", ") + ".")
		}
	}
	data := m()
	if value := c.args.Get("data"); value != nil {
		var ok bool
		if data, ok = object(value); !ok {
			return c.fail("data must be a JSON object.")
		}
	}
	params, context := m(), m("action", name, "resource", c.args.Get("resource"), "status", nil)
	for _, param := range t.params {
		value := c.args.Get(param[0])
		switch value.(type) {
		case nil:
			continue
		case fields, []any:
			return c.fail(param[0] + " must be a string.")
		}
		params.Set(param[0], value)
		if !context.Has(param[0]) {
			context.Set(param[0], apiwrite.String(value))
		}
	}
	if t.name == "manage_application" && a.method == http.MethodPatch {
		if err := c.keepRepositoryCredentials(params, data); err != nil {
			return nil, err
		}
	}
	result, refused := c.callAPI(a.method, path, params, data)
	if refused != "" {
		return c.fail(refused)
	}
	context.Set("status", result.status)
	if result.status >= 400 {
		message := result.message()
		if errors, ok := array(result.body.Get("errors")); ok {
			raw, err := apiwrite.Encode(errors)
			if err != nil {
				return nil, err
			}
			message += " " + string(raw)
		}
		if conflict, ok := array(result.body.Get("conflict")); ok {
			raw, err := apiwrite.Encode(m("conflict", conflict))
			if err != nil {
				return nil, err
			}
			message += " " + string(raw)
		}
		return c.failWith(message, context)
	}
	var pagination any
	if result.total != nil {
		pagination = m("total", *result.total)
	}
	body := any(result.list)
	if result.list == nil {
		body = result.body
	}
	text, err := encodeText(c.respond(body, nil, pagination))
	if err != nil {
		return nil, err
	}
	return &response{text: text}, c.audit("success", context)
}

// MCP lists repositories without credentials even for a root token. A client
// that sends the listed URL back must not erase the stored credentials.
func (c *call) keepRepositoryCredentials(params, data fields) error {
	repository, ok := data.Get("git_repository").(string)
	if !ok || params.Get("uuid") == nil {
		return nil
	}
	uuid := apiwrite.String(params.Get("uuid"))
	var project, environment string
	var stored *string
	err := c.s.DB.QueryRowContext(c.ctx, `SELECT p.uuid,e.uuid,a.git_repository FROM applications a
 JOIN environments e ON e.id=a.environment_id JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$1 AND a.uuid=$2 AND a.deleted_at IS NULL`, c.p.TeamID, uuid).Scan(&project, &environment, &stored)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if c.sees(project, environment, uuid) && stored != nil && repository != *stored && repository == phpvalue.GitURLWithoutCredentials(*stored) {
		data.Delete("git_repository")
	}
	return nil
}

func array(value any) (any, bool) {
	switch v := value.(type) {
	case []any:
		return v, true
	case fields:
		return v, v != nil
	}
	return nil, false
}

// apiResult is the reply of a route: an object in body, or a list.
type apiResult struct {
	status int
	body   fields
	list   []any
	total  *int64
}

func (r apiResult) message() string {
	if value := r.body.Get("message"); value != nil {
		return apiwrite.String(value)
	}
	return "Request failed."
}

var (
	placeholder = regexp.MustCompile(`\{(\w+)\}`)
	segment     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:\-]{0,254}\n?$`)
	neverReturn = regexp.MustCompile(`(?i)(private_key|secret|api_key|license_key|user_key|webhook_url|authorization_header|password|^(internal|external)_db_url\n?$|(^|_)token\n?$)`)
	// Routes that MCP must never reach, even by mistake.
	blockedPaths = []string{"api/v1/enable", "api/v1/disable", "api/v1/mcp/", "api/v1/feedback", "api/v1/sentinel/", "api/v1/settings/", "api/v1/teams"}
)

const maxData = 1_048_576

// callAPI runs a fixed API route inside this request. The route has its own checks for the token, the address, the
// team and the abilities. refused is a message for the client when no route runs.
func (c *call) callAPI(method, path string, params, data fields) (result apiResult, refused string) {
	path = placeholder.ReplaceAllStringFunc(path, func(match string) string {
		name := match[1 : len(match)-1]
		value := params.Get(name)
		text, ok := value.(string)
		if number, isNumber := value.(int64); isNumber && number >= 0 {
			text = strconv.FormatInt(number, 10)
		} else if !ok || !segment.MatchString(text) || strings.Contains(text, "..") {
			if refused == "" {
				refused = name + " is missing or has invalid characters."
			}
			return ""
		}
		return url.PathEscape(text)
	})
	if refused != "" {
		return result, refused
	}
	target := "/api/v1/" + strings.TrimLeft(path, "/")
	for _, blocked := range blockedPaths {
		if strings.HasPrefix(target[1:], blocked) {
			return result, "This API route is not available through MCP."
		}
	}
	raw := []byte("{}")
	if data.Len() > 0 {
		var err error
		if raw, err = apiwrite.Encode(data); err != nil {
			return apiResult{status: 500, body: m("message", "Something went wrong while processing the request.")}, ""
		}
	}
	if len(raw) > maxData {
		return result, "Request data is too large."
	}
	if method == http.MethodGet || method == http.MethodDelete {
		raw = nil
		if query := buildQuery(data); query != "" {
			target += "?" + query
		}
	}
	ctx, bridge := access.WithBridge(c.ctx)
	r, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(raw))
	if err != nil {
		return apiResult{status: 500, body: m("message", "Something went wrong while processing the request.")}, ""
	}
	r.Header = c.r.Header.Clone()
	r.Header.Del("Content-Length")
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Content-Type", "application/json")
	r.Host, r.RemoteAddr, r.TLS, r.RequestURI = c.r.Host, c.r.RemoteAddr, c.r.TLS, target
	w := httptest.NewRecorder()
	c.s.API.ServeHTTP(w, r)

	result.status = w.Code
	if values := w.Header().Values("X-Total-Count"); len(values) > 0 {
		total := apiwrite.Int(values[0])
		result.total = &total
	}
	decoded, err := apiwrite.Decode(w.Body.Bytes())
	decoded = filterKeys(decoded, neverReturn.MatchString)
	if !bridge.Sensitive {
		// Some write responses have credentials for a token that can only write. The management actions need the id.
		decoded = scrub(decoded, "id")
	}
	switch v := decoded.(type) {
	case []any:
		result.list, result.body = v, m()
	case fields:
		result.body = v
	}
	if err != nil || result.body == nil {
		result.body, result.list = m("message", w.Body.String()), nil
	}
	return result, ""
}

// buildQuery is http_build_query().
func buildQuery(data fields) string {
	var parts []string
	var add func(prefix string, value any)
	add = func(prefix string, value any) {
		switch v := value.(type) {
		case nil:
		case fields:
			for _, key := range v.Keys() {
				add(prefix+"["+key+"]", v.Get(key))
			}
		case []any:
			for i, item := range v {
				add(fmt.Sprintf("%s[%d]", prefix, i), item)
			}
		case bool:
			parts = append(parts, url.QueryEscape(prefix)+"="+map[bool]string{true: "1", false: "0"}[v])
		default:
			parts = append(parts, url.QueryEscape(prefix)+"="+url.QueryEscape(apiwrite.String(v)))
		}
	}
	for _, key := range data.Keys() {
		add(key, data.Get(key))
	}
	return strings.Join(parts, "&")
}

// Routes are the API routes that the tools can call, as "METHOD /api/v1/path".
func Routes() []string {
	var out []string
	for _, t := range meta().tools {
		if t.rest == nil {
			continue
		}
		for _, a := range t.rest.actions {
			paths := []any{a.path}
			if a.paths != nil {
				paths = nil
				for _, resource := range a.paths.Keys() {
					paths = append(paths, a.paths.Get(resource))
				}
			}
			for _, path := range paths {
				out = append(out, a.method+" /api/v1/"+strings.TrimLeft(apiwrite.String(path), "/"))
			}
		}
	}
	return out
}
