package teams_test

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"

	"app/handlers/api/teams"
	"app/internal/access"
	"app/internal/api"
	"app/internal/sqltext"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestMembershipRemovedAfterAuthentication(t *testing.T) {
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
	if _, err := db.Exec(`CREATE TEMP TABLE teams(id bigint, name text, description text, personal_team bool,show_boarding bool,
       is_mcp_server_enabled bool,is_terminal_api_enabled bool,is_build_server_fallback_enabled bool,
       is_two_factor_required bool,scan_images_on_new_servers bool,avatar_path text,avatar_storage_type text,
       avatar_s3_storage_id bigint,created_at timestamp,updated_at timestamp,custom_server_limit int);
       CREATE TEMP TABLE team_user(user_id bigint, team_id bigint);
       INSERT INTO teams VALUES (0,'Root',NULL,false,true,true,true,true,false,false,NULL,NULL,NULL,NULL,NULL,12);
       INSERT INTO team_user VALUES (1,0),(2,0),(1,8);`); err != nil {
		t.Fatal(err)
	}
	request := func(path string, handler api.Handler) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		handler(&api.Context{App: &api.App{DB: db}, W: w, R: httptest.NewRequest("GET", path, nil), P: access.Principal{TeamID: 0, UserID: 1}})
		return w
	}
	w := request("/api/v1/team", teams.Current)
	var current map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &current) != nil || current["name"] != "Root" {
		t.Fatalf("unexpected root team: %d %s", w.Code, w.Body)
	}
	if _, ok := current["custom_server_limit"]; ok {
		t.Fatal("exposed server limit")
	}
	if _, err := db.Exec("DELETE FROM pg_temp.team_user WHERE user_id=1 AND team_id=0"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/team", "/api/v1/teams/current"} {
		w = request(path, teams.Current)
		if w.Code != 404 || w.Body.String() != "{\"message\":\"Team not found.\"}\n" {
			t.Fatalf("removed member: %d %s", w.Code, w.Body)
		}
	}
	w = request("/api/v1/teams", teams.Index)
	if w.Code != 200 || w.Body.String() != "[]\n" {
		t.Fatalf("removed member list: %d %s", w.Code, w.Body)
	}
}
