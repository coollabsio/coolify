// Package mcp serves Coolify's MCP server (app/Mcp) for the /mcp route. A tool that groups REST actions calls the Go
// API route in this process, so the validation, permissions and redaction of the route apply.
package mcp

import (
	"context"
	"database/sql"
	"math"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"
)

// Server holds what the tools need.
type Server struct {
	API     http.Handler // The routes of /api/v1.
	DB      *sql.DB      // The read-only pool.
	Write   *apiwrite.Service
	Version string // Of Coolify.
	Root    string // The directory with the service templates.
}

// call is one request of a client. Its middleware already checked the token, the team and the MCP switches.
type call struct {
	s    *Server
	r    *http.Request
	ctx  context.Context
	p    access.Principal
	args fields
	name string // Of the tool.
}

// response is Response::text() or Response::error().
type response struct {
	text   string
	failed bool
}

type tool func(c *call) (*response, error)

// tools are the ports of the tools that are not a list of REST actions. Each file adds its own from init().
var tools = map[string]tool{}

func register(name, ability string, run tool) {
	if tools[name] != nil {
		panic("registered twice: " + name)
	}
	tools[name] = func(c *call) (*response, error) {
		if denied, err := c.ensureAbility(ability); denied != nil || err != nil {
			return denied, err
		}
		return run(c)
	}
}

func (c *call) run(t *definition) (*response, error) {
	if t.rest != nil {
		return c.guard(t.rest.run)
	}
	return c.guard(tools[t.name])
}

func (c *call) guard(fn func(*call) (*response, error)) (reply *response, err error) {
	defer func() {
		if value := recover(); value != nil {
			err = &panicked{value, debug.Stack()}
		}
	}()
	return fn(c)
}

// can is currentTokenCan().
func (c *call) can(ability string) bool { return c.p.HasAbility("root") || c.p.HasAbility(ability) }

// wholeTeam is AccessResolver::coversWholeTeam().
func (c *call) wholeTeam() bool { return len(c.p.Layers) == 0 }

// actorTools is CoolifyServer::toolsForCurrentActor().
func (c *call) actorTools() []*definition {
	if c.wholeTeam() {
		return meta().tools
	}
	servers := len(c.p.ServerGrants()) > 0
	return slices.DeleteFunc(slices.Clone(meta().tools), func(t *definition) bool { return t.teamLevel && !(servers && t.serverScope) })
}

// visible is Tool::shouldRegister().
func (c *call) visible(t *definition) bool {
	if slices.Contains([]string{"list_workers", "manage_workers", "manage_failed_jobs"}, t.name) && (c.p.TeamID != 0 || !c.p.Admin) {
		return false
	}
	if slices.Contains([]string{"list_clusters", "manage_cluster", "list_nodes", "manage_node", "manage_cluster_application", "manage_cluster_database", "manage_cluster_stack", "manage_registry_credential"}, t.name) && !c.nodesInUse() {
		return false
	}
	if t.rest != nil {
		return slices.ContainsFunc(t.rest.actions, func(a action) bool { return c.can(a.ability) })
	}
	switch t.name {
	case "control", "deploy", "cancel_deployment":
		return c.can("deploy")
	case "get_logs":
		return c.can("read:sensitive")
	case "list_github_repositories", "list_github_branches":
		return c.hasGithubApp()
	}
	return true
}

func (c *call) hasGithubApp() bool {
	found, err := models.Exists[models.GithubApp](c.s.Write.Context(c.ctx), "true")
	if err != nil {
		c.s.report(err)
	}
	return found
}

func (c *call) ensureAbility(ability string) (*response, error) {
	if c.can(ability) {
		return nil, nil
	}
	err := c.audit("denied", m("reason", "missing_ability", "required_ability", ability))
	return &response{text: "Missing required permissions: " + ability, failed: true}, err
}

func (c *call) ensureConfirmed(action string) (*response, error) {
	if truth(c.args.Get("confirm")) {
		return nil, nil
	}
	return c.fail(action + " requires confirm=true.")
}

func (c *call) ensureTeamCredentials() (*response, error) {
	if c.p.CanUseTeamCredentials() {
		return nil, nil
	}
	err := c.audit("denied", m("reason", "team_credentials"))
	return &response{text: "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages.", failed: true}, err
}

