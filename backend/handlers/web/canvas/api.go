package canvas

import (
	"net/http"

	"app/internal/access"
	"app/internal/api"
	"app/internal/apiwrite"
	"app/internal/webauth"
)

// API is a route of the REST API whose handler does not use apiwrite.Handler. The canvas calls it with the browser session:
// canvas/api/<path> is /api/v1/<path>.
func API(handler api.Handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		a := c.App
		return c.API(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
			handler(&api.Context{App: &api.App{DB: a.DB, Write: a.Write, Effects: a.Write.Effects, Audit: a.Crypt}, W: w, R: r, P: p})
		}), nil
	}
}

// Call is a route of the REST API whose handler uses apiwrite.Handler.
func Call(handler apiwrite.Handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) { return c.API(c.App.Write.Handle(handler)), nil }
}
