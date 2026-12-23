package access

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"app/internal/scopes"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestClientIP(t *testing.T) {
	for _, c := range []struct {
		name, peer, trusted, forwarded, cf string
		cloud                              bool
		want                               string
	}{
		{"direct client", "192.0.2.5:45", "203.0.113.1", "198.51.100.1", "198.51.100.2", false, "192.0.2.5"},
		{"last forwarded hop", "192.0.2.5:45", "192.0.2.0/24", "203.0.113.1, 198.51.100.1:78", "", false, "198.51.100.1"},
		{"IPv6 loopback", "[::1]:45", "", "[2001:db8::1]:78", "", false, "2001:db8::1"},
		{"Cloudflare edge", "127.0.0.1:45", "", "173.245.48.13", "203.0.113.2", false, "203.0.113.2"},
		{"cloud", "192.0.2.5:45", "203.0.113.1", "", "198.51.100.2", true, "198.51.100.2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/api/v1/version", nil)
			r.RemoteAddr = c.peer
			r.Header.Set("X-Forwarded-For", c.forwarded)
			r.Header.Set("CF-Connecting-IP", c.cf)
			if got := ClientIP(r, c.trusted, c.cloud).String(); got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestReadGuard(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires TEST_DATABASE_URL")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TEMP TABLE users(id bigint);
 CREATE TEMP TABLE teams(id bigint);
 CREATE TEMP TABLE projects(id bigint,team_id bigint,uuid text);
 CREATE TEMP TABLE environments(project_id bigint,uuid text);
 CREATE TEMP TABLE instance_settings(id bigint,is_api_enabled bool,allowed_ips text,trusted_proxies text);
 CREATE TEMP TABLE team_user(team_id bigint,user_id bigint,role text,access json);
 CREATE TEMP TABLE personal_access_tokens(id bigint,tokenable_type text,tokenable_id bigint,team_id varchar(255),token text,abilities text,scopes json,expires_at timestamp,paused_at timestamp);
 INSERT INTO users VALUES (0);
 INSERT INTO teams VALUES (0),(1);
 INSERT INTO team_user VALUES (0,0,'owner',null),(1,0,'owner',null);
 INSERT INTO instance_settings VALUES (0,true,null,null);
 INSERT INTO projects VALUES (6,0,'one'),(7,0,'two'),(8,1,'other');
 INSERT INTO environments VALUES (6,'child');`)
	const fixture = "synthetic"
	exec(`INSERT INTO personal_access_tokens VALUES (21,$1,0,0,$2,'["read"]',null,null,null)`, `App\Models\User`, fmt.Sprintf("%x", sha256.Sum256([]byte(fixture))))
	check := func(auth string, cloud bool, status int, message string) Principal {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/v1/version", nil)
		r.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		p, ok := Authenticate(w, r, db, cloud, func(int64) bool { return true })
		if ok != (status == 200) || w.Code != status {
			t.Fatalf("expected %d, got %d: %s", status, w.Code, w.Body.String())
		}
		if ok {
			if p.TeamID != 0 || p.UserID != 0 || p.TokenID != 21 {
				t.Fatal("wrong identity")
			}
		} else {
			var body map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["message"] != message {
				t.Fatalf("unexpected denial %s", w.Body.String())
			}
			if (message == "API is disabled." || message == "You are not allowed to access the API.") && body["success"] != false {
				t.Fatal("missing success flag")
			}
		}
		return p
	}
	const auth = "Bearer 21|" + fixture
	const exceeds = "This API token has more access than you have in this team. Revoke it and create a new token."
	const unauthorized = "Unauthenticated."
	for _, header := range []string{"", "Bearer 21|", "Bearer 22|" + fixture, "Bearer xyz|" + fixture, "Bearer 21|wrong", "Basic " + fixture} {
		check(header, false, 401, unauthorized)
	}
	check("Bearer "+fixture, false, 200, "")
	check(auth, false, 200, "")
	exec(`UPDATE pg_temp.personal_access_tokens SET scopes = '[{"scope":"project","uuid":"one"}]', abilities = '["*"]'`)
	if p := check(auth, false, 200, ""); len(p.Layers) != 1 || len(p.Layers[0]) != 0 {
		t.Fatal("a scoped wildcard has no project grant levels")
	}
	exec(`UPDATE pg_temp.personal_access_tokens SET scopes = null, abilities = '["read"]'`)
	exec("UPDATE pg_temp.personal_access_tokens SET expires_at = now() - interval '1 minute'")
	check(auth, false, 401, unauthorized)
	exec("UPDATE pg_temp.personal_access_tokens SET expires_at = NULL, paused_at = now()")
	check(auth, false, 401, unauthorized)
	exec(`UPDATE pg_temp.personal_access_tokens SET paused_at = NULL, abilities = '["deploy"]'`)
	check(auth, false, 403, "Missing required permissions: read")
	exec("UPDATE pg_temp.instance_settings SET is_api_enabled = false")
	check(auth, false, 403, "API is disabled.")
	exec(`UPDATE pg_temp.personal_access_tokens SET abilities = '["root"]'`)
	check(auth, true, 200, "")
	exec("UPDATE pg_temp.instance_settings SET is_api_enabled = true, allowed_ips='2001:db8::/32'")
	check(auth, false, 403, "You are not allowed to access the API.")
	exec("UPDATE pg_temp.instance_settings SET allowed_ips='2001:db8::/32, 192.0.2.0/24'")
	check(auth, false, 200, "")
	exec("UPDATE pg_temp.team_user SET role = 'member' WHERE team_id = 0")
	check(auth, false, 403, exceeds)
	exec(`UPDATE pg_temp.personal_access_tokens SET abilities = '["read"]'`)
	check(auth, false, 200, "")
	exec(`UPDATE pg_temp.team_user SET access = '[{"scope":"project","uuid":"one","levels":["write"]}]' WHERE team_id=0`)
	check(auth, false, 403, exceeds)
	exec(`UPDATE pg_temp.personal_access_tokens SET scopes = '[{"scope":"environment","uuid":"child"}]'`)
	p := check(auth, false, 200, "")
	want := [][]scopes.Location{{{Project: "one"}}, {{Project: "one", Environment: "child"}}}
	if !reflect.DeepEqual(p.Layers, want) {
		t.Fatalf("wrong visibility layers %+v", p.Layers)
	}
	exec(`UPDATE pg_temp.personal_access_tokens SET scopes = '[{"scope":"project","uuid":"two"}]'`)
	check(auth, false, 403, exceeds)
	exec(`UPDATE pg_temp.personal_access_tokens SET scopes = '[{"scope":"project","uuid":"other"}]'`)
	check(auth, false, 403, exceeds)
	exec("DELETE FROM pg_temp.team_user WHERE team_id=0")
	check(auth, false, 401, "Invalid token.")
	exec("DELETE FROM pg_temp.personal_access_tokens")
	check(auth, false, 401, unauthorized)
}
