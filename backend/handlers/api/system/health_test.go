package system_test

import (
	"database/sql"
	"net/http/httptest"
	"os"
	"testing"

	"app/handlers/api/system"
	"app/internal/api"
	"app/internal/sqltext"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestVersion(t *testing.T) {
	w := httptest.NewRecorder()
	system.Version(&api.Context{App: &api.App{Version: "4.8.0-rc.2"}, W: w})
	if w.Code != 200 || w.Body.String() != "4.8.0-rc.2" || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("wrong version response: %d %q %v", w.Code, w.Body.String(), w.Header())
	}
}

func TestMigrationReadiness(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL for PostgreSQL tests")
	}
	pool, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	db := sqltext.New(pool)
	defer db.Close()
	// Keep every check on the same connection and hide permanent tables.
	db.SetMaxOpenConns(1)
	exec := func(query sqltext.SQL) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}
	exec("SET search_path = pg_temp")

	check := func(enabled bool, status int, body string) {
		t.Helper()
		for _, path := range []string{"/api/health", "/api/v1/health"} {
			w := httptest.NewRecorder()
			req := httptest.NewRequest("GET", path, nil)
			system.Health(&api.Context{App: &api.App{DB: db, Enabled: enabled, Migrations: []string{"01_first", "02_second"}}, W: w, R: req})
			if w.Code != status || w.Body.String() != body || w.Header().Get("X-Coolify-Version") != "" {
				t.Errorf("%s returned %d %q %v", path, w.Code, w.Body.String(), w.Header())
			}
		}
	}

	const busy = "Database migrations are running."
	check(true, 503, busy)
	exec("CREATE TEMP TABLE migrations (migration varchar(255))")
	exec("INSERT INTO pg_temp.migrations VALUES ('01_first'), ('00_obsolete')")
	check(true, 503, busy)
	check(false, 200, "OK")
	exec("INSERT INTO pg_temp.migrations VALUES ('02_second')")
	check(true, 200, "OK")
	// PHP catches database errors separately from an absent repository.
	exec("ALTER TABLE pg_temp.migrations RENAME COLUMN migration TO old_name")
	check(true, 200, "OK")
}
