// Package api has what the routes of the API program share: the router with its checks, the limits, the blocks of failing clients and the
// audit file. The routes are in app/routes, the handlers in app/handlers/api, and app/bootstrap connects the parts.
package api

import (
	"context"
	"net/http"
	"time"

	"app/internal/access"
	"app/internal/apipage"
	"app/internal/apiwrite"

	"go.laravel.com/routing"
)

const prefix = "/api/v1"

// Context is a request that passed the checks of its route.
type Context struct {
	*App
	W http.ResponseWriter
	R *http.Request
	P access.Principal
}

// ModelContext is the context for reads of app/models.
func (c *Context) ModelContext() context.Context { return apiwrite.WithReads(c.R.Context(), c.DB) }

// Deny records that a policy refused the request, and answers it.
func (c *Context) Deny() {
	c.Effects.AuditPolicyDenied(c.R, c.DB, c.Cloud, &c.P)
	apipage.Write(c.W, http.StatusForbidden, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
}

// Handler answers a request that only reads, and the project routes.
type Handler func(*Context)

// Router registers routes. The name of the method says which checks run before the handler. A method registers nothing while the setting of
// its routes is off. Paths are relative to /api/v1, except for Health, Feedback, Webhook and MCP.
type Router struct {
	*App
	routes *routing.Router
}

// NewRouter registers on routes. The app must be complete, because the routes keep its write service.
func NewRouter(a *App, routes *routing.Router) *Router { return &Router{a, routes} }

func (r *Router) read(pattern string, h Handler) {
	a := r.App
	r.routes.Handle(pattern, a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) { h(&Context{a, w, r, p}) }))
}

// Health registers a route without a token. Only the limit of the client applies.
func (r *Router) Health(pattern string, h Handler) {
	a := r.App
	r.routes.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := a.Rate
		if r.URL.Path == "/api/health" {
			limit = 1000
		}
		if a.Limits.allow(r.Context(), w, a.client(r), limit, time.Now().Unix()) {
			h(&Context{App: a, W: w, R: r})
		}
	}))
}

// Core registers a GET route that is always on.
func (r *Router) Core(path string, h Handler) { r.read("GET "+prefix+path, h) }

// Get registers a GET route behind COOLIFY_EXTENDED_API.
func (r *Router) Get(path string, h Handler) {
	if r.Extended {
		r.read("GET "+prefix+path, h)
	}
}

// Instance registers a GET route behind COOLIFY_EXTENDED_API that only an instance admin with a token of the root team reads.
func (r *Router) Instance(path string, read func(*Context) (any, error)) {
	if r.Extended {
		r.routes.Handle("GET "+prefix+path, r.instance(read))
	}
}

// ProjectUpdate registers a route behind COOLIFY_PROJECT_WRITES.
func (r *Router) ProjectUpdate(pattern string, h Handler) {
	if r.ProjectWrites && r.Effects != nil {
		r.read(versioned(pattern), h)
	}
}

// ProjectWrite registers a route behind COOLIFY_PROJECT_WRITES and COOLIFY_EXTENDED_API.
func (r *Router) ProjectWrite(pattern string, h Handler) {
	if r.Extended {
		r.ProjectUpdate(pattern, h)
	}
}

// writes tells whether COOLIFY_API_WRITES is on.
func (r *Router) writes() bool { return r.Effects != nil && r.Writes && r.Extended }

// Write registers a route behind COOLIFY_API_WRITES, for example "POST /tags".
func (r *Router) Write(pattern string, handler apiwrite.Handler) {
	if r.writes() {
		r.routes.Handle(versioned(pattern), r.Protected(r.App.Write.Handle(handler)))
	}
}

// Terminal is Write with the middleware of the terminal API: throttle:terminal-api-exec and terminal.team.enabled.
func (r *Router) Terminal(pattern string, handler apiwrite.Handler) {
	if r.writes() {
		r.routes.Handle(versioned(pattern), r.terminal(handler))
	}
}

// Limited is Write without a token: only the limit of the api group applies, and the handler checks who sends the request.
func (r *Router) Limited(pattern string, handler apiwrite.Handler) {
	if !r.writes() {
		return
	}
	a, push := r.App, r.App.Write.HandleGuest(handler)
	r.routes.Handle(versioned(pattern), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.Limits.allow(r.Context(), w, a.client(r), a.Rate, time.Now().Unix()) {
			push(w, r)
		}
	}))
}

// TokenExchange is Write for a CI job, which sends its ID token instead of an API token.
func (r *Router) TokenExchange(pattern string, handler apiwrite.Handler) {
	if r.writes() {
		r.routes.Handle(versioned(pattern), r.exchangeToken(handler))
	}
}

// Feedback is Write without a token and with throttle:feedback.
func (r *Router) Feedback(pattern string, handler apiwrite.Handler) {
	if r.writes() {
		r.routes.Handle(pattern, r.feedback(handler))
	}
}

// Webhook registers a route behind COOLIFY_GO_WEBHOOKS. It has no token and no limit.
func (r *Router) Webhook(pattern string, handler apiwrite.Handler) {
	if r.Effects != nil && r.Webhooks {
		r.routes.Handle(pattern, r.App.Write.HandleGuest(handler))
	}
}

// mcpOn tells whether COOLIFY_GO_MCP is on. The tools need the write service.
func (r *Router) mcpOn() bool { return r.MCPServer && r.App.Write != nil }

// ServeMCP registers the route of the MCP server behind COOLIFY_GO_MCP.
func (r *Router) ServeMCP(pattern string) {
	if r.mcpOn() {
		r.enableMCP()
		r.routes.Handle(pattern, http.HandlerFunc(r.serveMCP))
	}
}

// RefuseMCP registers a method that the MCP server does not have.
func (r *Router) RefuseMCP(pattern string) {
	if r.mcpOn() {
		r.routes.Handle(pattern, http.HandlerFunc(noMCP))
	}
}

func versioned(pattern string) string {
	for i := range pattern {
		if pattern[i] == ' ' {
			return pattern[:i+1] + prefix + pattern[i+1:]
		}
	}
	panic("api: the pattern " + pattern + " has no method")
}
