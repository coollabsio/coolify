package access

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"app/internal/scopes"
	"app/internal/sqltext"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"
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
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db := sqltext.New(pool)
	defer db.Close()
	db.SetMaxOpenConns(1)
	exec := func(query sqltext.SQL, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TEMP TABLE users(id bigint,name text DEFAULT 'Alice', email text DEFAULT 'alice@example.test');
 CREATE TEMP TABLE teams(id bigint);
 CREATE TEMP TABLE servers(team_id bigint,uuid text,deleted_at timestamp);
 CREATE TEMP TABLE projects(id bigint,team_id bigint,uuid text);
 CREATE TEMP TABLE environments(project_id bigint,uuid text);
 CREATE TEMP TABLE instance_settings(id bigint,is_api_enabled bool,allowed_ips text,trusted_proxies text);
 CREATE TEMP TABLE team_user(team_id bigint,user_id bigint,role text,access json);
 CREATE TEMP TABLE personal_access_tokens(id bigint,tokenable_type text,tokenable_id bigint,team_id varchar(255),token text,abilities text,scopes json,expires_at timestamp,paused_at timestamp,
 name text DEFAULT 'client', last_used_at timestamp, updated_at timestamp);
 INSERT INTO users VALUES (0);
 INSERT INTO teams VALUES (0),(1);
 INSERT INTO team_user VALUES (0,0,'owner',null),(1,0,'owner',null);
 INSERT INTO instance_settings VALUES (0,true,null,null);
 INSERT INTO servers VALUES (0,'local',null),(0,'other',null),(0,'gone',now()),(1,'foreign',null);
 INSERT INTO projects VALUES (6,0,'one'),(7,0,'two'),(8,1,'other');
 INSERT INTO environments VALUES (6,'child');`)
	const fixture = "synthetic"
	exec(`INSERT INTO personal_access_tokens VALUES (21,$1,0,0,$2,'["read"]',null,null,null)`, `App\Models\User`, fmt.Sprintf("%x", sha256.Sum256([]byte(fixture))))
	var effects *Effects
	request := func(method, path, auth string, cloud bool, status int, message string) Principal {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Authorization", auth)
		r.Header.Set("User-Agent", strings.Repeat("a", 220))
		w := httptest.NewRecorder()
		p, ok := Authenticate(w, r, db, cloud, func(Principal) bool { return true }, effects)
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
	check := func(auth string, cloud bool, status int, message string) Principal {
		t.Helper()
		return request("GET", "/api/v1/version", auth, cloud, status, message)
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
	exec("INSERT INTO pg_temp.team_user VALUES (0,0,'owner',null)")
	exec(`UPDATE pg_temp.personal_access_tokens SET scopes=null;
 CREATE TEMP TABLE audit_events(id bigserial,team_id bigint,event text,source text,action text,level text,
 actor_type text,actor_id bigint,actor_name text,actor_email text,actor_token_id bigint,actor_token_name text,
 resource_type text,description text,metadata json,ip_address text,user_agent text,created_at timestamp);`)
	count := func(query sqltext.SQL, want int) {
		t.Helper()
		var got int
		if err := db.QueryRowContext(t.Context(), query).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d want %d, err=%v", query, got, want, err)
		}
	}
	check(auth, false, 200, "")
	check("", false, 401, unauthorized)
	count("SELECT count(*) FROM pg_temp.audit_events", 0)
	count("SELECT count(last_used_at) FROM pg_temp.personal_access_tokens", 0)
	effects = &Effects{Writer: db}
	check("Bearer 21|wrong", false, 401, unauthorized)
	count("SELECT count(last_used_at) FROM pg_temp.personal_access_tokens", 0)
	count(`SELECT count(*) FROM pg_temp.audit_events WHERE event='api.auth.unauthenticated' AND actor_type='system'
 AND actor_id IS NULL AND actor_token_id IS NULL AND team_id IS NULL AND ip_address='192.0.2.1' AND length(user_agent)=200
 AND metadata::jsonb='{"guards":["sanctum"],"reason":"Unauthenticated."}'`, 1)
	check(auth, false, 200, "")
	count("SELECT count(*) FROM pg_temp.personal_access_tokens WHERE last_used_at=updated_at AND last_used_at > now() - interval '1 minute'", 1)
	// A delayed update must never replace a newer usage timestamp.
	exec(`UPDATE pg_temp.personal_access_tokens SET last_used_at=(CURRENT_TIMESTAMP AT TIME ZONE 'UTC')+interval '1 minute',updated_at=NULL`)
	check(auth, false, 200, "")
	count("SELECT count(updated_at) FROM pg_temp.personal_access_tokens", 0)
	exec(`UPDATE pg_temp.personal_access_tokens SET abilities='["deploy"]',last_used_at=NULL`)
	check(auth, false, 403, "Missing required permissions: read")
	count("SELECT count(last_used_at) FROM pg_temp.personal_access_tokens", 1)
	count(`SELECT count(*) FROM pg_temp.audit_events WHERE event='api.auth.ability_denied' AND actor_type='api_token'
 AND actor_id=0 AND actor_token_id=21 AND team_id=0 AND actor_name='Alice' AND actor_email='alice@example.test' AND actor_token_name='client'
 AND metadata::jsonb='{"token_id":21,"required_abilities":["read"],"reason":"Invalid ability provided."}'`, 1)
	exec(`UPDATE pg_temp.team_user SET role='member'; UPDATE pg_temp.personal_access_tokens SET abilities='["root"]'`)
	check(auth, false, 403, exceeds)
	count(`SELECT count(*) FROM pg_temp.audit_events WHERE event='api.auth.token_exceeds_access'
 AND metadata::jsonb='{"token_id":21,"team_id":0,"abilities":["root"]}'`, 1)
	count("SELECT count(*) FROM pg_temp.audit_events", 3)
	if url := os.Getenv("TEST_REDIS_URL"); url != "" {
		options, err := redis.ParseURL(url)
		if err != nil {
			t.Fatal(err)
		}
		client := redis.NewClient(options)
		defer client.Close()
		effects.Redis = client
		effects.Prefix = fmt.Sprintf("access-test-%d:", time.Now().UnixNano())
		// Fingerprints from PHP shouldRecordAuditEvent for the test IP and token.
		keys := []string{
			effects.Prefix + "audit-failure-dedup:a58d59c7179016ffa3bc5d652968532ca7aebfa4d37db67e911bf5d8c5df4b89",
			effects.Prefix + "audit-failure-dedup:cca069b68567ddd58349f00ca8dc16a21d255bbc0e7ca2576658589f8d2633e5",
		}
		defer client.Del(t.Context(), keys...)
		check("", false, 401, unauthorized)
		check("", false, 401, unauthorized)
		check(auth, false, 403, exceeds)
		check(auth, false, 403, exceeds)
		exec(`UPDATE pg_temp.team_user SET role='owner'; UPDATE pg_temp.personal_access_tokens SET abilities='["deploy"]'`)
		check(auth, false, 403, "Missing required permissions: read")
		check(auth, false, 403, "Missing required permissions: read")
		count("SELECT count(*) FROM pg_temp.audit_events", 7)
		for _, key := range keys {
			ttl, err := client.TTL(t.Context(), key).Result()
			if err != nil || ttl < 4*time.Minute || ttl > 5*time.Minute {
				t.Fatalf("unexpected PHP audit window %v: %v", ttl, err)
			}
		}
		effects.Redis = nil
	}
	const path = "/api/v1/projects/one"
	exec(`UPDATE pg_temp.team_user SET role='owner'; UPDATE pg_temp.personal_access_tokens SET abilities='["read"]'`)
	request("PATCH", path, auth, false, 403, "Missing required permissions: write")
	count(`SELECT count(*) FROM pg_temp.audit_events WHERE event='api.auth.ability_denied' AND metadata::jsonb->'required_abilities'='["write"]'`, 1)

	exec(`UPDATE pg_temp.personal_access_tokens SET abilities='["write"]', scopes='[{"scope":"environment","uuid":"child"}]'`)
	p = request("PATCH", path, auth, false, 200, "")
	if p.CanWriteProject("one") {
		t.Fatal("environment write access must not authorize its parent")
	}
	for _, endpoint := range []string{"team", "teams", "teams/current", "tags"} {
		request("GET", "/api/v1/"+endpoint, auth, false, 403, "This API token is limited to selected projects, environments, resources, or servers, so it cannot use this endpoint.")
	}
	count(`SELECT count(*) FROM pg_temp.audit_events WHERE event='api.auth.scope_denied' AND metadata::jsonb='{"token_id":21,"path":"api/v1/tags"}'`, 1)

	exec(`UPDATE pg_temp.personal_access_tokens SET scopes='[{"scope":"project","uuid":"one"}]';
        UPDATE pg_temp.team_user SET role='member', access='[{"scope":"project","uuid":"one","levels":["write"]}]' WHERE team_id=0`)
	p = request("PATCH", path, auth, false, 200, "")
	if !p.CanWriteProject("one") || p.CanWriteProject("two") {
		t.Fatal("write permission must stay within the project grant")
	}
	exec(`UPDATE pg_temp.team_user SET access=null WHERE team_id=0`)
	request("PATCH", path, auth, false, 403, exceeds)
	exec(`UPDATE pg_temp.team_user SET role='owner' WHERE team_id=0; UPDATE pg_temp.personal_access_tokens SET abilities='["*", "read"]'`)
	if request("PATCH", path, auth, false, 200, "").CanWriteProject("one") {
		t.Fatal("a wildcard must not expand the access levels of a scoped token")
	}
	exec(`UPDATE pg_temp.personal_access_tokens SET abilities='["root"]', scopes=null`)
	if !request("PATCH", path, auth, false, 200, "").CanWriteProject("one") {
		t.Fatal("the team owner can update a project with an unrestricted root token")
	}
	const scoped = "This API token is limited to selected projects, environments, resources, or servers, so it cannot use this endpoint."
	const resources = "/api/v1/servers/local/resources"
	request("GET", resources, auth, false, 200, "")
	exec(`UPDATE pg_temp.personal_access_tokens SET abilities='["read"]', scopes='[{"scope":"server","uuid":"local"},{"scope":"server","uuid":"foreign"},{"scope":"server","uuid":"gone"}]'`)
	request("GET", resources, auth, false, 200, "")
	for _, route := range []string{"servers/other/resources", "servers/foreign/resources", "servers/gone/resources", "servers/local/envs", "tags"} {
		request("GET", "/api/v1/"+route, auth, false, 403, scoped)
	}
	request("PATCH", resources, auth, false, 403, scoped)
	exec(`UPDATE pg_temp.team_user SET role='member', access=null WHERE team_id=0`)
	request("GET", resources, auth, false, 200, "")
	exec(`UPDATE pg_temp.team_user SET access='[{"scope":"project","uuid":"one","levels":["read"]}]' WHERE team_id=0`)
	request("GET", resources, auth, false, 403, exceeds)
	exec(`UPDATE pg_temp.personal_access_tokens SET scopes='[{"scope":"project","uuid":"one"}]'`)
	request("GET", resources, auth, false, 403, scoped)
	exec(`UPDATE pg_temp.team_user SET role='admin', access=null WHERE team_id=0;
	    UPDATE pg_temp.personal_access_tokens SET scopes=null, abilities='["read"]'`)
	for _, tc := range []struct{ method, path, ability string }{
		{"GET", "applications/app/logs", "read:sensitive"},
		{"GET", "services/service/applications/app/logs", "read:sensitive"},
		{"GET", "applications/app/start", "deploy"},
		{"GET", "servers/local/validate", "write"},
		{"POST", "deployments/deployment/cancel", "deploy"},
		{"POST", "projects", "write"},
		{"DELETE", "projects/one", "delete"},
		{"PUT", "servers/local/proxy/configuration", "write"},
		{"PATCH", "settings/email", "write:sensitive"},
	} {
		request(tc.method, "/api/v1/"+tc.path, auth, false, 403, "Missing required permissions: "+tc.ability)
	}
	request("POST", "/api/v1/environments/child/config/plan", auth, false, 200, "")
	exec(`UPDATE pg_temp.personal_access_tokens SET abilities='["write"]'`)
	request("GET", "/api/v1/servers/local/transfer", auth, false, 200, "")
	request("PATCH", "/api/v1/servers/local/sentinel", auth, false, 403, "Missing required permissions: deploy")
	exec(`UPDATE pg_temp.personal_access_tokens SET abilities='["deploy"]'`)
	request("GET", "/api/v1/servers/local/transfer", auth, false, 403, "Missing required permissions: read, write")
	request("GET", "/api/v1/applications/app/start", auth, false, 200, "")
	request("POST", "/api/v1/services/service/scheduled-tasks/task/execute", auth, false, 200, "")
	exec(`UPDATE pg_temp.personal_access_tokens SET abilities='["root"]'`)
	request("POST", "/api/v1/servers/local/exec", auth, false, 403, "Missing required permissions: terminal")
	request("POST", "/api/v1/config/revisions/revision/approve", auth, false, 200, "")
	p = check(auth, false, 200, "")
	if !p.Admin || !p.Sensitive || !p.ServerSensitive || !p.CanUseTeamCredentials() || !p.CanWriteTeam() {
		t.Fatal("an admin root token can manage its whole team")
	}
	exec(`UPDATE pg_temp.personal_access_tokens SET abilities='["read"]'`)
	p = check(auth, false, 200, "")
	if p.Sensitive || p.ServerSensitive || p.CanWriteTeam() || !p.CanUseTeamCredentials() || !p.CanManageEnvironment("one", "child", "app") {
		t.Fatal("an unscoped read token must preserve owner policies without granting write or sensitive abilities")
	}
	exec(`UPDATE pg_temp.personal_access_tokens SET abilities='["read","read:sensitive"]',
	      scopes='[{"scope":"server","uuid":"local"},{"scope":"server","uuid":"foreign"},{"scope":"server","uuid":"gone"}]'`)
	p = request("GET", "/api/v1/servers", auth, false, 200, "")
	if !p.Admin || !p.Sensitive || p.ServerSensitive || !p.CanAccessServer("local") || p.CanAccessServer("other") ||
		p.CanAccessServer("gone") || p.CanAccessServer("foreign") || p.CanUseTeamCredentials() {
		t.Fatal("server grants must exclude stale and foreign servers, team credentials and server secrets")
	}
	request("GET", "/api/v1/servers/local", auth, false, 200, "")
	request("GET", "/api/v1/servers/local/metrics", auth, false, 200, "")
	request("GET", "/api/v1/servers/local/registries", auth, false, 403, scoped)
	request("DELETE", "/api/v1/servers/local", auth, false, 403, scoped)
	exec(`UPDATE pg_temp.personal_access_tokens SET scopes='[{"scope":"server","uuid":"gone"}]'`)
	request("GET", "/api/v1/servers", auth, false, 403, scoped)
	exec(`UPDATE pg_temp.team_user SET role='member', access='[{"scope":"project","uuid":"one","levels":["write"]}]' WHERE team_id=0;
	    UPDATE pg_temp.personal_access_tokens SET scopes='[{"scope":"environment","uuid":"child"}]'`)
	p = request("GET", "/api/v1/applications", auth, false, 200, "")
	if p.Admin || p.Sensitive || p.ServerSensitive || !p.CanReadResourceSecrets("one", "child", "app") ||
		p.CanReadResourceSecrets("one", "other", "sibling") || p.CanReadResourceSecrets("two", "child", "app") ||
		!p.CanReadEnvironment("one", "child") || p.CanReadProject("one") ||
		p.CanManageEnvironment("one", "child", "app") || p.CanUseTeamCredentials() {
		t.Fatal("resource secret grants must honor member and token layers")
	}
	exec(`UPDATE pg_temp.personal_access_tokens SET abilities='["read","write"]'`)
	p = request("PATCH", "/api/v1/services/app", auth, false, 200, "")
	if !p.CanWriteResource("one", "child", "app") || !p.CanManageEnvironment("one", "child", "app") ||
		p.CanReadResourceSecrets("one", "child", "app") || !p.CanWriteEnvironment("one", "child") ||
		p.CanWriteProject("one") || p.CanWriteTeam() || p.CanDeleteEnvironment("one", "child") {
		t.Fatal("write permission applies only to its environment and resources")
	}
	exec(`UPDATE pg_temp.team_user SET access='[{"scope":"team","levels":["write","delete"]}]' WHERE team_id=0;
	    UPDATE pg_temp.personal_access_tokens SET scopes=null, abilities='["read","delete"]'`)
	p = request("DELETE", "/api/v1/projects/one", auth, false, 200, "")
	if !p.CanUseTeamCredentials() || p.CanWriteTeam() || !p.CanDeleteProject("one") || !p.CanDeleteEnvironment("one", "child") {
		t.Fatal("team credentials use member policy while routes require literal token abilities")
	}
	exec(`UPDATE pg_temp.instance_settings SET is_api_enabled=false, allowed_ips='203.0.113.1';
	    UPDATE pg_temp.team_user SET role='admin', access=null WHERE team_id=0;
	    UPDATE pg_temp.personal_access_tokens SET scopes=null, abilities='["root"]'`)
	request("GET", "/api/v1/disable", "", false, 401, unauthorized)
	request("GET", "/api/v1/disable", auth, false, 403, ipDeniedMessage)
	exec("UPDATE pg_temp.instance_settings SET allowed_ips=null")
	request("GET", "/api/v1/disable", "", false, 401, unauthorized)
	p = request("GET", "/api/v1/disable", auth, false, 200, "")
	if p.ServerSensitive || p.Sensitive {
		t.Fatal("administrative switch routes do not attach sensitive data permissions")
	}
	request("POST", "/api/v1/mcp/disable", auth, false, 200, "")
	request("GET", "/api/v1/projects", auth, false, 403, disabledMessage)
	exec("DELETE FROM pg_temp.personal_access_tokens")
	check(auth, false, 401, unauthorized)
}
