package teams_test

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"

	"app/handlers/api/tags"
	"app/handlers/api/teams"
	"app/internal/access"
	"app/internal/api"
	"app/internal/scopes"
	"app/internal/sqltext"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func testDB(t *testing.T, schema sqltext.SQL) *sqltext.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db := sqltext.New(pool)
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestMemberReadRechecksTeamRole(t *testing.T) {
	db := testDB(t, `
 CREATE TEMP TABLE team_user(id bigint,team_id bigint,user_id bigint,role text);
 CREATE TEMP TABLE users(id bigint,name text,email text,marketing_emails bool,
    email_verified_at timestamp,created_at timestamp,updated_at timestamp,two_factor_confirmed_at timestamp,force_password_reset bool);
 INSERT INTO team_user VALUES (1,0,1,'admin'), (2,1,1,'owner');
 INSERT INTO users VALUES (1,'Member','member@example.test',false,NULL,NULL,NULL,NULL,false);`)
	actor := access.Principal{TeamID: 0, UserID: 1, Admin: true}
	read := func(code int, security bool) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/v1/teams/0/members", nil)
		r.SetPathValue("id", "0")
		teams.Members(&api.Context{App: &api.App{DB: db}, W: w, R: r, P: actor})
		if w.Code != code {
			t.Fatalf("members response %d, want %d", w.Code, code)
		}
		if code == 200 {
			var list []map[string]any
			if json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list) != 1 {
				t.Fatal("expected current team member")
			}
			for _, key := range []string{"two_factor_confirmed_at", "force_password_reset"} {
				if _, ok := list[0][key]; ok != security {
					t.Fatalf("unexpected visibility for %s", key)
				}
			}
		}
	}
	read(200, true)
	if _, err := db.Exec("UPDATE pg_temp.team_user SET role='member' WHERE team_id=0"); err != nil {
		t.Fatal(err)
	}
	read(200, false)
	if _, err := db.Exec("DELETE FROM pg_temp.team_user WHERE team_id=0"); err != nil {
		t.Fatal(err)
	}
	read(404, false)
}

func TestResourceTagsRequireTypeOwnershipAndScope(t *testing.T) {
	db := testDB(t, `
 CREATE TEMP TABLE team_user(team_id bigint,user_id bigint);
 CREATE TEMP TABLE projects(id bigint,uuid text,team_id bigint);
 CREATE TEMP TABLE environments(id bigint,uuid text,project_id bigint);
 CREATE TEMP TABLE applications(id bigint,uuid text,environment_id bigint,deleted_at timestamp);
 CREATE TEMP TABLE tags(id bigint,team_id bigint,uuid text,name text,created_at timestamp,updated_at timestamp);
 CREATE TEMP TABLE taggables(taggable_type text,taggable_id bigint,tag_id bigint);
 INSERT INTO team_user VALUES (0,1);
 INSERT INTO projects VALUES(1,'project',0);
 INSERT INTO environments VALUES(1,'env',1);
 INSERT INTO applications VALUES(1,'app',1,NULL);
 INSERT INTO tags VALUES(1,0,'visible','visible',NULL,NULL),(2,0,'wrong-type','wrong-type',NULL,NULL),(3,2,'foreign','foreign',NULL,NULL);
 INSERT INTO taggables VALUES ('App\Models\Application',1,1),('App\Models\Service',1,2),('App\Models\Application',1,3);`)
	actor := access.Principal{TeamID: 0, UserID: 1, Layers: [][]scopes.Location{{{Project: "project"}}}}
	read := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/v1/applications/app/tags", nil)
		r.SetPathValue("uuid", "app")
		tags.Application(&api.Context{App: &api.App{DB: db}, W: w, R: r, P: actor})
		return w
	}
	var tags []struct{ UUID string }
	w := read()
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &tags) != nil || len(tags) != 1 || tags[0].UUID != "visible" {
		t.Fatalf("expected exactly one accessible tag, status %d", w.Code)
	}
	actor.Layers = append(actor.Layers, []scopes.Location{{Project: "project", Environment: "env", Resource: "other"}})
	if read().Code != 404 {
		t.Fatal("ungranted sibling must be hidden")
	}
}
