package api

import (
	"errors"
	"net/http"

	"app/internal/access"
	"app/internal/apipage"
)

// NotFound is the error of an Instance route for a 404 with "<label> not found.".
type NotFound string

func (label NotFound) Error() string { return string(label) + " not found." }

// instance is Protected for a route that only an instance admin with a token of the root team reads.
func (a *App) instance(read func(*Context) (any, error)) http.HandlerFunc {
	return a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		c := &Context{a, w, r, p}
		if p.TeamID != 0 {
			apipage.Message(w, http.StatusForbidden, "Workers require a root-team API token.")
			return
		}
		if !p.Admin {
			c.Deny()
			return
		}
		body, err := read(c)
		if missing, ok := errors.AsType[NotFound](err); ok {
			apipage.Message(w, http.StatusNotFound, missing.Error())
			return
		}
		if err != nil {
			apipage.Failed(w)
			return
		}
		apipage.Write(w, http.StatusOK, body)
	})
}
