package other_test

import (
	"database/sql"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"app/internal/other"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestVersion(t *testing.T) {
	w := httptest.NewRecorder()
	other.Version(w, "4.8.0-rc.2")
	if w.Code != 200 || w.Body.String() != "4.8.0-rc.2" || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("wrong version response: %d %q %v", w.Code, w.Body.String(), w.Header())
	}
}

func TestMigrationNames(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "database", "migrations")
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"02_second.php", "01_first.php", "nested/03_inner.php", "notes.php", "04_later.php.txt", ".01_copy.php"} {
		if err := os.WriteFile(filepath.Join(dir, file), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}

	names, err := other.MigrationNames(root)
	if err != nil || !slices.Equal(names, []string{"01_first", "02_second"}) {
		t.Fatalf("got migrations %v, error %v", names, err)
	}
}

func TestMigrationReadiness(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL for PostgreSQL tests")
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Keep every check on the same connection and hide permanent tables.
	db.SetMaxOpenConns(1)
	exec := func(query string) {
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
			other.Health(w, req, db, enabled, []string{"01_first", "02_second"})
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
