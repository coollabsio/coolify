package applications

import (
	"context"
	"encoding/base64"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/database"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/runtimestore"
	"app/internal/schema"
	"app/internal/sqltext"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
)

func applicationAPI(t *testing.T) *apiwrite.Service {
	t.Helper()
	t.Setenv("COOLIFY_VERSION", "4.7.13")
	address := "sqlite:" + filepath.Join(t.TempDir(), "coolify.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := schema.CreateSQLite(t.Context(), address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	for _, query := range []sqltext.SQL{
		"INSERT INTO users (id,email) VALUES (1,'owner@example.com')",
		"INSERT INTO instance_settings (id,fqdn) VALUES (0,'https://taken.invalid')",
		"INSERT INTO teams (id,name) VALUES (1,'team')",
		"INSERT INTO projects (id,uuid,name,team_id) VALUES (1,'project','project',1)",
		"INSERT INTO environments (id,uuid,name,project_id) VALUES (1,'env','production',1)",
		"INSERT INTO servers (id,uuid,name,ip,team_id,private_key_id) VALUES (1,'server','server','192.0.2.1',1,1)",
		"INSERT INTO server_settings (server_id) VALUES (1)",
		"INSERT INTO standalone_dockers (id,name,uuid,network,server_id) VALUES (1,'docker','docker','coolify',1)",
		`INSERT INTO applications (id,uuid,name,environment_id,destination_id,destination_type,build_pack,git_repository,git_branch,ports_exposes,redirect,fqdn) VALUES (1,'app','original',1,1,'App\Models\StandaloneDocker','nixpacks','https://example.org/app.git','main','3000','both','https://app.example.org')`,
		"INSERT INTO application_settings (application_id,is_static,is_container_label_readonly_enabled) VALUES (1,true,true)",
		`UPDATE servers SET proxy='{"type":"NONE"}'`,
	} {
		if _, err := db.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}
	key, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	cache := redis.NewClient(&redis.Options{})
	cache.Close() // A failed cache flush must not require a Redis server.
	return &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db, Redis: cache}, Debug: true, Crypt: key}
}

