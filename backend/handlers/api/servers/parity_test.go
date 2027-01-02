package servers

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"app/database/migrations"
	"app/handlers/api/destinations"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/schema"
	"app/internal/sqltext"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
)

type deletionQueue []handoff.Job

func (q *deletionQueue) Push(_ context.Context, job handoff.Job) error {
	if job.Class == `App\Actions\Server\DeleteServer` {
		*q = append(*q, job)
	}
	return nil
}

func TestServerParity(t *testing.T) {
	t.Setenv("COOLIFY_VERSION", "4.7.13")
	address := "sqlite:" + filepath.Join(t.TempDir(), "servers.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := schema.CreateSQLite(t.Context(), address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	exec := func(query sqltext.SQL) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO users (id,email) VALUES (1,'owner@example.com')")
	exec("INSERT INTO instance_settings (id) VALUES (0)")
	exec("INSERT INTO teams (id,name) VALUES (1,'team')")
	exec(`INSERT INTO servers (id,uuid,name,ip,team_id,private_key_id,proxy,hostinger_virtual_machine_id) VALUES (1,'server','server','192.0.2.1',1,1,'{"type":"NONE","unknown_host_status":503}',123)`)
	exec("INSERT INTO server_settings (server_id,is_metrics_enabled,is_swarm_manager) VALUES (1,false,true)")
	key, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	cache := redis.NewClient(&redis.Options{})
	cache.Close()
	api := &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db, Redis: cache}, Debug: true, Crypt: key}
	var jobs deletionQueue
	api.Queue = &jobs
	api.Remote = remote.New(remote.Options{DB: db, Key: key, Cache: remote.RedisCache{Values: cache, Locks: cache}})
	actor := access.Principal{TeamID: 1, UserID: 1, Admin: true}
	check := func(h apiwrite.Handler, method, path, body string, status int, want string) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/servers/server"+path, strings.NewReader(body))
		req.SetPathValue("uuid", "server")
		req.SetPathValue("server_uuid", "server")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.Handle(h)(w, req, actor)
		if w.Code != status || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s %s %s: got %d %s, want %d %s", method, path, body, w.Code, w.Body.String(), status, want)
		}
	}
	for _, field := range []string{"ip", "user", "port"} {
		for _, value := range []string{"null", `""`} {
			check(Update, "PATCH", "", `{"`+field+`":`+value+`}`, 422, `"`+field+`":["This field is required."]`)
		}
	}
	check(Update, "PATCH", "", `{"validate_private_key":"no"}`, 422, `"validate_private_key":[`)
	check(UpdateProxy, "PATCH", "/proxy", `{"unknown_host_status":404}`, 403, "the status for unknown hosts")
	check(UpdateProxy, "PATCH", "/proxy", `{"unknown_host_status":"503"}`, 200, `"unknown_host_status":503`)
	check(UpdateSentinel, "PATCH", "/sentinel", `{"is_metrics_enabled":true}`, 422, "Sentinel does not run on Swarm servers.")
	check(destinations.Create, "POST", "/destinations", `{"network":"HoSt"}`, 422, "reserved by Docker")
	exec("INSERT INTO swarm_dockers (id,name,uuid,network,server_id) VALUES (10,'network','server','test-net',1)")
	exec("INSERT INTO projects (id,uuid,name,team_id) VALUES (1,'project','project',1)")
	exec("INSERT INTO environments (id,uuid,name,project_id) VALUES (1,'env','production',1)")
	exec(`INSERT INTO services (docker_compose_raw,compose_parsing_version,environment_id,id,name,uuid,server_id,destination_type,destination_id) VALUES ('services: {}','4',1,11,'service','service',1,'App\Models\SwarmDocker',10)`)
	check(destinations.Delete, "DELETE", "/destinations/server", "", 409, "Destination has attached resources, detach first.")
	exec("DELETE FROM services WHERE id=11")
	exec("DELETE FROM swarm_dockers WHERE id=10")
	exec("UPDATE server_settings SET is_swarm_manager=false,server_role='build',is_build_server_sentinel_enabled=false")
	check(UpdateSentinel, "PATCH", "/sentinel", `{"is_metrics_enabled":true}`, 422, "Sentinel is off on this build server.")
	check(Delete, "DELETE", "?delete_from_provider=true", "", 422, "No hostinger token found for this team.")
	check(SwitchTunnel(false), "POST", "/cloudflare-tunnel/disable", "", 200, `"warnings":[]`)
	exec("UPDATE server_settings SET is_cloudflare_tunnel=true")
	check(SwitchTunnel(false), "POST", "/cloudflare-tunnel/disable", "", 403, "Disabling the tunnel removes")
	check(UpdateTunnel, "PATCH", "/cloudflare-tunnel", `{"is_cloudflare_tunnel":false}`, 403, "Disabling the tunnel removes")
	exec(`UPDATE servers SET server_metadata='{"transfer":{"status":"transferred"}}'`)
	actor, err = access.ForSession(t.Context(), db, 1, 1, "owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{false, true} {
		check(SwitchTunnel(enabled), "POST", "/cloudflare-tunnel", "", 422, "This server is managed by another Coolify instance.")
	}

	exec("UPDATE servers SET server_metadata=NULL,ip_previous='192.0.2.2'")
	exec("UPDATE server_settings SET force_disabled=true,cloudflare_tunnel_id='tunnel',is_reachable=false")
	check(SwitchTunnel(false), "POST", "/cloudflare-tunnel/disable", "", 200, `"warnings":["The server server did not respond.`)
	var restored bool
	if err := db.QueryRow("SELECT s.ip='192.0.2.2' AND NOT t.is_cloudflare_tunnel AND t.cloudflare_tunnel_id IS NULL FROM servers s JOIN server_settings t ON t.server_id=s.id WHERE s.id=1").Scan(&restored); err != nil || !restored {
		t.Fatalf("restore: %v, %v", restored, err)
	}
	check(UpdateTunnel, "PATCH", "/cloudflare-tunnel", `{"is_cloudflare_tunnel":false}`, 200, `"warnings":[]`)
	exec("INSERT INTO private_keys(id,uuid,team_id,name,private_key) VALUES (1,'old',1,'old','unused'),(2,'new',1,'new','unused')")
	exec("UPDATE servers SET ip='0.0.0.0'")
	check(Update, "PATCH", "", `{"ip":"1.2.3.4","name":"wrong","private_key_uuid":"new"}`, 422, "Server is not reachable. Check this documentation for further help. Error: Server skipped.")
	var unchanged bool
	if err := db.QueryRow("SELECT ip='0.0.0.0' AND name='server' AND private_key_id=1 FROM servers WHERE id=1").Scan(&unchanged); err != nil || !unchanged {
		t.Fatalf("failed key test changed server: %v", err)
	}
	check(Update, "PATCH", "", `{"private_key_uuid":"new","validate_private_key":false}`, 201, `"uuid":"server"`)
	var saved int
	if err := db.QueryRow("SELECT private_key_id FROM servers WHERE id=1").Scan(&saved); err != nil || saved != 2 {
		t.Fatalf("offline key update: %d %v", saved, err)
	}
	exec("INSERT INTO cloud_provider_tokens(id,uuid,team_id,provider,name,token) VALUES (10,'token',1,'hostinger','test','unused')")
	check(Delete, "DELETE", "?delete_from_provider=true&remove_ssh_key=true", "", 422, "The server is not reachable")
	check(Delete, "DELETE", "?delete_from_provider=true", "", 200, "Server deleted.")
	if len(jobs) != 1 {
		t.Fatalf("got %d deletions", len(jobs))
	}
	var args map[string]any
	raw, err := json.Marshal(jobs[0].Args)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]any{"deleteFromHostinger": true, "hostingerVirtualMachineId": float64(123), "deleteFromHetzner": false, "deleteFromDigitalOcean": false, "deleteFromVultr": false, "sentinelStopAttempted": false, "removeResourcesFromServer": true} {
		if args[name] != want {
			t.Errorf("%s got %v want %v", name, args[name], want)
		}
	}
}
