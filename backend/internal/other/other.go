package other

import (
	"database/sql"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// MigrationNames mirrors Laravel's non-recursive *_*.php discovery.
// Coolify currently registers no additional migration directories.
func MigrationNames(root string) ([]string, error) {
	files, err := os.ReadDir(filepath.Join(root, "database", "migrations"))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, file := range files {
		name := file.Name()
		if !file.IsDir() && !strings.HasPrefix(name, ".") && strings.Contains(name, "_") && strings.HasSuffix(name, ".php") {
			names = append(names, strings.TrimSuffix(name, ".php"))
		}
	}
	return names, nil
}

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
