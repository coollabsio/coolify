package dbstart

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"app/database/migrations"
	"app/internal/access"
	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/envvars"
	"app/internal/outbound"
	"app/internal/remote"
	"app/internal/runtimestore"
	"app/internal/schema"
	"app/internal/secretmanager"
	"app/internal/serverstate"
	"app/internal/sqltext"
	"go.laravel.com/crypt"
)

func TestDatabaseStartOutput(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"KEY":"synthetic-value","OTHER":"second-value"}`)
	}))
	defer source.Close()
	t.Setenv("APP_ENV", "testing")
	t.Setenv("COOLIFY_OUTBOUND_FIXTURE", source.URL)
	t.Setenv("COOLIFY_VERSION", "4.7.13")
	const ssh = `#!/bin/sh
cat >/dev/null
printf 'out synthetic-'
printf 'value\n'
printf 'err synthetic-value second-value' >&2
exit 1
`
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(ssh), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	address := "sqlite:" + filepath.Join(dir, "start.sqlite")
	db, err := database.Open(address, database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := schema.CreateSQLite(ctx, address, db, migrations.Services{Log: t.Logf}); err != nil {
		t.Fatal(err)
	}
	cache, err := runtimestore.Open("sqlite:" + filepath.Join(dir, "cache.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	key, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query sqltext.SQL, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO teams (id,name) VALUES (1,'team')")
	exec("INSERT INTO projects (id,uuid,name,team_id) VALUES (1,'project','project',1)")
	exec("INSERT INTO environments (id,uuid,name,project_id) VALUES (1,'env','production',1)")
	exec("INSERT INTO private_keys (id,uuid,name,team_id,private_key) VALUES (1,'key','key',1,$1)", key.EncryptString("test"))
	exec("INSERT INTO servers (id,uuid,name,ip,team_id,private_key_id) VALUES (1,'server','server','192.0.2.1',1,1)")
	exec("INSERT INTO server_settings (server_id) VALUES (1)")
	exec("INSERT INTO standalone_dockers (id,name,uuid,network,server_id) VALUES (1,'docker','docker','coolify',1)")
	exec(`INSERT INTO standalone_redis (id,uuid,name,environment_id,destination_id,destination_type) VALUES (1,'redis','redis',1,1,'App\Models\StandaloneDocker')`)
	exec("INSERT INTO integration_tokens (id,uuid,team_id,provider,name,token,capabilities) VALUES (1,'token',1,'doppler','test',$1,'[]')", key.EncryptString("test"))
	exec(`INSERT INTO secret_manager_links (uuid,resourceable_type,resourceable_id,integration_token_id) VALUES ('link','App\Models\StandaloneRedis',1,1)`)
	exec(`INSERT INTO environment_variables (uuid,key,value,resourceable_type,resourceable_id) VALUES ('var','REDIS_PASSWORD',$1,'App\Models\StandaloneRedis',1)`, key.EncryptString(`s:18:"test-{{vault.KEY}}";`))
	write := &apiwrite.Service{DB: db, Effects: &access.Effects{Writer: db}, Crypt: key, HTTP: outbound.New(db, false)}
	runner := remote.New(remote.Options{DB: db, Key: key, Config: &remote.Config{StorageDir: dir, HostKeyChecking: "off"}})
	deps := Deps{&serverstate.Env{DB: db, Write: write, Remote: runner, Cache: remote.RedisCache{Values: cache}, Now: time.Now}}
	resource, err := Load(ctx, deps, "StandaloneRedis", 1)
	if err != nil {
		t.Fatal(err)
	}
	check := func(stdout, stderr string) {
		t.Helper()
		run, err := activity.LogStart(ctx, write, deps.Now, resource.Model.Class, 1, "redis", resource.server.Server.Server)
		if err != nil {
			t.Fatal(err)
		}
		if err := deps.Run(ctx, resource, run); err == nil || err.Error() != stderr {
			t.Errorf("start error = %v, want %q", err, stderr)
		}
		var raw string
		if err := db.QueryRow("SELECT description FROM activity_log WHERE id=$1", run.ID()).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var entries []struct{ Type, Output string }
		if err := json.Unmarshal([]byte(raw), &entries); err != nil {
			t.Fatal(err)
		}
		output := map[string]string{}
		for _, entry := range entries {
			output[entry.Type] += entry.Output
		}
		if output["out"] != stdout || output["err"] != stderr {
			t.Errorf("stored output = %q", output)
		}
	}
	check("out <REDACTED>\n", "err <REDACTED> <REDACTED>")
	exec("UPDATE integration_tokens SET restrict_to_environments=true")
	exec("INSERT INTO environment_integration_token VALUES (1,1)")
	if err := write.InTx(ctx, func(u *apiwrite.Unit) error {
		records, err := u.List(resource.Model.Type, "id", "id=1")
		if err != nil {
			return err
		}
		owner, err := envvars.OwnerOf(u, records[0])
		if err != nil {
			return err
		}
		resolver := secretmanager.For(u, owner, "")
		resolve := func(r *secretmanager.Resolver, want string, message string) {
			t.Helper()
			got, _, err := r.ResolveText("REDIS_PASSWORD", false, "{{vault.KEY}}")
			if got != want || err == nil && message != "" || err != nil && err.Error() != message {
				t.Errorf("resolution error %v, want %q, value matched %t", err, message, got == want)
			}
		}
		resolve(resolver, "synthetic-value", "")
		if _, err := u.Tx.ExecContext(ctx, "DELETE FROM environment_integration_token"); err != nil {
			return err
		}
		resolve(resolver, "", "The secret manager source is no longer available.")
		resolve(secretmanager.For(u, owner, ""), "", "This secret manager is unavailable in this environment.")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	exec("DELETE FROM secret_manager_links")
	exec("UPDATE environment_variables SET value=$1", key.EncryptString(`s:15:"synthetic-value";`))
	check("out synthetic-value\n", "err synthetic-value second-value")
}
