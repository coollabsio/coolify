package applications

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/sqltext"
	_ "github.com/jackc/pgx/v5/stdlib"
	"go.laravel.com/crypt"
)

func TestComposeProxyAccess(t *testing.T) {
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
	if _, err := db.Exec(`
 CREATE TEMP TABLE projects(id bigint,uuid text,team_id bigint);
 CREATE TEMP TABLE environments(id bigint,uuid text,project_id bigint);
 CREATE TEMP TABLE servers(id bigint,uuid text,name text,team_id bigint,private_key_id bigint,"user" text,ip text,
     port int,unreachable_count int,server_metadata json,proxy json,detected_traefik_version text,deleted_at timestamp);
 CREATE TEMP TABLE server_settings(id bigint,server_id bigint,is_cloudflare_tunnel boolean,force_disabled boolean,
     is_reachable boolean,is_usable boolean,connection_timeout int,ssh_host_key text,
     is_ssh_host_key_check_disabled boolean,is_ssh_host_key_check_enforced boolean,is_swarm_manager boolean,
     is_swarm_worker boolean,server_role text,is_build_server boolean);
 CREATE TEMP TABLE standalone_dockers(id bigint,server_id bigint,network text);
 CREATE TEMP TABLE swarm_dockers(id bigint,server_id bigint,network text);
 CREATE TEMP TABLE additional_destinations(id bigint,server_id bigint,application_id bigint);
 CREATE TEMP TABLE applications(id bigint,uuid text,environment_id bigint,destination_type text,destination_id bigint,
     name text,build_pack text,compose_parsing_version text,
     is_http_basic_auth_enabled boolean,ip_allowlist text,http_basic_auth_username text,http_basic_auth_password text,
     custom_labels text,updated_at timestamp,deleted_at timestamp);
 CREATE TEMP TABLE application_settings(id bigint,application_id bigint,is_raw_compose_deployment_enabled boolean,
     is_build_server_enabled boolean,updated_at timestamp);
 CREATE TEMP TABLE instance_settings(id bigint,trusted_proxies text);
 INSERT INTO instance_settings VALUES(0);
 CREATE TEMP TABLE users(id bigint,name text,email text);
 CREATE TEMP TABLE personal_access_tokens(id bigint,name text);
 CREATE TEMP TABLE audit_events(team_id bigint,event text,source text,action text,level text,actor_type text,
     actor_id bigint,actor_name text,actor_email text,actor_token_id bigint,actor_token_name text,resource_type text,
     resource_uuid text,resource_name text,description text,metadata json,changes text,ip_address text,user_agent text,
     created_at timestamp);
 INSERT INTO projects VALUES(1,'project',1);
 INSERT INTO environments VALUES(1,'env',1);
 INSERT INTO servers VALUES(1,'server','server',1,1,'root','192.0.2.1',22,0);
 INSERT INTO server_settings VALUES(1,1,false,false,true,true,30,null,false,false,false,false,null,false);
 INSERT INTO standalone_dockers VALUES(1,1,'coolify');
 INSERT INTO applications VALUES(1,'app',1,'App\Models\StandaloneDocker',1,'app','dockercompose','3',false);
 INSERT INTO application_settings VALUES(1,1,false,false);
 `); err != nil {
		t.Fatal(err)
	}
	key, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	service := &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}, Crypt: key}
	principal := access.Principal{TeamID: 1, UserID: 1, Admin: true, TokenName: "test"}
	type state struct {
		raw, basic bool
		ips        string
	}
	const ip = "192.0.2.10"
	const auth = `"is_http_basic_auth_enabled":true,"http_basic_auth_username":"user","http_basic_auth_password":"test"`
	const allow = `"ip_allowlist":"192.0.2.10"`
	const create = `"project_uuid":"project","environment_uuid":"env","server_uuid":"server","build_pack":"dockercompose","git_repository":"https://example.org/app.git","git_branch":"main",`
	const raw = `"is_raw_compose_deployment_enabled":true`
	for _, setting := range []struct {
		field, on, off string
		saved          state
	}{
		{"is_http_basic_auth_enabled", auth, `"is_http_basic_auth_enabled":false`, state{basic: true}},
		{"ip_allowlist", allow, `"ip_allowlist":null`, state{ips: ip}},
	} {
		for _, tc := range []struct {
			name, version string
			before        state
			fields        string
			want          state
			refused       bool
		}{
			{"raw", "3", state{raw: true}, setting.on, state{raw: true}, true},
			{"parser2", "2", state{}, setting.on, state{}, true},
			{"switch", "3", setting.saved, raw, setting.saved, true},
			{"switchAndClear", "3", setting.saved, raw + "," + setting.off, state{raw: true}, false},
			{"clearRaw", "3", state{true, setting.saved.basic, setting.saved.ips}, setting.off, state{raw: true}, false},
			{"clearParser2", "2", setting.saved, setting.off, state{}, false},
			{"create", "3", state{}, create + raw + "," + setting.on, state{}, true},
			{"managed", "3", state{}, setting.on, setting.saved, false},
			{"both", "3", setting.saved, auth + "," + allow, state{basic: true, ips: ip}, false},
		} {
			t.Run(setting.field+"/"+tc.name, func(t *testing.T) {
				if _, err := db.Exec(`UPDATE applications SET compose_parsing_version=$1, is_http_basic_auth_enabled=$2,
                    ip_allowlist=NULLIF($3,''), http_basic_auth_username=null, http_basic_auth_password=null, updated_at=null`,
					tc.version, tc.before.basic, tc.before.ips); err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec("UPDATE application_settings SET is_raw_compose_deployment_enabled=$1,updated_at=null", tc.before.raw); err != nil {
					t.Fatal(err)
				}
				method, path, h := "PATCH", "/api/v1/applications/app", Update
				if tc.name == "create" {
					method, path, h = "POST", "/api/v1/applications/public", Create(Public)
				}
				r := httptest.NewRequest(method, path, strings.NewReader("{"+tc.fields+"}"))
				r.Header.Set("Content-Type", "application/json")
				if method == "PATCH" {
					r.SetPathValue("uuid", "app")
				}
				w := httptest.NewRecorder()
				service.Handle(h)(w, r, principal)
				if tc.refused {
					var response struct{ Errors map[string][]string }
					if w.Code != 422 || json.Unmarshal(w.Body.Bytes(), &response) != nil || len(response.Errors[setting.field]) == 0 {
						t.Errorf("want 422 for %s, got %d %s", setting.field, w.Code, w.Body)
					}
				} else if w.Code != 200 {
					t.Errorf("want 200, got %d %s", w.Code, w.Body)
				}
				var got state
				var untouched bool
				if err := db.QueryRow(`SELECT is_raw_compose_deployment_enabled,is_http_basic_auth_enabled,coalesce(ip_allowlist,''),
                    a.updated_at IS NULL AND s.updated_at IS NULL AND http_basic_auth_username IS NULL
                    AND http_basic_auth_password IS NULL AND (SELECT count(*) FROM applications)=1
                    FROM applications a JOIN application_settings s ON s.application_id=a.id WHERE a.id=1`).Scan(&got.raw, &got.basic, &got.ips, &untouched); err != nil {
					t.Fatal(err)
				}
				if got != tc.want || tc.refused && !untouched {
					t.Errorf("saved %+v, want %+v, untouched=%v", got, tc.want, untouched)
				}
			})
		}
	}
	errorsOf := func(t *testing.T, method, path, body string) map[string]any {
		t.Helper()
		h := Update
		r := httptest.NewRequest(method, path, strings.NewReader("{"+body+"}"))
		r.Header.Set("Content-Type", "application/json")
		if r.SetPathValue("uuid", "app"); method == "POST" {
			h = Create(Public)
		}
		w := httptest.NewRecorder()
		service.Handle(h)(w, r, principal)
		var response struct{ Errors map[string]any }
		if w.Code != 422 || json.Unmarshal(w.Body.Bytes(), &response) != nil {
			t.Fatalf("want 422, got %d %s", w.Code, w.Body)
		}
		return response.Errors
	}
	const username, password = "http_basic_auth_username", "http_basic_auth_password"
	for _, tc := range []struct {
		name, stored, fields string
		want                 []string
	}{
		{"true", "", `"is_http_basic_auth_enabled":true`, []string{username, password}},
		{"number", "", `"is_http_basic_auth_enabled":1`, []string{username, password}},
		{"text", "", `"is_http_basic_auth_enabled":"1"`, []string{username, password}},
		{"emptyUsername", "", `"is_http_basic_auth_enabled":true,"http_basic_auth_username":" ","http_basic_auth_password":"test"`, []string{username}},
		{"clearUsername", "demo", `"http_basic_auth_username":""`, []string{username}},
	} {
		t.Run("credentials/"+tc.name, func(t *testing.T) {
			if _, err := db.Exec(`UPDATE applications SET compose_parsing_version='3',is_http_basic_auth_enabled=$1<>'',
                ip_allowlist=null,http_basic_auth_username=NULLIF($1,''),http_basic_auth_password=null`, tc.stored); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("UPDATE application_settings SET is_raw_compose_deployment_enabled=false"); err != nil {
				t.Fatal(err)
			}
			requests := map[string]string{"PATCH": tc.fields}
			if tc.stored == "" {
				requests["POST"] = create + tc.fields
			}
			for method, body := range requests {
				found := errorsOf(t, method, "/api/v1/applications/app", body)
				for _, field := range tc.want {
					if _, ok := found[field]; !ok {
						t.Errorf("%s has no error for %s: %v", method, field, found)
					}
				}
				if len(found) != len(tc.want) {
					t.Errorf("%s has the errors %v, want %v", method, found, tc.want)
				}
			}
			var stored string
			if err := db.QueryRow("SELECT coalesce(http_basic_auth_username,'') FROM applications").Scan(&stored); err != nil || stored != tc.stored {
				t.Errorf("saved the username %q, want %q: %v", stored, tc.stored, err)
			}
		})
	}
	for _, name := range []string{"a{$HOME}", "a`\"b", "a\"b`c", "a`b\\", "`a", "#a", `a\}b`} {
		t.Run("caddyUsername/"+name, func(t *testing.T) {
			if _, err := db.Exec(`UPDATE servers SET proxy='{"type":"CADDY"}'`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("UPDATE applications SET is_http_basic_auth_enabled=true,http_basic_auth_username='demo',http_basic_auth_password=null"); err != nil {
				t.Fatal(err)
			}
			text, _ := json.Marshal(name)
			fields := `"http_basic_auth_username":` + string(text)
			for method, body := range map[string]string{
				"PATCH": fields, "POST": create + `"is_http_basic_auth_enabled":true,"http_basic_auth_password":"test",` + fields,
			} {
				found := errorsOf(t, method, "/api/v1/applications/app", body)
				if _, ok := found[username]; !ok || len(found) != 1 {
					t.Errorf("%s has the errors %v", method, found)
				}
			}
			if _, err := db.Exec("UPDATE applications SET is_http_basic_auth_enabled=false,http_basic_auth_username=$1", name); err != nil {
				t.Fatal(err)
			}
			turnOn := `"is_http_basic_auth_enabled":true,"http_basic_auth_password":"test"`
			if _, ok := errorsOf(t, "PATCH", "/api/v1/applications/app", turnOn)[username]; !ok {
				t.Error("turned on with a stored username that Caddy cannot use")
			}
			r := httptest.NewRequest("PATCH", "/api/v1/applications/app", strings.NewReader(`{"is_http_basic_auth_enabled":true,"http_basic_auth_username":"{a}\\","http_basic_auth_password":"test"}`))
			r.Header.Set("Content-Type", "application/json")
			r.SetPathValue("uuid", "app")
			w := httptest.NewRecorder()
			if service.Handle(Update)(w, r, principal); w.Code != 200 {
				t.Errorf("braces and a backslash at the end: want 200, got %d %s", w.Code, w.Body)
			}
			if _, err := db.Exec(`UPDATE servers SET proxy='{"type":"TRAEFIK"}'`); err != nil {
				t.Fatal(err)
			}
			r = httptest.NewRequest("PATCH", "/api/v1/applications/app", strings.NewReader("{"+turnOn+","+fields+"}"))
			r.Header.Set("Content-Type", "application/json")
			r.SetPathValue("uuid", "app")
			w = httptest.NewRecorder()
			if service.Handle(Update)(w, r, principal); w.Code != 200 {
				t.Errorf("Traefik: want 200, got %d %s", w.Code, w.Body)
			}
		})
	}
}
