package bootstrap

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"app/internal/api"
	"app/internal/sqltext"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestPilotRoutes(t *testing.T) {
	a := &api.App{Rate: 2}
	h, err := Handler(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		path   string
		status int
		body   string
	}{
		{"/api/v1/health", 200, "OK"},
		{"/api/v1/health", 200, "OK"},
		{"/api/v1/health", 429, ""},
		{"/api/health", 200, "OK"},
		{"/api/v1/missing", 404, ""},
	} {
		r := httptest.NewRequest("GET", test.path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != test.status || (test.body != "" && w.Body.String() != test.body) {
			t.Fatalf("%s: got %d %q", test.path, w.Code, w.Body.String())
		}
	}
}

func TestPilotUsesReadOnlyConnections(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := openDB(url, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A transaction-local probe leaves no table even if the guard is broken.
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(t.Context(), "CREATE TABLE pilot_write_probe (id bigint)")
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != "25006" {
		t.Fatalf("expected PostgreSQL to reject writes, got %v", err)
	}
}

// Requests share the Laravel kernel and limits. Each token must keep its own
// team even when other requests run between the guard and project query.
func TestConcurrentTeams(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	pool, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	db := sqltext.New(pool)
	defer db.Close()
	db.SetMaxOpenConns(1) // PostgreSQL temporary tables are connection-local.
	_, err = db.Exec(`
 CREATE TEMP TABLE users(id bigint);
 CREATE TEMP TABLE teams(id bigint);
 CREATE TEMP TABLE team_user(team_id bigint,user_id bigint,role text,access json);
 CREATE TEMP TABLE personal_access_tokens(id bigint,tokenable_type text,tokenable_id bigint,team_id varchar,token text,abilities text,scopes json,expires_at timestamp,paused_at timestamp,last_used_at timestamp);
 CREATE TEMP TABLE projects(id bigint,uuid text,name text,description text,team_id bigint);
 INSERT INTO users VALUES (1);
 INSERT INTO teams VALUES (0),(7);
 INSERT INTO team_user VALUES (0,1,'owner',null),(7,1,'member',null);
 INSERT INTO projects VALUES (1,'root','Root',null,0),(2,'store','Store',null,7)`)
	if err != nil {
		t.Fatal(err)
	}
	for i, team := range []string{"0", "7"} {
		_, err = db.Exec(`INSERT INTO personal_access_tokens VALUES ($1,'App\Models\User',1,$2,$3,'["read"]',null,null,null)`, i+1, team, fmt.Sprintf("%x", sha256.Sum256([]byte(team))))
		if err != nil {
			t.Fatal(err)
		}
	}
	a := &api.App{DB: db, Cloud: true, Rate: 100, Failed: 30}
	h, err := Handler(a)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 20 {
		for token, expected := range map[string]string{"1|0": "root", "2|7": "store"} {
			wg.Go(func() {
				r := httptest.NewRequest("GET", "/api/v1/projects", nil)
				r.Header.Set("Authorization", "Bearer "+token)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				var projects []struct{ UUID string }
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &projects) != nil || len(projects) != 1 || projects[0].UUID != expected {
					t.Errorf("expected only %s, got %d %s", expected, w.Code, w.Body.String())
				}
			})
		}
	}
	wg.Wait()
}

func TestParallelRequestsReuseTheirConnections(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := openDB(url, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var requests sync.WaitGroup
	for range 32 {
		requests.Go(func() {
			if _, err := db.ExecContext(t.Context(), `SELECT pg_sleep(0.02)`); err != nil {
				t.Error(err)
			}
		})
	}
	requests.Wait()
	if stats := db.Raw().Stats(); stats.MaxIdleClosed > 0 || stats.OpenConnections > 8 {
		t.Errorf("%d connections are open and %d were closed", stats.OpenConnections, stats.MaxIdleClosed)
	}
}