func requestApp(t *testing.T, api *apiwrite.Service, body string, status int, want string) {
	t.Helper()
	method, path, handler := "PATCH", "/api/v1/applications/app", Update
	if body == "" {
		method, path, handler = "DELETE", path+"/destinations/unknown", RemoveDestination
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.SetPathValue("uuid", "app")
	req.SetPathValue("destination_uuid", "unknown")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.Handle(handler)(w, req, access.Principal{TeamID: 1, UserID: 1, Admin: true})
	if w.Code != status || !strings.Contains(w.Body.String(), want) {
		t.Errorf("%s: got %d %s, expected %d %s", body, w.Code, w.Body, status, want)
	}
}

func TestApplicationDeployPermission(t *testing.T) {
	api := applicationAPI(t)
	requestApp(t, api, "", 403, "Missing required permissions: deploy. Removing the destination")
	requestApp(t, api, `{"build_pack":"dockercompose"}`, 200, "app")
	for _, body := range []string{`{"base_directory":"/new","name":"wrong"}`, `{"docker_compose_location":"/new.yml","is_static":true}`} {
		requestApp(t, api, body, 403, "Missing required permissions: deploy. Changing the Compose path")
	}
	var name, path string
	var static bool
	if err := api.DB.QueryRow("SELECT name,docker_compose_location,is_static FROM applications JOIN application_settings ON application_id=applications.id").Scan(&name, &path, &static); err != nil || name != "original" || path != "/docker-compose.yaml" || static {
		t.Fatalf("%v %s %s %v", err, name, path, static)
	}
	requestApp(t, api, `{"base_directory":"/","docker_compose_location":"/docker-compose.yaml"}`, 200, "app")
	requestApp(t, api, `{"redirect":"www"}`, 422, "Set the redirect direction per compose service.")
}

func TestApplicationRoutesAndBuild(t *testing.T) {
	api := applicationAPI(t)
	requestApp(t, api, `{"build_pack":"static","domains":"https://new.example.org:8080","redirect":"www","is_spa":true}`, 200, "app")
	var fqdn, ports, nginx, overrides string
	var static bool
	if err := api.DB.QueryRow("SELECT fqdn,ports_exposes,custom_nginx_configuration,domain_port_overrides,is_static FROM applications JOIN application_settings ON application_id=applications.id").Scan(&fqdn, &ports, &nginx, &overrides, &static); err != nil {
		t.Fatal(err)
	}
	if fqdn != "https://new.example.org,https://www.new.example.org" || ports != "80" || static || nginx != base64.StdEncoding.EncodeToString([]byte(application.NginxConfiguration(true))) || strings.Count(overrides, "8080") != 2 {
		t.Errorf("%s %s %v %s %s", fqdn, ports, static, nginx, overrides)
	}
	requestApp(t, api, `{"domains":null,"is_container_label_readonly_enabled":false}`, 200, "app")
	requestApp(t, api, `{"domains":"https://new.example.org"}`, 422, "Domains cannot be edited")
	requestApp(t, api, `{"domains":null}`, 200, "app")
}

func TestApplicationLimits(t *testing.T) {
	for _, tc := range []struct {
		field   string
		value   any
		invalid bool
	}{
		{"limits_memory", "lots", true},
		{"limits_memory_swap", "-1", false},
		{"limits_memory_reservation", "512mb", false},
		{"limits_memory", "1.5g", false},
		{"limits_memory_swappiness", 101, true},
		{"limits_cpus", nil, true},
		{"limits_cpuset", nil, false},
		{"limits_cpu_shares", -1, true},
		{"health_check_interval", -5, true},
		{"health_check_timeout", 0, true},
		{"health_check_retries", 0, true},
		{"health_check_start_period", 1.5, true},
		{"health_check_start_period", 0, false},
		{"pre_deployment_command_container", nil, false},
		{"post_deployment_command_container", nil, false},
	} {
		in := apiwrite.Input{Map: apiwrite.M(tc.field, tc.value)}
		errors := in.Validate(nil, application.RulesFor(nil)...)
		if errors.Has(tc.field) != tc.invalid {
			t.Errorf("%s=%v invalid=%t: %s", tc.field, tc.value, tc.invalid, errors.First())
		}
	}
}

func TestManagedProxyLabels(t *testing.T) {
	api := applicationAPI(t)
	if _, err := api.DB.Exec(`UPDATE servers SET proxy='{"type":"TRAEFIK"}'`); err != nil {
		t.Fatal(err)
	}
	labels := func(want ...string) {
		t.Helper()
		var saved string
		if err := api.DB.QueryRow("SELECT custom_labels FROM applications").Scan(&saved); err != nil {
			t.Fatal(err)
		}
		for _, value := range want {
			if !strings.Contains(saved, value) {
				t.Errorf("missing %s in %s", value, saved)
			}
		}
	}
	requestApp(t, api, `{"ip_allowlist":"203.0.113.5/32"}`, 200, "app")
	labels("ipallowlist", "203.0.113.5/32", "loadbalancer.server.port=80")
	requestApp(t, api, `{"is_static":false}`, 200, "app")
	labels("loadbalancer.server.port=3000")
	requestApp(t, api, `{"domains":"https://www.taken.invalid","redirect":"non-www"}`, 409, "Domain conflicts detected.")
	requestApp(t, api, `{"domains":"http://192.0.2.10","redirect":"www"}`, 422, "Redirect requires both www and non-www domains")
	requestApp(t, api, `{"domains":"https://www.taken.invalid:8080","redirect":"non-www","force_domain_override":true}`, 200, "app")
	labels("Host(`taken.invalid`)", "Host(`www.taken.invalid`)", "loadbalancer.server.port=8080")
}

type destinationJobs []handoff.Job

func (jobs *destinationJobs) Push(_ context.Context, job handoff.Job) error {
	*jobs = append(*jobs, job)
	return nil
}

func TestRemoveUnavailableDestination(t *testing.T) {
	api := applicationAPI(t)
	for _, query := range []sqltext.SQL{
		"INSERT INTO servers (id,uuid,name,ip,team_id,private_key_id) VALUES (2,'secondary','Offline','192.0.2.2',1,1)",
		"INSERT INTO server_settings (server_id,is_reachable,is_usable) VALUES (2,false,false)",
		"INSERT INTO standalone_dockers (id,name,uuid,network,server_id) VALUES (2,'second','second','coolify',2)",
		"INSERT INTO additional_destinations (application_id,server_id,standalone_docker_id) VALUES (1,2,2)",
	} {
		if _, err := api.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	var jobs destinationJobs
	api.Queue = &jobs
	req := httptest.NewRequest("DELETE", "/api/v1/applications/app/destinations/second", nil)
	req.SetPathValue("uuid", "app")
	req.SetPathValue("destination_uuid", "second")
	w := httptest.NewRecorder()
	api.Handle(RemoveDestination)(w, req, access.Member(1, 1, "owner", nil))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"message":"Destination detached.","warnings":["Server Offline does not respond, so the containers of this application may still run there."]}` {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if len(jobs) != 1 || jobs[0].Class != `App\Events\ApplicationStatusChanged` {
		t.Errorf("unexpected destination events: %v", jobs)
	}
	var remaining int
	if err := api.DB.QueryRow("SELECT count(*) FROM additional_destinations").Scan(&remaining); err != nil || remaining != 0 {
		t.Errorf("remaining %d: %v", remaining, err)
	}
}

func TestComposeReloadIsAtomic(t *testing.T) {
	api := applicationAPI(t)
	requestApp(t, api, `{"build_pack":"dockercompose"}`, 200, "app")
	dir := t.TempDir()
	cache, err := runtimestore.Open("sqlite:" + filepath.Join(dir, "cache.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	api.Effects.Redis = cache
	api.Queue = &handoff.Queue{Config: handoff.Config{Redis: cache}}
	if _, err := api.DB.Exec("INSERT INTO private_keys (id,uuid,name,team_id,private_key) VALUES (1,'key','key',1,$1)", api.Crypt.EncryptString("test")); err != nil {
		t.Fatal(err)
	}
	api.Remote = remote.New(remote.Options{DB: api.DB, Key: api.Crypt, Config: &remote.Config{StorageDir: dir, HostKeyChecking: "off"}})
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\ncat >/dev/null\necho 'repository unavailable' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	reload := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("PATCH", "/api/v1/applications/app", strings.NewReader(`{"name":"new-name","docker_compose_location":"/new.yaml"}`))
		req.SetPathValue("uuid", "app")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.Handle(Update)(w, req, access.Member(1, 1, "owner", nil))
		return w
	}
	w := reload()
	if w.Code != 422 || !strings.Contains(w.Body.String(), "docker_compose_location") || !strings.Contains(w.Body.String(), "repository unavailable") || strings.Contains(w.Body.String(), "<br") {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	var name, path string
	if err := api.DB.QueryRow("SELECT name,docker_compose_location FROM applications").Scan(&name, &path); err != nil || name != "original" || path != "/docker-compose.yaml" {
		t.Fatalf("after rollback: %v %s %s", err, name, path)
	}

	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\ncat >/dev/null\necho 'services: {web: {image: nginx}}'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	w = reload()
	if w.Code != 200 {
		t.Fatalf("successful load: %d %s", w.Code, w.Body.String())
	}
	var raw string
	if err := api.DB.QueryRow("SELECT name,docker_compose_location,docker_compose_raw FROM applications").Scan(&name, &path, &raw); err != nil || name != "new-name" || path != "/new.yaml" || !strings.Contains(raw, "nginx") {
		t.Fatalf("after load: %v %s %s %s", err, name, path, raw)
	}
}
