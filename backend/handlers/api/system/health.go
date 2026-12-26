// Package system serves the health and version of the instance, its API and MCP switches, and the feedback route.
package system

import (
	"database/sql"
	"errors"
	"io"
	"net/http"

	"github.com/jackc/pgx/v5/pgconn"
)

func Health(w http.ResponseWriter, r *http.Request, db *sql.DB, enabled bool, migrations []string) {
	if enabled {
		var pending bool
		err := db.QueryRowContext(r.Context(), `
            SELECT EXISTS (
                SELECT unnest($1::text[])
                EXCEPT SELECT migration FROM migrations
            )`, migrations).Scan(&pending)
		// PHP reports a missing repository as pending, but ignores all other
		// database errors. This endpoint checks upgrade progress, not DB liveness.
		pgErr, _ := errors.AsType[*pgconn.PgError](err)
		if pending || (pgErr != nil && pgErr.Code == "42P01") {
			respond(w, http.StatusServiceUnavailable, "Database migrations are running.")
			return
		}
	}
	respond(w, http.StatusOK, "OK")
}

func Version(w http.ResponseWriter, version string) {
	respond(w, http.StatusOK, version)
}

func respond(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}
