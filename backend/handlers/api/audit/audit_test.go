package audit

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"app/internal/access"
	"app/internal/api"
	"app/internal/sqltext"
	_ "github.com/jackc/pgx/v5/stdlib"
	"go.laravel.com/crypt"
)

func TestQuery(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want filters
	}{
		{"", filters{"", "all", "all", 0, 25}},
		{"action=&source=&page=&per_page=", filters{"", "all", "all", 0, 25}},
		{"search=%20A;B%20&source=api&action=updated&page=3&per_page=5", filters{"A;B", "updated", "api", 10, 5}},
		{"source[]=ui&source=system&per.page=100&page=92233720368547759", filters{"", "all", "system", 9223372036854775800, 100}},
	} {
		got, errs := parseQuery(tc.raw)
		if got != tc.want || len(errs) != 0 {
			t.Errorf("%s got %#v %v", tc.raw, got, errs)
		}
	}
}

func TestInvalidFilters(t *testing.T) {
	for _, tc := range []struct{ raw, key, msg string }{
		{"per_page=101", "per_page", "The per page field must not be greater than 100."},
		{"page=92233720368547760", "page", "The page field must not be greater than 92233720368547759."},
		{"page=-3", "page", "The page field must be at least 1."},
		{"page=01", "page", "The page field must be an integer."},
		{"source=missing", "source", "The selected source is invalid."},
		{"search=word&search[]=other", "search", "The search field must be a string."},
		{"action=" + strings.Repeat("界", 256), "action", "The action field must not be greater than 255 characters."},
	} {
		w := httptest.NewRecorder()
		Index(&api.Context{App: &api.App{}, W: w, R: httptest.NewRequest("GET", "/api/v1/audit-events?"+tc.raw, nil), P: access.Principal{Admin: true}})
		var body struct{ Errors map[string][]string }
		if w.Code != 422 || json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.Errors[tc.key]) != 1 || body.Errors[tc.key][0] != tc.msg {
			t.Errorf("query %s produced %v", tc.raw, w.Body)
		}
	}
}

func TestUnreadableAuditDetailsFailClosed(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db := sqltext.New(pool)
	defer db.Close()
	db.SetMaxOpenConns(1)
	t.Setenv("APP_KEY", crypt.GenerateKey(crypt.AES256CBC))
	t.Setenv("APP_PREVIOUS_KEYS", "")
	_, err = db.Exec(`CREATE TEMP TABLE audit_events (
	id bigint,team_id bigint,event text,source text,action text,level text,actor_type text,actor_id bigint,
	actor_name text,resource_type text,resource_uuid text,resource_name text,description text,created_at timestamp,
	actor_email text,actor_token_id bigint,actor_token_name text,metadata json,changes text,ip_address text,user_agent text
	);
	INSERT INTO pg_temp.audit_events (id,team_id,event,source,action,level,actor_type,description,created_at,actor_email,changes)
	VALUES (1,0,'api.updated','api','updated','info','user','First','2026-01-02','first@example.test','broken'),
	(2,0,'api.created','api','created','info','user','Second','2026-01-02','second@example.test',NULL),
	(3,3,'api.updated','api','updated','info','user','Other','2026-01-03',NULL,NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	get := func(sensitive bool, query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		Index(&api.Context{App: &api.App{DB: db}, W: w, R: httptest.NewRequest("GET", "/api/v1/audit-events"+query, nil), P: access.Principal{Admin: true, TeamID: 0, Sensitive: sensitive}})
		return w
	}
	w := get(false, "")
	if w.Code != 200 || w.Header().Get("X-Total-Count") != "2" || strings.Contains(w.Body.String(), "actor_email") || strings.Contains(w.Body.String(), "changes") {
		t.Fatal("ordinary reader could not read public event fields safely")
	}
	w = get(true, "?per_page=1")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"metadata":null`) || !strings.Contains(w.Body.String(), `"changes":null`) {
		t.Fatal("missing null sensitive fields on page one")
	}
	w = get(true, "")
	if w.Code != 500 || w.Body.String() != "{\"message\":\"Server Error\"}\n" || w.Header().Get("X-Total-Count") != "" {
		t.Fatal("an unreadable row must fail before returning any audit data")
	}
}
