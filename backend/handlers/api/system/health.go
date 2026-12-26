// Package system serves the health and version of the instance, its API and MCP switches, and the feedback route.
package system

import (
	"errors"
	"io"
	"net/http"

	"app/internal/api"

	"github.com/jackc/pgx/v5/pgconn"
)

func Health(c *api.Context) {
	if c.Enabled {
		var pending bool
		err := c.DB.QueryRowContext(c.R.Context(), `
            SELECT EXISTS (
                SELECT unnest($1::text[])
                EXCEPT SELECT migration FROM migrations
            )`, c.Migrations).Scan(&pending)
		// PHP reports a missing repository as pending, but ignores all other
		// database errors. This endpoint checks upgrade progress, not DB liveness.
		pgErr, _ := errors.AsType[*pgconn.PgError](err)
		if pending || (pgErr != nil && pgErr.Code == "42P01") {
			respond(c.W, http.StatusServiceUnavailable, "Database migrations are running.")
			return
		}
	}
	respond(c.W, http.StatusOK, "OK")
}

func Version(c *api.Context) {
	respond(c.W, http.StatusOK, c.Version)
}

// PostRequired answers the former control URLs, which remain readable solely
// to direct callers to POST. Like PHP, the ability check of the operation runs
// before this 405.
func PostRequired(c *api.Context) {
	w := c.W
	w.Header().Set("Allow", "POST")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(http.StatusMethodNotAllowed)
	w.Write([]byte(`{"message":"This endpoint has changed to a POST request."}`))
}

func respond(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}