// truth is filter_var($value, FILTER_VALIDATE_BOOLEAN).
func truth(value any) bool {
	switch value.(type) {
	case fields, []any:
		return false
	}
	switch strings.ToLower(strings.Trim(apiwrite.String(value), " \t\n\r\v\f")) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

// success is mcpSuccess(): the reply and its audit event.
func (c *call) success(payload fields, context ...any) (*response, error) {
	text, err := encodeText(payload)
	if err != nil {
		return nil, err
	}
	return &response{text: text}, c.audit("success", m(context...))
}

// fail is mcpError().
func (c *call) fail(message string, context ...any) (*response, error) {
	return c.failWith(message, m(context...))
}

func (c *call) failWith(message string, context fields) (*response, error) {
	if !context.Has("reason") {
		context.Set("reason", message)
	}
	return &response{text: message, failed: true}, c.audit("error", context)
}

// audit records mcp.tool.called. A long argument is cut after the redaction.
func (c *call) audit(outcome string, context fields) error {
	entry := m("tool", c.name, "team_id", c.p.TeamID, "outcome", outcome)
	redacted := apiwrite.Redact(context).(fields)
	for _, key := range redacted.Keys() {
		value := redacted.Get(key)
		switch value.(type) {
		case fields, []any:
			raw, err := apiwrite.Encode(value)
			if err != nil {
				return err
			}
			value = string(unescape(raw, true, false))
		}
		if text, ok := value.(string); ok {
			limit := 255
			if key == "reason" {
				limit = 1000
			}
			value = phpvalue.Limit(text, limit)
		}
		entry.Set(key, value)
	}
	return c.write(func(u *apiwrite.Unit) error { return u.Audit("mcp.tool.called", entry) })
}

// write runs fn in its own transaction as the user of the token.
func (c *call) write(fn func(u *apiwrite.Unit) error) error {
	return c.s.Write.ActingAsToken(c.r, c.p).InTx(c.ctx, fn)
}

// respond is the payload of respond(). Suggestions for hidden tools are left out.
func (c *call) respond(data any, actions []any, pagination any) fields {
	payload := m("data", data)
	if actions = c.onlyVisible(actions); len(actions) > 0 {
		payload.Set("_actions", actions)
	}
	if page, ok := pagination.(fields); ok && page != nil {
		payload.Set("_pagination", page)
	}
	return payload
}

func (c *call) onlyVisible(suggestions []any) []any {
	shown := map[any]bool{}
	return slices.DeleteFunc(suggestions, func(item any) bool {
		name := item.(fields).Get("tool")
		if _, known := shown[name]; !known {
			i := slices.IndexFunc(meta().tools, func(t *definition) bool { return t.name == name })
			shown[name] = i >= 0 && c.visible(meta().tools[i])
		}
		return !shown[name]
	})
}

// suggest is one entry of _actions or next_tools.
func suggest(tool string, args any, hint string) any {
	return m("tool", tool, "args", args, "hint", hint)
}

// text is an argument that is a string and not empty.
func (c *call) text(name string) (string, bool) {
	value, ok := c.args.Get(name).(string)
	return value, ok && value != ""
}

type page struct{ number, size, offset int64 }

func (c *call) page() page {
	size := int64(50)
	if value := c.args.Get("per_page"); value != nil {
		size = min(100, max(1, intOf(value)))
	}
	number := int64(1)
	if value := c.args.Get("page"); value != nil {
		number = max(1, min(math.MaxInt64/size, intOf(value)))
	}
	return page{number, size, (number - 1) * size}
}

// intOf is the (int) cast. PHP casts an array to 0 or 1.
func intOf(value any) int64 {
	switch v := value.(type) {
	case fields:
		return int64(min(1, v.Len()))
	case []any:
		return int64(min(1, len(v)))
	}
	return apiwrite.Int(value)
}

func slicePage[T any](p page, all []T) []T {
	total := int64(len(all))
	start := min(p.offset, total)
	return all[start:min(start+p.size, total)]
}

func (c *call) pagination(p page, total int, extra fields) fields {
	pages := (int64(total) + p.size - 1) / p.size
	out := m("page", p.number, "per_page", p.size, "total", total, "total_pages", pages)
	if p.number < pages {
		args := m()
		if extra != nil {
			for _, key := range extra.Keys() {
				args.Set(key, extra.Get(key))
			}
		}
		args.Set("page", p.number+1)
		args.Set("per_page", p.size)
		out.Set("next", m("tool", c.name, "args", args))
	}
	return out
}

func summary(description string) string {
	first, _, _ := strings.Cut(description, ". ")
	return first + "."
}

// scrub removes the sensitive keys at each depth, without the kept ones.
func scrub(value any, keep ...string) any {
	return filterKeys(value, func(key string) bool { return meta().sensitive[key] && !slices.Contains(keep, key) })
}

func filterKeys(value any, drop func(string) bool) any {
	switch v := value.(type) {
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = filterKeys(v[i], drop)
		}
		return out
	case fields:
		if v == nil {
			return value
		}
		out := m()
		for _, key := range v.Keys() {
			if !drop(key) {
				out.Set(key, filterKeys(v.Get(key), drop))
			}
		}
		return out
	}
	return value
}
