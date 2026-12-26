package routes

import (
	"net/http"

	"app/internal/access"
	"app/internal/api"
)

func adapt(h func(http.ResponseWriter, *http.Request, access.Principal)) api.Handler {
	return func(c *api.Context) { h(c.W, c.R, c.P) }
}
